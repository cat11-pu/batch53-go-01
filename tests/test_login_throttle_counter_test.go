package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-a-12"
)

func baseConfig() impl.ThrottleConfig {
	return impl.ThrottleConfig{
		Window:           10 * time.Minute,
		Threshold:        3,
		BaseBackoff:      30 * time.Second,
		MaxBackoff:       5 * time.Minute,
		MaxEntriesPerDim: 8,
	}
}

func key(account, subnet, device string) impl.FailureKey {
	return impl.FailureKey{Account: account, Subnet: subnet, Device: device}
}

func at(minutes int) time.Time {
	return time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC).Add(time.Duration(minutes) * time.Minute)
}

func mustRecord(t *testing.T, c *impl.LoginThrottleCounter, k impl.FailureKey, now time.Time) impl.ThrottleState {
	t.Helper()
	state, err := c.RecordFailure(k, now)
	if err != nil {
		t.Fatalf("record failure %+v: %v", k, err)
	}
	return state
}

func TestRecordFailureRejectsBadKey(t *testing.T) {
	c := impl.NewLoginThrottleCounter(baseConfig())
	cases := []impl.FailureKey{
		{Account: "", Subnet: "10.1.0.0/16", Device: "dev-1"},
		{Account: "acc-1", Subnet: "", Device: "dev-1"},
		{Account: "acc-1", Subnet: "not-a-cidr", Device: "dev-1"},
		{Account: "acc-1", Subnet: "10.1.0.0/16", Device: ""},
	}
	for _, k := range cases {
		if _, err := c.RecordFailure(k, at(0)); !errors.Is(err, impl.ErrBadKey) {
			t.Fatalf("key %+v: want ErrBadKey, got %v", k, err)
		}
	}
}

func TestRecordFailureCountsAllDimensions(t *testing.T) {
	c := impl.NewLoginThrottleCounter(baseConfig())
	state := mustRecord(t, c, key("acc-1", "10.1.0.0/16", "dev-1"), at(0))
	if state.Account != 1 || state.Subnet != 1 || state.Device != 1 {
		t.Fatalf("want one failure in every dimension, got %+v", state)
	}
	if state.Locked || state.Level != 0 {
		t.Fatalf("a single failure must not lock, got %+v", state)
	}
}

func TestRecordFailureLocksAtThreshold(t *testing.T) {
	c := impl.NewLoginThrottleCounter(baseConfig())
	k := key("acc-1", "10.1.0.0/16", "dev-1")
	for i := 0; i < 3; i++ {
		mustRecord(t, c, k, at(0))
	}
	state, err := c.Check(k, at(0))
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if !state.Locked || state.Level != 1 {
		t.Fatalf("want lock level 1, got %+v", state)
	}
	if state.Backoff != 30*time.Second {
		t.Fatalf("want backoff 30s, got %v", state.Backoff)
	}
	if !state.LockedUntil.Equal(at(0).Add(30 * time.Second)) {
		t.Fatalf("want lock until %v, got %v", at(0).Add(30*time.Second), state.LockedUntil)
	}
}

func TestRecordFailureEscalatesBackoff(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxBackoff = 50 * time.Second
	c := impl.NewLoginThrottleCounter(cfg)
	k := key("acc-1", "10.1.0.0/16", "dev-1")
	for i := 0; i < 3; i++ {
		mustRecord(t, c, k, at(0))
	}
	state := mustRecord(t, c, k, at(1))
	if state.Level != 2 {
		t.Fatalf("want level 2, got %+v", state)
	}
	if state.Backoff != 50*time.Second {
		t.Fatalf("backoff must be capped at 50s, got %v", state.Backoff)
	}
	state = mustRecord(t, c, k, at(2))
	if state.Level != 3 || state.Backoff != 50*time.Second {
		t.Fatalf("want level 3 with a capped backoff, got %+v", state)
	}
}

func TestCheckReportsLockWithoutChangingCounts(t *testing.T) {
	c := impl.NewLoginThrottleCounter(baseConfig())
	k := key("acc-1", "10.1.0.0/16", "dev-1")
	mustRecord(t, c, k, at(0))
	mustRecord(t, c, k, at(1))
	first, err := c.Check(k, at(1))
	if err != nil {
		t.Fatalf("first check: %v", err)
	}
	second, err := c.Check(k, at(1))
	if err != nil {
		t.Fatalf("second check: %v", err)
	}
	if first.Account != 2 || second.Account != 2 || first.Subnet != 2 || second.Device != 2 {
		t.Fatalf("check changed counts: first %+v second %+v", first, second)
	}
	if first.Locked || second.Locked {
		t.Fatalf("two failures must not lock, got %+v", second)
	}
}

func TestCheckAfterLockExpires(t *testing.T) {
	c := impl.NewLoginThrottleCounter(baseConfig())
	k := key("acc-1", "10.1.0.0/16", "dev-1")
	for i := 0; i < 3; i++ {
		mustRecord(t, c, k, at(0))
	}
	state, err := c.Check(k, at(0).Add(31*time.Second))
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if state.Locked {
		t.Fatalf("lock must be over after the deadline, got %+v", state)
	}
	if state.Account != 3 {
		t.Fatalf("counts must survive an expired lock, got %+v", state)
	}
}

func TestRecordSuccessClearsAccountDimension(t *testing.T) {
	c := impl.NewLoginThrottleCounter(baseConfig())
	k := key("acc-1", "10.1.0.0/16", "dev-1")
	mustRecord(t, c, k, at(0))
	mustRecord(t, c, k, at(1))
	if err := c.RecordSuccess(k, at(2)); err != nil {
		t.Fatalf("record success: %v", err)
	}
	state, err := c.Check(k, at(2))
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if state.Account != 0 {
		t.Fatalf("account dimension must be cleared, got %+v", state)
	}
}

func TestRecordSuccessRejectsBadKey(t *testing.T) {
	c := impl.NewLoginThrottleCounter(baseConfig())
	if err := c.RecordSuccess(key("acc-1", "10.1.0.0/16", ""), at(0)); !errors.Is(err, impl.ErrBadKey) {
		t.Fatalf("want ErrBadKey, got %v", err)
	}
}

func TestResetDimensionRemovesOnlyThatDimension(t *testing.T) {
	c := impl.NewLoginThrottleCounter(baseConfig())
	mustRecord(t, c, key("acc-1", "10.1.0.0/16", "dev-1"), at(0))
	if got := c.ResetDimension(impl.DimDevice, "dev-1"); got != 1 {
		t.Fatalf("want one removed entry, got %d", got)
	}
	if _, ok := c.Entry(impl.DimDevice, "dev-1"); ok {
		t.Fatalf("device entry must be gone")
	}
	if _, ok := c.Entry(impl.DimAccount, "acc-1"); !ok {
		t.Fatalf("account entry must survive")
	}
}

func TestEntryLimitRejectsNewKey(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxEntriesPerDim = 1
	c := impl.NewLoginThrottleCounter(cfg)
	first := key("acc-1", "10.1.0.0/16", "dev-1")
	mustRecord(t, c, first, at(0))
	if _, err := c.RecordFailure(key("acc-2", "10.2.0.0/16", "dev-2"), at(1)); !errors.Is(err, impl.ErrDimensionFull) {
		t.Fatalf("want ErrDimensionFull, got %v", err)
	}
	mustRecord(t, c, first, at(2))
	state, err := c.Check(first, at(2))
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if state.Account != 2 {
		t.Fatalf("existing entry must keep counting, got %+v", state)
	}
}

func TestTopOrdersByCountThenName(t *testing.T) {
	c := impl.NewLoginThrottleCounter(baseConfig())
	hot := key("acc-1", "10.1.0.0/16", "dev-1")
	mild := key("acc-2", "10.2.0.0/16", "dev-2")
	cold := key("acc-3", "10.3.0.0/16", "dev-3")
	for i := 0; i < 3; i++ {
		mustRecord(t, c, hot, at(0))
	}
	for i := 0; i < 2; i++ {
		mustRecord(t, c, mild, at(0))
	}
	mustRecord(t, c, cold, at(0))
	top := c.Top(4)
	if len(top) != 4 {
		t.Fatalf("want 4 entries, got %d", len(top))
	}
	want := []struct {
		dim string
		id  string
	}{
		{impl.DimAccount, "acc-1"},
		{impl.DimDevice, "dev-1"},
		{impl.DimSubnet, "10.1.0.0/16"},
		{impl.DimAccount, "acc-2"},
	}
	for i, entry := range top {
		if entry.Dimension != want[i].dim || entry.ID != want[i].id {
			t.Fatalf("entry %d: want %s/%s, got %s/%s", i, want[i].dim, want[i].id, entry.Dimension, entry.ID)
		}
	}
}

func TestSubnetAggregatesByPrefix(t *testing.T) {
	c := impl.NewLoginThrottleCounter(baseConfig())
	mustRecord(t, c, key("acc-1", "10.1.0.0/16", "dev-1"), at(0))
	mustRecord(t, c, key("acc-2", "10.1.0.0/16", "dev-2"), at(1))
	state, err := c.Check(key("acc-9", "10.1.2.0/24", "dev-9"), at(2))
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if state.Subnet != 2 {
		t.Fatalf("want the enclosing subnet count 2, got %+v", state)
	}
	if state.Account != 0 || state.Device != 0 {
		t.Fatalf("account and device must stay empty, got %+v", state)
	}
}

func TestConcurrentFailuresAreAtomic(t *testing.T) {
	c := impl.NewLoginThrottleCounter(baseConfig())
	k := key("acc-1", "10.1.0.0/16", "dev-1")
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = c.RecordFailure(k, at(0))
		}()
	}
	wg.Wait()
	state, err := c.Check(k, at(0))
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if state.Account != 64 || state.Subnet != 64 || state.Device != 64 {
		t.Fatalf("want 64 failures in every dimension, got %+v", state)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	c := impl.NewLoginThrottleCounter(baseConfig())
	k := key("acc-1", "10.1.0.0/16", "dev-1")
	for i := 0; i < 3; i++ {
		mustRecord(t, c, k, at(0))
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := impl.NewLoginThrottleCounter(baseConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	state, err := restored.Check(k, at(0).Add(time.Second))
	if err != nil {
		t.Fatalf("check after restore: %v", err)
	}
	if state.Account != 3 || !state.Locked {
		t.Fatalf("want three failures under lock after restore, got %+v", state)
	}
}

func TestRestoreRejectsCorruptPayload(t *testing.T) {
	c := impl.NewLoginThrottleCounter(baseConfig())
	mustRecord(t, c, key("acc-1", "10.1.0.0/16", "dev-1"), at(0))
	if err := c.Restore([]byte("<<<broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("want ErrBadSnapshot, got %v", err)
	}
	if _, ok := c.Entry(impl.DimAccount, "acc-1"); !ok {
		t.Fatalf("existing entry disappeared after a rejected restore")
	}
}

package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-r4"
)

var baseTime = time.Date(2024, 5, 6, 8, 0, 0, 0, time.UTC)

func newQuota() *impl.SlowlorisQuota {
	return impl.NewSlowlorisQuota(impl.QuotaConfig{
		GlobalLimit:      8,
		DefaultPeerLimit: 3,
		HeaderTimeout:    2 * time.Second,
		BodyTimeout:      10 * time.Second,
	})
}

func TestAcquireReturnsBoundLease(t *testing.T) {
	q := newQuota()
	if err := q.Advance(baseTime); err != nil {
		t.Fatalf("advance: %v", err)
	}
	lease, err := q.Acquire("10.0.0.1", "conn-a")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if lease.ConnID != "conn-a" || lease.Peer != "10.0.0.1" || lease.Stage != "header" {
		t.Fatalf("lease = %+v", lease)
	}
	if !lease.AcquiredAt.Equal(baseTime) || !lease.LastSeen.Equal(baseTime) {
		t.Fatalf("lease timestamps = %+v", lease)
	}
	if got := q.GlobalActive(); got != 1 {
		t.Fatalf("global active = %d, want 1", got)
	}
	if got := q.PeerActive("10.0.0.1"); got != 1 {
		t.Fatalf("peer active = %d, want 1", got)
	}
	if got := q.Stats().Acquired; got != 1 {
		t.Fatalf("acquired = %d, want 1", got)
	}
}

func TestAcquireRejectsInvalidInput(t *testing.T) {
	q := newQuota()
	if err := q.Advance(baseTime); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if _, err := q.Acquire("", "conn-a"); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty peer: want ErrInvalidInput, got %v", err)
	}
	if _, err := q.Acquire("10.0.0.1", ""); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty connID: want ErrInvalidInput, got %v", err)
	}
	if _, err := q.Acquire("10.0.0.1", "conn-a"); err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if _, err := q.Acquire("10.0.0.1", "conn-a"); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("duplicate connID: want ErrInvalidInput, got %v", err)
	}
	if got := q.GlobalActive(); got != 1 {
		t.Fatalf("global active = %d, want 1", got)
	}
}

func TestAcquireEnforcesPeerQuota(t *testing.T) {
	q := impl.NewSlowlorisQuota(impl.QuotaConfig{
		GlobalLimit:      8,
		DefaultPeerLimit: 2,
		HeaderTimeout:    2 * time.Second,
		BodyTimeout:      10 * time.Second,
	})
	if err := q.Advance(baseTime); err != nil {
		t.Fatalf("advance: %v", err)
	}
	for _, connID := range []string{"conn-a", "conn-b"} {
		if _, err := q.Acquire("10.0.0.1", connID); err != nil {
			t.Fatalf("acquire %s: %v", connID, err)
		}
	}
	if _, err := q.Acquire("10.0.0.1", "conn-c"); !errors.Is(err, impl.ErrPeerQuota) {
		t.Fatalf("third conn: want ErrPeerQuota, got %v", err)
	}
	if got := q.PeerActive("10.0.0.1"); got != 2 {
		t.Fatalf("peer active = %d, want 2", got)
	}
	if got := q.Stats().Rejected; got != 1 {
		t.Fatalf("rejected = %d, want 1", got)
	}
	if got := q.GlobalActive(); got != 2 {
		t.Fatalf("global active = %d, want 2", got)
	}
}

func TestAcquireEvictsLeastRecentWhenGlobalFull(t *testing.T) {
	q := impl.NewSlowlorisQuota(impl.QuotaConfig{
		GlobalLimit:      2,
		DefaultPeerLimit: 4,
		HeaderTimeout:    time.Minute,
		BodyTimeout:      time.Minute,
	})
	if err := q.Advance(baseTime); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if _, err := q.Acquire("10.0.0.1", "conn-a"); err != nil {
		t.Fatalf("acquire conn-a: %v", err)
	}
	if err := q.Advance(baseTime.Add(time.Second)); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if _, err := q.Acquire("10.0.0.2", "conn-b"); err != nil {
		t.Fatalf("acquire conn-b: %v", err)
	}
	if err := q.Advance(baseTime.Add(2 * time.Second)); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if _, err := q.Acquire("10.0.0.3", "conn-c"); err != nil {
		t.Fatalf("acquire conn-c: %v", err)
	}
	evictions := q.Evictions()
	if len(evictions) != 1 {
		t.Fatalf("evictions = %d, want 1", len(evictions))
	}
	if evictions[0].ConnID != "conn-b" || evictions[0].Reason != "quota" || evictions[0].Age != time.Second {
		t.Fatalf("eviction = %+v", evictions[0])
	}
	if got := q.GlobalActive(); got != 2 {
		t.Fatalf("global active = %d, want 2", got)
	}
	if got := q.Stats().Evicted; got != 1 {
		t.Fatalf("evicted = %d, want 1", got)
	}
}

func TestTouchRejectsUnknownLeaseAndBadStage(t *testing.T) {
	q := newQuota()
	if err := q.Advance(baseTime); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if err := q.Touch(impl.ConnLease{ConnID: "ghost", Peer: "10.0.0.1"}, "header"); !errors.Is(err, impl.ErrLeaseUnknown) {
		t.Fatalf("unknown lease: want ErrLeaseUnknown, got %v", err)
	}
	lease, err := q.Acquire("10.0.0.1", "conn-a")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := q.Touch(lease, ""); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty stage: want ErrInvalidInput, got %v", err)
	}
	if err := q.Touch(lease, "upgrade"); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("bad stage: want ErrInvalidInput, got %v", err)
	}
	if got := q.GlobalActive(); got != 1 {
		t.Fatalf("global active = %d, want 1", got)
	}
}

func TestTouchRejectsBodyToHeader(t *testing.T) {
	q := newQuota()
	if err := q.Advance(baseTime); err != nil {
		t.Fatalf("advance: %v", err)
	}
	lease, err := q.Acquire("10.0.0.1", "conn-a")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := q.Touch(lease, "body"); err != nil {
		t.Fatalf("touch body: %v", err)
	}
	if err := q.Touch(lease, "header"); !errors.Is(err, impl.ErrInvalidStage) {
		t.Fatalf("body to header: want ErrInvalidStage, got %v", err)
	}
	if got := q.GlobalActive(); got != 1 {
		t.Fatalf("global active = %d, want 1", got)
	}
}

func TestTouchHeaderTimeoutExpiresLease(t *testing.T) {
	q := newQuota()
	if err := q.Advance(baseTime); err != nil {
		t.Fatalf("advance: %v", err)
	}
	lease, err := q.Acquire("10.0.0.1", "conn-a")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := q.Advance(baseTime.Add(3 * time.Second)); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if err := q.Touch(lease, "header"); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("late touch: want ErrLeaseExpired, got %v", err)
	}
	if got := q.GlobalActive(); got != 0 {
		t.Fatalf("global active = %d, want 0", got)
	}
	if got := q.Stats().Expired; got != 1 {
		t.Fatalf("expired = %d, want 1", got)
	}
}

func TestTouchBodyTimeoutExpiresLease(t *testing.T) {
	q := impl.NewSlowlorisQuota(impl.QuotaConfig{
		GlobalLimit:      8,
		DefaultPeerLimit: 3,
		HeaderTimeout:    60 * time.Second,
		BodyTimeout:      10 * time.Second,
	})
	if err := q.Advance(baseTime); err != nil {
		t.Fatalf("advance: %v", err)
	}
	lease, err := q.Acquire("10.0.0.1", "conn-a")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := q.Advance(baseTime.Add(time.Second)); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if err := q.Touch(lease, "body"); err != nil {
		t.Fatalf("touch body: %v", err)
	}
	if err := q.Advance(baseTime.Add(11 * time.Second)); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if err := q.Touch(lease, "body"); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("late body touch: want ErrLeaseExpired, got %v", err)
	}
	if got := q.Stats().Expired; got != 1 {
		t.Fatalf("expired = %d, want 1", got)
	}
}

func TestReleaseIsIdempotent(t *testing.T) {
	q := newQuota()
	if err := q.Advance(baseTime); err != nil {
		t.Fatalf("advance: %v", err)
	}
	lease, err := q.Acquire("10.0.0.1", "conn-a")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := q.Release(lease); err != nil {
		t.Fatalf("release: %v", err)
	}
	if err := q.Release(lease); err != nil {
		t.Fatalf("second release: %v", err)
	}
	if got := q.GlobalActive(); got != 0 {
		t.Fatalf("global active = %d, want 0", got)
	}
	if got := q.Stats().Released; got != 1 {
		t.Fatalf("released = %d, want 1", got)
	}
	if err := q.Release(impl.ConnLease{}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty lease: want ErrInvalidInput, got %v", err)
	}
}

func TestSweepReturnsExpiredSortedByConnID(t *testing.T) {
	q := newQuota()
	if err := q.Advance(baseTime); err != nil {
		t.Fatalf("advance: %v", err)
	}
	for _, connID := range []string{"conn-b", "conn-a"} {
		if _, err := q.Acquire("10.0.0.1", connID); err != nil {
			t.Fatalf("acquire %s: %v", connID, err)
		}
	}
	evictions := q.Sweep(baseTime.Add(3 * time.Second))
	if len(evictions) != 2 {
		t.Fatalf("evictions = %d, want 2", len(evictions))
	}
	if evictions[0].ConnID != "conn-a" || evictions[1].ConnID != "conn-b" {
		t.Fatalf("evictions not sorted: %+v", evictions)
	}
	for _, ev := range evictions {
		if ev.Reason != "header-timeout" || ev.Age != 3*time.Second {
			t.Fatalf("eviction = %+v", ev)
		}
	}
	if got := q.GlobalActive(); got != 0 {
		t.Fatalf("global active = %d, want 0", got)
	}
	if got := q.Stats().Expired; got != 2 {
		t.Fatalf("expired = %d, want 2", got)
	}
}

func TestSweepKeepsFreshLease(t *testing.T) {
	q := newQuota()
	if err := q.Advance(baseTime); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if _, err := q.Acquire("10.0.0.1", "conn-a"); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if got := q.Sweep(baseTime.Add(time.Second)); len(got) != 0 {
		t.Fatalf("fresh lease should survive, got %+v", got)
	}
	if got := q.GlobalActive(); got != 1 {
		t.Fatalf("global active = %d, want 1", got)
	}
	if got := q.Stats().Expired; got != 0 {
		t.Fatalf("expired = %d, want 0", got)
	}
}

func TestSetPeerLimitOverridesDefault(t *testing.T) {
	q := newQuota()
	if err := q.Advance(baseTime); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if err := q.SetPeerLimit("10.0.0.9", 1); err != nil {
		t.Fatalf("set peer limit: %v", err)
	}
	if _, err := q.Acquire("10.0.0.9", "conn-a"); err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if _, err := q.Acquire("10.0.0.9", "conn-b"); !errors.Is(err, impl.ErrPeerQuota) {
		t.Fatalf("second acquire: want ErrPeerQuota, got %v", err)
	}
	if err := q.SetPeerLimit("", 1); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty peer: want ErrInvalidInput, got %v", err)
	}
	if err := q.SetPeerLimit("10.0.0.9", 0); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("zero limit: want ErrInvalidInput, got %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := q.Acquire("10.0.0.1", fmt.Sprintf("conn-p1-%d", i)); err != nil {
			t.Fatalf("default peer limit acquire %d: %v", i, err)
		}
	}
}

func TestSnapshotRestoreKeepsLeases(t *testing.T) {
	q := newQuota()
	if err := q.Advance(baseTime); err != nil {
		t.Fatalf("advance: %v", err)
	}
	for _, connID := range []string{"conn-a", "conn-b"} {
		if _, err := q.Acquire("10.0.0.1", connID); err != nil {
			t.Fatalf("acquire %s: %v", connID, err)
		}
	}
	data, err := q.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("snapshot: len=%d err=%v", len(data), err)
	}
	restored := newQuota()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := restored.GlobalActive(); got != 2 {
		t.Fatalf("global active after restore = %d, want 2", got)
	}
	if got := restored.PeerActive("10.0.0.1"); got != 2 {
		t.Fatalf("peer active after restore = %d, want 2", got)
	}
	evictions := restored.Sweep(baseTime.Add(3 * time.Second))
	if len(evictions) != 2 {
		t.Fatalf("sweep after restore = %d, want 2", len(evictions))
	}
	if evictions[0].Reason != "header-timeout" || evictions[0].Age != 3*time.Second {
		t.Fatalf("eviction after restore = %+v", evictions[0])
	}
}

func TestStatsAggregatesQuotaLifecycle(t *testing.T) {
	q := newQuota()
	if err := q.Advance(baseTime); err != nil {
		t.Fatalf("advance: %v", err)
	}
	first, err := q.Acquire("10.0.0.1", "conn-a")
	if err != nil {
		t.Fatalf("acquire conn-a: %v", err)
	}
	if _, err := q.Acquire("10.0.0.2", "conn-b"); err != nil {
		t.Fatalf("acquire conn-b: %v", err)
	}
	if err := q.Touch(first, "body"); err != nil {
		t.Fatalf("touch body: %v", err)
	}
	if err := q.Release(first); err != nil {
		t.Fatalf("release: %v", err)
	}
	if _, err := q.Acquire("10.0.0.3", "conn-c"); err != nil {
		t.Fatalf("acquire conn-c: %v", err)
	}
	stats := q.Stats()
	if stats.Acquired != 3 || stats.Released != 1 || stats.Active != 2 || stats.Peers != 2 {
		t.Fatalf("stats = %+v", stats)
	}
	if stats.Rejected != 0 || stats.Evicted != 0 || stats.Expired != 0 {
		t.Fatalf("unexpected counters: %+v", stats)
	}
}

func TestConcurrentAcquireRespectsPeerLimit(t *testing.T) {
	q := impl.NewSlowlorisQuota(impl.QuotaConfig{
		GlobalLimit:      100,
		DefaultPeerLimit: 4,
		HeaderTimeout:    time.Minute,
		BodyTimeout:      time.Minute,
	})
	if err := q.Advance(baseTime); err != nil {
		t.Fatalf("advance: %v", err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	acquired, rejected := 0, 0
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := q.Acquire("10.0.0.1", fmt.Sprintf("conn-%02d", i))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				acquired++
			case errors.Is(err, impl.ErrPeerQuota):
				rejected++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if acquired != 4 || rejected != 12 {
		t.Fatalf("acquired/rejected = %d/%d, want 4/12", acquired, rejected)
	}
	if got := q.PeerActive("10.0.0.1"); got != 4 {
		t.Fatalf("peer active = %d, want 4", got)
	}
	if got := q.Stats().Rejected; got != 12 {
		t.Fatalf("rejected = %d, want 12", got)
	}
}

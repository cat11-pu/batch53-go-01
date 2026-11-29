package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-a-23"
)

const base = int64(1700006400000)

func compConfig() impl.CompConfig {
	return impl.CompConfig{
		MinOfflineMs:  60000,
		PerMinuteRate: 2,
		DailyCap:      100,
		SessionTTL:    3600000,
		MaxSessions:   8,
	}
}

func newLedger() *impl.ReconnectGrant {
	return impl.NewCompensationLedger(compConfig())
}

func TestDayOfUtcKey(t *testing.T) {
	if got := impl.DayOf(base); got != impl.DayKey("2023-11-15") {
		t.Fatalf("day key want 2023-11-15 got %q", got)
	}
	if got := impl.DayOf(base + 86400000); got != impl.DayKey("2023-11-16") {
		t.Fatalf("next day key want 2023-11-16 got %q", got)
	}
}

func TestOnDisconnectOpensSession(t *testing.T) {
	l := newLedger()
	p := impl.PlayerID("p-1")
	id, err := l.OnDisconnect(p, base)
	if err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	if id == "" {
		t.Fatal("empty session id")
	}
	sess, ok := l.SessionOf(p)
	if !ok {
		t.Fatal("session must exist after disconnect")
	}
	if sess.ID != id || sess.Status != impl.SessionOpen || sess.OpenedAt != base {
		t.Fatalf("unexpected session %+v", sess)
	}
	if sess.ExpiresAt != base+3600000 {
		t.Fatalf("expire want %d got %d", base+3600000, sess.ExpiresAt)
	}
}

func TestOnDisconnectRejectsDoubleOpen(t *testing.T) {
	l := newLedger()
	p := impl.PlayerID("p-2")
	if _, err := l.OnDisconnect(p, base); err != nil {
		t.Fatalf("first disconnect: %v", err)
	}
	if _, err := l.OnDisconnect(p, base+1000); !errors.Is(err, impl.ErrAlreadyDisconnected) {
		t.Fatalf("second disconnect want ErrAlreadyDisconnected got %v", err)
	}
}

func TestOnReconnectBelowThreshold(t *testing.T) {
	l := newLedger()
	p := impl.PlayerID("p-3")
	if _, err := l.OnDisconnect(p, base); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	if _, err := l.OnReconnect(p, base+30000); !errors.Is(err, impl.ErrBelowThreshold) {
		t.Fatalf("short gap want ErrBelowThreshold got %v", err)
	}
	if got := l.Cap(p, "2023-11-15"); got != 0 {
		t.Fatalf("short gap must not credit, cap want 0 got %d", got)
	}
	if _, ok := l.SessionOf(p); ok {
		t.Fatal("session must be closed after short gap reconnect")
	}
}

func TestOnReconnectComputesAmount(t *testing.T) {
	l := newLedger()
	p := impl.PlayerID("p-4")
	if _, err := l.OnDisconnect(p, base); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	grant, err := l.OnReconnect(p, base+90000)
	if err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	if grant.ID == "" || grant.Session == "" {
		t.Fatalf("grant ids must be set, got %+v", grant)
	}
	if grant.Minutes != 1 || grant.Amount != 2 {
		t.Fatalf("want 1 minute amount 2, got %+v", grant)
	}
	if grant.From != base || grant.To != base+90000 || grant.At != base+90000 {
		t.Fatalf("unexpected interval %+v", grant)
	}
	if len(grant.Days) != 1 || grant.Days[0] != impl.DayKey("2023-11-15") {
		t.Fatalf("days want [2023-11-15] got %v", grant.Days)
	}
	if got := l.Cap(p, "2023-11-15"); got != 2 {
		t.Fatalf("cap want 2 got %d", got)
	}
	if _, ok := l.SessionOf(p); ok {
		t.Fatal("session must be closed after reconnect")
	}
}

func TestOnReconnectIdempotentGrant(t *testing.T) {
	l := newLedger()
	p := impl.PlayerID("p-5")
	if _, err := l.OnDisconnect(p, base); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	first, err := l.OnReconnect(p, base+90000)
	if err != nil {
		t.Fatalf("first reconnect: %v", err)
	}
	second, err := l.OnReconnect(p, base+120000)
	if err != nil {
		t.Fatalf("repeat reconnect: %v", err)
	}
	if second.ID != first.ID || second.Amount != first.Amount || second.Minutes != first.Minutes {
		t.Fatalf("repeat reconnect want first grant %+v got %+v", first, second)
	}
	if got := l.Cap(p, "2023-11-15"); got != 2 {
		t.Fatalf("cap want 2 got %d", got)
	}
}

func TestEstimatePure(t *testing.T) {
	l := newLedger()
	p := impl.PlayerID("p-6")
	grant := l.Estimate(p, base, base+120000)
	if grant.Minutes != 2 || grant.Amount != 4 {
		t.Fatalf("estimate want 2 minutes amount 4, got %+v", grant)
	}
	if got := l.Cap(p, "2023-11-15"); got != 0 {
		t.Fatalf("estimate must not credit, cap want 0 got %d", got)
	}
	empty := l.Estimate(p, base, base)
	if empty.Minutes != 0 || empty.Amount != 0 {
		t.Fatalf("zero interval want empty grant got %+v", empty)
	}
}

func TestGrantIsIdempotent(t *testing.T) {
	l := newLedger()
	p := impl.PlayerID("p-7")
	g := impl.CompGrant{
		Player:  p,
		Session: "manual-1",
		From:    base,
		To:      base + 120000,
		Minutes: 2,
		Amount:  4,
		Days:    []impl.DayKey{"2023-11-15"},
		At:      base + 120000,
	}
	first, err := l.Grant(p, g)
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if first == "" {
		t.Fatal("empty grant id")
	}
	second, err := l.Grant(p, g)
	if err != nil {
		t.Fatalf("repeat grant: %v", err)
	}
	if second != first {
		t.Fatalf("repeat grant want %q got %q", first, second)
	}
	if got := l.Cap(p, "2023-11-15"); got != 4 {
		t.Fatalf("cap want 4 got %d", got)
	}
	bad := g
	bad.Amount = 0
	if _, err := l.Grant(p, bad); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("zero amount want ErrInvalidInput got %v", err)
	}
}

func TestDailyCapDiscardsExcess(t *testing.T) {
	l := newLedger()
	p := impl.PlayerID("p-8")
	if _, err := l.OnDisconnect(p, base); err != nil {
		t.Fatalf("disconnect 1: %v", err)
	}
	g1, err := l.OnReconnect(p, base+2400000)
	if err != nil {
		t.Fatalf("reconnect 1: %v", err)
	}
	if g1.Amount != 80 {
		t.Fatalf("first grant want 80 got %d", g1.Amount)
	}
	if _, err := l.OnDisconnect(p, base+2500000); err != nil {
		t.Fatalf("disconnect 2: %v", err)
	}
	g2, err := l.OnReconnect(p, base+4300000)
	if err != nil {
		t.Fatalf("reconnect 2: %v", err)
	}
	if g2.Amount != 20 {
		t.Fatalf("second grant want 20 after cap got %d", g2.Amount)
	}
	if got := l.Cap(p, "2023-11-15"); got != 100 {
		t.Fatalf("cap after second grant want 100 got %d", got)
	}
	if _, err := l.OnDisconnect(p, base+4400000); err != nil {
		t.Fatalf("disconnect 3: %v", err)
	}
	g3, err := l.OnReconnect(p, base+5000000)
	if err != nil {
		t.Fatalf("reconnect 3: %v", err)
	}
	if g3.Amount != 0 {
		t.Fatalf("third grant want 0 after cap got %d", g3.Amount)
	}
	if got := l.Cap(p, "2023-11-15"); got != 100 {
		t.Fatalf("cap must stay 100 got %d", got)
	}
}

func TestCapUnknownDayZero(t *testing.T) {
	l := newLedger()
	p := impl.PlayerID("p-9")
	if got := l.Cap(p, "1999-01-01"); got != 0 {
		t.Fatalf("unknown day cap want 0 got %d", got)
	}
	if _, err := l.OnDisconnect(p, base); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	if _, err := l.OnReconnect(p, base+90000); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	if got := l.Cap(p, "1999-01-01"); got != 0 {
		t.Fatalf("other day cap want 0 got %d", got)
	}
}

func TestReconcileSweepsExpired(t *testing.T) {
	l := newLedger()
	p := impl.PlayerID("p-10")
	if _, err := l.OnDisconnect(p, base); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	if n := l.Reconcile(p, base+3600001); n != 1 {
		t.Fatalf("reconcile want 1 got %d", n)
	}
	if n := l.Reconcile(p, base+3600002); n != 0 {
		t.Fatalf("second reconcile want 0 got %d", n)
	}
	if _, ok := l.SessionOf(p); ok {
		t.Fatal("expired session must be dropped")
	}
}

func TestSettleDedupesMatch(t *testing.T) {
	l := newLedger()
	p := impl.PlayerID("p-11")
	first, err := l.Settle(p, "m-1", 50, base)
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if first == "" {
		t.Fatal("empty settle id")
	}
	again, err := l.Settle(p, "m-1", 50, base+1000)
	if err != nil {
		t.Fatalf("repeat settle: %v", err)
	}
	if again != first {
		t.Fatalf("repeat settle want %q got %q", first, again)
	}
	if got := l.Cap(p, "2023-11-15"); got != 50 {
		t.Fatalf("cap want 50 got %d", got)
	}
	if _, err := l.Settle(p, "m-2", 30, base+2000); err != nil {
		t.Fatalf("settle second match: %v", err)
	}
	if got := l.Cap(p, "2023-11-15"); got != 80 {
		t.Fatalf("cap want 80 got %d", got)
	}
	if _, err := l.Settle(p, "m-3", -1, base+3000); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("negative amount want ErrInvalidInput got %v", err)
	}
}

func TestSnapshotRestoreKeepsCaps(t *testing.T) {
	l := newLedger()
	p := impl.PlayerID("p-12")
	if _, err := l.OnDisconnect(p, base); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	if _, err := l.OnReconnect(p, base+90000); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	snap := l.Snapshot()
	restored := newLedger()
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := restored.Cap(p, "2023-11-15"); got != 2 {
		t.Fatalf("restored cap want 2 got %d", got)
	}
	if _, ok := restored.SessionOf(p); ok {
		t.Fatal("restored ledger must not invent an open session")
	}
}

func TestRestoreRejectsBadState(t *testing.T) {
	l := newLedger()
	if err := l.Restore(impl.LedgerState{}); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("empty state want ErrInvalidSnapshot got %v", err)
	}
}

func TestConcurrentReconnectSingleGrant(t *testing.T) {
	l := newLedger()
	p := impl.PlayerID("p-13")
	if _, err := l.OnDisconnect(p, base); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	const workers = 8
	var mu sync.Mutex
	var wg sync.WaitGroup
	ids := make([]impl.GrantID, 0, workers)
	errs := make([]error, 0, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			grant, err := l.OnReconnect(p, base+90000)
			mu.Lock()
			defer mu.Unlock()
			ids = append(ids, grant.ID)
			errs = append(errs, err)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("concurrent reconnect: %v", err)
		}
	}
	first := ids[0]
	if first == "" {
		t.Fatal("empty grant id")
	}
	for _, id := range ids {
		if id != first {
			t.Fatalf("grant ids differ: %q vs %q", first, id)
		}
	}
	if got := l.Cap(p, "2023-11-15"); got != 2 {
		t.Fatalf("cap want 2 got %d", got)
	}
}

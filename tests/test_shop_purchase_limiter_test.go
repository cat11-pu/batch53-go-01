package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-a-21"
)

const base = int64(1700000000000)

func limiterConfig() impl.ShopConfig {
	return impl.ShopConfig{
		PeriodKind: impl.PeriodDay,
		AccountLimits: map[impl.SKU]int{
			"skin-rare": 5,
			"potion":    3,
		},
		RoleLimits: map[impl.SKU]int{
			"skin-rare": 2,
			"potion":    3,
		},
		Prices: map[impl.SKU]int64{
			"skin-rare": 990,
			"potion":    50,
		},
		QuoteTTL:   60000,
		MaxPending: 4,
		MaxRecords: 16,
	}
}

func newLimiter() *impl.PurchaseLimit {
	return impl.NewPurchaseLimiter(limiterConfig())
}

func player(account, role string) impl.PlayerID {
	return impl.PlayerID{Account: account, Role: role}
}

func TestPeriodForKeyFormat(t *testing.T) {
	if got := impl.PeriodFor(impl.PeriodDay, base); got != impl.PeriodKey("2023-11-14") {
		t.Fatalf("day key want 2023-11-14 got %q", got)
	}
	if got := impl.PeriodFor(impl.PeriodMonth, base); got != impl.PeriodKey("2023-11") {
		t.Fatalf("month key want 2023-11 got %q", got)
	}
	if got := impl.PeriodFor(impl.PeriodDay, base+86400000); got != impl.PeriodKey("2023-11-15") {
		t.Fatalf("next day key want 2023-11-15 got %q", got)
	}
}

func TestQuoteReservesWithoutRecording(t *testing.T) {
	l := newLimiter()
	p := player("acct-1", "role-1")
	if got := l.Remaining(p, "skin-rare", base); got != 2 {
		t.Fatalf("initial remaining want 2 got %d", got)
	}
	q, err := l.Quote(p, "skin-rare", 2, base)
	if err != nil {
		t.Fatalf("quote: %v", err)
	}
	if q.ID == "" || q.Qty != 2 || q.Total != 1980 {
		t.Fatalf("unexpected quote %+v", q)
	}
	if q.ExpireAt != base+60000 {
		t.Fatalf("expire want %d got %d", base+60000, q.ExpireAt)
	}
	if q.Period != impl.PeriodKey("2023-11-14") {
		t.Fatalf("period want 2023-11-14 got %q", q.Period)
	}
	if got := l.Remaining(p, "skin-rare", base); got != 0 {
		t.Fatalf("remaining after quote want 0 got %d", got)
	}
	if recs := l.Audit(p); len(recs) != 0 {
		t.Fatalf("quote must not write purchase records, got %d", len(recs))
	}
}

func TestRemainingTakesSmallerLayer(t *testing.T) {
	l := newLimiter()
	p1 := player("acct-2", "role-a")
	acct, role := l.Limit(p1, "skin-rare")
	if acct != 5 || role != 2 {
		t.Fatalf("limit want (5,2) got (%d,%d)", acct, role)
	}
	if got := l.Remaining(p1, "skin-rare", base); got != 2 {
		t.Fatalf("role-limited remaining want 2 got %d", got)
	}
	q1, err := l.Quote(p1, "skin-rare", 2, base)
	if err != nil {
		t.Fatalf("quote first role: %v", err)
	}
	if _, err := l.Commit(q1.ID, base+10); err != nil {
		t.Fatalf("commit first role: %v", err)
	}
	if got := l.Remaining(player("acct-2", "role-b"), "skin-rare", base); got != 2 {
		t.Fatalf("second role remaining want 2 got %d", got)
	}
	if got := l.Remaining(p1, "skin-rare", base); got != 0 {
		t.Fatalf("first role remaining after commit want 0 got %d", got)
	}
}

func TestQuoteRejectsInvalidInput(t *testing.T) {
	l := newLimiter()
	if _, err := l.Quote(player("", "r"), "potion", 1, base); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty account want ErrInvalidInput got %v", err)
	}
	if _, err := l.Quote(player("a", ""), "potion", 1, base); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty role want ErrInvalidInput got %v", err)
	}
	if _, err := l.Quote(player("a", "r"), "potion", 0, base); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("zero qty want ErrInvalidInput got %v", err)
	}
	if _, err := l.Quote(player("a", "r"), "hat", 1, base); !errors.Is(err, impl.ErrUnknownSKU) {
		t.Fatalf("unknown sku want ErrUnknownSKU got %v", err)
	}
}

func TestQuoteRejectsOverLimit(t *testing.T) {
	l := newLimiter()
	p := player("acct-3", "role-1")
	if _, err := l.Quote(p, "potion", 4, base); !errors.Is(err, impl.ErrInsufficientLimit) {
		t.Fatalf("want ErrInsufficientLimit got %v", err)
	}
	if got := l.Remaining(p, "potion", base); got != 3 {
		t.Fatalf("remaining must stay 3 got %d", got)
	}
	if recs := l.Audit(p); len(recs) != 0 {
		t.Fatalf("rejected quote must not write records, got %d", len(recs))
	}
}

func TestPendingQuotesBounded(t *testing.T) {
	cfg := limiterConfig()
	cfg.MaxPending = 2
	l := impl.NewPurchaseLimiter(cfg)
	p := player("acct-4", "role-1")
	q1, err := l.Quote(p, "potion", 1, base)
	if err != nil {
		t.Fatalf("first quote: %v", err)
	}
	if _, err := l.Quote(p, "potion", 1, base+1); err != nil {
		t.Fatalf("second quote: %v", err)
	}
	if _, err := l.Quote(p, "potion", 1, base+2); !errors.Is(err, impl.ErrTooManyPending) {
		t.Fatalf("want ErrTooManyPending got %v", err)
	}
	if _, err := l.Commit(q1.ID, base+3); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if _, err := l.Quote(p, "potion", 1, base+4); err != nil {
		t.Fatalf("quote after commit: %v", err)
	}
}

func TestCommitRecordsAndDeducts(t *testing.T) {
	l := newLimiter()
	p := player("acct-5", "role-1")
	q, err := l.Quote(p, "potion", 2, base)
	if err != nil {
		t.Fatalf("quote: %v", err)
	}
	rc, err := l.Commit(q.ID, base+1000)
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if rc.ID == "" || rc.QuoteID != q.ID || rc.Qty != 2 || rc.Total != 100 {
		t.Fatalf("unexpected receipt %+v", rc)
	}
	if rc.Period != impl.PeriodKey("2023-11-14") || rc.At != base+1000 || rc.Refunded {
		t.Fatalf("receipt fields want period 2023-11-14 at %d, got %+v", base+1000, rc)
	}
	if got := l.Remaining(p, "potion", base+1000); got != 1 {
		t.Fatalf("remaining want 1 got %d", got)
	}
	recs := l.Audit(p)
	if len(recs) != 1 {
		t.Fatalf("audit want 1 record got %d", len(recs))
	}
	if recs[0].Receipt != rc.ID || recs[0].Qty != 2 || recs[0].Total != 100 || recs[0].Refunded {
		t.Fatalf("unexpected audit record %+v", recs[0])
	}
}

func TestCommitIdempotent(t *testing.T) {
	l := newLimiter()
	p := player("acct-6", "role-1")
	q, err := l.Quote(p, "potion", 2, base)
	if err != nil {
		t.Fatalf("quote: %v", err)
	}
	first, err := l.Commit(q.ID, base+1000)
	if err != nil {
		t.Fatalf("first commit: %v", err)
	}
	second, err := l.Commit(q.ID, base+2000)
	if err != nil {
		t.Fatalf("repeat commit: %v", err)
	}
	if second.ID != first.ID || second.At != base+1000 || second.Qty != 2 {
		t.Fatalf("repeat commit want first receipt, got %+v", second)
	}
	if got := l.Remaining(p, "potion", base+2000); got != 1 {
		t.Fatalf("remaining want 1 got %d", got)
	}
	if recs := l.Audit(p); len(recs) != 1 {
		t.Fatalf("audit want 1 record got %d", len(recs))
	}
}

func TestCommitExpiredQuote(t *testing.T) {
	l := newLimiter()
	p := player("acct-7", "role-1")
	q, err := l.Quote(p, "potion", 3, base)
	if err != nil {
		t.Fatalf("quote: %v", err)
	}
	if _, err := l.Commit(q.ID, base+60001); !errors.Is(err, impl.ErrQuoteExpired) {
		t.Fatalf("want ErrQuoteExpired got %v", err)
	}
	if got := l.Remaining(p, "potion", base+60001); got != 3 {
		t.Fatalf("expired quote must release reservation, remaining want 3 got %d", got)
	}
	if _, err := l.Commit(q.ID, base+100); !errors.Is(err, impl.ErrQuoteNotFound) {
		t.Fatalf("recycled quote want ErrQuoteNotFound got %v", err)
	}
	if recs := l.Audit(p); len(recs) != 0 {
		t.Fatalf("audit want 0 records got %d", len(recs))
	}
}

func TestExpireSweepsOnlyExpired(t *testing.T) {
	cfg := limiterConfig()
	cfg.QuoteTTL = 1000
	l := impl.NewPurchaseLimiter(cfg)
	p := player("acct-8", "role-1")
	if _, err := l.Quote(p, "potion", 1, base); err != nil {
		t.Fatalf("first quote: %v", err)
	}
	if _, err := l.Quote(p, "potion", 2, base+500); err != nil {
		t.Fatalf("second quote: %v", err)
	}
	if got := l.Expire(base + 900); got != 0 {
		t.Fatalf("nothing expired yet, got %d", got)
	}
	if got := l.Expire(base + 1001); got != 1 {
		t.Fatalf("first sweep want 1 got %d", got)
	}
	if got := l.Remaining(p, "potion", base+1001); got != 1 {
		t.Fatalf("remaining after first sweep want 1 got %d", got)
	}
	if got := l.Expire(base + 1501); got != 1 {
		t.Fatalf("second sweep want 1 got %d", got)
	}
	if got := l.Remaining(p, "potion", base+1501); got != 3 {
		t.Fatalf("remaining after second sweep want 3 got %d", got)
	}
	if got := l.Expire(base + 1502); got != 0 {
		t.Fatalf("third sweep want 0 got %d", got)
	}
}

func TestRefundRestoresLimits(t *testing.T) {
	l := newLimiter()
	p := player("acct-9", "role-1")
	q, err := l.Quote(p, "potion", 2, base)
	if err != nil {
		t.Fatalf("quote: %v", err)
	}
	rc, err := l.Commit(q.ID, base+1)
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := l.Refund(rc.ID); err != nil {
		t.Fatalf("refund: %v", err)
	}
	if got := l.Remaining(p, "potion", base+2); got != 3 {
		t.Fatalf("remaining after refund want 3 got %d", got)
	}
	recs := l.Audit(p)
	if len(recs) != 1 || !recs[0].Refunded {
		t.Fatalf("audit want one refunded record, got %+v", recs)
	}
	if err := l.Refund(rc.ID); !errors.Is(err, impl.ErrAlreadyRefunded) {
		t.Fatalf("second refund want ErrAlreadyRefunded got %v", err)
	}
	if err := l.Refund("rc-missing"); !errors.Is(err, impl.ErrReceiptNotFound) {
		t.Fatalf("unknown receipt want ErrReceiptNotFound got %v", err)
	}
}

func TestResetClearsPeriodUsage(t *testing.T) {
	l := newLimiter()
	p := player("acct-10", "role-1")
	q, err := l.Quote(p, "potion", 2, base)
	if err != nil {
		t.Fatalf("quote: %v", err)
	}
	if _, err := l.Commit(q.ID, base+1); err != nil {
		t.Fatalf("commit: %v", err)
	}
	day := impl.PeriodFor(impl.PeriodDay, base)
	if n := l.Reset(day); n != 2 {
		t.Fatalf("reset want 2 usage records got %d", n)
	}
	if got := l.Remaining(p, "potion", base+5); got != 3 {
		t.Fatalf("remaining after reset want 3 got %d", got)
	}
	if n := l.Reset(day); n != 0 {
		t.Fatalf("second reset want 0 got %d", n)
	}
	if n := l.Reset(impl.PeriodKey("1999-01-01")); n != 0 {
		t.Fatalf("unknown period reset want 0 got %d", n)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	l := newLimiter()
	p := player("acct-11", "role-1")
	q1, err := l.Quote(p, "potion", 1, base)
	if err != nil {
		t.Fatalf("first quote: %v", err)
	}
	if _, err := l.Commit(q1.ID, base+1); err != nil {
		t.Fatalf("commit: %v", err)
	}
	q2, err := l.Quote(p, "potion", 1, base+2)
	if err != nil {
		t.Fatalf("second quote: %v", err)
	}
	snap := l.Snapshot()
	restored := impl.NewPurchaseLimiter(limiterConfig())
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := restored.Remaining(p, "potion", base+3); got != 1 {
		t.Fatalf("restored remaining want 1 got %d", got)
	}
	if recs := restored.Audit(p); len(recs) != 1 {
		t.Fatalf("restored audit want 1 record got %d", len(recs))
	}
	if _, err := restored.Commit(q2.ID, base+4); err != nil {
		t.Fatalf("commit restored pending quote: %v", err)
	}
	if got := restored.Remaining(p, "potion", base+5); got != 1 {
		t.Fatalf("remaining after restored commit want 1 got %d", got)
	}
	if recs := restored.Audit(p); len(recs) != 2 {
		t.Fatalf("restored audit want 2 records got %d", len(recs))
	}
}

func TestRestoreRejectsBadSnapshot(t *testing.T) {
	l := newLimiter()
	if err := l.Restore(impl.ShopSnapshot{}); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("empty snapshot want ErrInvalidSnapshot got %v", err)
	}
	if err := l.Restore(impl.ShopSnapshot{PeriodKind: impl.PeriodDay}); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("nil tables want ErrInvalidSnapshot got %v", err)
	}
}

func TestConcurrentCommitSameQuoteOnce(t *testing.T) {
	l := newLimiter()
	p := player("acct-12", "role-1")
	q, err := l.Quote(p, "potion", 1, base)
	if err != nil {
		t.Fatalf("quote: %v", err)
	}
	const workers = 8
	var mu sync.Mutex
	var wg sync.WaitGroup
	ids := make([]impl.ReceiptID, 0, workers)
	errs := make([]error, 0, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rc, err := l.Commit(q.ID, base+1)
			mu.Lock()
			defer mu.Unlock()
			ids = append(ids, rc.ID)
			errs = append(errs, err)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("concurrent commit: %v", err)
		}
	}
	if len(ids) != workers {
		t.Fatalf("want %d receipts got %d", workers, len(ids))
	}
	first := ids[0]
	if first == "" {
		t.Fatal("empty receipt id")
	}
	for _, id := range ids {
		if id != first {
			t.Fatalf("receipt ids differ: %q vs %q", first, id)
		}
	}
	if got := l.Remaining(p, "potion", base+2); got != 2 {
		t.Fatalf("remaining want 2 got %d", got)
	}
	if recs := l.Audit(p); len(recs) != 1 {
		t.Fatalf("audit want 1 record got %d", len(recs))
	}
}

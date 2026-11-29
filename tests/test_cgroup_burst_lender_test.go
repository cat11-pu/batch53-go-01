package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-10"
)

func newLender() *impl.Lender {
	return impl.NewLender(impl.Config{PoolLimit: 100, TTL: time.Minute})
}

func TestEnsureRegistersReserve(t *testing.T) {
	l := newLender()
	if err := l.Ensure("a", 40, 20); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	reserve, borrowed := l.Usage("a")
	if reserve != 40 || borrowed != 0 {
		t.Fatalf("want 40/0, got %d/%d", reserve, borrowed)
	}
	if got := l.PoolFree(); got != 60 {
		t.Fatalf("want 60 free, got %d", got)
	}
}

func TestEnsureRejectsOverPool(t *testing.T) {
	l := newLender()
	if err := l.Ensure("a", 60, 10); err != nil {
		t.Fatalf("ensure a: %v", err)
	}
	if err := l.Ensure("b", 50, 10); !errors.Is(err, impl.ErrPoolExhausted) {
		t.Fatalf("want ErrPoolExhausted, got %v", err)
	}
	if reserve, borrowed := l.Usage("b"); reserve != 0 || borrowed != 0 {
		t.Fatalf("rejected ensure must not register: %d/%d", reserve, borrowed)
	}
	if got := l.ExplainDenied("b"); got != impl.ReasonPoolExhausted {
		t.Fatalf("want ReasonPoolExhausted, got %v", got)
	}
}

func TestEnsureRejectsShrinkBelowBorrowed(t *testing.T) {
	l := newLender()
	if err := l.Ensure("a", 10, 50); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if _, err := l.Borrow("a", 20); err != nil {
		t.Fatalf("borrow: %v", err)
	}
	if err := l.Ensure("a", 10, 15); !errors.Is(err, impl.ErrShrinkBlocked) {
		t.Fatalf("want ErrShrinkBlocked, got %v", err)
	}
	reserve, borrowed := l.Usage("a")
	if reserve != 10 || borrowed != 20 {
		t.Fatalf("old config must survive: %d/%d", reserve, borrowed)
	}
	if got := l.ExplainDenied("a"); got != impl.ReasonShrinkBlocked {
		t.Fatalf("want ReasonShrinkBlocked, got %v", got)
	}
}

func TestBorrowRequiresEnsure(t *testing.T) {
	l := newLender()
	if _, err := l.Borrow("x", 1); !errors.Is(err, impl.ErrNotEnsured) {
		t.Fatalf("want ErrNotEnsured, got %v", err)
	}
	if got := l.ExplainDenied("x"); got != impl.ReasonNotEnsured {
		t.Fatalf("want ReasonNotEnsured, got %v", got)
	}
}

func TestBorrowRejectsZeroAmount(t *testing.T) {
	l := newLender()
	if err := l.Ensure("a", 0, 10); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if _, err := l.Borrow("a", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("want ErrInvalidAmount, got %v", err)
	}
	if got := l.ExplainDenied("a"); got != impl.ReasonInvalidAmount {
		t.Fatalf("want ReasonInvalidAmount, got %v", got)
	}
}

func TestBorrowCappedByBurst(t *testing.T) {
	l := newLender()
	if err := l.Ensure("a", 0, 10); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if _, err := l.Borrow("a", 8); err != nil {
		t.Fatalf("borrow 8: %v", err)
	}
	if _, err := l.Borrow("a", 3); !errors.Is(err, impl.ErrBurstExceeded) {
		t.Fatalf("want ErrBurstExceeded, got %v", err)
	}
	if _, borrowed := l.Usage("a"); borrowed != 8 {
		t.Fatalf("want borrowed 8, got %d", borrowed)
	}
	if got := l.ExplainDenied("a"); got != impl.ReasonBurstExceeded {
		t.Fatalf("want ReasonBurstExceeded, got %v", got)
	}
}

func TestBorrowReportsTicket(t *testing.T) {
	l := newLender()
	if err := l.Ensure("a", 0, 10); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	ticket, err := l.Borrow("a", 4)
	if err != nil {
		t.Fatalf("borrow: %v", err)
	}
	if ticket.ID == 0 || ticket.Cgroup != "a" || ticket.Amount != 4 {
		t.Fatalf("unexpected ticket: %+v", ticket)
	}
	if ticket.ExpiresAt.Sub(ticket.BorrowedAt) != time.Minute {
		t.Fatalf("want ttl 1m, got %v", ticket.ExpiresAt.Sub(ticket.BorrowedAt))
	}
	if _, borrowed := l.Usage("a"); borrowed != 4 {
		t.Fatalf("want borrowed 4, got %d", borrowed)
	}
	tickets := l.Tickets()
	if len(tickets) != 1 || tickets[0].ID != ticket.ID {
		t.Fatalf("ticket not listed: %+v", tickets)
	}
}

func TestBorrowReclaimsLatestFirst(t *testing.T) {
	l := newLender()
	if err := l.Ensure("a", 20, 80); err != nil {
		t.Fatalf("ensure a: %v", err)
	}
	if err := l.Ensure("b", 20, 80); err != nil {
		t.Fatalf("ensure b: %v", err)
	}
	if _, err := l.Borrow("a", 30); err != nil {
		t.Fatalf("borrow a: %v", err)
	}
	if _, err := l.Borrow("b", 30); err != nil {
		t.Fatalf("borrow b: %v", err)
	}
	if got := l.PoolFree(); got != 0 {
		t.Fatalf("want pool full, got %d", got)
	}
	if _, err := l.Borrow("a", 20); err != nil {
		t.Fatalf("reclaiming borrow: %v", err)
	}
	if _, borrowed := l.Usage("b"); borrowed != 0 {
		t.Fatalf("latest borrower must be reclaimed first, b borrowed %d", borrowed)
	}
	reserve, borrowed := l.Usage("a")
	if reserve != 20 || borrowed != 50 {
		t.Fatalf("want a 20/50, got %d/%d", reserve, borrowed)
	}
	tickets := l.Tickets()
	if len(tickets) != 2 {
		t.Fatalf("want 2 outstanding tickets, got %d", len(tickets))
	}
	if got := l.PoolFree(); got != 10 {
		t.Fatalf("want 10 free, got %d", got)
	}
}

func TestRepayRestoresCapacity(t *testing.T) {
	l := newLender()
	if err := l.Ensure("a", 0, 10); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	ticket, err := l.Borrow("a", 6)
	if err != nil {
		t.Fatalf("borrow: %v", err)
	}
	if err := l.Repay(ticket); err != nil {
		t.Fatalf("repay: %v", err)
	}
	if _, borrowed := l.Usage("a"); borrowed != 0 {
		t.Fatalf("want borrowed 0, got %d", borrowed)
	}
	if got := l.PoolFree(); got != 100 {
		t.Fatalf("want 100 free, got %d", got)
	}
	if err := l.Repay(ticket); err != nil {
		t.Fatalf("second repay must be idempotent: %v", err)
	}
	if _, borrowed := l.Usage("a"); borrowed != 0 {
		t.Fatalf("double repay corrupted accounting: %d", borrowed)
	}
}

func TestRepayRejectsUnknownTicket(t *testing.T) {
	l := newLender()
	if err := l.Repay(impl.BorrowTicket{ID: 999, Cgroup: "a", Amount: 1}); !errors.Is(err, impl.ErrTicketUnknown) {
		t.Fatalf("want ErrTicketUnknown, got %v", err)
	}
}

func TestSweepReclaimsExpired(t *testing.T) {
	l := impl.NewLender(impl.Config{PoolLimit: 100, TTL: time.Minute})
	if err := l.Ensure("a", 0, 10); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if _, err := l.Borrow("a", 2); err != nil {
		t.Fatalf("borrow 2: %v", err)
	}
	if _, err := l.Borrow("a", 3); err != nil {
		t.Fatalf("borrow 3: %v", err)
	}
	swept := l.Sweep(time.Now().Add(2 * time.Minute))
	if len(swept) != 2 {
		t.Fatalf("want 2 swept tickets, got %d", len(swept))
	}
	if swept[0].ID >= swept[1].ID {
		t.Fatalf("swept tickets not in issue order: %+v", swept)
	}
	if _, borrowed := l.Usage("a"); borrowed != 0 {
		t.Fatalf("sweep must release accounting, got %d", borrowed)
	}
	if err := l.Repay(swept[0]); err != nil {
		t.Fatalf("repay after sweep must be idempotent: %v", err)
	}
	if len(l.Tickets()) != 0 {
		t.Fatalf("tickets remain after sweep")
	}
}

func TestSweepLeavesUnexpired(t *testing.T) {
	l := newLender()
	if err := l.Ensure("a", 0, 10); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if _, err := l.Borrow("a", 2); err != nil {
		t.Fatalf("borrow: %v", err)
	}
	if swept := l.Sweep(time.Now().Add(-time.Minute)); len(swept) != 0 {
		t.Fatalf("unexpired ticket swept: %+v", swept)
	}
	if _, borrowed := l.Usage("a"); borrowed != 2 {
		t.Fatalf("want borrowed 2, got %d", borrowed)
	}
}

func TestExplainDeniedReportsLastReason(t *testing.T) {
	l := newLender()
	if _, err := l.Borrow("b", 1); !errors.Is(err, impl.ErrNotEnsured) {
		t.Fatalf("want ErrNotEnsured, got %v", err)
	}
	if got := l.ExplainDenied("b"); got != impl.ReasonNotEnsured {
		t.Fatalf("want ReasonNotEnsured, got %v", got)
	}
	if err := l.Ensure("b", 0, 10); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if _, err := l.Borrow("b", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("want ErrInvalidAmount, got %v", err)
	}
	if got := l.ExplainDenied("b"); got != impl.ReasonInvalidAmount {
		t.Fatalf("want ReasonInvalidAmount, got %v", got)
	}
	if err := l.Ensure("b", 0, 10); err != nil {
		t.Fatalf("ensure reset: %v", err)
	}
	if _, err := l.Borrow("b", 3); err != nil {
		t.Fatalf("borrow: %v", err)
	}
	if got := l.ExplainDenied("b"); got != impl.ReasonNone {
		t.Fatalf("successful borrow must clear reason, got %v", got)
	}
}

func TestRemoveReleasesReserve(t *testing.T) {
	l := newLender()
	if err := l.Remove("ghost"); !errors.Is(err, impl.ErrNotEnsured) {
		t.Fatalf("want ErrNotEnsured, got %v", err)
	}
	if err := l.Ensure("a", 40, 10); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := l.Remove("a"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if reserve, borrowed := l.Usage("a"); reserve != 0 || borrowed != 0 {
		t.Fatalf("want 0/0, got %d/%d", reserve, borrowed)
	}
	if got := l.PoolFree(); got != 100 {
		t.Fatalf("want 100 free, got %d", got)
	}
	if err := l.Ensure("a", 10, 10); err != nil {
		t.Fatalf("re-ensure: %v", err)
	}
}

func TestConcurrentBorrowWithinPool(t *testing.T) {
	l := newLender()
	if err := l.Ensure("a", 0, 10); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	errs := make(chan error, 16)
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := l.Borrow("a", 1); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent borrow: %v", err)
	}
	if _, borrowed := l.Usage("a"); borrowed != 8 {
		t.Fatalf("want borrowed 8, got %d", borrowed)
	}
	if len(l.Tickets()) != 8 {
		t.Fatalf("want 8 tickets, got %d", len(l.Tickets()))
	}
	if got := l.PoolFree(); got != 92 {
		t.Fatalf("want 92 free, got %d", got)
	}
}

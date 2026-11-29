package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-b-09"
)

func ledgerCaps() impl.BudgetCaps {
	return impl.BudgetCaps{FrameBudget: 100, MaxPerEmitter: 200, MaxActiveParticles: 500, MaxEmitters: 8}
}

func TestRequestBeforeBeginFrame(t *testing.T) {
	l := impl.NewLedger(ledgerCaps())
	_, err := l.Request(1, 10, 0)
	if !errors.Is(err, impl.ErrFrameNotStarted) {
		t.Fatalf("want ErrFrameNotStarted, got %v", err)
	}
}

func TestRequestRejectsNonPositiveWant(t *testing.T) {
	l := impl.NewLedger(ledgerCaps())
	if err := l.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if _, err := l.Request(1, 0, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("want ErrInvalidRequest for zero want, got %v", err)
	}
	if _, err := l.Request(1, -3, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("want ErrInvalidRequest for negative want, got %v", err)
	}
}

func TestRequestCapsPerEmitter(t *testing.T) {
	l := impl.NewLedger(impl.BudgetCaps{FrameBudget: 100, MaxPerEmitter: 50, MaxActiveParticles: 500, MaxEmitters: 4})
	if err := l.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	q, err := l.Request(9, 75, 5)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if q.Granted != 50 {
		t.Fatalf("granted = %d, want 50", q.Granted)
	}
	if q.Debt != 25 {
		t.Fatalf("debt = %d, want 25", q.Debt)
	}
	if q.EmitterID != 9 || q.FrameID != 1 {
		t.Fatalf("quota identity = %d/%d, want 9/1", q.EmitterID, q.FrameID)
	}
}

func TestRequestHighPriorityStopsAtRemaining(t *testing.T) {
	l := impl.NewLedger(impl.BudgetCaps{FrameBudget: 100, MaxPerEmitter: 60, MaxActiveParticles: 500, MaxEmitters: 4})
	if err := l.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	first, err := l.Request(2, 60, 0)
	if err != nil || first.Granted != 60 {
		t.Fatalf("first request granted %d err %v, want 60", first.Granted, err)
	}
	second, err := l.Request(3, 60, 0)
	if err != nil || second.Granted != 40 {
		t.Fatalf("second request granted %d err %v, want 40", second.Granted, err)
	}
	if second.Borrowed != 0 {
		t.Fatalf("second borrowed = %d, want 0", second.Borrowed)
	}
	third, err := l.Request(4, 10, 0)
	if !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("want ErrBudgetExhausted, got %v", err)
	}
	if third.Granted != 0 {
		t.Fatalf("third granted = %d, want 0", third.Granted)
	}
}

func TestLowPriorityBorrowsBeyondBudget(t *testing.T) {
	l := impl.NewLedger(impl.BudgetCaps{FrameBudget: 100, MaxPerEmitter: 200, MaxActiveParticles: 400, MaxEmitters: 4})
	if err := l.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	q, err := l.Request(1, 130, -1)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if q.Granted != 130 {
		t.Fatalf("granted = %d, want 130", q.Granted)
	}
	if q.Borrowed != 30 {
		t.Fatalf("borrowed = %d, want 30", q.Borrowed)
	}
	if q.Debt != 30 {
		t.Fatalf("debt = %d, want 30", q.Debt)
	}
	if rem := l.Remaining(); rem != 0 {
		t.Fatalf("remaining = %d, want 0", rem)
	}
	if d := l.Debt(1); d != 30 {
		t.Fatalf("emitter debt = %d, want 30", d)
	}
}

func TestRepeatRequestMergesInFrame(t *testing.T) {
	l := impl.NewLedger(ledgerCaps())
	if err := l.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	first, err := l.Request(7, 10, 0)
	if err != nil {
		t.Fatalf("first request: %v", err)
	}
	second, err := l.Request(7, 10, 0)
	if err != nil {
		t.Fatalf("repeat request: %v", err)
	}
	if second.Granted != first.Granted {
		t.Fatalf("repeat granted = %d, want %d", second.Granted, first.Granted)
	}
	if second.Seq != first.Seq {
		t.Fatalf("repeat seq = %d, want %d", second.Seq, first.Seq)
	}
	if rem := l.Remaining(); rem != 90 {
		t.Fatalf("remaining = %d, want 90", rem)
	}
}

func TestCommitReturnsUnusedBudget(t *testing.T) {
	l := impl.NewLedger(ledgerCaps())
	if err := l.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	q, err := l.Request(1, 30, 0)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if rem := l.Remaining(); rem != 70 {
		t.Fatalf("remaining after request = %d, want 70", rem)
	}
	if err := l.Commit(q, 12); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if rem := l.Remaining(); rem != 88 {
		t.Fatalf("remaining after commit = %d, want 88", rem)
	}
}

func TestCommitOverGrantRejected(t *testing.T) {
	l := impl.NewLedger(ledgerCaps())
	if err := l.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	q, err := l.Request(1, 30, 0)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if err := l.Commit(q, 40); !errors.Is(err, impl.ErrOverEmit) {
		t.Fatalf("want ErrOverEmit, got %v", err)
	}
	if rem := l.Remaining(); rem != 70 {
		t.Fatalf("remaining after rejected commit = %d, want 70", rem)
	}
	if err := l.Commit(q, 30); err != nil {
		t.Fatalf("commit within grant: %v", err)
	}
}

func TestCommitTwiceRejected(t *testing.T) {
	l := impl.NewLedger(ledgerCaps())
	if err := l.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	q, err := l.Request(1, 20, 0)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if err := l.Commit(q, 10); err != nil {
		t.Fatalf("first commit: %v", err)
	}
	if err := l.Commit(q, 10); !errors.Is(err, impl.ErrQuotaClosed) {
		t.Fatalf("want ErrQuotaClosed, got %v", err)
	}
}

func TestRefundRestoresBudget(t *testing.T) {
	l := impl.NewLedger(ledgerCaps())
	if err := l.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	q, err := l.Request(1, 25, 0)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if err := l.Refund(q); err != nil {
		t.Fatalf("refund: %v", err)
	}
	if rem := l.Remaining(); rem != 100 {
		t.Fatalf("remaining after refund = %d, want 100", rem)
	}
	if err := l.Refund(q); !errors.Is(err, impl.ErrQuotaClosed) {
		t.Fatalf("want ErrQuotaClosed on second refund, got %v", err)
	}
}

func TestActiveParticleCeilingTruncates(t *testing.T) {
	l := impl.NewLedger(impl.BudgetCaps{FrameBudget: 200, MaxPerEmitter: 200, MaxActiveParticles: 120, MaxEmitters: 4})
	if err := l.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	first, err := l.Request(1, 100, 0)
	if err != nil {
		t.Fatalf("first request: %v", err)
	}
	if err := l.Commit(first, 100); err != nil {
		t.Fatalf("first commit: %v", err)
	}
	second, err := l.Request(2, 100, 0)
	if err != nil {
		t.Fatalf("second request: %v", err)
	}
	if second.Granted != 20 {
		t.Fatalf("second granted = %d, want 20", second.Granted)
	}
	if second.Debt != 80 {
		t.Fatalf("second debt = %d, want 80", second.Debt)
	}
	if rem := l.Remaining(); rem != 80 {
		t.Fatalf("remaining = %d, want 80", rem)
	}
}

func TestRolloverCarriesDebt(t *testing.T) {
	l := impl.NewLedger(impl.BudgetCaps{FrameBudget: 100, MaxPerEmitter: 200, MaxActiveParticles: 400, MaxEmitters: 4})
	if err := l.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if _, err := l.Request(1, 130, -1); err != nil {
		t.Fatalf("request: %v", err)
	}
	carried, err := l.Rollover()
	if err != nil {
		t.Fatalf("rollover: %v", err)
	}
	if len(carried) != 1 {
		t.Fatalf("carried entries = %d, want 1", len(carried))
	}
	if carried[0].EmitterID != 1 || carried[0].Debt != 30 {
		t.Fatalf("carried entry = %+v, want emitter 1 debt 30", carried[0])
	}
	if err := l.BeginFrame(2); err != nil {
		t.Fatalf("begin frame 2: %v", err)
	}
	if rem := l.Remaining(); rem != 70 {
		t.Fatalf("remaining after debt repayment = %d, want 70", rem)
	}
}

func TestBeginFrameRejectsBackwardID(t *testing.T) {
	l := impl.NewLedger(ledgerCaps())
	if err := l.BeginFrame(5); err != nil {
		t.Fatalf("begin frame 5: %v", err)
	}
	if err := l.BeginFrame(3); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("want ErrFrameOrder, got %v", err)
	}
	if stats := l.Stats(); stats.FrameID != 5 {
		t.Fatalf("frame id = %d, want 5", stats.FrameID)
	}
}

func TestConcurrentRequestsDoNotOverIssue(t *testing.T) {
	l := impl.NewLedger(impl.BudgetCaps{FrameBudget: 100, MaxPerEmitter: 10, MaxActiveParticles: 1000, MaxEmitters: 32})
	if err := l.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	type outcome struct {
		granted int
		err     error
	}
	ch := make(chan outcome, 20)
	for i := 0; i < 20; i++ {
		go func(id uint32) {
			q, err := l.Request(id, 10, 0)
			ch <- outcome{granted: q.Granted, err: err}
		}(uint32(i + 1))
	}
	total := 0
	for i := 0; i < 20; i++ {
		out := <-ch
		if out.err != nil {
			t.Fatalf("concurrent request: %v", out.err)
		}
		total += out.granted
	}
	if total != 100 {
		t.Fatalf("total granted = %d, want 100", total)
	}
}

func TestSnapshotRestorePreservesDebt(t *testing.T) {
	caps := impl.BudgetCaps{FrameBudget: 100, MaxPerEmitter: 200, MaxActiveParticles: 400, MaxEmitters: 4}
	l := impl.NewLedger(caps)
	if err := l.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if _, err := l.Request(1, 130, -1); err != nil {
		t.Fatalf("request: %v", err)
	}
	snap := l.Snapshot()
	other := impl.NewLedger(caps)
	if err := other.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if rem := other.Remaining(); rem != 0 {
		t.Fatalf("restored remaining = %d, want 0", rem)
	}
	if d := other.Debt(1); d != 30 {
		t.Fatalf("restored debt = %d, want 30", d)
	}
	q, ok := other.Outstanding(1)
	if !ok {
		t.Fatalf("outstanding quota missing after restore")
	}
	if q.Granted != 130 || q.Borrowed != 30 {
		t.Fatalf("restored quota = %+v, want granted 130 borrowed 30", q)
	}
	if stats := other.Stats(); stats.FrameID != 1 {
		t.Fatalf("restored frame id = %d, want 1", stats.FrameID)
	}
}

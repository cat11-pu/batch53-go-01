package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch53-go-game-c-06"
)

func newTestLedger(t *testing.T, maxInflight, dedupWindow int) *impl.KeyframeAck {
	t.Helper()
	k, err := impl.NewKeyframeAck(impl.LedgerConfig{MaxInflight: maxInflight, DedupWindow: dedupWindow, TicketTTL: 100 * time.Millisecond})
	if err != nil {
		t.Fatalf("new ledger: %v", err)
	}
	return k
}

func mustRequest(t *testing.T, k *impl.KeyframeAck, session string, atSeq uint32) impl.Ticket {
	t.Helper()
	tk, err := k.Request(session, atSeq)
	if err != nil {
		t.Fatalf("request %s@%d: %v", session, atSeq, err)
	}
	return tk
}

func TestNewKeyframeAckRejectsZeroInflight(t *testing.T) {
	_, err := impl.NewKeyframeAck(impl.LedgerConfig{MaxInflight: 0, DedupWindow: 2, TicketTTL: time.Second})
	if !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("want ErrInvalidConfig, got %v", err)
	}
}

func TestRequestRejectsEmptySession(t *testing.T) {
	k := newTestLedger(t, 8, 2)
	if _, err := k.Request("", 100); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("want ErrInvalidConfig, got %v", err)
	}
}

func TestRequestAssignsIncreasingIDs(t *testing.T) {
	k := newTestLedger(t, 8, 2)
	first := mustRequest(t, k, "a", 100)
	second := mustRequest(t, k, "b", 200)
	if first.ID == 0 || second.ID == 0 {
		t.Fatalf("ticket ids must be non-zero: %d %d", first.ID, second.ID)
	}
	if second.ID <= first.ID {
		t.Fatalf("ids must increase: %d then %d", first.ID, second.ID)
	}
	if first.Session != "a" || first.AtSeq != 100 {
		t.Fatalf("ticket does not echo request: %+v", first)
	}
}

func TestInflightLimitEnforced(t *testing.T) {
	k := newTestLedger(t, 2, 2)
	mustRequest(t, k, "a", 100)
	mustRequest(t, k, "b", 100)
	if _, err := k.Request("c", 100); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("want ErrSessionLimit, got %v", err)
	}
}

func TestDuplicateRequestWithinDedupWindow(t *testing.T) {
	k := newTestLedger(t, 8, 2)
	mustRequest(t, k, "a", 100)
	if _, err := k.Request("a", 120); !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("want ErrDuplicateRequest, got %v", err)
	}
}

func TestRequestAllowedAfterDedupWindow(t *testing.T) {
	k := newTestLedger(t, 8, 2)
	mustRequest(t, k, "a", 100)
	if got := k.OnIDR(150, 1); got != 1 {
		t.Fatalf("want 1 covered ticket, got %d", got)
	}
	if got := k.OnIDR(160, 2); got != 0 {
		t.Fatalf("want 0 newly covered tickets, got %d", got)
	}
	if _, err := k.Request("a", 170); err != nil {
		t.Fatalf("request after window rejected: %v", err)
	}
}

func TestOnIDRCoversTicketsAtOrBeforeSeq(t *testing.T) {
	k := newTestLedger(t, 8, 2)
	mustRequest(t, k, "a", 100)
	mustRequest(t, k, "b", 200)
	if got := k.OnIDR(150, 1); got != 1 {
		t.Fatalf("want 1 covered ticket, got %d", got)
	}
	if got := len(k.PendingFor("a")); got != 0 {
		t.Fatalf("covered session must leave resend queue, got %d", got)
	}
	if got := len(k.PendingFor("b")); got != 1 {
		t.Fatalf("uncovered session must stay queued, got %d", got)
	}
}

func TestOnIDRBelowRequestPointIgnored(t *testing.T) {
	k := newTestLedger(t, 8, 2)
	mustRequest(t, k, "a", 200)
	if got := k.OnIDR(150, 1); got != 0 {
		t.Fatalf("want 0 covered tickets, got %d", got)
	}
	if got := len(k.PendingFor("a")); got != 1 {
		t.Fatalf("ticket must stay queued, got %d", got)
	}
}

func TestAckCoveredTicketThenRejectSecondAck(t *testing.T) {
	k := newTestLedger(t, 8, 2)
	tk := mustRequest(t, k, "a", 100)
	if got := k.OnIDR(120, 1); got != 1 {
		t.Fatalf("want 1 covered ticket, got %d", got)
	}
	if err := k.Ack(tk); err != nil {
		t.Fatalf("ack: %v", err)
	}
	if err := k.Ack(tk); !errors.Is(err, impl.ErrAlreadyAcked) {
		t.Fatalf("want ErrAlreadyAcked, got %v", err)
	}
}

func TestAckUnknownTicket(t *testing.T) {
	k := newTestLedger(t, 8, 2)
	if err := k.Ack(impl.Ticket{ID: 999, Session: "ghost", AtSeq: 10}); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("want ErrUnknownTicket, got %v", err)
	}
}

func TestReportLossReenqueues(t *testing.T) {
	k := newTestLedger(t, 8, 2)
	tk := mustRequest(t, k, "a", 100)
	if got := k.OnIDR(100, 1); got != 1 {
		t.Fatalf("want 1 covered ticket, got %d", got)
	}
	if err := k.Ack(tk); err != nil {
		t.Fatalf("ack: %v", err)
	}
	if got := k.ReportLoss("a", 100); got != 1 {
		t.Fatalf("want 1 reenqueued ticket, got %d", got)
	}
	if got := len(k.PendingFor("a")); got != 1 {
		t.Fatalf("want 1 ticket in resend queue, got %d", got)
	}
	if got := k.Stats().Resends; got != 1 {
		t.Fatalf("want 1 resend, got %d", got)
	}
}

func TestExpireRemovesStaleTickets(t *testing.T) {
	k := newTestLedger(t, 8, 2)
	mustRequest(t, k, "a", 100)
	if got := k.Expire(time.Now().Add(time.Second)); got != 1 {
		t.Fatalf("want 1 expired ticket, got %d", got)
	}
	if got := k.PendingCount(); got != 0 {
		t.Fatalf("want empty ledger after expire, got %d", got)
	}
	if got := k.Stats().Expired; got != 1 {
		t.Fatalf("want 1 expired in stats, got %d", got)
	}
}

func TestSnapshotRestorePreservesLedger(t *testing.T) {
	src := newTestLedger(t, 8, 2)
	tk := mustRequest(t, src, "a", 100)
	snap := src.Snapshot()
	if len(snap.Tickets) != 1 {
		t.Fatalf("want 1 ticket in snapshot, got %d", len(snap.Tickets))
	}
	dst := newTestLedger(t, 8, 2)
	if err := dst.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := len(dst.PendingFor("a")); got != 1 {
		t.Fatalf("want 1 pending ticket after restore, got %d", got)
	}
	if err := dst.Ack(tk); err != nil {
		t.Fatalf("ack after restore: %v", err)
	}
}

func TestRestoreRejectsOverLimitSnapshot(t *testing.T) {
	k := newTestLedger(t, 2, 2)
	snap := impl.LedgerSnapshot{NextID: 4}
	for i := uint64(1); i <= 3; i++ {
		snap.Tickets = append(snap.Tickets, impl.Ticket{ID: i, Session: "s", AtSeq: uint32(i * 100)})
	}
	if err := k.Restore(snap); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("want ErrSessionLimit, got %v", err)
	}
}

func TestStatsCounters(t *testing.T) {
	k := newTestLedger(t, 8, 2)
	first := mustRequest(t, k, "a", 100)
	mustRequest(t, k, "b", 200)
	if got := k.OnIDR(150, 1); got != 1 {
		t.Fatalf("want 1 covered ticket, got %d", got)
	}
	if err := k.Ack(first); err != nil {
		t.Fatalf("ack: %v", err)
	}
	st := k.Stats()
	if st.Requested != 2 {
		t.Fatalf("want 2 requests, got %d", st.Requested)
	}
	if st.Covered != 1 {
		t.Fatalf("want 1 covered, got %d", st.Covered)
	}
	if st.Acked != 1 {
		t.Fatalf("want 1 acked, got %d", st.Acked)
	}
}

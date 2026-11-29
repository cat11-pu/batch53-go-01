package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-02"
)

func path(ip string, port int) impl.PathAddr { return impl.PathAddr{IP: ip, Port: port} }

func TestIssueTicketExpiryAndID(t *testing.T) {
	t0 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	l := impl.NewLedger(impl.LedgerConfig{}, impl.WithTicketTTL(30*time.Second))
	tk, err := l.Issue([]byte("conn-a"), path("10.0.0.1", 443), t0)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if len(tk.ID) != 32 {
		t.Fatalf("id: want 32 hex chars, got %d", len(tk.ID))
	}
	if !tk.Expires.Equal(t0.Add(30 * time.Second)) {
		t.Fatalf("expires: want %v, got %v", t0.Add(30*time.Second), tk.Expires)
	}
	if tk.Redeemed || tk.Retired {
		t.Fatalf("fresh ticket must be live: %+v", tk)
	}
	if got := tk.Path.String(); got != "10.0.0.1:443" {
		t.Fatalf("path string: want 10.0.0.1:443, got %q", got)
	}
}

func TestIssueRejectsEmptyConnID(t *testing.T) {
	t0 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	l := impl.NewLedger(impl.LedgerConfig{}, impl.WithTicketTTL(time.Minute))
	if _, err := l.Issue(nil, path("10.0.0.1", 443), t0); !errors.Is(err, impl.ErrEmptyConnID) {
		t.Fatalf("want ErrEmptyConnID, got %v", err)
	}
}

func TestIssueRejectsBadPath(t *testing.T) {
	t0 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	l := impl.NewLedger(impl.LedgerConfig{}, impl.WithTicketTTL(time.Minute))
	if _, err := l.Issue([]byte("conn-a"), path("", 443), t0); !errors.Is(err, impl.ErrBadPath) {
		t.Fatalf("missing ip: want ErrBadPath, got %v", err)
	}
	if _, err := l.Issue([]byte("conn-a"), path("10.0.0.1", 0), t0); !errors.Is(err, impl.ErrBadPath) {
		t.Fatalf("zero port: want ErrBadPath, got %v", err)
	}
}

func TestIssueRejectsDuplicatePath(t *testing.T) {
	t0 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	l := impl.NewLedger(impl.LedgerConfig{}, impl.WithTicketTTL(time.Minute))
	if _, err := l.Issue([]byte("conn-a"), path("10.0.0.1", 443), t0); err != nil {
		t.Fatalf("first issue: %v", err)
	}
	if _, err := l.Issue([]byte("conn-a"), path("10.0.0.1", 443), t0); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("want ErrTicketExists, got %v", err)
	}
}

func TestIssuePerConnLimit(t *testing.T) {
	t0 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	l := impl.NewLedger(impl.LedgerConfig{}, impl.WithTicketTTL(time.Minute), impl.WithMaxTicketsPerConn(1))
	if _, err := l.Issue([]byte("conn-a"), path("10.0.0.1", 443), t0); err != nil {
		t.Fatalf("first issue: %v", err)
	}
	if _, err := l.Issue([]byte("conn-a"), path("10.0.0.2", 443), t0); !errors.Is(err, impl.ErrTicketLimit) {
		t.Fatalf("want ErrTicketLimit, got %v", err)
	}
}

func TestRedeemAcceptsMatchingPath(t *testing.T) {
	t0 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	l := impl.NewLedger(impl.LedgerConfig{}, impl.WithTicketTTL(time.Minute))
	tk, err := l.Issue([]byte("conn-a"), path("10.0.0.1", 443), t0)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	res, err := l.Redeem(tk, path("10.0.0.1", 443), t0.Add(time.Second))
	if err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if !res.OK || res.Reason != "" {
		t.Fatalf("want accepted, got ok=%v reason=%q", res.OK, res.Reason)
	}
	if got := l.Active([]byte("conn-a")); got != 0 {
		t.Fatalf("active after redeem: want 0, got %d", got)
	}
	snap, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap) != 1 || !snap[0].Redeemed {
		t.Fatalf("ticket must be marked redeemed: %+v", snap)
	}
}

func TestRedeemRejectsSecondUse(t *testing.T) {
	t0 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	l := impl.NewLedger(impl.LedgerConfig{}, impl.WithTicketTTL(time.Minute))
	tk, err := l.Issue([]byte("conn-a"), path("10.0.0.1", 443), t0)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if _, err := l.Redeem(tk, tk.Path, t0.Add(time.Second)); err != nil {
		t.Fatalf("first redeem: %v", err)
	}
	res, err := l.Redeem(tk, tk.Path, t0.Add(2*time.Second))
	if err != nil {
		t.Fatalf("second redeem: %v", err)
	}
	if res.OK {
		t.Fatalf("second redeem must fail")
	}
	if res.Reason != impl.ReasonConsumed {
		t.Fatalf("reason: want %q, got %q", impl.ReasonConsumed, res.Reason)
	}
}

func TestRedeemRejectsWrongPathKeepsTicket(t *testing.T) {
	t0 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	l := impl.NewLedger(impl.LedgerConfig{}, impl.WithTicketTTL(time.Minute))
	tk, err := l.Issue([]byte("conn-a"), path("10.0.0.1", 443), t0)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	res, err := l.Redeem(tk, path("10.0.0.1", 8443), t0.Add(time.Second))
	if err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if res.OK {
		t.Fatalf("path mismatch must be rejected")
	}
	if res.Reason != impl.ReasonPathMismatch {
		t.Fatalf("reason: want %q, got %q", impl.ReasonPathMismatch, res.Reason)
	}
	if got := l.Active([]byte("conn-a")); got != 1 {
		t.Fatalf("ticket must stay redeemable: active=%d", got)
	}
	ok, err := l.Redeem(tk, tk.Path, t0.Add(2*time.Second))
	if err != nil {
		t.Fatalf("retry redeem: %v", err)
	}
	if !ok.OK {
		t.Fatalf("ticket must be redeemable on the matching path")
	}
}

func TestRedeemRejectsExpired(t *testing.T) {
	t0 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	l := impl.NewLedger(impl.LedgerConfig{}, impl.WithTicketTTL(30*time.Second))
	tk, err := l.Issue([]byte("conn-a"), path("10.0.0.1", 443), t0)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	res, err := l.Redeem(tk, tk.Path, tk.Expires.Add(time.Second))
	if err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if res.OK {
		t.Fatalf("expired ticket must be rejected")
	}
	if res.Reason != impl.ReasonExpired {
		t.Fatalf("reason: want %q, got %q", impl.ReasonExpired, res.Reason)
	}
}

func TestRedeemRejectsUnknownTicket(t *testing.T) {
	t0 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	l := impl.NewLedger(impl.LedgerConfig{}, impl.WithTicketTTL(time.Minute))
	res, err := l.Redeem(impl.PathTicket{ID: "deadbeef"}, path("10.0.0.1", 443), t0)
	if err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if res.OK {
		t.Fatalf("unknown ticket must be rejected")
	}
	if res.Reason != impl.ReasonUnknown {
		t.Fatalf("reason: want %q, got %q", impl.ReasonUnknown, res.Reason)
	}
}

func TestRetireMarksConnTickets(t *testing.T) {
	t0 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	l := impl.NewLedger(impl.LedgerConfig{}, impl.WithTicketTTL(time.Minute))
	if _, err := l.Issue([]byte("conn-a"), path("10.0.0.1", 443), t0); err != nil {
		t.Fatalf("issue a1: %v", err)
	}
	if _, err := l.Issue([]byte("conn-a"), path("10.0.0.1", 8443), t0); err != nil {
		t.Fatalf("issue a2: %v", err)
	}
	if _, err := l.Issue([]byte("conn-b"), path("10.0.0.2", 443), t0); err != nil {
		t.Fatalf("issue b1: %v", err)
	}
	if got := l.Retire([]byte("conn-a")); got != 2 {
		t.Fatalf("retired: want 2, got %d", got)
	}
	if got := l.Active([]byte("conn-a")); got != 0 {
		t.Fatalf("conn-a active: want 0, got %d", got)
	}
	if got := l.Active([]byte("conn-b")); got != 1 {
		t.Fatalf("conn-b active: want 1, got %d", got)
	}
	if got := l.Tickets(); got != 3 {
		t.Fatalf("stored tickets: want 3, got %d", got)
	}
}

func TestSweepRemovesOnlyExpired(t *testing.T) {
	t0 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	l := impl.NewLedger(impl.LedgerConfig{}, impl.WithTicketTTL(5*time.Second))
	if _, err := l.Issue([]byte("conn-a"), path("10.0.0.1", 443), t0); err != nil {
		t.Fatalf("issue old: %v", err)
	}
	if _, err := l.Issue([]byte("conn-b"), path("10.0.0.2", 443), t0.Add(10*time.Second)); err != nil {
		t.Fatalf("issue fresh: %v", err)
	}
	if got := l.Sweep(t0.Add(11 * time.Second)); got != 1 {
		t.Fatalf("swept: want 1, got %d", got)
	}
	if got := l.Tickets(); got != 1 {
		t.Fatalf("remaining tickets: want 1, got %d", got)
	}
}

func TestRedeemConcurrentSingleWinner(t *testing.T) {
	t0 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	l := impl.NewLedger(impl.LedgerConfig{}, impl.WithTicketTTL(time.Minute))
	tk, err := l.Issue([]byte("conn-a"), path("10.0.0.1", 443), t0)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	const n = 8
	at := t0.Add(time.Second)
	var wg sync.WaitGroup
	errs := make([]error, n)
	results := make([]impl.RedeemResult, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = l.Redeem(tk, tk.Path, at)
		}(i)
	}
	wg.Wait()
	winners := 0
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("goroutine %d: %v", i, errs[i])
		}
		if results[i].OK {
			winners++
			continue
		}
		if results[i].Reason != impl.ReasonConsumed {
			t.Fatalf("goroutine %d: reason want %q, got %q", i, impl.ReasonConsumed, results[i].Reason)
		}
	}
	if winners != 1 {
		t.Fatalf("winners: want 1, got %d", winners)
	}
}

func TestSnapshotRestoreKeepsTickets(t *testing.T) {
	t0 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	l := impl.NewLedger(impl.LedgerConfig{}, impl.WithTicketTTL(time.Minute))
	if _, err := l.Issue([]byte("conn-a"), path("10.0.0.1", 443), t0); err != nil {
		t.Fatalf("issue a: %v", err)
	}
	if _, err := l.Issue([]byte("conn-b"), path("10.0.0.2", 443), t0); err != nil {
		t.Fatalf("issue b: %v", err)
	}
	snap, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap) != 2 {
		t.Fatalf("snapshot: want 2, got %d", len(snap))
	}
	l2 := impl.NewLedger(impl.LedgerConfig{}, impl.WithTicketTTL(time.Minute))
	if err := l2.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := l2.Tickets(); got != 2 {
		t.Fatalf("tickets after restore: want 2, got %d", got)
	}
	res, err := l2.Redeem(snap[0], snap[0].Path, t0.Add(time.Second))
	if err != nil {
		t.Fatalf("Redeem after restore: %v", err)
	}
	if !res.OK {
		t.Fatalf("restored ticket must be redeemable, reason=%q", res.Reason)
	}
}

func TestIssueRejectsGlobalLimit(t *testing.T) {
	t0 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	l := impl.NewLedger(impl.LedgerConfig{}, impl.WithTicketTTL(time.Minute), impl.WithMaxTotalTickets(3))
	for i := 1; i <= 3; i++ {
		if _, err := l.Issue([]byte("conn-a"), path("10.0.0.1", 4000+i), t0); err != nil {
			t.Fatalf("issue %d: %v", i, err)
		}
	}
	if _, err := l.Issue([]byte("conn-a"), path("10.0.0.1", 4444), t0); !errors.Is(err, impl.ErrTicketLimit) {
		t.Fatalf("want ErrTicketLimit, got %v", err)
	}
}

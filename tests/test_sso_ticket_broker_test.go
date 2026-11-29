package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-a-15"
)

func newBroker() *impl.SSOTicketBroker {
	return impl.NewSSOTicketBroker(impl.BrokerConfig{
		TicketTTL:            45 * time.Second,
		SessionTTL:           30 * time.Minute,
		MaxPendingPerDomain:  2,
		MaxTicketsPerSession: 2,
	})
}

func mustDomain(t *testing.T, b *impl.SSOTicketBroker, domain string) {
	t.Helper()
	if err := b.RegisterDomain(domain); err != nil {
		t.Fatalf("register domain %q: %v", domain, err)
	}
}

func mustSession(t *testing.T, b *impl.SSOTicketBroker, account string) impl.SessionInfo {
	t.Helper()
	session, err := b.OpenSession(account)
	if err != nil {
		t.Fatalf("open session for %q: %v", account, err)
	}
	if session.SessionID == "" {
		t.Fatalf("open session for %q returned an empty session id", account)
	}
	return session
}

func mustTicket(t *testing.T, b *impl.SSOTicketBroker, session impl.SessionInfo, domain string) impl.DomainTicket {
	t.Helper()
	ticket, err := b.Issue(session.SessionID, domain)
	if err != nil {
		t.Fatalf("issue ticket for %q: %v", domain, err)
	}
	if ticket.ID == "" {
		t.Fatalf("issue ticket for %q returned an empty ticket id", domain)
	}
	return ticket
}

func TestRegisterDomainRejectsEmpty(t *testing.T) {
	b := newBroker()
	if err := b.RegisterDomain(""); !errors.Is(err, impl.ErrBadDomain) {
		t.Fatalf("want ErrBadDomain, got %v", err)
	}
}

func TestSessionLifecycle(t *testing.T) {
	b := newBroker()
	session := mustSession(t, b, "acct-1")
	if session.Version != 1 || !session.Active || session.Account != "acct-1" {
		t.Fatalf("unexpected session %+v", session)
	}
	if got := session.ExpiresAt.Sub(session.IssuedAt); got != 30*time.Minute {
		t.Fatalf("want a 30m session, got %v", got)
	}
	renewed, err := b.Refresh(session.SessionID)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if renewed.Version != 2 || !renewed.Active {
		t.Fatalf("want version 2 after refresh, got %+v", renewed)
	}
	if !renewed.ExpiresAt.After(session.ExpiresAt) {
		t.Fatalf("refresh must extend the session, got %v after %v", renewed.ExpiresAt, session.ExpiresAt)
	}
}

func TestIssueRejectsBadInputs(t *testing.T) {
	b := newBroker()
	if _, err := b.Issue("session-missing", "app.example.com"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("want ErrUnknownSession, got %v", err)
	}
	session := mustSession(t, b, "acct-1")
	if _, err := b.Issue(session.SessionID, "unknown.example.com"); !errors.Is(err, impl.ErrBadDomain) {
		t.Fatalf("want ErrBadDomain, got %v", err)
	}
}

func TestIssueBindsTicketToSessionAndDomain(t *testing.T) {
	b := newBroker()
	mustDomain(t, b, "app.example.com")
	session := mustSession(t, b, "acct-1")
	ticket := mustTicket(t, b, session, "app.example.com")
	if ticket.SessionID != session.SessionID || ticket.Domain != "app.example.com" || ticket.Version != 1 {
		t.Fatalf("unexpected ticket %+v", ticket)
	}
	if ticket.Redeemed || ticket.Revoked {
		t.Fatalf("a fresh ticket must be usable, got %+v", ticket)
	}
	if got := ticket.ExpiresAt.Sub(ticket.IssuedAt); got != 45*time.Second {
		t.Fatalf("want a 45s ticket, got %v", got)
	}
}

func TestRedeemReturnsLocalSession(t *testing.T) {
	b := newBroker()
	mustDomain(t, b, "app.example.com")
	session := mustSession(t, b, "acct-1")
	ticket := mustTicket(t, b, session, "app.example.com")
	local, err := b.Redeem(ticket.ID, "app.example.com", ticket.IssuedAt.Add(time.Second))
	if err != nil {
		t.Fatalf("redeem: %v", err)
	}
	if local.ID == "" || local.Account != "acct-1" || local.Domain != "app.example.com" || local.TicketID != ticket.ID {
		t.Fatalf("unexpected local session %+v", local)
	}
	saved, ok := b.Ticket(ticket.ID)
	if !ok || !saved.Redeemed {
		t.Fatalf("ticket must be marked redeemed, got %+v ok=%v", saved, ok)
	}
	if _, ok := b.LocalSession(local.ID); !ok {
		t.Fatalf("local session %q was not stored", local.ID)
	}
}

func TestRedeemTwiceRejected(t *testing.T) {
	b := newBroker()
	mustDomain(t, b, "app.example.com")
	session := mustSession(t, b, "acct-1")
	ticket := mustTicket(t, b, session, "app.example.com")
	now := ticket.IssuedAt.Add(time.Second)
	if _, err := b.Redeem(ticket.ID, "app.example.com", now); err != nil {
		t.Fatalf("first redeem: %v", err)
	}
	if _, err := b.Redeem(ticket.ID, "app.example.com", now.Add(time.Second)); !errors.Is(err, impl.ErrTicketRedeemed) {
		t.Fatalf("want ErrTicketRedeemed, got %v", err)
	}
}

func TestRedeemRejectsExpiredTicket(t *testing.T) {
	b := newBroker()
	mustDomain(t, b, "app.example.com")
	session := mustSession(t, b, "acct-1")
	ticket := mustTicket(t, b, session, "app.example.com")
	if _, err := b.Redeem(ticket.ID, "app.example.com", ticket.ExpiresAt.Add(time.Second)); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("want ErrTicketExpired, got %v", err)
	}
}

func TestRedeemRejectsUnknownTicket(t *testing.T) {
	b := newBroker()
	mustDomain(t, b, "app.example.com")
	if _, err := b.Redeem("ticket-missing", "app.example.com", time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("want ErrUnknownTicket, got %v", err)
	}
}

func TestPendingCountsUnredeemedPerDomain(t *testing.T) {
	b := newBroker()
	mustDomain(t, b, "app.example.com")
	first := mustTicket(t, b, mustSession(t, b, "acct-1"), "app.example.com")
	mustTicket(t, b, mustSession(t, b, "acct-2"), "app.example.com")
	if got := b.Pending("app.example.com"); got != 2 {
		t.Fatalf("want 2 pending tickets, got %d", got)
	}
	if _, err := b.Redeem(first.ID, "app.example.com", first.IssuedAt.Add(time.Second)); err != nil {
		t.Fatalf("redeem: %v", err)
	}
	if got := b.Pending("app.example.com"); got != 1 {
		t.Fatalf("want 1 pending ticket after a redemption, got %d", got)
	}
}

func TestIssueRejectsPendingLimit(t *testing.T) {
	b := newBroker()
	mustDomain(t, b, "app.example.com")
	mustTicket(t, b, mustSession(t, b, "acct-1"), "app.example.com")
	mustTicket(t, b, mustSession(t, b, "acct-2"), "app.example.com")
	third := mustSession(t, b, "acct-3")
	if _, err := b.Issue(third.SessionID, "app.example.com"); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("want ErrPendingLimit, got %v", err)
	}
}

func TestIssueRejectsSessionTicketLimit(t *testing.T) {
	b := newBroker()
	mustDomain(t, b, "one.example.com")
	mustDomain(t, b, "two.example.com")
	mustDomain(t, b, "three.example.com")
	session := mustSession(t, b, "acct-1")
	mustTicket(t, b, session, "one.example.com")
	mustTicket(t, b, session, "two.example.com")
	if _, err := b.Issue(session.SessionID, "three.example.com"); !errors.Is(err, impl.ErrSessionTicketLimit) {
		t.Fatalf("want ErrSessionTicketLimit, got %v", err)
	}
}

func TestConcurrentRedeemOnlyOneWins(t *testing.T) {
	b := newBroker()
	mustDomain(t, b, "app.example.com")
	session := mustSession(t, b, "acct-1")
	ticket := mustTicket(t, b, session, "app.example.com")
	now := ticket.IssuedAt.Add(time.Second)
	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = b.Redeem(ticket.ID, "app.example.com", now)
		}(i)
	}
	wg.Wait()
	success := 0
	for _, err := range errs {
		if err == nil {
			success++
			continue
		}
		if !errors.Is(err, impl.ErrTicketRedeemed) {
			t.Fatalf("want ErrTicketRedeemed, got %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("want exactly one successful redemption, got %d", success)
	}
}

func TestInvalidateBySessionRevokesPendingTickets(t *testing.T) {
	b := newBroker()
	mustDomain(t, b, "app.example.com")
	session := mustSession(t, b, "acct-1")
	first := mustTicket(t, b, session, "app.example.com")
	second := mustTicket(t, b, session, "app.example.com")
	if got := b.InvalidateBySession(session.SessionID); got != 2 {
		t.Fatalf("want 2 invalidated tickets, got %d", got)
	}
	if got := b.Pending("app.example.com"); got != 0 {
		t.Fatalf("want no pending tickets, got %d", got)
	}
	for _, ticket := range []impl.DomainTicket{first, second} {
		if _, err := b.Redeem(ticket.ID, "app.example.com", ticket.IssuedAt.Add(time.Second)); !errors.Is(err, impl.ErrTicketRevoked) {
			t.Fatalf("ticket %q: want ErrTicketRevoked, got %v", ticket.ID, err)
		}
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	b := newBroker()
	mustDomain(t, b, "app.example.com")
	session := mustSession(t, b, "acct-1")
	ticket := mustTicket(t, b, session, "app.example.com")
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newBroker()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	saved, ok := restored.Ticket(ticket.ID)
	if !ok || saved.SessionID != session.SessionID || saved.Redeemed {
		t.Fatalf("unexpected restored ticket %+v ok=%v", saved, ok)
	}
	if got := restored.Pending("app.example.com"); got != 1 {
		t.Fatalf("want 1 pending ticket after restore, got %d", got)
	}
	if _, err := restored.Redeem(ticket.ID, "app.example.com", ticket.IssuedAt.Add(time.Second)); err != nil {
		t.Fatalf("redeem after restore: %v", err)
	}
}

func TestRestoreRejectsCorruptPayload(t *testing.T) {
	b := newBroker()
	mustDomain(t, b, "app.example.com")
	session := mustSession(t, b, "acct-1")
	if err := b.Restore([]byte("}{ broken snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("want ErrBadSnapshot, got %v", err)
	}
	if _, ok := b.Session(session.SessionID); !ok {
		t.Fatalf("session %q disappeared after a rejected restore", session.SessionID)
	}
}

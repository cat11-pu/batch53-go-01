package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-a-04"
)

const testRPID = "app.example.com"

func newLedger() *impl.ChallengeTicket {
	return impl.NewChallengeTicket(impl.LedgerConfig{MaxOutstandingPerRP: 4, MaxAllowedCredentials: 3})
}

func enrollAlice(t *testing.T, ledger *impl.ChallengeTicket) impl.Subject {
	t.Helper()
	subject, err := ledger.RegisterSubject(testRPID, "handle-alice", "Alice")
	if err != nil {
		t.Fatalf("register subject: %v", err)
	}
	if err := ledger.RegisterCredential(testRPID, "cred-alice-1", "handle-alice"); err != nil {
		t.Fatalf("register credential: %v", err)
	}
	return subject
}

func issueAlice(t *testing.T, ledger *impl.ChallengeTicket) impl.ChallengeTicket {
	t.Helper()
	ticket, err := ledger.Issue(testRPID, "handle-alice", []impl.CredentialID{"cred-alice-1"}, 5*time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	return ticket
}

func validAssertion(counter uint32) impl.Assertion {
	return impl.Assertion{
		CredentialID: "cred-alice-1",
		Signature:    "sig-value",
		Counter:      counter,
		ClientTime:   time.Now(),
	}
}

func TestRegisterSubjectAndResolve(t *testing.T) {
	ledger := newLedger()
	subject, err := ledger.RegisterSubject(testRPID, "handle-alice", "Alice")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if subject.ID == "" {
		t.Fatal("empty subject id")
	}
	if subject.RPID != testRPID || subject.DisplayName != "Alice" {
		t.Fatalf("subject mismatch: %+v", subject)
	}
	got, err := ledger.ResolveUserHandle(testRPID, "handle-alice")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got != subject {
		t.Fatalf("resolve want %+v got %+v", subject, got)
	}
	if _, err := ledger.ResolveUserHandle(testRPID, "handle-ghost"); !errors.Is(err, impl.ErrHandleUnknown) {
		t.Fatalf("want ErrHandleUnknown, got %v", err)
	}
}

func TestRegisterSubjectRejectsDuplicateHandle(t *testing.T) {
	ledger := newLedger()
	if _, err := ledger.RegisterSubject(testRPID, "handle-alice", "Alice"); err != nil {
		t.Fatalf("first register: %v", err)
	}
	if _, err := ledger.RegisterSubject(testRPID, "handle-alice", "Alice Clone"); !errors.Is(err, impl.ErrHandleConflict) {
		t.Fatalf("want ErrHandleConflict, got %v", err)
	}
	if _, err := ledger.RegisterSubject("other.example.com", "handle-alice", "Alice Elsewhere"); err != nil {
		t.Fatalf("same handle under another rpID must be allowed, got %v", err)
	}
}

func TestRegisterCredentialRequiresKnownHandle(t *testing.T) {
	ledger := newLedger()
	if err := ledger.RegisterCredential(testRPID, "cred-ghost", "handle-ghost"); !errors.Is(err, impl.ErrHandleUnknown) {
		t.Fatalf("want ErrHandleUnknown, got %v", err)
	}
	if _, err := ledger.RegisterSubject(testRPID, "handle-alice", "Alice"); err != nil {
		t.Fatalf("register subject: %v", err)
	}
	if err := ledger.RegisterCredential(testRPID, "cred-alice-1", "handle-alice"); err != nil {
		t.Fatalf("register credential: %v", err)
	}
	if err := ledger.RegisterCredential("other.example.com", "cred-alice-9", "handle-alice"); !errors.Is(err, impl.ErrHandleUnknown) {
		t.Fatalf("handle is scoped to rpID, want ErrHandleUnknown, got %v", err)
	}
}

func TestIssueCreatesBoundTicket(t *testing.T) {
	ledger := newLedger()
	enrollAlice(t, ledger)
	first := issueAlice(t, ledger)
	second := issueAlice(t, ledger)
	if first.TicketID == "" || second.TicketID == "" {
		t.Fatal("empty ticket id")
	}
	if first.TicketID == second.TicketID {
		t.Fatal("ticket ids must be unique")
	}
	if first.Challenge == "" || second.Challenge == "" {
		t.Fatal("empty challenge")
	}
	if first.Challenge == second.Challenge {
		t.Fatal("challenges must differ between tickets")
	}
	if first.RPID != testRPID || first.UserHandle != "handle-alice" {
		t.Fatalf("ticket not bound: %+v", first)
	}
	if len(first.AllowedCredentials) != 1 || first.AllowedCredentials[0] != "cred-alice-1" {
		t.Fatalf("allow list not copied: %+v", first.AllowedCredentials)
	}
	if !first.ExpiresAt.After(time.Now()) {
		t.Fatalf("expiry must be in the future, got %v", first.ExpiresAt)
	}
	tooMany := []impl.CredentialID{"cred-1", "cred-2", "cred-3", "cred-4"}
	if _, err := ledger.Issue(testRPID, "handle-alice", tooMany, time.Minute); !errors.Is(err, impl.ErrTooManyCredentials) {
		t.Fatalf("want ErrTooManyCredentials, got %v", err)
	}
}

func TestIssueEnforcesOutstandingQuota(t *testing.T) {
	ledger := impl.NewChallengeTicket(impl.LedgerConfig{MaxOutstandingPerRP: 2, MaxAllowedCredentials: 3})
	enrollAlice(t, ledger)
	issueAlice(t, ledger)
	issueAlice(t, ledger)
	if got := ledger.Outstanding(testRPID); got != 2 {
		t.Fatalf("outstanding want 2 got %d", got)
	}
	if _, err := ledger.Issue(testRPID, "handle-alice", []impl.CredentialID{"cred-alice-1"}, time.Minute); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("want ErrQuotaExceeded, got %v", err)
	}
	if got := ledger.Sweep(time.Now().Add(10 * time.Minute)); got != 2 {
		t.Fatalf("swept want 2 got %d", got)
	}
	if got := ledger.Outstanding(testRPID); got != 0 {
		t.Fatalf("outstanding after sweep want 0 got %d", got)
	}
	if _, err := ledger.Issue(testRPID, "handle-alice", []impl.CredentialID{"cred-alice-1"}, time.Minute); err != nil {
		t.Fatalf("issue after sweep: %v", err)
	}
}

func TestCancelRemovesPendingTicket(t *testing.T) {
	ledger := newLedger()
	enrollAlice(t, ledger)
	ticket := issueAlice(t, ledger)
	if err := ledger.Cancel("ticket-missing"); !errors.Is(err, impl.ErrTicketUnknown) {
		t.Fatalf("want ErrTicketUnknown, got %v", err)
	}
	if err := ledger.Cancel(ticket.TicketID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if got := ledger.Outstanding(testRPID); got != 0 {
		t.Fatalf("outstanding want 0 got %d", got)
	}
	if _, err := ledger.Consume(ticket.TicketID, testRPID, "handle-alice", validAssertion(1)); !errors.Is(err, impl.ErrTicketUnknown) {
		t.Fatalf("want ErrTicketUnknown, got %v", err)
	}
}

func TestConsumeReturnsCeremony(t *testing.T) {
	ledger := newLedger()
	subject := enrollAlice(t, ledger)
	ticket := issueAlice(t, ledger)
	at := time.Now()
	assertion := impl.Assertion{CredentialID: "cred-alice-1", Signature: "sig-value", Counter: 1, ClientTime: at}
	ceremony, err := ledger.Consume(ticket.TicketID, testRPID, "handle-alice", assertion)
	if err != nil {
		t.Fatalf("consume: %v", err)
	}
	if ceremony.TicketID != ticket.TicketID || ceremony.RPID != testRPID {
		t.Fatalf("ceremony mismatch: %+v", ceremony)
	}
	if ceremony.Subject != subject {
		t.Fatalf("subject want %+v got %+v", subject, ceremony.Subject)
	}
	if ceremony.CredentialID != "cred-alice-1" {
		t.Fatalf("credential want cred-alice-1 got %q", ceremony.CredentialID)
	}
	if ceremony.Challenge != ticket.Challenge {
		t.Fatalf("challenge want %q got %q", ticket.Challenge, ceremony.Challenge)
	}
	if !ceremony.ConsumedAt.Equal(at) {
		t.Fatalf("consumed at want %v got %v", at, ceremony.ConsumedAt)
	}
}

func TestConsumeRejectsUnknownTicket(t *testing.T) {
	ledger := newLedger()
	enrollAlice(t, ledger)
	if _, err := ledger.Consume("ticket-missing", testRPID, "handle-alice", validAssertion(1)); !errors.Is(err, impl.ErrTicketUnknown) {
		t.Fatalf("want ErrTicketUnknown, got %v", err)
	}
}

func TestConsumeRejectsExpiredTicket(t *testing.T) {
	ledger := newLedger()
	enrollAlice(t, ledger)
	ticket := issueAlice(t, ledger)
	late := impl.Assertion{CredentialID: "cred-alice-1", Signature: "sig-value", Counter: 1, ClientTime: time.Now().Add(10 * time.Minute)}
	if _, err := ledger.Consume(ticket.TicketID, testRPID, "handle-alice", late); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("want ErrTicketExpired, got %v", err)
	}
	if got := ledger.Outstanding(testRPID); got != 0 {
		t.Fatalf("expired ticket must not count as outstanding, got %d", got)
	}
}

func TestConsumeRejectsRPIDMismatch(t *testing.T) {
	ledger := newLedger()
	enrollAlice(t, ledger)
	ticket := issueAlice(t, ledger)
	if _, err := ledger.Consume(ticket.TicketID, "other.example.com", "handle-alice", validAssertion(1)); !errors.Is(err, impl.ErrRPIDMismatch) {
		t.Fatalf("want ErrRPIDMismatch, got %v", err)
	}
	if _, err := ledger.Consume(ticket.TicketID, testRPID, "handle-alice", validAssertion(1)); err != nil {
		t.Fatalf("ticket must survive rpID rejection, got %v", err)
	}
}

func TestConsumeRejectsUserHandleMismatch(t *testing.T) {
	ledger := newLedger()
	enrollAlice(t, ledger)
	if _, err := ledger.RegisterSubject(testRPID, "handle-bob", "Bob"); err != nil {
		t.Fatalf("register bob: %v", err)
	}
	ticket := issueAlice(t, ledger)
	if _, err := ledger.Consume(ticket.TicketID, testRPID, "handle-bob", validAssertion(1)); !errors.Is(err, impl.ErrUserHandleMismatch) {
		t.Fatalf("want ErrUserHandleMismatch, got %v", err)
	}
}

func TestConsumeRejectsCredentialNotAllowed(t *testing.T) {
	ledger := newLedger()
	enrollAlice(t, ledger)
	ticket := issueAlice(t, ledger)
	assertion := impl.Assertion{CredentialID: "cred-alice-2", Signature: "sig-value", Counter: 1, ClientTime: time.Now()}
	if _, err := ledger.Consume(ticket.TicketID, testRPID, "handle-alice", assertion); !errors.Is(err, impl.ErrCredentialNotAllowed) {
		t.Fatalf("want ErrCredentialNotAllowed, got %v", err)
	}
}

func TestConsumeIsSingleUse(t *testing.T) {
	ledger := newLedger()
	enrollAlice(t, ledger)
	ticket := issueAlice(t, ledger)
	if _, err := ledger.Consume(ticket.TicketID, testRPID, "handle-alice", validAssertion(1)); err != nil {
		t.Fatalf("first consume: %v", err)
	}
	if got := ledger.Outstanding(testRPID); got != 0 {
		t.Fatalf("outstanding want 0 got %d", got)
	}
	if _, err := ledger.Consume(ticket.TicketID, testRPID, "handle-alice", validAssertion(2)); !errors.Is(err, impl.ErrTicketConsumed) {
		t.Fatalf("want ErrTicketConsumed, got %v", err)
	}
}

func TestConsumeRejectsCounterReplay(t *testing.T) {
	ledger := newLedger()
	enrollAlice(t, ledger)
	first := issueAlice(t, ledger)
	if _, err := ledger.Consume(first.TicketID, testRPID, "handle-alice", validAssertion(5)); err != nil {
		t.Fatalf("first consume: %v", err)
	}
	second := issueAlice(t, ledger)
	if _, err := ledger.Consume(second.TicketID, testRPID, "handle-alice", validAssertion(5)); !errors.Is(err, impl.ErrCounterReplay) {
		t.Fatalf("want ErrCounterReplay, got %v", err)
	}
	third := issueAlice(t, ledger)
	if _, err := ledger.Consume(third.TicketID, testRPID, "handle-alice", validAssertion(6)); err != nil {
		t.Fatalf("counter above stored value must pass, got %v", err)
	}
}

func TestSnapshotRestoreKeepsPendingTicket(t *testing.T) {
	ledger := newLedger()
	subject := enrollAlice(t, ledger)
	ticket := issueAlice(t, ledger)
	blob, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newLedger()
	if err := restored.Restore(blob); err != nil {
		t.Fatalf("restore: %v", err)
	}
	got, err := restored.ResolveUserHandle(testRPID, "handle-alice")
	if err != nil {
		t.Fatalf("resolve after restore: %v", err)
	}
	if got != subject {
		t.Fatalf("subject want %+v got %+v", subject, got)
	}
	ceremony, err := restored.Consume(ticket.TicketID, testRPID, "handle-alice", validAssertion(1))
	if err != nil {
		t.Fatalf("consume after restore: %v", err)
	}
	if ceremony.Subject != subject {
		t.Fatalf("ceremony subject want %+v got %+v", subject, ceremony.Subject)
	}
}

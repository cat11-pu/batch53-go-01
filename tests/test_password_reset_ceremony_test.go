package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-a-13"
)

func newCeremony() *impl.PasswordResetCeremony {
	return impl.NewPasswordResetCeremony(impl.CeremonyConfig{
		TicketTTL:            10 * time.Minute,
		MaxAttempts:          3,
		MaxPendingPerAccount: 2,
		Cooldown:             30 * time.Second,
	})
}

func mustRequest(t *testing.T, c *impl.PasswordResetCeremony, account, channel string) impl.ResetTicket {
	t.Helper()
	ticket, err := c.Request(account, channel)
	if err != nil {
		t.Fatalf("request %s/%s: %v", account, channel, err)
	}
	if ticket.ID == "" {
		t.Fatalf("request %s/%s returned an empty ticket id", account, channel)
	}
	return ticket
}

func mustVerify(t *testing.T, c *impl.PasswordResetCeremony, ticket impl.ResetTicket, now time.Time) {
	t.Helper()
	state, err := c.VerifyAt(ticket.ID, ticket.Code, now)
	if err != nil {
		t.Fatalf("verify %q: %v", ticket.ID, err)
	}
	if state != impl.StateVerified {
		t.Fatalf("verify %q: want verified, got %s", ticket.ID, state)
	}
}

func TestRequestRejectsBadInput(t *testing.T) {
	c := newCeremony()
	if _, err := c.Request("", impl.ChannelEmail); !errors.Is(err, impl.ErrBadAccount) {
		t.Fatalf("empty account: want ErrBadAccount, got %v", err)
	}
	if _, err := c.Request("acc-1", "carrier-pigeon"); !errors.Is(err, impl.ErrBadChannel) {
		t.Fatalf("unknown channel: want ErrBadChannel, got %v", err)
	}
}

func TestRequestIssuesTicket(t *testing.T) {
	c := newCeremony()
	ticket := mustRequest(t, c, "acc-1", impl.ChannelEmail)
	if ticket.Account != "acc-1" || ticket.Channel != impl.ChannelEmail {
		t.Fatalf("unexpected ticket %+v", ticket)
	}
	if ticket.State != impl.StateIssued {
		t.Fatalf("want issued state, got %s", ticket.State)
	}
	if ticket.Code == "" {
		t.Fatalf("ticket carries no verification code")
	}
	if got := ticket.ExpiresAt.Sub(ticket.IssuedAt); got != 10*time.Minute {
		t.Fatalf("want a 10m lifetime, got %v", got)
	}
}

func TestRequestSupersedesPendingTicket(t *testing.T) {
	c := newCeremony()
	first := mustRequest(t, c, "acc-1", impl.ChannelEmail)
	second := mustRequest(t, c, "acc-1", impl.ChannelEmail)
	if first.ID == second.ID {
		t.Fatalf("re-request returned the same ticket id %q", first.ID)
	}
	saved, ok := c.Ticket(first.ID)
	if !ok {
		t.Fatalf("old ticket %q disappeared", first.ID)
	}
	if saved.State != impl.StateSuperseded {
		t.Fatalf("want superseded state, got %s", saved.State)
	}
	if _, err := c.VerifyAt(first.ID, first.Code, first.IssuedAt.Add(time.Minute)); !errors.Is(err, impl.ErrWrongState) {
		t.Fatalf("want ErrWrongState for the old ticket, got %v", err)
	}
}

func TestRequestRejectsPendingLimit(t *testing.T) {
	c := newCeremony()
	mustRequest(t, c, "acc-1", impl.ChannelEmail)
	mustRequest(t, c, "acc-1", impl.ChannelSMS)
	if _, err := c.Request("acc-1", impl.ChannelVoice); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("want ErrPendingLimit, got %v", err)
	}
}

func TestVerifyAcceptsCorrectCode(t *testing.T) {
	c := newCeremony()
	ticket := mustRequest(t, c, "acc-1", impl.ChannelEmail)
	state, err := c.Verify(ticket.ID, ticket.Code)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if state != impl.StateVerified {
		t.Fatalf("want verified state, got %s", state)
	}
}

func TestVerifyRejectsWrongCode(t *testing.T) {
	c := newCeremony()
	ticket := mustRequest(t, c, "acc-1", impl.ChannelSMS)
	state, err := c.VerifyAt(ticket.ID, "000000", ticket.IssuedAt.Add(time.Minute))
	if !errors.Is(err, impl.ErrBadCode) {
		t.Fatalf("want ErrBadCode, got %v", err)
	}
	if state != impl.StateIssued {
		t.Fatalf("ticket must stay issued, got %s", state)
	}
	saved, ok := c.Ticket(ticket.ID)
	if !ok {
		t.Fatalf("ticket %q disappeared", ticket.ID)
	}
	if saved.Attempts != 1 {
		t.Fatalf("want one recorded attempt, got %d", saved.Attempts)
	}
}

func TestVerifyRejectsCompletedTicket(t *testing.T) {
	c := newCeremony()
	ticket := mustRequest(t, c, "acc-1", impl.ChannelEmail)
	mustVerify(t, c, ticket, ticket.IssuedAt.Add(time.Minute))
	if _, err := c.Complete(ticket.ID, "s3cret"); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if _, err := c.VerifyAt(ticket.ID, ticket.Code, ticket.IssuedAt.Add(2*time.Minute)); !errors.Is(err, impl.ErrWrongState) {
		t.Fatalf("want ErrWrongState, got %v", err)
	}
}

func TestCompleteRequiresVerifiedTicket(t *testing.T) {
	c := newCeremony()
	ticket := mustRequest(t, c, "acc-1", impl.ChannelEmail)
	if _, err := c.Complete(ticket.ID, "s3cret"); !errors.Is(err, impl.ErrWrongState) {
		t.Fatalf("want ErrWrongState, got %v", err)
	}
	saved, ok := c.Ticket(ticket.ID)
	if !ok || saved.State != impl.StateIssued {
		t.Fatalf("ticket must stay issued, got %+v ok=%v", saved, ok)
	}
}

func TestCompleteWritesSecretAndClearsSessions(t *testing.T) {
	c := newCeremony()
	first := mustRequest(t, c, "acc-1", impl.ChannelEmail)
	second := mustRequest(t, c, "acc-1", impl.ChannelSMS)
	mustVerify(t, c, first, first.IssuedAt.Add(time.Minute))
	for i := 0; i < 3; i++ {
		if _, err := c.OpenSession("acc-1"); err != nil {
			t.Fatalf("open session: %v", err)
		}
	}
	result, err := c.Complete(first.ID, "n3w-s3cret")
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if result.SecretVersion != 1 || result.RevokedSessions != 3 || result.RevokedTickets != 1 {
		t.Fatalf("unexpected result %+v", result)
	}
	if version, ok := c.SecretVersion("acc-1"); !ok || version != 1 {
		t.Fatalf("want secret version 1, got %d ok=%v", version, ok)
	}
	if got := c.Sessions("acc-1"); got != 0 {
		t.Fatalf("want no active sessions, got %d", got)
	}
	saved, ok := c.Ticket(second.ID)
	if !ok || saved.State != impl.StateCancelled {
		t.Fatalf("other pending ticket must be cancelled, got %+v ok=%v", saved, ok)
	}
}

func TestCompleteConcurrentlyOnlyOnce(t *testing.T) {
	c := newCeremony()
	ticket := mustRequest(t, c, "acc-1", impl.ChannelEmail)
	mustVerify(t, c, ticket, ticket.IssuedAt.Add(time.Minute))
	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = c.Complete(ticket.ID, "s3cret")
		}(i)
	}
	wg.Wait()
	success := 0
	for _, err := range errs {
		if err == nil {
			success++
			continue
		}
		if !errors.Is(err, impl.ErrAlreadyCompleted) {
			t.Fatalf("want ErrAlreadyCompleted, got %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("want exactly one success, got %d", success)
	}
	if version, _ := c.SecretVersion("acc-1"); version != 1 {
		t.Fatalf("secret version must advance once, got %d", version)
	}
}

func TestCancelRejectsCompletedTicket(t *testing.T) {
	c := newCeremony()
	ticket := mustRequest(t, c, "acc-1", impl.ChannelEmail)
	mustVerify(t, c, ticket, ticket.IssuedAt.Add(time.Minute))
	if _, err := c.Complete(ticket.ID, "s3cret"); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if err := c.Cancel(ticket.ID); !errors.Is(err, impl.ErrAlreadyCompleted) {
		t.Fatalf("want ErrAlreadyCompleted, got %v", err)
	}
}

func TestCancelMarksTicketUnusable(t *testing.T) {
	c := newCeremony()
	ticket := mustRequest(t, c, "acc-1", impl.ChannelEmail)
	if err := c.Cancel(ticket.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	saved, ok := c.Ticket(ticket.ID)
	if !ok || saved.State != impl.StateCancelled {
		t.Fatalf("want cancelled state, got %+v ok=%v", saved, ok)
	}
	if _, err := c.VerifyAt(ticket.ID, ticket.Code, ticket.IssuedAt.Add(time.Minute)); !errors.Is(err, impl.ErrWrongState) {
		t.Fatalf("want ErrWrongState, got %v", err)
	}
}

func TestSweepExpiresOverdueTickets(t *testing.T) {
	c := newCeremony()
	ticket := mustRequest(t, c, "acc-1", impl.ChannelEmail)
	expired := ticket.ExpiresAt.Add(time.Second)
	if got := c.Sweep(expired); got != 1 {
		t.Fatalf("want one swept ticket, got %d", got)
	}
	saved, ok := c.Ticket(ticket.ID)
	if !ok || saved.State != impl.StateExpired {
		t.Fatalf("want expired state, got %+v ok=%v", saved, ok)
	}
	if _, err := c.VerifyAt(ticket.ID, ticket.Code, expired); !errors.Is(err, impl.ErrWrongState) {
		t.Fatalf("want ErrWrongState, got %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	c := newCeremony()
	ticket := mustRequest(t, c, "acc-1", impl.ChannelEmail)
	mustVerify(t, c, ticket, ticket.IssuedAt.Add(time.Minute))
	if _, err := c.Complete(ticket.ID, "s3cret"); err != nil {
		t.Fatalf("complete: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newCeremony()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	saved, ok := restored.Ticket(ticket.ID)
	if !ok || saved.State != impl.StateCompleted {
		t.Fatalf("want completed state after restore, got %+v ok=%v", saved, ok)
	}
	if version, ok := restored.SecretVersion("acc-1"); !ok || version != 1 {
		t.Fatalf("want secret version 1 after restore, got %d ok=%v", version, ok)
	}
	if got := restored.Sessions("acc-1"); got != 0 {
		t.Fatalf("want no sessions after restore, got %d", got)
	}
	if _, err := restored.VerifyAt(ticket.ID, ticket.Code, ticket.IssuedAt.Add(2*time.Minute)); !errors.Is(err, impl.ErrWrongState) {
		t.Fatalf("completed ticket must stay unusable, got %v", err)
	}
}

func TestRestoreRejectsCorruptPayload(t *testing.T) {
	c := newCeremony()
	ticket := mustRequest(t, c, "acc-1", impl.ChannelEmail)
	if err := c.Restore([]byte("###not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("want ErrBadSnapshot, got %v", err)
	}
	if _, ok := c.Ticket(ticket.ID); !ok {
		t.Fatalf("ticket %q disappeared after a rejected restore", ticket.ID)
	}
}

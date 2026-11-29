package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-a-07"
)

func ticketConfig() impl.TicketConfig {
	return impl.TicketConfig{
		MaxAssertions: 4,
		MaxPending:    4,
		ClockSkew:     2 * time.Minute,
		Destination:   "https://sp.corp.example/saml/acs",
		Audience:      "urn:corp:portal",
	}
}

func goodResponse(requestID string) impl.Response {
	now := time.Now()
	return impl.Response{
		AssertionID:  "a-001",
		InResponseTo: requestID,
		Issuer:       "https://idp.corp.example",
		Destination:  "https://sp.corp.example/saml/acs",
		Audience:     "urn:corp:portal",
		Subject:      "alice@corp.example",
		NotBefore:    now.Add(-time.Minute),
		NotOnOrAfter: now.Add(30 * time.Minute),
	}
}

func mustBegin(t *testing.T, a *impl.AssertionTicket, relay string) impl.PendingRequest {
	t.Helper()
	pr, err := a.Begin(relay, 5*time.Minute)
	if err != nil {
		t.Fatalf("begin %q: %v", relay, err)
	}
	return pr
}

func TestBeginReturnsPendingRequest(t *testing.T) {
	a := impl.NewAssertionTicket(ticketConfig())
	start := time.Now()
	pr, err := a.Begin("rs-1", 5*time.Minute)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if pr.ID == "" {
		t.Fatalf("pending request has an empty id")
	}
	if pr.RelayState != "rs-1" {
		t.Fatalf("relay state = %q, want rs-1", pr.RelayState)
	}
	if !pr.ExpiresAt.After(start.Add(4*time.Minute)) || !pr.ExpiresAt.Before(start.Add(6*time.Minute)) {
		t.Fatalf("expires at %v, want roughly five minutes after %v", pr.ExpiresAt, start)
	}
	stored, ok := a.Pending(pr.ID)
	if !ok {
		t.Fatalf("pending request %q is not readable", pr.ID)
	}
	if stored.RelayState != "rs-1" {
		t.Fatalf("stored relay state = %q, want rs-1", stored.RelayState)
	}
	if got := a.PendingCount(); got != 1 {
		t.Fatalf("pending count = %d, want 1", got)
	}
}

func TestBeginRejectsEmptyRelayState(t *testing.T) {
	a := impl.NewAssertionTicket(ticketConfig())
	if _, err := a.Begin("   ", time.Minute); !errors.Is(err, impl.ErrEmptyRelayState) {
		t.Fatalf("begin with a blank relay state = %v, want ErrEmptyRelayState", err)
	}
	if got := a.PendingCount(); got != 0 {
		t.Fatalf("pending count after rejected begin = %d, want 0", got)
	}
	if _, err := a.Begin("rs-ok", time.Minute); err != nil {
		t.Fatalf("begin after rejection: %v", err)
	}
	if got := a.PendingCount(); got != 1 {
		t.Fatalf("pending count = %d, want 1", got)
	}
}

func TestBeginRejectsDuplicateRelayState(t *testing.T) {
	a := impl.NewAssertionTicket(ticketConfig())
	if _, err := a.Begin("rs-dup", time.Minute); err != nil {
		t.Fatalf("first begin: %v", err)
	}
	if _, err := a.Begin("rs-dup", time.Minute); !errors.Is(err, impl.ErrDuplicateRelay) {
		t.Fatalf("second begin with the same relay state = %v, want ErrDuplicateRelay", err)
	}
	if got := a.PendingCount(); got != 1 {
		t.Fatalf("pending count = %d, want 1", got)
	}
}

func TestAcceptRequiresKnownInResponseTo(t *testing.T) {
	a := impl.NewAssertionTicket(ticketConfig())
	resp := goodResponse("req-unknown")
	if _, err := a.Accept(resp); !errors.Is(err, impl.ErrNoPendingRequest) {
		t.Fatalf("accept for an unknown request = %v, want ErrNoPendingRequest", err)
	}
}

func TestAcceptRejectsDestinationMismatch(t *testing.T) {
	a := impl.NewAssertionTicket(ticketConfig())
	pr := mustBegin(t, a, "rs-1")
	resp := goodResponse(pr.ID)
	resp.Destination = "https://evil.example/saml/acs"
	if _, err := a.Accept(resp); !errors.Is(err, impl.ErrDestinationMismatch) {
		t.Fatalf("accept with a foreign destination = %v, want ErrDestinationMismatch", err)
	}
	if got := a.PendingCount(); got != 1 {
		t.Fatalf("pending count after rejected accept = %d, want the request to stay in flight", got)
	}
}

func TestAcceptRejectsNotYetValid(t *testing.T) {
	a := impl.NewAssertionTicket(ticketConfig())
	pr := mustBegin(t, a, "rs-1")
	resp := goodResponse(pr.ID)
	resp.NotBefore = time.Now().Add(2 * time.Hour)
	if _, err := a.Accept(resp); !errors.Is(err, impl.ErrNotYetValid) {
		t.Fatalf("accept of a future assertion = %v, want ErrNotYetValid", err)
	}
	if got := a.PendingCount(); got != 1 {
		t.Fatalf("pending count after rejected accept = %d, want 1", got)
	}
}

func TestAcceptRejectsExpired(t *testing.T) {
	a := impl.NewAssertionTicket(ticketConfig())
	pr := mustBegin(t, a, "rs-1")
	resp := goodResponse(pr.ID)
	resp.NotBefore = time.Now().Add(-2 * time.Hour)
	resp.NotOnOrAfter = time.Now().Add(-time.Hour)
	if _, err := a.Accept(resp); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("accept of an expired assertion = %v, want ErrExpired", err)
	}
}

func TestAcceptConsumesPendingRequest(t *testing.T) {
	a := impl.NewAssertionTicket(ticketConfig())
	pr := mustBegin(t, a, "rs-1")
	resp := goodResponse(pr.ID)
	receipt, err := a.Accept(resp)
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if receipt.ID == "" {
		t.Fatalf("receipt has an empty id")
	}
	if receipt.AssertionID != "a-001" || receipt.Subject != "alice@corp.example" || receipt.Issuer != "https://idp.corp.example" {
		t.Fatalf("receipt = %+v, want the assertion id, subject and issuer of the accepted response", receipt)
	}
	if receipt.Completed {
		t.Fatalf("fresh receipt is already marked completed")
	}
	if _, ok := a.Pending(pr.ID); ok {
		t.Fatalf("consumed request %q is still pending", pr.ID)
	}
	if got := a.PendingCount(); got != 0 {
		t.Fatalf("pending count after accept = %d, want 0", got)
	}
	stored, ok := a.Receipt(receipt.ID)
	if !ok {
		t.Fatalf("receipt %q is not readable", receipt.ID)
	}
	if stored.AssertionID != "a-001" {
		t.Fatalf("stored assertion id = %q, want a-001", stored.AssertionID)
	}
}

func TestAcceptRejectsReplayAcrossRequests(t *testing.T) {
	a := impl.NewAssertionTicket(ticketConfig())
	first := mustBegin(t, a, "rs-1")
	second := mustBegin(t, a, "rs-2")
	if _, err := a.Accept(goodResponse(first.ID)); err != nil {
		t.Fatalf("first accept: %v", err)
	}
	if _, err := a.Accept(goodResponse(second.ID)); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("second accept of the same assertion id = %v, want ErrReplay", err)
	}
	if _, ok := a.Pending(second.ID); !ok {
		t.Fatalf("replay rejection consumed the second pending request")
	}
	if got := a.PendingCount(); got != 1 {
		t.Fatalf("pending count = %d, want 1", got)
	}
}

func TestCheckReplayIsReadOnly(t *testing.T) {
	a := impl.NewAssertionTicket(ticketConfig())
	future := time.Now().Add(time.Hour)
	if got, err := a.CheckReplay("a-001", future); err != nil || got {
		t.Fatalf("check on an unused id = (%v, %v), want (false, nil)", got, err)
	}
	pr := mustBegin(t, a, "rs-1")
	bad := goodResponse(pr.ID)
	bad.Destination = "https://evil.example/saml/acs"
	if _, err := a.Accept(bad); !errors.Is(err, impl.ErrDestinationMismatch) {
		t.Fatalf("rejected accept = %v, want ErrDestinationMismatch", err)
	}
	if got, err := a.CheckReplay("a-001", future); err != nil || got {
		t.Fatalf("check after a rejected accept = (%v, %v), want (false, nil)", got, err)
	}
	pr2 := mustBegin(t, a, "rs-2")
	if _, err := a.Accept(goodResponse(pr2.ID)); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if got, err := a.CheckReplay("a-001", future); err != nil || !got {
		t.Fatalf("check after an accepted assertion = (%v, %v), want (true, nil)", got, err)
	}
	if _, err := a.CheckReplay("a-001", time.Time{}); !errors.Is(err, impl.ErrBadExpiry) {
		t.Fatalf("check without an expiry = %v, want ErrBadExpiry", err)
	}
}

func TestCompleteTicket(t *testing.T) {
	a := impl.NewAssertionTicket(ticketConfig())
	pr := mustBegin(t, a, "rs-1")
	receipt, err := a.Accept(goodResponse(pr.ID))
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if err := a.Complete(receipt.ID); err != nil {
		t.Fatalf("complete: %v", err)
	}
	stored, ok := a.Receipt(receipt.ID)
	if !ok {
		t.Fatalf("receipt %q disappeared after complete", receipt.ID)
	}
	if !stored.Completed {
		t.Fatalf("receipt is not marked completed")
	}
	if err := a.Complete(receipt.ID); err != nil {
		t.Fatalf("repeated complete: %v", err)
	}
	if err := a.Complete("tk-missing"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("complete of an unknown ticket = %v, want ErrUnknownTicket", err)
	}
}

func TestCacheFullRejectsNewAssertion(t *testing.T) {
	cfg := ticketConfig()
	cfg.MaxAssertions = 1
	a := impl.NewAssertionTicket(cfg)
	first := mustBegin(t, a, "rs-1")
	if _, err := a.Accept(goodResponse(first.ID)); err != nil {
		t.Fatalf("first accept: %v", err)
	}
	second := mustBegin(t, a, "rs-2")
	resp := goodResponse(second.ID)
	resp.AssertionID = "a-002"
	if _, err := a.Accept(resp); !errors.Is(err, impl.ErrCacheFull) {
		t.Fatalf("accept with a full one-shot set = %v, want ErrCacheFull", err)
	}
	if got, err := a.CheckReplay("a-001", time.Now().Add(time.Hour)); err != nil || !got {
		t.Fatalf("check of the reserved id = (%v, %v), want (true, nil)", got, err)
	}
	if got := a.PendingCount(); got != 1 {
		t.Fatalf("pending count = %d, want the rejected request to stay in flight", got)
	}
}

func TestPurgeExpiredDropsOnlyExpiredRecords(t *testing.T) {
	a := impl.NewAssertionTicket(ticketConfig())
	now := time.Now()
	first := mustBegin(t, a, "rs-1")
	resp := goodResponse(first.ID)
	resp.NotOnOrAfter = now.Add(30 * time.Minute)
	if _, err := a.Accept(resp); err != nil {
		t.Fatalf("first accept: %v", err)
	}
	second := mustBegin(t, a, "rs-2")
	resp2 := goodResponse(second.ID)
	resp2.AssertionID = "a-002"
	resp2.NotOnOrAfter = now.Add(time.Second)
	if _, err := a.Accept(resp2); err != nil {
		t.Fatalf("second accept: %v", err)
	}
	if removed := a.PurgeExpired(now.Add(30 * time.Second)); removed != 1 {
		t.Fatalf("purged %d assertion records, want 1", removed)
	}
	if got, err := a.CheckReplay("a-001", now.Add(time.Hour)); err != nil || !got {
		t.Fatalf("check of the live record = (%v, %v), want (true, nil)", got, err)
	}
	if got, err := a.CheckReplay("a-002", now.Add(time.Hour)); err != nil || got {
		t.Fatalf("check of the purged record = (%v, %v), want (false, nil)", got, err)
	}
	if removed := a.PurgeExpired(now.Add(2 * time.Hour)); removed != 1 {
		t.Fatalf("second purge removed %d assertion records, want 1", removed)
	}
}

func TestConcurrentAcceptSameAssertionOnlyOneWins(t *testing.T) {
	a := impl.NewAssertionTicket(ticketConfig())
	first := mustBegin(t, a, "rs-1")
	second := mustBegin(t, a, "rs-2")
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, requestID := range []string{first.ID, second.ID} {
		wg.Add(1)
		go func(slot int, reqID string) {
			defer wg.Done()
			_, err := a.Accept(goodResponse(reqID))
			errs[slot] = err
		}(i, requestID)
	}
	wg.Wait()
	won, replayed := 0, 0
	for i, err := range errs {
		switch {
		case err == nil:
			won++
		case errors.Is(err, impl.ErrReplay):
			replayed++
		default:
			t.Fatalf("worker %d got unexpected error %v", i, err)
		}
	}
	if won != 1 || replayed != 1 {
		t.Fatalf("accept outcomes won=%d replayed=%d, want exactly one winner and one replay", won, replayed)
	}
	if got := a.PendingCount(); got != 1 {
		t.Fatalf("pending count = %d, want exactly one request consumed", got)
	}
}

func TestSnapshotRestoreRoundTripAndRejectsCorrupt(t *testing.T) {
	a := impl.NewAssertionTicket(ticketConfig())
	first := mustBegin(t, a, "rs-1")
	receipt, err := a.Accept(goodResponse(first.ID))
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	inflight := mustBegin(t, a, "rs-2")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("snapshot returned an empty payload")
	}
	fresh := impl.NewAssertionTicket(ticketConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got, err := fresh.CheckReplay("a-001", time.Now().Add(time.Hour)); err != nil || !got {
		t.Fatalf("check after restore = (%v, %v), want (true, nil)", got, err)
	}
	if _, ok := fresh.Pending(inflight.ID); !ok {
		t.Fatalf("restored ledger lost the in-flight request")
	}
	stored, ok := fresh.Receipt(receipt.ID)
	if !ok {
		t.Fatalf("restored ledger lost the receipt")
	}
	if stored.Subject != "alice@corp.example" || stored.AssertionID != "a-001" {
		t.Fatalf("restored receipt = %+v, want the original assertion and subject", stored)
	}
	bad := append([]byte(nil), data...)
	bad[len(bad)/2] ^= 0xff
	broken := impl.NewAssertionTicket(ticketConfig())
	if err := broken.Restore(bad); !errors.Is(err, impl.ErrSnapshotCorrupt) {
		t.Fatalf("restore of a tampered payload = %v, want ErrSnapshotCorrupt", err)
	}
	if got := broken.PendingCount(); got != 0 {
		t.Fatalf("pending count after rejected restore = %d, want 0", got)
	}
}

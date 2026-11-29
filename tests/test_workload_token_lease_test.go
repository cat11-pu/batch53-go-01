package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-a-10"
)

func leaseConfig() impl.LeaseConfig {
	return impl.LeaseConfig{
		MaxChainsPerWorkload: 4,
		MaxChainLength:       5,
		MaxLeaseLifetime:     30 * time.Minute,
	}
}

func leaseRequest(workload, proof string, ttl time.Duration) impl.LeaseRequest {
	return impl.LeaseRequest{
		Workload: workload,
		Audience: "https://api.corp.example",
		TTL:      ttl,
		Proof:    proof,
	}
}

func mustIssue(t *testing.T, c *impl.LeaseController, req impl.LeaseRequest) impl.LeaseToken {
	t.Helper()
	tok, err := c.Issue(req)
	if err != nil {
		t.Fatalf("issue for %q: %v", req.Workload, err)
	}
	return tok
}

func mustRenew(t *testing.T, c *impl.LeaseController, tokenID, proof string) impl.LeaseToken {
	t.Helper()
	tok, err := c.Renew(tokenID, proof)
	if err != nil {
		t.Fatalf("renew %q: %v", tokenID, err)
	}
	return tok
}

func TestIssueReturnsTokenAndChain(t *testing.T) {
	c := impl.NewLeaseController(leaseConfig())
	start := time.Now()
	tok := mustIssue(t, c, leaseRequest("w1", "attested-w1", 5*time.Minute))
	if tok.ID == "" || tok.LeaseID == "" {
		t.Fatalf("issued token = %+v, want non empty id and lease id", tok)
	}
	if tok.Depth != 0 {
		t.Fatalf("depth of the first token = %d, want 0", tok.Depth)
	}
	if tok.Workload != "w1" || tok.Audience != "https://api.corp.example" {
		t.Fatalf("token = %+v, want the workload and audience of the request", tok)
	}
	if !tok.ExpiresAt.After(start.Add(4*time.Minute)) || !tok.ExpiresAt.Before(start.Add(6*time.Minute)) {
		t.Fatalf("expires at %v, want roughly five minutes after %v", tok.ExpiresAt, start)
	}
	if !tok.NotAfter.After(start.Add(29*time.Minute)) || !tok.NotAfter.Before(start.Add(31*time.Minute)) {
		t.Fatalf("chain deadline %v, want roughly the thirty minute lifetime after %v", tok.NotAfter, start)
	}
	expiry, ok := c.ExpireAt(tok.ID)
	if !ok {
		t.Fatalf("expiry of %q is not readable", tok.ID)
	}
	if !expiry.Equal(tok.ExpiresAt) {
		t.Fatalf("expiry = %v, want %v", expiry, tok.ExpiresAt)
	}
}

func TestIssueRejectsMissingFields(t *testing.T) {
	c := impl.NewLeaseController(leaseConfig())
	cases := []impl.LeaseRequest{
		leaseRequest("", "proof", 5*time.Minute),
		{Workload: "w1", TTL: 5 * time.Minute, Proof: "proof"},
		leaseRequest("w1", "", 5*time.Minute),
		leaseRequest("w1", "proof", 0),
	}
	for i, req := range cases {
		if _, err := c.Issue(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("case %d = %+v returned %v, want ErrInvalidRequest", i, req, err)
		}
	}
	if got := c.Stats().Tokens; got != 0 {
		t.Fatalf("issued tokens after rejected requests = %d, want 0", got)
	}
}

func TestIssueRejectsTTLOverLifetime(t *testing.T) {
	c := impl.NewLeaseController(leaseConfig())
	if _, err := c.Issue(leaseRequest("w1", "proof", 2*time.Hour)); !errors.Is(err, impl.ErrLifetimeExceeded) {
		t.Fatalf("issue with a TTL beyond the chain lifetime = %v, want ErrLifetimeExceeded", err)
	}
	if got := c.Stats().Issued; got != 0 {
		t.Fatalf("issued chains after the rejected request = %d, want 0", got)
	}
}

func TestIssueRespectsChainLimit(t *testing.T) {
	cfg := leaseConfig()
	cfg.MaxChainsPerWorkload = 1
	c := impl.NewLeaseController(cfg)
	first := mustIssue(t, c, leaseRequest("w1", "proof", 5*time.Minute))
	if _, err := c.Issue(leaseRequest("w1", "proof", 5*time.Minute)); !errors.Is(err, impl.ErrChainLimit) {
		t.Fatalf("second chain of the same workload = %v, want ErrChainLimit", err)
	}
	state, err := c.Introspect(first.ID)
	if err != nil {
		t.Fatalf("introspect of the surviving token: %v", err)
	}
	if state.Status != impl.StatusActive {
		t.Fatalf("status = %q, want active", state.Status)
	}
}

func TestRenewSupersedesOldToken(t *testing.T) {
	c := impl.NewLeaseController(leaseConfig())
	first := mustIssue(t, c, leaseRequest("w1", "attested-w1", 5*time.Minute))
	second := mustRenew(t, c, first.ID, "attested-w1")
	if second.Depth != 1 {
		t.Fatalf("depth of the successor = %d, want 1", second.Depth)
	}
	if second.LeaseID != first.LeaseID {
		t.Fatalf("successor lease id = %q, want %q", second.LeaseID, first.LeaseID)
	}
	if !second.NotAfter.Equal(first.NotAfter) {
		t.Fatalf("chain deadline moved from %v to %v, want it frozen", first.NotAfter, second.NotAfter)
	}
	if second.ID == first.ID {
		t.Fatalf("successor reused the predecessor token id")
	}
	state, err := c.Introspect(second.ID)
	if err != nil {
		t.Fatalf("introspect of the successor: %v", err)
	}
	if state.Status != impl.StatusActive || state.Depth != 1 {
		t.Fatalf("state = %+v, want an active token at depth 1", state)
	}
	ids, err := c.Chain(first.LeaseID)
	if err != nil {
		t.Fatalf("chain: %v", err)
	}
	if len(ids) != 2 || ids[0] != first.ID || ids[1] != second.ID {
		t.Fatalf("chain = %v, want the predecessor followed by its successor", ids)
	}
}

func TestRenewStopsAtAbsoluteLifetime(t *testing.T) {
	cfg := leaseConfig()
	cfg.MaxLeaseLifetime = 10 * time.Minute
	c := impl.NewLeaseController(cfg)
	first := mustIssue(t, c, leaseRequest("w1", "proof", 10*time.Minute))
	if _, err := c.Renew(first.ID, "proof"); !errors.Is(err, impl.ErrLifetimeExceeded) {
		t.Fatalf("renew that would cross the chain deadline = %v, want ErrLifetimeExceeded", err)
	}
	ids, err := c.Chain(first.LeaseID)
	if err != nil {
		t.Fatalf("chain: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("chain length after the rejected renew = %d, want 1", len(ids))
	}
}

func TestRenewRejectsWrongProof(t *testing.T) {
	c := impl.NewLeaseController(leaseConfig())
	first := mustIssue(t, c, leaseRequest("w1", "attested-w1", 5*time.Minute))
	if _, err := c.Renew(first.ID, "forged"); !errors.Is(err, impl.ErrBadProof) {
		t.Fatalf("renew with a foreign proof = %v, want ErrBadProof", err)
	}
	if got := c.Stats().Renewed; got != 0 {
		t.Fatalf("successful renewals after the rejected proof = %d, want 0", got)
	}
}

func TestRenewBreaksAtChainLength(t *testing.T) {
	cfg := leaseConfig()
	cfg.MaxChainLength = 2
	c := impl.NewLeaseController(cfg)
	first := mustIssue(t, c, leaseRequest("w1", "proof", 5*time.Minute))
	second := mustRenew(t, c, first.ID, "proof")
	if _, err := c.Renew(second.ID, "proof"); !errors.Is(err, impl.ErrChainTooLong) {
		t.Fatalf("renew beyond the chain length cap = %v, want ErrChainTooLong", err)
	}
	ids, err := c.Chain(first.LeaseID)
	if err != nil {
		t.Fatalf("chain: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("chain length after the rejected renew = %d, want 2", len(ids))
	}
}

func TestRevokeKillsWholeChain(t *testing.T) {
	c := impl.NewLeaseController(leaseConfig())
	first := mustIssue(t, c, leaseRequest("w1", "proof", 5*time.Minute))
	second := mustRenew(t, c, first.ID, "proof")
	if err := c.Revoke(first.LeaseID, "material leaked"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := c.Introspect(second.ID); !errors.Is(err, impl.ErrChainRevoked) {
		t.Fatalf("introspect of the live token after revocation = %v, want ErrChainRevoked", err)
	}
	if _, err := c.Renew(second.ID, "proof"); !errors.Is(err, impl.ErrChainRevoked) {
		t.Fatalf("renew after revocation = %v, want ErrChainRevoked", err)
	}
}

func TestRevokeIsIdempotent(t *testing.T) {
	c := impl.NewLeaseController(leaseConfig())
	first := mustIssue(t, c, leaseRequest("w1", "proof", 5*time.Minute))
	if err := c.Revoke(first.LeaseID, "manual"); err != nil {
		t.Fatalf("first revoke: %v", err)
	}
	if err := c.Revoke(first.LeaseID, "manual"); err != nil {
		t.Fatalf("second revoke: %v", err)
	}
	if err := c.Revoke("lease-missing", "manual"); !errors.Is(err, impl.ErrUnknownLease) {
		t.Fatalf("revoke of an unknown lease = %v, want ErrUnknownLease", err)
	}
}

func TestIntrospectUnknownToken(t *testing.T) {
	c := impl.NewLeaseController(leaseConfig())
	if _, err := c.Introspect("token-missing"); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("introspect of an unknown token = %v, want ErrUnknownToken", err)
	}
	if _, err := c.Renew("token-missing", "proof"); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("renew of an unknown token = %v, want ErrUnknownToken", err)
	}
}

func TestIntrospectExpiredToken(t *testing.T) {
	c := impl.NewLeaseController(leaseConfig())
	first := mustIssue(t, c, leaseRequest("w1", "proof", time.Nanosecond))
	if _, err := c.Introspect(first.ID); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("introspect of an expired token = %v, want ErrTokenExpired", err)
	}
}

func TestConcurrentRenewProducesSingleSuccessor(t *testing.T) {
	c := impl.NewLeaseController(leaseConfig())
	first := mustIssue(t, c, leaseRequest("w1", "proof", 5*time.Minute))
	const workers = 8
	results := make([]impl.LeaseToken, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			tok, err := c.Renew(first.ID, "proof")
			results[slot] = tok
			errs[slot] = err
		}(i)
	}
	wg.Wait()
	successors := make(map[string]bool)
	won, rejected := 0, 0
	for i := range errs {
		switch {
		case errs[i] == nil:
			won++
			if results[i].ID == "" {
				t.Fatalf("worker %d succeeded with an empty token id", i)
			}
			successors[results[i].ID] = true
		case errors.Is(errs[i], impl.ErrTokenSuperseded):
			rejected++
		default:
			t.Fatalf("worker %d got unexpected error %v", i, errs[i])
		}
	}
	if won < 1 || rejected != workers-won {
		t.Fatalf("renew outcomes won=%d rejected=%d, want at least one winner and the rest rejected as superseded", won, rejected)
	}
	if len(successors) != 1 {
		t.Fatalf("concurrent renew produced %d distinct successors, want exactly one chain successor", len(successors))
	}
	ids, err := c.Chain(first.LeaseID)
	if err != nil {
		t.Fatalf("chain: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("chain length after the race = %d, want 2", len(ids))
	}
}

func TestChainListsTokensInOrder(t *testing.T) {
	c := impl.NewLeaseController(leaseConfig())
	first := mustIssue(t, c, leaseRequest("w1", "proof", 5*time.Minute))
	second := mustRenew(t, c, first.ID, "proof")
	third := mustRenew(t, c, second.ID, "proof")
	ids, err := c.Chain(first.LeaseID)
	if err != nil {
		t.Fatalf("chain: %v", err)
	}
	if len(ids) != 3 {
		t.Fatalf("chain length = %d, want 3", len(ids))
	}
	if ids[0] != first.ID || ids[1] != second.ID || ids[2] != third.ID {
		t.Fatalf("chain order = %v, want %q then %q then %q", ids, first.ID, second.ID, third.ID)
	}
	if _, err := c.Chain("lease-missing"); !errors.Is(err, impl.ErrUnknownLease) {
		t.Fatalf("chain of an unknown lease = %v, want ErrUnknownLease", err)
	}
}

func TestSnapshotRestoreRoundTripAndRejectsCorrupt(t *testing.T) {
	c := impl.NewLeaseController(leaseConfig())
	first := mustIssue(t, c, leaseRequest("w1", "proof", 5*time.Minute))
	second := mustRenew(t, c, first.ID, "proof")
	if err := c.Revoke(first.LeaseID, "manual"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("snapshot returned an empty payload")
	}
	fresh := impl.NewLeaseController(leaseConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := fresh.Introspect(second.ID); !errors.Is(err, impl.ErrChainRevoked) {
		t.Fatalf("introspect after restore = %v, want the revoked chain to stay revoked", err)
	}
	expiry, ok := fresh.ExpireAt(second.ID)
	if !ok || !expiry.Equal(second.ExpiresAt) {
		t.Fatalf("expiry after restore = (%v, %v), want %v", expiry, ok, second.ExpiresAt)
	}
	ids, err := fresh.Chain(first.LeaseID)
	if err != nil {
		t.Fatalf("chain after restore: %v", err)
	}
	if len(ids) != 2 || ids[0] != first.ID || ids[1] != second.ID {
		t.Fatalf("restored chain = %v, want [%q %q]", ids, first.ID, second.ID)
	}
	bad := append([]byte(nil), data...)
	bad[len(bad)/2] ^= 0xff
	broken := impl.NewLeaseController(leaseConfig())
	if err := broken.Restore(bad); !errors.Is(err, impl.ErrSnapshotCorrupt) {
		t.Fatalf("restore of a tampered payload = %v, want ErrSnapshotCorrupt", err)
	}
	if got := broken.Stats().Tokens; got != 0 {
		t.Fatalf("token count after the rejected restore = %d, want 0", got)
	}
}

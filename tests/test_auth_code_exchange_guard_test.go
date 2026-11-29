package task

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-a-01"
)

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func baseRequest(now time.Time) impl.CodeRequest {
	return impl.CodeRequest{
		ClientID:        "client-portal",
		RedirectURI:     "https://portal.example.com/callback",
		Challenge:       pkceChallenge("verifier-alpha"),
		ChallengeMethod: "S256",
		Subject:         "user-42",
		FamilyID:        "fam-default",
		Now:             now,
	}
}

func newGuard() *impl.CodeGrant {
	return impl.NewCodeGrant(impl.GrantConfig{
		CodeTTL:             5 * time.Minute,
		MaxPendingPerClient: 4,
		MaxFamilies:         8,
	})
}

func TestIssueBindsClientAndRedirect(t *testing.T) {
	guard := newGuard()
	now := time.Now()
	req := baseRequest(now)
	grant, err := guard.Issue(req)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if grant.Code == "" {
		t.Fatal("empty authorization code")
	}
	if grant.ClientID != req.ClientID || grant.RedirectURI != req.RedirectURI {
		t.Fatalf("grant not bound to request: %+v", grant)
	}
	if grant.FamilyID != req.FamilyID {
		t.Fatalf("family want %q got %q", req.FamilyID, grant.FamilyID)
	}
	if !grant.ExpiresAt.Equal(now.Add(5 * time.Minute)) {
		t.Fatalf("expiry want %v got %v", now.Add(5*time.Minute), grant.ExpiresAt)
	}
	state, ok := guard.Inspect(grant.Code)
	if !ok || state != impl.GrantActive {
		t.Fatalf("inspect want active, got %v ok=%v", state, ok)
	}
}

func TestIssueRejectsEmptyClient(t *testing.T) {
	guard := newGuard()
	req := baseRequest(time.Now())
	req.ClientID = ""
	if _, err := guard.Issue(req); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("want ErrInvalidRequest, got %v", err)
	}
}

func TestIssueEnforcesPendingLimit(t *testing.T) {
	guard := impl.NewCodeGrant(impl.GrantConfig{CodeTTL: 5 * time.Minute, MaxPendingPerClient: 1, MaxFamilies: 8})
	req := baseRequest(time.Now())
	if _, err := guard.Issue(req); err != nil {
		t.Fatalf("first issue: %v", err)
	}
	if got := guard.PendingCodes(req.ClientID); got != 1 {
		t.Fatalf("pending want 1 got %d", got)
	}
	req.FamilyID = "fam-second"
	if _, err := guard.Issue(req); !errors.Is(err, impl.ErrTooManyPending) {
		t.Fatalf("want ErrTooManyPending, got %v", err)
	}
}

func TestRedeemReturnsTokensAndConsumes(t *testing.T) {
	guard := newGuard()
	req := baseRequest(time.Now())
	req.FamilyID = "fam-redeem"
	grant, err := guard.Issue(req)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	bundle, err := guard.Redeem(grant.Code, "verifier-alpha", req.RedirectURI)
	if err != nil {
		t.Fatalf("redeem: %v", err)
	}
	if bundle.AccessToken == "" || bundle.RefreshToken == "" {
		t.Fatalf("empty tokens: %+v", bundle)
	}
	if bundle.FamilyID != "fam-redeem" || bundle.Subject != "user-42" {
		t.Fatalf("bundle mismatch: %+v", bundle)
	}
	if state, ok := guard.Inspect(grant.Code); !ok || state != impl.GrantRedeemed {
		t.Fatalf("inspect want redeemed got %v ok=%v", state, ok)
	}
	refreshed, err := guard.Refresh("fam-redeem", bundle.RefreshToken)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if refreshed.AccessToken == "" {
		t.Fatal("refresh returned empty access token")
	}
	if refreshed.RefreshToken == bundle.RefreshToken {
		t.Fatal("refresh token was not rotated")
	}
	if st, ok := guard.FamilyState("fam-redeem"); !ok || st != impl.FamilyActive {
		t.Fatalf("family want active got %v ok=%v", st, ok)
	}
}

func TestRedeemRejectsUnknownCode(t *testing.T) {
	guard := newGuard()
	if _, err := guard.Redeem("code-not-issued", "verifier-alpha", "https://portal.example.com/callback"); !errors.Is(err, impl.ErrCodeUnknown) {
		t.Fatalf("want ErrCodeUnknown, got %v", err)
	}
	if _, ok := guard.Inspect("code-not-issued"); ok {
		t.Fatal("unknown code must not be visible")
	}
}

func TestRedeemRejectsRedirectMismatch(t *testing.T) {
	guard := newGuard()
	req := baseRequest(time.Now())
	grant, err := guard.Issue(req)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, err := guard.Redeem(grant.Code, "verifier-alpha", "https://attacker.example.net/callback"); !errors.Is(err, impl.ErrRedirectMismatch) {
		t.Fatalf("want ErrRedirectMismatch, got %v", err)
	}
	if _, err := guard.Redeem(grant.Code, "verifier-alpha", req.RedirectURI); err != nil {
		t.Fatalf("code must survive redirect rejection, got %v", err)
	}
}

func TestRedeemRejectsPKCEVerifierMismatch(t *testing.T) {
	guard := newGuard()
	req := baseRequest(time.Now())
	grant, err := guard.Issue(req)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, err := guard.Redeem(grant.Code, "verifier-bravo", req.RedirectURI); !errors.Is(err, impl.ErrPKCEMismatch) {
		t.Fatalf("want ErrPKCEMismatch, got %v", err)
	}
	if _, err := guard.Redeem(grant.Code, "verifier-alpha", req.RedirectURI); err != nil {
		t.Fatalf("code must survive pkce rejection, got %v", err)
	}
}

func TestRedeemReusedCodeRevokesFamily(t *testing.T) {
	guard := newGuard()
	req := baseRequest(time.Now())
	req.FamilyID = "fam-reuse"
	grant, err := guard.Issue(req)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	bundle, err := guard.Redeem(grant.Code, "verifier-alpha", req.RedirectURI)
	if err != nil {
		t.Fatalf("redeem: %v", err)
	}
	if _, err := guard.Redeem(grant.Code, "verifier-alpha", req.RedirectURI); !errors.Is(err, impl.ErrCodeUsed) {
		t.Fatalf("want ErrCodeUsed, got %v", err)
	}
	if state, ok := guard.Inspect(grant.Code); !ok || state != impl.GrantRevoked {
		t.Fatalf("code want revoked got %v ok=%v", state, ok)
	}
	if st, ok := guard.FamilyState("fam-reuse"); !ok || st != impl.FamilyRevoked {
		t.Fatalf("family want revoked got %v ok=%v", st, ok)
	}
	if _, err := guard.Refresh("fam-reuse", bundle.RefreshToken); !errors.Is(err, impl.ErrFamilyRevoked) {
		t.Fatalf("want ErrFamilyRevoked, got %v", err)
	}
}

func TestRevokeFamilyBlocksRefresh(t *testing.T) {
	guard := newGuard()
	req := baseRequest(time.Now())
	req.FamilyID = "fam-revoked"
	grant, err := guard.Issue(req)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, err := guard.Redeem(grant.Code, "verifier-alpha", req.RedirectURI); err != nil {
		t.Fatalf("redeem: %v", err)
	}
	if err := guard.RevokeFamily("fam-revoked"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := guard.Refresh("fam-revoked", "some-refresh-token"); !errors.Is(err, impl.ErrFamilyRevoked) {
		t.Fatalf("want ErrFamilyRevoked, got %v", err)
	}
	if err := guard.RevokeFamily("fam-missing"); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("want ErrGrantNotFound, got %v", err)
	}
	if err := guard.RevokeFamily(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("want ErrInvalidRequest, got %v", err)
	}
}

func TestPurgeRemovesExpiredCodes(t *testing.T) {
	guard := newGuard()
	now := time.Now()
	stale := baseRequest(now.Add(-2 * time.Hour))
	stale.FamilyID = "fam-stale"
	staleGrant, err := guard.Issue(stale)
	if err != nil {
		t.Fatalf("issue stale: %v", err)
	}
	fresh := baseRequest(now)
	fresh.FamilyID = "fam-fresh"
	freshGrant, err := guard.Issue(fresh)
	if err != nil {
		t.Fatalf("issue fresh: %v", err)
	}
	if got := guard.Purge(now); got != 1 {
		t.Fatalf("purged want 1 got %d", got)
	}
	if _, ok := guard.Inspect(staleGrant.Code); ok {
		t.Fatal("expired code still present after purge")
	}
	if state, ok := guard.Inspect(freshGrant.Code); !ok || state != impl.GrantActive {
		t.Fatalf("fresh code lost: %v ok=%v", state, ok)
	}
}

func TestSnapshotRestoreKeepsRevocation(t *testing.T) {
	guard := newGuard()
	req := baseRequest(time.Now())
	req.FamilyID = "fam-snap-revoked"
	grant, err := guard.Issue(req)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, err := guard.Redeem(grant.Code, "verifier-alpha", req.RedirectURI); err != nil {
		t.Fatalf("redeem: %v", err)
	}
	if err := guard.RevokeFamily("fam-snap-revoked"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	blob, err := guard.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newGuard()
	if err := restored.Restore(blob); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := restored.Refresh("fam-snap-revoked", "any-token"); !errors.Is(err, impl.ErrFamilyRevoked) {
		t.Fatalf("want ErrFamilyRevoked after restore, got %v", err)
	}
	if st, ok := restored.FamilyState("fam-snap-revoked"); !ok || st != impl.FamilyRevoked {
		t.Fatalf("family want revoked got %v ok=%v", st, ok)
	}
}

func TestSnapshotRestoreKeepsPendingCode(t *testing.T) {
	guard := newGuard()
	req := baseRequest(time.Now())
	req.FamilyID = "fam-snap-pending"
	grant, err := guard.Issue(req)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	blob, err := guard.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newGuard()
	if err := restored.Restore(blob); err != nil {
		t.Fatalf("restore: %v", err)
	}
	bundle, err := restored.Redeem(grant.Code, "verifier-alpha", req.RedirectURI)
	if err != nil {
		t.Fatalf("redeem after restore: %v", err)
	}
	if bundle.FamilyID != "fam-snap-pending" {
		t.Fatalf("family want fam-snap-pending got %q", bundle.FamilyID)
	}
}

func TestRefreshRejectsUnknownFamilyAndEmptyToken(t *testing.T) {
	guard := newGuard()
	if _, err := guard.Refresh("fam-nowhere", "token"); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("want ErrGrantNotFound, got %v", err)
	}
	if _, err := guard.Refresh("fam-nowhere", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("want ErrInvalidRequest, got %v", err)
	}
}

func TestIssueEnforcesFamilyLimit(t *testing.T) {
	guard := impl.NewCodeGrant(impl.GrantConfig{CodeTTL: 5 * time.Minute, MaxPendingPerClient: 4, MaxFamilies: 1})
	now := time.Now()
	req := baseRequest(now)
	req.FamilyID = "fam-only"
	if _, err := guard.Issue(req); err != nil {
		t.Fatalf("first family: %v", err)
	}
	other := baseRequest(now)
	other.FamilyID = "fam-blocked"
	if _, err := guard.Issue(other); !errors.Is(err, impl.ErrTooManyFamilies) {
		t.Fatalf("want ErrTooManyFamilies, got %v", err)
	}
	again := baseRequest(now)
	again.FamilyID = "fam-only"
	if _, err := guard.Issue(again); err != nil {
		t.Fatalf("existing family must stay usable: %v", err)
	}
	if got := len(guard.Families()); got != 1 {
		t.Fatalf("families want 1 got %d", got)
	}
}

func TestConcurrentRedeemSingleWinner(t *testing.T) {
	guard := newGuard()
	req := baseRequest(time.Now())
	req.FamilyID = "fam-race"
	grant, err := guard.Issue(req)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	const workers = 8
	var wg sync.WaitGroup
	results := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = guard.Redeem(grant.Code, "verifier-alpha", req.RedirectURI)
		}(i)
	}
	wg.Wait()
	success := 0
	used := 0
	for _, err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrCodeUsed):
			used++
		}
	}
	if success != 1 || used != workers-1 {
		t.Fatalf("want 1 winner and %d used, got success=%d used=%d errors=%v", workers-1, success, used, results)
	}
}

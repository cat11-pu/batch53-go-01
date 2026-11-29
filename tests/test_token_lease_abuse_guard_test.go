package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-r5"
)

var leaseBase = time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC)

func newLeaseGuard() *impl.LeaseAbuseGuard {
	return impl.NewLeaseAbuseGuard(impl.LeaseConfig{
		DefaultQuota:        100,
		MaxLeasesPerSubject: 2,
		MaxTTL:              time.Hour,
	})
}

func TestIssueReturnsBoundLease(t *testing.T) {
	g := newLeaseGuard()
	if err := g.Advance(leaseBase); err != nil {
		t.Fatalf("advance: %v", err)
	}
	first, err := g.Issue("tenant-a", "user-1", 10*time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if first.ID == "" || first.Tenant != "tenant-a" || first.Subject != "user-1" {
		t.Fatalf("lease not bound: %+v", first)
	}
	if first.Quota != 100 || first.Generation != 1 {
		t.Fatalf("lease quota/generation = %+v", first)
	}
	if !first.ExpiresAt.Equal(leaseBase.Add(10 * time.Minute)) {
		t.Fatalf("expires at %v, want %v", first.ExpiresAt, leaseBase.Add(10*time.Minute))
	}
	second, err := g.Issue("tenant-a", "user-2", time.Minute)
	if err != nil {
		t.Fatalf("second issue: %v", err)
	}
	if second.ID == first.ID {
		t.Fatalf("lease ids must be unique")
	}
	stats := g.Stats()
	if stats.IssuedTotal != 2 || stats.ActiveLeases != 2 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestIssueRejectsEmptyIdentifiers(t *testing.T) {
	g := newLeaseGuard()
	if _, err := g.Issue("", "user-1", time.Minute); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty tenant: want ErrInvalidInput, got %v", err)
	}
	if _, err := g.Issue("tenant-a", "", time.Minute); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty subject: want ErrInvalidInput, got %v", err)
	}
	if got := g.Stats().IssuedTotal; got != 0 {
		t.Fatalf("issued = %d, want 0", got)
	}
}

func TestIssueRejectsInvalidTTL(t *testing.T) {
	g := newLeaseGuard()
	if _, err := g.Issue("tenant-a", "user-1", 0); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("zero ttl: want ErrInvalidTTL, got %v", err)
	}
	if _, err := g.Issue("tenant-a", "user-1", -time.Minute); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("negative ttl: want ErrInvalidTTL, got %v", err)
	}
	if _, err := g.Issue("tenant-a", "user-1", 2*time.Hour); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("ttl beyond max: want ErrInvalidTTL, got %v", err)
	}
	if _, err := g.Issue("tenant-a", "user-1", time.Hour); err != nil {
		t.Fatalf("ttl at max: %v", err)
	}
}

func TestIssueEnforcesPerSubjectLeaseLimit(t *testing.T) {
	g := newLeaseGuard()
	for i := 0; i < 2; i++ {
		if _, err := g.Issue("tenant-a", "user-1", time.Minute); err != nil {
			t.Fatalf("issue %d: %v", i, err)
		}
	}
	if _, err := g.Issue("tenant-a", "user-1", time.Minute); !errors.Is(err, impl.ErrLeaseLimit) {
		t.Fatalf("third lease: want ErrLeaseLimit, got %v", err)
	}
	if _, err := g.Issue("tenant-a", "user-2", time.Minute); err != nil {
		t.Fatalf("different subject: %v", err)
	}
	if got := g.Stats().ActiveLeases; got != 3 {
		t.Fatalf("active leases = %d, want 3", got)
	}
}

func TestRedeemDeductsQuota(t *testing.T) {
	g := newLeaseGuard()
	lease, err := g.Issue("tenant-a", "user-1", time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	result, err := g.Redeem(lease, "nonce-1", 30)
	if err != nil {
		t.Fatalf("redeem: %v", err)
	}
	if result.LeaseID != lease.ID || result.Nonce != "nonce-1" || result.Cost != 30 || result.Remaining != 70 {
		t.Fatalf("result = %+v", result)
	}
	if got, ok := g.Balance(lease.ID); !ok || got != 70 {
		t.Fatalf("balance = %d/%v, want 70/true", got, ok)
	}
	if got := g.Stats().RedeemedTotal; got != 1 {
		t.Fatalf("redeemed total = %d, want 1", got)
	}
}

func TestRedeemRejectsDuplicateNonce(t *testing.T) {
	g := newLeaseGuard()
	lease, err := g.Issue("tenant-a", "user-1", time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, err := g.Redeem(lease, "nonce-1", 10); err != nil {
		t.Fatalf("first redeem: %v", err)
	}
	if _, err := g.Redeem(lease, "nonce-1", 10); !errors.Is(err, impl.ErrNonceUsed) {
		t.Fatalf("duplicate nonce: want ErrNonceUsed, got %v", err)
	}
	if got, _ := g.Balance(lease.ID); got != 90 {
		t.Fatalf("balance = %d, want 90", got)
	}
}

func TestRedeemRejectsQuotaOverrunWithoutConsumingNonce(t *testing.T) {
	g := newLeaseGuard()
	lease, err := g.Issue("tenant-a", "user-1", time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, err := g.Redeem(lease, "nonce-big", 150); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("overrun: want ErrQuotaExhausted, got %v", err)
	}
	if got, _ := g.Balance(lease.ID); got != 100 {
		t.Fatalf("balance after rejection = %d, want 100", got)
	}
	result, err := g.Redeem(lease, "nonce-big", 100)
	if err != nil {
		t.Fatalf("retry with smaller cost: %v", err)
	}
	if result.Remaining != 0 {
		t.Fatalf("remaining = %d, want 0", result.Remaining)
	}
}

func TestRedeemRejectsUnknownAndMismatchedLease(t *testing.T) {
	g := newLeaseGuard()
	lease, err := g.Issue("tenant-a", "user-1", time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, err := g.Redeem(impl.Lease{ID: "lease-ghost", Tenant: "tenant-a", Subject: "user-1"}, "n1", 1); !errors.Is(err, impl.ErrLeaseUnknown) {
		t.Fatalf("unknown lease: want ErrLeaseUnknown, got %v", err)
	}
	forged := lease
	forged.Subject = "user-2"
	if _, err := g.Redeem(forged, "n1", 1); !errors.Is(err, impl.ErrLeaseMismatch) {
		t.Fatalf("forged subject: want ErrLeaseMismatch, got %v", err)
	}
	forged = lease
	forged.Tenant = "tenant-b"
	if _, err := g.Redeem(forged, "n1", 1); !errors.Is(err, impl.ErrLeaseMismatch) {
		t.Fatalf("forged tenant: want ErrLeaseMismatch, got %v", err)
	}
	if got, _ := g.Balance(lease.ID); got != 100 {
		t.Fatalf("balance = %d, want 100", got)
	}
}

func TestRedeemRejectsExpiredLease(t *testing.T) {
	g := newLeaseGuard()
	if err := g.Advance(leaseBase); err != nil {
		t.Fatalf("advance: %v", err)
	}
	lease, err := g.Issue("tenant-a", "user-1", time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if err := g.Advance(leaseBase.Add(2 * time.Minute)); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if _, err := g.Redeem(lease, "n1", 1); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("expired redeem: want ErrLeaseExpired, got %v", err)
	}
	if _, err := g.Redeem(lease, "n2", 1); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("second expired redeem: want ErrLeaseExpired, got %v", err)
	}
	if got := g.Stats().ExpiredTotal; got != 1 {
		t.Fatalf("expired total = %d, want 1", got)
	}
	if state, ok := g.State(lease.ID); !ok || state != impl.LeaseExpired {
		t.Fatalf("state = %q/%v, want expired", state, ok)
	}
}

func TestRedeemRejectsRevokedLease(t *testing.T) {
	g := newLeaseGuard()
	lease, err := g.Issue("tenant-a", "user-1", time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if err := g.Revoke(lease.ID, "abuse"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := g.Redeem(lease, "n1", 1); !errors.Is(err, impl.ErrLeaseRevoked) {
		t.Fatalf("revoked redeem: want ErrLeaseRevoked, got %v", err)
	}
	if state, ok := g.State(lease.ID); !ok || state != impl.LeaseRevoked {
		t.Fatalf("state = %q/%v, want revoked", state, ok)
	}
	if got, ok := g.Balance(lease.ID); !ok || got != 100 {
		t.Fatalf("balance = %d/%v, want 100/true", got, ok)
	}
}

func TestRevokeIsIdempotentAndCountsOnce(t *testing.T) {
	g := newLeaseGuard()
	lease, err := g.Issue("tenant-a", "user-1", time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if err := g.Revoke(lease.ID, "abuse"); err != nil {
		t.Fatalf("first revoke: %v", err)
	}
	if err := g.Revoke(lease.ID, "abuse"); err != nil {
		t.Fatalf("second revoke: %v", err)
	}
	stats := g.Stats()
	if stats.RevokedTotal != 1 || stats.ActiveLeases != 0 {
		t.Fatalf("stats = %+v", stats)
	}
	if err := g.Revoke("lease-ghost", "abuse"); !errors.Is(err, impl.ErrLeaseUnknown) {
		t.Fatalf("unknown lease: want ErrLeaseUnknown, got %v", err)
	}
	if err := g.Revoke("", "abuse"); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty lease id: want ErrInvalidInput, got %v", err)
	}
}

func TestRenewExtendsAndIncrementsGeneration(t *testing.T) {
	g := newLeaseGuard()
	if err := g.Advance(leaseBase); err != nil {
		t.Fatalf("advance: %v", err)
	}
	lease, err := g.Issue("tenant-a", "user-1", 5*time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if err := g.Advance(leaseBase.Add(time.Minute)); err != nil {
		t.Fatalf("advance: %v", err)
	}
	renewed, err := g.Renew(lease)
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	if renewed.ID != lease.ID || renewed.Generation != 2 || renewed.Quota != 100 {
		t.Fatalf("renewed = %+v", renewed)
	}
	if !renewed.ExpiresAt.Equal(leaseBase.Add(6 * time.Minute)) {
		t.Fatalf("renewed expires at %v, want %v", renewed.ExpiresAt, leaseBase.Add(6*time.Minute))
	}
	if _, err := g.Redeem(renewed, "n1", 10); err != nil {
		t.Fatalf("redeem renewed: %v", err)
	}
	forged := renewed
	forged.Subject = "user-2"
	if _, err := g.Renew(forged); !errors.Is(err, impl.ErrLeaseMismatch) {
		t.Fatalf("forged renew: want ErrLeaseMismatch, got %v", err)
	}
	if err := g.Advance(leaseBase.Add(7 * time.Minute)); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if _, err := g.Renew(renewed); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("renew after expiry: want ErrLeaseExpired, got %v", err)
	}
}

func TestSnapshotRestoreKeepsQuotaAndNonces(t *testing.T) {
	g := newLeaseGuard()
	lease, err := g.Issue("tenant-a", "user-1", time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, err := g.Redeem(lease, "nonce-1", 40); err != nil {
		t.Fatalf("redeem: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("snapshot: len=%d err=%v", len(data), err)
	}
	restored := newLeaseGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got, ok := restored.Balance(lease.ID); !ok || got != 60 {
		t.Fatalf("balance after restore = %d/%v, want 60/true", got, ok)
	}
	if _, err := restored.Redeem(lease, "nonce-1", 10); !errors.Is(err, impl.ErrNonceUsed) {
		t.Fatalf("restored nonce: want ErrNonceUsed, got %v", err)
	}
	result, err := restored.Redeem(lease, "nonce-2", 60)
	if err != nil {
		t.Fatalf("redeem remaining quota: %v", err)
	}
	if result.Remaining != 0 {
		t.Fatalf("remaining = %d, want 0", result.Remaining)
	}
	if got := restored.Stats().RedeemedTotal; got != 2 {
		t.Fatalf("redeemed total = %d, want 2", got)
	}
}

func TestConcurrentRedeemDoesNotOverspend(t *testing.T) {
	g := newLeaseGuard()
	lease, err := g.Issue("tenant-a", "user-1", time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted, rejected := 0, 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := g.Redeem(lease, fmt.Sprintf("nonce-%02d", i), 10)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				accepted++
			case errors.Is(err, impl.ErrQuotaExhausted):
				rejected++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if accepted != 10 || rejected != 10 {
		t.Fatalf("accepted/rejected = %d/%d, want 10/10", accepted, rejected)
	}
	if got, _ := g.Balance(lease.ID); got != 0 {
		t.Fatalf("balance = %d, want 0", got)
	}
	if got := g.Stats().RedeemedTotal; got != 10 {
		t.Fatalf("redeemed total = %d, want 10", got)
	}
}

func TestStatsAndLeaseListing(t *testing.T) {
	g := newLeaseGuard()
	first, err := g.Issue("tenant-a", "user-1", time.Minute)
	if err != nil {
		t.Fatalf("issue first: %v", err)
	}
	second, err := g.Issue("tenant-a", "user-2", time.Minute)
	if err != nil {
		t.Fatalf("issue second: %v", err)
	}
	if _, err := g.Issue("tenant-b", "user-3", time.Minute); err != nil {
		t.Fatalf("issue third: %v", err)
	}
	if _, err := g.Redeem(first, "nonce-1", 10); err != nil {
		t.Fatalf("redeem: %v", err)
	}
	if err := g.Revoke(second.ID, "abuse"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	stats := g.Stats()
	if stats.IssuedTotal != 3 || stats.RedeemedTotal != 1 || stats.RevokedTotal != 1 || stats.ActiveLeases != 2 {
		t.Fatalf("stats = %+v", stats)
	}
	ids := g.Leases("tenant-a")
	if len(ids) != 2 || ids[0] >= ids[1] {
		t.Fatalf("leases = %v, want two sorted ids", ids)
	}
	if ids := g.Leases("tenant-c"); len(ids) != 0 {
		t.Fatalf("leases for unknown tenant = %v", ids)
	}
	if state, ok := g.State(first.ID); !ok || state != impl.LeaseActive {
		t.Fatalf("first state = %q/%v, want active", state, ok)
	}
}

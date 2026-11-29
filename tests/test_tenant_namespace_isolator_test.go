package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-a-09"
)

func nsConfig() impl.NamespaceConfig {
	return impl.NamespaceConfig{
		MaxSubjectsPerTenant: 8,
		MaxGrantsPerPair:     4,
		GrantTTL:             time.Hour,
	}
}

func mustRegister(t *testing.T, n *impl.TenantNamespace, tenant, canonical string, attrs impl.Attrs) impl.SubjectKey {
	t.Helper()
	k, err := n.Register(tenant, canonical, attrs)
	if err != nil {
		t.Fatalf("register %s/%s: %v", tenant, canonical, err)
	}
	return k
}

func TestRegisterReturnsCompositeKey(t *testing.T) {
	n := impl.NewTenantNamespace(nsConfig())
	k := mustRegister(t, n, "t1", "  Alice@Corp.Example ", impl.Attrs{"dept": "hr"})
	if k.Tenant != "t1" {
		t.Fatalf("tenant of the key = %q, want t1", k.Tenant)
	}
	if k.Canonical != "alice@corp.example" {
		t.Fatalf("canonical of the key = %q, want the folded form alice@corp.example", k.Canonical)
	}
	if got := n.Count("t1"); got != 1 {
		t.Fatalf("tenant t1 holds %d subjects, want 1", got)
	}
	got, ok := n.Resolve("t1", "ALICE@corp.example")
	if !ok {
		t.Fatalf("resolve of the registered subject failed")
	}
	if got != k {
		t.Fatalf("resolve returned %+v, want %+v", got, k)
	}
}

func TestRegisterRejectsEmptyParts(t *testing.T) {
	n := impl.NewTenantNamespace(nsConfig())
	if _, err := n.Register("", "alice", nil); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("register without a tenant = %v, want ErrInvalidKey", err)
	}
	if _, err := n.Register("t1", "   ", nil); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("register without a canonical name = %v, want ErrInvalidKey", err)
	}
	if got := n.Count("t1"); got != 0 {
		t.Fatalf("tenant t1 holds %d subjects after rejected registrations, want 0", got)
	}
}

func TestRegisterRejectsDuplicate(t *testing.T) {
	n := impl.NewTenantNamespace(nsConfig())
	mustRegister(t, n, "t1", "alice", impl.Attrs{"dept": "hr"})
	if _, err := n.Register("t1", " ALICE ", impl.Attrs{"dept": "eng"}); !errors.Is(err, impl.ErrDuplicateSubject) {
		t.Fatalf("second registration of the same key = %v, want ErrDuplicateSubject", err)
	}
	attrs, ok := n.ResolveAttrs("t1", "alice")
	if !ok {
		t.Fatalf("attributes of the registered subject are not readable")
	}
	if attrs["dept"] != "hr" {
		t.Fatalf("attributes after the rejected duplicate = %v, want the original dept hr", attrs)
	}
	if got := n.Count("t1"); got != 1 {
		t.Fatalf("tenant t1 holds %d subjects, want 1", got)
	}
}

func TestResolveFoldsCanonical(t *testing.T) {
	n := impl.NewTenantNamespace(nsConfig())
	mustRegister(t, n, "t1", "Bob", nil)
	got, ok := n.Resolve("t1", "  BOB  ")
	if !ok {
		t.Fatalf("resolve with surrounding blanks and a different case failed")
	}
	if got.Tenant != "t1" || got.Canonical != "bob" {
		t.Fatalf("resolved key = %+v, want t1/bob", got)
	}
}

func TestCompositeKeyIncludesTenant(t *testing.T) {
	n := impl.NewTenantNamespace(nsConfig())
	mustRegister(t, n, "t1", "carol", impl.Attrs{"dept": "hr"})
	mustRegister(t, n, "t2", "carol", impl.Attrs{"dept": "eng"})
	first, ok := n.Resolve("t1", "carol")
	if !ok {
		t.Fatalf("resolve in t1 failed")
	}
	second, ok := n.Resolve("t2", "carol")
	if !ok {
		t.Fatalf("resolve in t2 failed")
	}
	if first == second {
		t.Fatalf("the same canonical name resolved to one key across tenants: %+v", first)
	}
	a1, ok1 := n.ResolveAttrs("t1", "carol")
	a2, ok2 := n.ResolveAttrs("t2", "carol")
	if !ok1 || !ok2 {
		t.Fatalf("attributes are not readable per tenant: t1=%v t2=%v", ok1, ok2)
	}
	if a1["dept"] != "hr" || a2["dept"] != "eng" {
		t.Fatalf("attributes leaked across tenants: t1=%v t2=%v", a1, a2)
	}
}

func TestResolveUnknownReturnsFalse(t *testing.T) {
	n := impl.NewTenantNamespace(nsConfig())
	mustRegister(t, n, "t1", "alice", nil)
	if _, ok := n.Resolve("t1", "nobody"); ok {
		t.Fatalf("resolve of an unknown subject succeeded")
	}
	if _, ok := n.ResolveAttrs("t1", "nobody"); ok {
		t.Fatalf("attribute resolve of an unknown subject succeeded")
	}
	if _, ok := n.Resolve("t1", "alice"); !ok {
		t.Fatalf("resolve of the registered subject failed")
	}
}

func TestRegisterRejectsOverTenantCap(t *testing.T) {
	cfg := nsConfig()
	cfg.MaxSubjectsPerTenant = 2
	n := impl.NewTenantNamespace(cfg)
	mustRegister(t, n, "t1", "alice", nil)
	mustRegister(t, n, "t1", "bob", nil)
	if _, err := n.Register("t1", "carol", nil); !errors.Is(err, impl.ErrTenantFull) {
		t.Fatalf("registration beyond the tenant cap = %v, want ErrTenantFull", err)
	}
	if got := n.Count("t1"); got != 2 {
		t.Fatalf("tenant t1 holds %d subjects, want the cap of 2", got)
	}
	if _, err := n.Register("t2", "carol", nil); err != nil {
		t.Fatalf("registration in another tenant: %v", err)
	}
}

func TestSealTenantBlocksRegister(t *testing.T) {
	n := impl.NewTenantNamespace(nsConfig())
	mustRegister(t, n, "t1", "alice", nil)
	if err := n.SealTenant("t1"); err != nil {
		t.Fatalf("seal: %v", err)
	}
	state, err := n.TenantState("t1")
	if err != nil {
		t.Fatalf("tenant state: %v", err)
	}
	if state != "sealed" {
		t.Fatalf("tenant state = %q, want sealed", state)
	}
	if _, err := n.Register("t1", "bob", nil); !errors.Is(err, impl.ErrTenantSealed) {
		t.Fatalf("registration into a sealed tenant = %v, want ErrTenantSealed", err)
	}
	if _, ok := n.Resolve("t1", "alice"); !ok {
		t.Fatalf("sealing hid an existing subject")
	}
	if err := n.SealTenant("t1"); err != nil {
		t.Fatalf("repeated seal: %v", err)
	}
}

func TestUnsealRestoresRegister(t *testing.T) {
	n := impl.NewTenantNamespace(nsConfig())
	mustRegister(t, n, "t1", "alice", nil)
	if err := n.SealTenant("t1"); err != nil {
		t.Fatalf("seal: %v", err)
	}
	if err := n.UnsealTenant("t1", time.Minute); err != nil {
		t.Fatalf("unseal: %v", err)
	}
	state, err := n.TenantState("t1")
	if err != nil || state != "active" {
		t.Fatalf("tenant state after unseal = (%q, %v), want active", state, err)
	}
	mustRegister(t, n, "t1", "bob", nil)
	if got := n.Count("t1"); got != 2 {
		t.Fatalf("tenant t1 holds %d subjects, want 2", got)
	}
	if err := n.UnsealTenant("t1", time.Minute); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("unseal of an active tenant = %v, want ErrNotSealed", err)
	}
}

func TestSealTenantInvalidatesGrants(t *testing.T) {
	n := impl.NewTenantNamespace(nsConfig())
	subject := mustRegister(t, n, "t1", "alice", nil)
	mustRegister(t, n, "t2", "dave", nil)
	grant, err := n.GrantCrossTenant("t1", "t2", subject)
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if _, err := n.ResolveWithGrant(grant, subject); err != nil {
		t.Fatalf("grant is not usable before the seal: %v", err)
	}
	if err := n.SealTenant("t1"); err != nil {
		t.Fatalf("seal: %v", err)
	}
	if _, err := n.ResolveWithGrant(grant, subject); !errors.Is(err, impl.ErrGrantRevoked) {
		t.Fatalf("grant after the source tenant was sealed = %v, want ErrGrantRevoked", err)
	}
}

func TestGrantRequiresSubjectInSourceTenant(t *testing.T) {
	n := impl.NewTenantNamespace(nsConfig())
	subject := mustRegister(t, n, "t1", "alice", nil)
	foreign := mustRegister(t, n, "t2", "bob", nil)
	if _, err := n.GrantCrossTenant("t1", "t2", foreign); !errors.Is(err, impl.ErrGrantScope) {
		t.Fatalf("grant for a subject of another tenant = %v, want ErrGrantScope", err)
	}
	if _, err := n.GrantCrossTenant("t1", "t1", subject); !errors.Is(err, impl.ErrGrantScope) {
		t.Fatalf("grant towards the same tenant = %v, want ErrGrantScope", err)
	}
}

func TestResolveWithGrantRejectsRevoked(t *testing.T) {
	n := impl.NewTenantNamespace(nsConfig())
	subject := mustRegister(t, n, "t1", "alice", nil)
	mustRegister(t, n, "t2", "dave", nil)
	grant, err := n.GrantCrossTenant("t1", "t2", subject)
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if err := n.RevokeGrant(grant); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := n.ResolveWithGrant(grant, subject); !errors.Is(err, impl.ErrGrantRevoked) {
		t.Fatalf("resolve through a revoked grant = %v, want ErrGrantRevoked", err)
	}
	if err := n.RevokeGrant(grant); err != nil {
		t.Fatalf("repeated revoke: %v", err)
	}
	if _, err := n.ResolveWithGrant(grant, subject); !errors.Is(err, impl.ErrGrantRevoked) {
		t.Fatalf("resolve after the repeated revoke = %v, want ErrGrantRevoked", err)
	}
	if err := n.RevokeGrant(impl.GrantRef{ID: "g-missing"}); !errors.Is(err, impl.ErrUnknownGrant) {
		t.Fatalf("revoke of an unknown grant = %v, want ErrUnknownGrant", err)
	}
}

func TestConcurrentRegisterSameKeyOnlyOneWins(t *testing.T) {
	n := impl.NewTenantNamespace(nsConfig())
	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			_, err := n.Register("t1", "dave", impl.Attrs{"slot": "x"})
			errs[slot] = err
		}(i)
	}
	wg.Wait()
	won, duplicates := 0, 0
	for i, err := range errs {
		switch {
		case err == nil:
			won++
		case errors.Is(err, impl.ErrDuplicateSubject):
			duplicates++
		default:
			t.Fatalf("worker %d got unexpected error %v", i, err)
		}
	}
	if won != 1 || duplicates != workers-1 {
		t.Fatalf("registration outcomes won=%d duplicates=%d, want 1 and %d", won, duplicates, workers-1)
	}
	if got := n.Count("t1"); got != 1 {
		t.Fatalf("tenant t1 holds %d subjects after the race, want 1", got)
	}
}

func TestSnapshotRestoreKeepsTombstone(t *testing.T) {
	n := impl.NewTenantNamespace(nsConfig())
	mustRegister(t, n, "t1", "alice", impl.Attrs{"dept": "hr"})
	mustRegister(t, n, "t2", "bob", impl.Attrs{"dept": "eng"})
	if err := n.SealTenant("t2"); err != nil {
		t.Fatalf("seal: %v", err)
	}
	data, err := n.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("snapshot returned an empty payload")
	}
	fresh := impl.NewTenantNamespace(nsConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	state, err := fresh.TenantState("t2")
	if err != nil {
		t.Fatalf("tenant state after restore: %v", err)
	}
	if state != "sealed" {
		t.Fatalf("restored tenant state = %q, want the sealed tombstone", state)
	}
	if _, err := fresh.Register("t2", "carol", nil); !errors.Is(err, impl.ErrTenantSealed) {
		t.Fatalf("registration into the restored sealed tenant = %v, want ErrTenantSealed", err)
	}
	if _, ok := fresh.Resolve("t2", "bob"); !ok {
		t.Fatalf("restore lost an existing subject of the sealed tenant")
	}
	if _, err := fresh.Register("t1", "alice", nil); !errors.Is(err, impl.ErrDuplicateSubject) {
		t.Fatalf("registration of a restored subject = %v, want ErrDuplicateSubject", err)
	}
	attrs, ok := fresh.ResolveAttrs("t1", "alice")
	if !ok || attrs["dept"] != "hr" {
		t.Fatalf("restored attributes = %v (ok=%v), want dept hr", attrs, ok)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	n := impl.NewTenantNamespace(nsConfig())
	mustRegister(t, n, "t1", "alice", nil)
	data, err := n.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	bad := append([]byte(nil), data...)
	bad[len(bad)/2] ^= 0xff
	fresh := impl.NewTenantNamespace(nsConfig())
	if err := fresh.Restore(bad); !errors.Is(err, impl.ErrSnapshotCorrupt) {
		t.Fatalf("restore of a tampered payload = %v, want ErrSnapshotCorrupt", err)
	}
	if got := fresh.Count("t1"); got != 0 {
		t.Fatalf("tenant t1 holds %d subjects after the rejected restore, want 0", got)
	}
	if _, ok := fresh.Resolve("t1", "alice"); ok {
		t.Fatalf("rejected restore leaked a subject into the registry")
	}
}

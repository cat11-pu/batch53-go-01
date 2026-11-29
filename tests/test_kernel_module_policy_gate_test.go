package task

import (
	"errors"
	"strings"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-16"
)

const conntrackPath = "/lib/modules/6.8.0/kernel/net/netfilter/nf_conntrack.ko"

func newTestGate(maxEntries, maxPending int) *impl.Gate {
	return impl.NewGate(impl.Config{MaxEntries: maxEntries, MaxPending: maxPending})
}

func installBasicPolicy(t *testing.T, g *impl.Gate, names ...string) {
	t.Helper()
	entries := make([]impl.PolicyEntry, 0, len(names))
	for _, n := range names {
		entries = append(entries, impl.PolicyEntry{Name: n, Path: "/opt/" + n + ".ko", Allow: true})
	}
	if _, err := g.Policy(entries); err != nil {
		t.Fatalf("install policy: %v", err)
	}
}

func TestPolicyAssignsFirstVersion(t *testing.T) {
	g := newTestGate(8, 4)
	rev, err := g.Policy([]impl.PolicyEntry{{Name: "nf_conntrack", Path: conntrackPath, Allow: true}})
	if err != nil {
		t.Fatalf("policy: %v", err)
	}
	if rev != 1 {
		t.Fatalf("want revision 1, got %d", rev)
	}
	if got := g.Version(); got != 1 {
		t.Fatalf("version after first policy: want 1, got %d", got)
	}
}

func TestPolicyRejectsEmptyEntries(t *testing.T) {
	g := newTestGate(8, 4)
	if _, err := g.Policy(nil); !errors.Is(err, impl.ErrEmptyPolicy) {
		t.Fatalf("want ErrEmptyPolicy, got %v", err)
	}
}

func TestPolicyRejectsRelativePath(t *testing.T) {
	g := newTestGate(8, 4)
	_, err := g.Policy([]impl.PolicyEntry{{Name: "xfs", Path: "kernel/fs/xfs/xfs.ko", Allow: true}})
	if !errors.Is(err, impl.ErrBadPath) {
		t.Fatalf("want ErrBadPath, got %v", err)
	}
}

func TestPolicyRespectsEntryLimit(t *testing.T) {
	g := newTestGate(2, 4)
	entries := []impl.PolicyEntry{
		{Name: "a_mod", Path: "/opt/a.ko", Allow: true},
		{Name: "b_mod", Path: "/opt/b.ko", Allow: true},
		{Name: "c_mod", Path: "/opt/c.ko", Allow: true},
	}
	if _, err := g.Policy(entries); !errors.Is(err, impl.ErrPolicyTooLarge) {
		t.Fatalf("want ErrPolicyTooLarge, got %v", err)
	}
}

func TestRequestSortsAndDedupsDeps(t *testing.T) {
	g := newTestGate(8, 4)
	installBasicPolicy(t, g, "app_mod", "core_mod", "mid_mod")
	req, err := g.Request("app_mod", "/opt/app.ko", []string{"mid_mod", "core_mod", "mid_mod"})
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if got := strings.Join(req.Deps, ","); got != "core_mod,mid_mod" {
		t.Fatalf("deps: want core_mod,mid_mod got %s", got)
	}
	if req.Seq != 1 {
		t.Fatalf("seq: want 1 got %d", req.Seq)
	}
}

func TestRequestRejectsEmptyName(t *testing.T) {
	g := newTestGate(8, 4)
	installBasicPolicy(t, g, "app_mod")
	if _, err := g.Request("", "/opt/app.ko", nil); !errors.Is(err, impl.ErrEmptyName) {
		t.Fatalf("want ErrEmptyName, got %v", err)
	}
}

func TestRequestRejectsPendingOverflow(t *testing.T) {
	g := newTestGate(8, 1)
	installBasicPolicy(t, g, "app_mod", "extra_mod")
	if _, err := g.Request("app_mod", "/opt/app.ko", nil); err != nil {
		t.Fatalf("first request: %v", err)
	}
	if _, err := g.Request("extra_mod", "/opt/extra.ko", nil); !errors.Is(err, impl.ErrTooManyPending) {
		t.Fatalf("want ErrTooManyPending, got %v", err)
	}
}

func TestAdmitAllowsListedModule(t *testing.T) {
	g := newTestGate(8, 4)
	if _, err := g.Policy([]impl.PolicyEntry{{Name: "nf_conntrack", Path: conntrackPath, Allow: true}}); err != nil {
		t.Fatalf("policy: %v", err)
	}
	req, err := g.Request("nf_conntrack", conntrackPath, nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	d, err := g.Admit(req)
	if err != nil {
		t.Fatalf("admit: %v", err)
	}
	if !d.Allowed {
		t.Fatal("want allowed decision")
	}
	if d.Version != 1 {
		t.Fatalf("decision version: want 1 got %d", d.Version)
	}
	if got := strings.Join(d.Order, ","); got != "nf_conntrack" {
		t.Fatalf("order: want nf_conntrack got %s", got)
	}
	if d.Reason.Code != impl.ReasonAllow {
		t.Fatalf("reason: want %s got %s", impl.ReasonAllow, d.Reason.Code)
	}
}

func TestAdmitDeniesBlockedName(t *testing.T) {
	g := newTestGate(8, 4)
	if _, err := g.Policy([]impl.PolicyEntry{{Name: "cryptd", Path: "/opt/cryptd.ko", Allow: false}}); err != nil {
		t.Fatalf("policy: %v", err)
	}
	req, err := g.Request("cryptd", "/opt/cryptd.ko", nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	d, err := g.Admit(req)
	if !errors.Is(err, impl.ErrDenied) {
		t.Fatalf("want ErrDenied, got %v", err)
	}
	if d.Allowed {
		t.Fatal("denied request reported as allowed")
	}
}

func TestAdmitOrdersDependenciesBeforeDependents(t *testing.T) {
	g := newTestGate(8, 8)
	installBasicPolicy(t, g, "app_mod", "core_mod", "mid_mod")
	if _, err := g.Request("core_mod", "/opt/core.ko", nil); err != nil {
		t.Fatalf("request core: %v", err)
	}
	if _, err := g.Request("mid_mod", "/opt/mid.ko", []string{"core_mod"}); err != nil {
		t.Fatalf("request mid: %v", err)
	}
	appReq, err := g.Request("app_mod", "/opt/app.ko", []string{"mid_mod"})
	if err != nil {
		t.Fatalf("request app: %v", err)
	}
	d, err := g.Admit(appReq)
	if err != nil {
		t.Fatalf("admit: %v", err)
	}
	if got := strings.Join(d.Order, ","); got != "core_mod,mid_mod,app_mod" {
		t.Fatalf("order: want core_mod,mid_mod,app_mod got %s", got)
	}
}

func TestAdmitRejectsMissingDependency(t *testing.T) {
	g := newTestGate(8, 4)
	installBasicPolicy(t, g, "app_mod")
	req, err := g.Request("app_mod", "/opt/app.ko", []string{"dm_crypt"})
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if _, err := g.Admit(req); !errors.Is(err, impl.ErrDependencyGap) {
		t.Fatalf("want ErrDependencyGap, got %v", err)
	}
}

func TestMarkLoadedRequiresKnownModule(t *testing.T) {
	g := newTestGate(8, 4)
	installBasicPolicy(t, g, "app_mod")
	if err := g.MarkLoaded("ghost_mod", 1); !errors.Is(err, impl.ErrUnknownModule) {
		t.Fatalf("want ErrUnknownModule, got %v", err)
	}
}

func TestMarkLoadedRejectsSecondLoad(t *testing.T) {
	g := newTestGate(8, 4)
	installBasicPolicy(t, g, "app_mod")
	req, err := g.Request("app_mod", "/opt/app.ko", nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if _, err := g.Admit(req); err != nil {
		t.Fatalf("admit: %v", err)
	}
	if err := g.MarkLoaded("app_mod", 1); err != nil {
		t.Fatalf("first mark loaded: %v", err)
	}
	if err := g.MarkLoaded("app_mod", 1); !errors.Is(err, impl.ErrAlreadyLoaded) {
		t.Fatalf("want ErrAlreadyLoaded, got %v", err)
	}
}

func TestUnloadRejectsReferencedModule(t *testing.T) {
	g := newTestGate(8, 4)
	installBasicPolicy(t, g, "app_mod")
	req, err := g.Request("app_mod", "/opt/app.ko", nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if _, err := g.Admit(req); err != nil {
		t.Fatalf("admit: %v", err)
	}
	if err := g.MarkLoaded("app_mod", 2); err != nil {
		t.Fatalf("mark loaded: %v", err)
	}
	at := time.Date(2026, 4, 1, 9, 30, 0, 0, time.UTC)
	if err := g.Unload("app_mod", at); !errors.Is(err, impl.ErrInUse) {
		t.Fatalf("want ErrInUse, got %v", err)
	}
}

func TestSnapshotRestoreKeepsVersionAndLoads(t *testing.T) {
	g := newTestGate(8, 4)
	installBasicPolicy(t, g, "app_mod")
	req, err := g.Request("app_mod", "/opt/app.ko", nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if _, err := g.Admit(req); err != nil {
		t.Fatalf("admit: %v", err)
	}
	if err := g.MarkLoaded("app_mod", 2); err != nil {
		t.Fatalf("mark loaded: %v", err)
	}
	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newTestGate(8, 4)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := restored.Version(); got != 1 {
		t.Fatalf("restored version: want 1 got %d", got)
	}
	refs, ok := restored.Loaded("app_mod")
	if !ok || refs != 2 {
		t.Fatalf("restored refs: want 2/true got %d/%v", refs, ok)
	}
}

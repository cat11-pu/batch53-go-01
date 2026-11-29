package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-safety-d-28"
)

func fixedGuard() *impl.Guard {
	return impl.NewGuard(impl.Config{SandboxRoot: "/srv/sandbox", MaxGenerations: 4})
}

func sandboxEntry(id int, path string, peer int) impl.MountEntry {
	return impl.MountEntry{ID: id, MountPoint: path, PeerGroup: peer}
}

func TestParseMountInfoBasic(t *testing.T) {
	g := fixedGuard()
	raw := []byte("36 35 98:0 / /mnt/data rw,relatime shared:12 - ext4 /dev/sda1 rw\n")
	entries, err := g.Parse(raw)
	if err != nil {
		t.Fatalf("parse: want nil error, got %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("want 1 entry, got %d", len(entries))
	}
	e := entries[0]
	if e.ID != 36 || e.Parent != 35 || e.MajorMinor != "98:0" {
		t.Fatalf("unexpected identity fields: %+v", e)
	}
	if e.MountPoint != "/mnt/data" || e.PeerGroup != 12 {
		t.Fatalf("want /mnt/data with peer group 12, got %+v", e)
	}
}

func TestParseRejectsShortLine(t *testing.T) {
	g := fixedGuard()
	if _, err := g.Parse([]byte("36 35 98:0 / /mnt/data\n")); !errors.Is(err, impl.ErrBadMountInfo) {
		t.Fatalf("want ErrBadMountInfo, got %v", err)
	}
}

func TestAdmitDeniesSharedInsideSandbox(t *testing.T) {
	g := fixedGuard()
	decision, err := g.Admit(sandboxEntry(7, "/srv/sandbox/data", 12))
	if !errors.Is(err, impl.ErrSharedInSandbox) {
		t.Fatalf("want ErrSharedInSandbox, got %v", err)
	}
	if decision != impl.DecisionDeny {
		t.Fatalf("want DecisionDeny, got %v", decision)
	}
}

func TestAdmitAllowsPrivateInsideSandbox(t *testing.T) {
	g := fixedGuard()
	decision, err := g.Admit(sandboxEntry(8, "/srv/sandbox/cache", 0))
	if err != nil {
		t.Fatalf("want nil error, got %v", err)
	}
	if decision != impl.DecisionAllow {
		t.Fatalf("want DecisionAllow, got %v", decision)
	}
}

func TestAdmitAllowsOutsideSandbox(t *testing.T) {
	g := fixedGuard()
	decision, err := g.Admit(sandboxEntry(9, "/var/tmp/work", 7))
	if err != nil {
		t.Fatalf("want nil error, got %v", err)
	}
	if decision != impl.DecisionAllow {
		t.Fatalf("want DecisionAllow, got %v", decision)
	}
}

func TestAdmitDuplicateMountpointDenied(t *testing.T) {
	g := fixedGuard()
	if err := g.Load([]impl.MountEntry{sandboxEntry(11, "/srv/sandbox/a", 0)}); err != nil {
		t.Fatalf("load: %v", err)
	}
	decision, err := g.Admit(sandboxEntry(12, "/srv/sandbox/a", 0))
	if !errors.Is(err, impl.ErrDuplicateMount) {
		t.Fatalf("want ErrDuplicateMount, got %v", err)
	}
	if decision != impl.DecisionDeny {
		t.Fatalf("want DecisionDeny, got %v", decision)
	}
}

func TestConvertToPrivateIsIdempotent(t *testing.T) {
	g := fixedGuard()
	e := sandboxEntry(20, "/srv/sandbox/a", 5)
	if err := g.Load([]impl.MountEntry{e}); err != nil {
		t.Fatalf("load: %v", err)
	}
	if err := g.Convert(e, "private"); err != nil {
		t.Fatalf("convert: want nil error, got %v", err)
	}
	form, err := g.Form("/srv/sandbox/a")
	if err != nil {
		t.Fatalf("form: %v", err)
	}
	if form != "private" {
		t.Fatalf("want form private, got %q", form)
	}
	if got := g.Generations(); got != 2 {
		t.Fatalf("want 2 generations after convert, got %d", got)
	}
	if err := g.Convert(e, "private"); err != nil {
		t.Fatalf("second convert: %v", err)
	}
	if got := g.Generations(); got != 2 {
		t.Fatalf("idempotent convert must not add generation, got %d", got)
	}
}

func TestConvertRejectsInvalidTarget(t *testing.T) {
	g := fixedGuard()
	e := sandboxEntry(21, "/srv/sandbox/a", 5)
	if err := g.Load([]impl.MountEntry{e}); err != nil {
		t.Fatalf("load: %v", err)
	}
	if err := g.Convert(e, "shared"); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("want ErrInvalidTarget, got %v", err)
	}
}

func TestConvertUnknownMountRejected(t *testing.T) {
	g := fixedGuard()
	if err := g.Convert(sandboxEntry(22, "/srv/sandbox/ghost", 0), "private"); !errors.Is(err, impl.ErrUnknownMount) {
		t.Fatalf("want ErrUnknownMount, got %v", err)
	}
}

func TestPeersByPeerGroup(t *testing.T) {
	g := fixedGuard()
	entries := []impl.MountEntry{
		sandboxEntry(31, "/srv/a", 5),
		sandboxEntry(32, "/srv/b", 5),
		sandboxEntry(33, "/srv/c", 9),
	}
	if err := g.Load(entries); err != nil {
		t.Fatalf("load: %v", err)
	}
	peers, err := g.Peers(entries[0])
	if err != nil {
		t.Fatalf("peers: %v", err)
	}
	if len(peers) != 1 || peers[0].ID != 32 {
		t.Fatalf("want single peer with id 32, got %+v", peers)
	}
}

func TestLeaksReportsNewPeerGroup(t *testing.T) {
	g := fixedGuard()
	entries := []impl.MountEntry{
		sandboxEntry(41, "/var/lib/app", 3),
		sandboxEntry(42, "/srv/sandbox/child", 3),
		sandboxEntry(43, "/srv/sandbox/new", 8),
	}
	leaks := g.Leaks(entries)
	if len(leaks) != 1 || leaks[0].ID != 43 {
		t.Fatalf("want only mount 43 leaked, got %+v", leaks)
	}
}

func TestSnapshotReturnsGenerationAndCopy(t *testing.T) {
	g := fixedGuard()
	entries := []impl.MountEntry{
		sandboxEntry(51, "/srv/a", 0),
		sandboxEntry(52, "/srv/b", 0),
	}
	if err := g.Load(entries); err != nil {
		t.Fatalf("load: %v", err)
	}
	got, gen := g.Snapshot()
	if gen != 1 {
		t.Fatalf("want generation 1, got %d", gen)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 entries, got %d", len(got))
	}
	got[0].MountPoint = "/srv/hijacked"
	again, _ := g.Snapshot()
	if again[0].MountPoint != "/srv/a" {
		t.Fatalf("snapshot must be a copy, got %q", again[0].MountPoint)
	}
}

func TestRollbackRestoresEarlierState(t *testing.T) {
	g := fixedGuard()
	e := sandboxEntry(61, "/srv/sandbox/a", 5)
	if err := g.Load([]impl.MountEntry{e}); err != nil {
		t.Fatalf("load: %v", err)
	}
	if err := g.Convert(e, "private"); err != nil {
		t.Fatalf("convert: %v", err)
	}
	if err := g.Rollback(1); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	form, err := g.Form("/srv/sandbox/a")
	if err != nil {
		t.Fatalf("form: %v", err)
	}
	if form != "shared" {
		t.Fatalf("want form shared after rollback, got %q", form)
	}
	if got := g.Generations(); got != 1 {
		t.Fatalf("want single generation after rollback, got %d", got)
	}
}

func TestRollbackMissingGenerationRejected(t *testing.T) {
	g := fixedGuard()
	if err := g.Rollback(9); !errors.Is(err, impl.ErrGenerationGone) {
		t.Fatalf("want ErrGenerationGone, got %v", err)
	}
}

func TestSealRejectsSandboxLeak(t *testing.T) {
	g := fixedGuard()
	entries := []impl.MountEntry{
		sandboxEntry(71, "/var/lib/app", 3),
		sandboxEntry(72, "/srv/sandbox/x", 4),
	}
	n, err := g.Seal(entries)
	if !errors.Is(err, impl.ErrSharedInSandbox) {
		t.Fatalf("want ErrSharedInSandbox, got %v", err)
	}
	if n != 0 {
		t.Fatalf("want 0 sealed, got %d", n)
	}
}

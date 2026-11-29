package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-d-21"
)

func guardConfig() impl.Config {
	return impl.Config{ServiceUID: 1000, ServiceGID: 1000, MaxFindings: 8, HistoryDepth: 8}
}

func safeDirs() []impl.DirState {
	return []impl.DirState{
		{Path: "/etc", Mode: 0o755, UID: 0},
		{Path: "/etc/keys", Mode: 0o750, UID: 0},
	}
}

func compliantKey() impl.KeyFile {
	return impl.KeyFile{
		Path:  "/etc/keys/tls.key",
		Mode:  impl.ReadOnly,
		UID:   1000,
		GID:   1000,
		Links: 1,
		Dirs:  safeDirs(),
	}
}

func findingCodes(fs []impl.Finding) []error {
	out := make([]error, 0, len(fs))
	for _, f := range fs {
		out = append(out, f.Code)
	}
	return out
}

func TestRegisterAndCloseLifecycle(t *testing.T) {
	g := impl.NewGuard(guardConfig())
	k := compliantKey()
	if err := g.Register(k); err != nil {
		t.Fatalf("register key file: %v", err)
	}
	if got := g.Status().Registered; got != 1 {
		t.Fatalf("registered = %d, want 1", got)
	}
	if err := g.Register(k); !errors.Is(err, impl.ErrDuplicate) {
		t.Fatalf("registering the same path twice = %v, want ErrDuplicate", err)
	}
	if got := g.Status().Registered; got != 1 {
		t.Fatalf("registered after rejected duplicate = %d, want 1", got)
	}
	if err := g.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := g.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if !g.Status().Closed {
		t.Fatalf("status after close does not report the guard as closed")
	}
	if err := g.Register(compliantKey()); !errors.Is(err, impl.ErrClosed) {
		t.Fatalf("register after close = %v, want ErrClosed", err)
	}
}

func TestRegisterRejectsIncompleteRecord(t *testing.T) {
	g := impl.NewGuard(guardConfig())
	k := compliantKey()
	k.Path = ""
	if err := g.Register(k); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("register with an empty path = %v, want ErrInvalidPath", err)
	}
	k = compliantKey()
	k.Dirs = nil
	if err := g.Register(k); !errors.Is(err, impl.ErrBadChain) {
		t.Fatalf("register without a directory chain = %v, want ErrBadChain", err)
	}
	k = compliantKey()
	k.Dirs = nil
	k.Dirs = safeDirs()
	if err := g.Register(k); err != nil {
		t.Fatalf("register a complete record: %v", err)
	}
	chain, err := g.Chain(k.Path)
	if err != nil {
		t.Fatalf("chain of the registered path: %v", err)
	}
	if len(chain) != 2 || chain[0].Path != "/etc" || chain[1].Path != "/etc/keys" {
		t.Fatalf("chain = %+v, want /etc then /etc/keys", chain)
	}
}

func TestChainRejectsUnknownPath(t *testing.T) {
	g := impl.NewGuard(guardConfig())
	if _, err := g.Chain("/var/lib/keys/other.key"); !errors.Is(err, impl.ErrUnknownPath) {
		t.Fatalf("chain of an unregistered path = %v, want ErrUnknownPath", err)
	}
	if err := g.Register(compliantKey()); err != nil {
		t.Fatalf("register: %v", err)
	}
	chain, err := g.Chain("/etc/keys/tls.key")
	if err != nil {
		t.Fatalf("chain of the registered path: %v", err)
	}
	if len(chain) != 2 {
		t.Fatalf("chain length = %d, want 2", len(chain))
	}
	if chain[0].Mode != 0o755 || chain[1].Mode != 0o750 {
		t.Fatalf("chain modes = %o/%o, want 755/750", chain[0].Mode, chain[1].Mode)
	}
}

func TestAuditAcceptsCompliantKeyFile(t *testing.T) {
	g := impl.NewGuard(guardConfig())
	k := compliantKey()
	if err := g.Register(k); err != nil {
		t.Fatalf("register: %v", err)
	}
	fs, err := g.Audit(k)
	if err != nil {
		t.Fatalf("audit of a compliant file: %v", err)
	}
	if len(fs) != 0 {
		t.Fatalf("findings = %+v, want none", fs)
	}
	if got := g.Status().Findings; got != 0 {
		t.Fatalf("finding counter = %d, want 0", got)
	}
}

func TestAuditReportsModeTooPermissive(t *testing.T) {
	g := impl.NewGuard(guardConfig())
	k := compliantKey()
	k.Mode = 0o644
	if err := g.Register(k); err != nil {
		t.Fatalf("register: %v", err)
	}
	fs, err := g.Audit(k)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if len(fs) != 1 {
		t.Fatalf("findings = %+v, want exactly one", fs)
	}
	if !errors.Is(fs[0].Code, impl.ErrBadMode) || fs[0].Path != k.Path {
		t.Fatalf("finding = %+v, want ErrBadMode on %s", fs[0], k.Path)
	}
}

func TestAuditReportsForeignOwner(t *testing.T) {
	g := impl.NewGuard(guardConfig())
	k := compliantKey()
	k.UID = 1234
	if err := g.Register(k); err != nil {
		t.Fatalf("register: %v", err)
	}
	fs, err := g.Audit(k)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if len(fs) != 1 || !errors.Is(fs[0].Code, impl.ErrBadOwner) {
		t.Fatalf("findings = %+v, want a single ErrBadOwner", fs)
	}
}

func TestAuditReportsHardLinkCount(t *testing.T) {
	g := impl.NewGuard(guardConfig())
	k := compliantKey()
	k.Links = 2
	if err := g.Register(k); err != nil {
		t.Fatalf("register: %v", err)
	}
	fs, err := g.Audit(k)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if len(fs) != 1 || !errors.Is(fs[0].Code, impl.ErrHardLink) {
		t.Fatalf("findings = %+v, want a single ErrHardLink", fs)
	}
}

func TestAuditReportsWritableDirLevel(t *testing.T) {
	g := impl.NewGuard(guardConfig())
	k := compliantKey()
	k.Dirs[0].Mode = 0o775
	if err := g.Register(k); err != nil {
		t.Fatalf("register: %v", err)
	}
	fs, err := g.Audit(k)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if len(fs) != 1 {
		t.Fatalf("findings = %+v, want exactly one", fs)
	}
	if !errors.Is(fs[0].Code, impl.ErrDirWritable) || fs[0].Path != "/etc" {
		t.Fatalf("finding = %+v, want ErrDirWritable on /etc", fs[0])
	}
}

func TestAuditOrdersFindingsByRule(t *testing.T) {
	g := impl.NewGuard(guardConfig())
	k := compliantKey()
	k.Mode = 0o666
	k.UID = 1234
	k.Dirs[1].Mode = 0o777
	if err := g.Register(k); err != nil {
		t.Fatalf("register: %v", err)
	}
	fs, err := g.Audit(k)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if len(fs) != 3 {
		t.Fatalf("findings = %+v, want three", fs)
	}
	codes := findingCodes(fs)
	if !errors.Is(codes[0], impl.ErrBadMode) || !errors.Is(codes[1], impl.ErrBadOwner) || !errors.Is(codes[2], impl.ErrDirWritable) {
		t.Fatalf("finding codes = %v, want mode, owner, directory order", codes)
	}
	if fs[2].Path != "/etc/keys" {
		t.Fatalf("directory finding path = %q, want /etc/keys", fs[2].Path)
	}
}

func TestRepairTightensModeAndClearsFindings(t *testing.T) {
	g := impl.NewGuard(guardConfig())
	k := compliantKey()
	k.Mode = 0o666
	if err := g.Register(k); err != nil {
		t.Fatalf("register: %v", err)
	}
	ch, err := g.Repair(k)
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if !ch.Applied || ch.From != 0o666 || ch.To != impl.OwnerOnly || ch.Path != k.Path {
		t.Fatalf("change = %+v, want 666 -> 600 on %s", ch, k.Path)
	}
	if got := g.Status().Changes; got != 1 {
		t.Fatalf("change counter = %d, want 1", got)
	}
	repaired := k
	repaired.Mode = impl.OwnerOnly
	fs, err := g.Audit(repaired)
	if err != nil {
		t.Fatalf("audit after repair: %v", err)
	}
	if len(fs) != 0 {
		t.Fatalf("findings after repair = %+v, want none", fs)
	}
	h := g.History(k.Path, 5)
	if len(h) != 1 || h[0].From != 0o666 || h[0].To != impl.OwnerOnly || !h[0].Applied {
		t.Fatalf("history = %+v, want the single 666 -> 600 change", h)
	}
}

func TestRepairTightensDirectoryChain(t *testing.T) {
	g := impl.NewGuard(guardConfig())
	k := compliantKey()
	k.Dirs[0].Mode = 0o777
	k.Dirs[1].Mode = 0o775
	if err := g.Register(k); err != nil {
		t.Fatalf("register: %v", err)
	}
	ch, err := g.Repair(k)
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if ch.Applied {
		t.Fatalf("file change = %+v, want Applied false for an already tight file", ch)
	}
	h := g.History(k.Path, 5)
	if len(h) != 2 {
		t.Fatalf("history = %+v, want two directory changes", h)
	}
	if h[0].Path != "/etc/keys" || h[1].Path != "/etc" {
		t.Fatalf("history order = %q then %q, want the newest first", h[0].Path, h[1].Path)
	}
	for i, rec := range h {
		if rec.To != 0o755 || !rec.Applied {
			t.Fatalf("history entry %d = %+v, want 755 applied", i, rec)
		}
	}
	repaired := k
	repaired.Dirs = []impl.DirState{
		{Path: "/etc", Mode: 0o755, UID: 0},
		{Path: "/etc/keys", Mode: 0o755, UID: 0},
	}
	fs, err := g.Audit(repaired)
	if err != nil {
		t.Fatalf("audit after directory repair: %v", err)
	}
	if len(fs) != 0 {
		t.Fatalf("findings after directory repair = %+v, want none", fs)
	}
}

func TestRepairRequiresOwnership(t *testing.T) {
	g := impl.NewGuard(guardConfig())
	k := compliantKey()
	k.UID = 1234
	if err := g.Register(k); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := g.Repair(k); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("repair of a foreign owned file = %v, want ErrNotOwner", err)
	}
	if got := len(g.History(k.Path, 5)); got != 0 {
		t.Fatalf("history after refused repair has %d entries, want 0", got)
	}
	if got := g.Status().Changes; got != 0 {
		t.Fatalf("change counter after refused repair = %d, want 0", got)
	}
	fs, err := g.Audit(k)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if len(fs) != 1 || !errors.Is(fs[0].Code, impl.ErrBadOwner) {
		t.Fatalf("findings = %+v, want the owner finding to survive the refused repair", fs)
	}
}

func TestHistoryKeepsNewestUnderDepthCap(t *testing.T) {
	cfg := guardConfig()
	cfg.HistoryDepth = 1
	g := impl.NewGuard(cfg)
	k := compliantKey()
	k.Mode = 0o666
	k.Dirs[0].Mode = 0o777
	if err := g.Register(k); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := g.Repair(k); err != nil {
		t.Fatalf("repair: %v", err)
	}
	h := g.History(k.Path, 5)
	if len(h) != 1 {
		t.Fatalf("history = %+v, want only the newest entry under depth 1", h)
	}
	if h[0].Path != k.Path || h[0].From != 0o666 {
		t.Fatalf("newest history entry = %+v, want the file change for %s", h[0], k.Path)
	}
	if got := g.History(k.Path, 0); got != nil {
		t.Fatalf("history with a non positive limit = %+v, want nil", got)
	}
}

func TestOpenDeniesUnsafeFileAndOpensCleanOne(t *testing.T) {
	g := impl.NewGuard(guardConfig())
	k := compliantKey()
	k.Mode = 0o664
	if err := g.Register(k); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := g.Open(k); !errors.Is(err, impl.ErrDenied) {
		t.Fatalf("open of a group readable file = %v, want ErrDenied", err)
	}
	if got := g.Status().Denied; got != 1 {
		t.Fatalf("denied counter = %d, want 1", got)
	}
	if _, err := g.Repair(k); err != nil {
		t.Fatalf("repair: %v", err)
	}
	h, err := g.Open(func() impl.KeyFile {
		repaired := k
		repaired.Mode = impl.OwnerOnly
		return repaired
	}())
	if err != nil {
		t.Fatalf("open after repair: %v", err)
	}
	if h.Path != k.Path || h.Mode != impl.OwnerOnly {
		t.Fatalf("handle = %+v, want the repaired file at 600", h)
	}
	other := compliantKey()
	other.Path = "/etc/keys/backup.key"
	if err := g.Register(other); err != nil {
		t.Fatalf("register second key: %v", err)
	}
	if err := g.Deny(other, "material was copied off host"); err != nil {
		t.Fatalf("explicit deny: %v", err)
	}
	if _, err := g.Open(other); !errors.Is(err, impl.ErrDenied) {
		t.Fatalf("open of an explicitly denied path = %v, want ErrDenied", err)
	}
	if got := g.Status().Denied; got != 2 {
		t.Fatalf("denied counter = %d, want 2 distinct paths", got)
	}
}

func TestConcurrentAuditAndRepairApplyOnce(t *testing.T) {
	g := impl.NewGuard(guardConfig())
	k := compliantKey()
	k.Mode = 0o640
	if err := g.Register(k); err != nil {
		t.Fatalf("register: %v", err)
	}
	const workers = 12
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			if slot%2 == 0 {
				_, errs[slot] = g.Audit(k)
				return
			}
			_, errs[slot] = g.Repair(k)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: %v", i, err)
		}
	}
	if got := g.Status().Changes; got != 1 {
		t.Fatalf("change counter = %d, want the repair to be applied once", got)
	}
	if got := len(g.History(k.Path, 5)); got != 1 {
		t.Fatalf("history length = %d, want 1", got)
	}
	repaired := k
	repaired.Mode = impl.OwnerOnly
	fs, err := g.Audit(repaired)
	if err != nil {
		t.Fatalf("final audit: %v", err)
	}
	if len(fs) != 0 {
		t.Fatalf("final findings = %+v, want none", fs)
	}
}

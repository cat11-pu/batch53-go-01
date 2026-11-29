// Package task audits the key material files of a service account: the file
// mode, the owning account, the link count and every directory that leads to
// the file, and tightens whatever the service account is allowed to tighten.
package task

import (
	"errors"
	"fmt"
	"sync"
)


// Errors reported by the guard.
var (
	ErrBadMode      = errors.New("file mode is too permissive")
	ErrBadOwner     = errors.New("file is owned by another account")
	ErrHardLink     = errors.New("file has more than one link")
	ErrDirWritable  = errors.New("directory is writable by group or others")
	ErrNotOwner     = errors.New("repair needs the owning account")
	ErrDenied       = errors.New("key file access denied")
	ErrUnknownPath  = errors.New("path is not registered")
	ErrDuplicate    = errors.New("path is already registered")
	ErrInvalidPath  = errors.New("path is not usable")
	ErrBadChain     = errors.New("directory chain is incomplete")
	ErrFindingsFull = errors.New("finding buffer is full")
	ErrClosed       = errors.New("guard is closed")
)

// Mode is a POSIX permission triple.
type Mode uint32

// Permission values the guard reasons about.
const (
	ReadOnly  Mode = 0o400
	OwnerOnly Mode = 0o600
	DirSafe   Mode = 0o755
)

// Config bounds the work one guard call may do.
type Config struct {
	ServiceUID   uint32
	ServiceGID   uint32
	MaxFindings  int
	HistoryDepth int
}

// DirState is one directory on the way to a key file.
type DirState struct {
	Path    string
	Mode    Mode
	UID     uint32
	Symlink bool
	Target  string
}

// KeyFile is one registered key material file together with the directory
// chain that leads to it.
type KeyFile struct {
	Path  string
	Mode  Mode
	UID   uint32
	GID   uint32
	Links int
	Dirs  []DirState
}

// Finding is one violated rule.
type Finding struct {
	Path   string
	Code   error
	Detail string
}

// Change is one permission tightening that was applied or proposed.
type Change struct {
	Path    string
	From    Mode
	To      Mode
	Applied bool
}

// FileHandle is handed out for a key file that passed the audit.
type FileHandle struct {
	Path string
	Mode Mode
	FD   int
}

// GuardStatus is the observable state of the guard.
type GuardStatus struct {
	Registered int
	Denied     int
	Findings   int
	Changes    int
	Closed     bool
}

// Guard owns the registered key files and the repair history.
type Guard struct {
	mu       sync.Mutex
	cfg      Config
	files    map[string]KeyFile
	denied   map[string]bool // value marks an explicit deny
	history  map[string][]Change
	findings int
	changes  int
	closed   bool
}

// NewGuard builds a guard for the given service account.
func NewGuard(cfg Config) *Guard {
	return &Guard{
		cfg:     cfg,
		files:   make(map[string]KeyFile),
		denied:  make(map[string]bool),
		history: make(map[string][]Change),
	}
}

// Register adds one key file and its directory chain.
func (g *Guard) Register(k KeyFile) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return ErrClosed
	}
	if k.Path == "" {
		return ErrInvalidPath
	}
	if len(k.Dirs) == 0 {
		return ErrBadChain
	}
	if _, ok := g.files[k.Path]; ok {
		return ErrDuplicate
	}
	g.files[k.Path] = cloneKeyFile(k)
	return nil
}

// Unregister drops one registered path.
func (g *Guard) Unregister(path string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return ErrClosed
	}
	if _, ok := g.files[path]; !ok {
		return ErrUnknownPath
	}
	delete(g.files, path)
	return nil
}

// Audit checks one file against the guard rules.
func (g *Guard) Audit(k KeyFile) ([]Finding, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	findings := auditRules(k, g.cfg.ServiceUID)
	g.findings += len(findings)
	if g.cfg.MaxFindings >= 0 && len(findings) > g.cfg.MaxFindings {
		return findings[:g.cfg.MaxFindings], ErrFindingsFull
	}
	return findings, nil
}

// auditRules evaluates every rule in its fixed order: file mode, owner, link
// count, then the directory chain from root to leaf.
func auditRules(k KeyFile, serviceUID uint32) []Finding {
	var findings []Finding
	if k.Mode != ReadOnly && k.Mode != OwnerOnly {
		findings = append(findings, Finding{
			Path:   k.Path,
			Code:   ErrBadMode,
			Detail: fmt.Sprintf("mode %04o is not 0400 or 0600", k.Mode),
		})
	}
	if k.UID != serviceUID {
		findings = append(findings, Finding{
			Path:   k.Path,
			Code:   ErrBadOwner,
			Detail: fmt.Sprintf("owned by uid %d, service runs as uid %d", k.UID, serviceUID),
		})
	}
	if k.Links > 1 {
		findings = append(findings, Finding{
			Path:   k.Path,
			Code:   ErrHardLink,
			Detail: fmt.Sprintf("link count is %d", k.Links),
		})
	}
	for _, d := range k.Dirs {
		// For a symlink level Mode describes the resolved target; the
		// writability verdict is taken from the target either way.
		if d.Mode&0o022 != 0 {
			findings = append(findings, Finding{
				Path:   d.Path,
				Code:   ErrDirWritable,
				Detail: fmt.Sprintf("mode %04o is writable by group or others", d.Mode),
			})
		}
	}
	return findings
}

// Repair tightens one file and its directories where the rules allow it.
func (g *Guard) Repair(k KeyFile) (Change, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return Change{}, ErrClosed
	}
	// Work from the registered record when there is one so that concurrent
	// repairs of the same path observe each other and apply only once.
	current, ok := g.files[k.Path]
	if !ok {
		current = k
	}
	if current.UID != g.cfg.ServiceUID {
		return Change{}, ErrNotOwner
	}
	if current.Links > 1 {
		return Change{}, ErrHardLink
	}
	// Tighten the directory chain first, root to leaf, so the file's own
	// change ends up as the newest history entry.
	for i, d := range current.Dirs {
		if d.Mode&0o022 == 0 {
			continue
		}
		tightened := d.Mode &^ 0o022
		// A symlink level is judged by its target; the tightening is
		// recorded for that level only and never rewrites the link as if
		// it were a plain directory.
		g.recordChange(k.Path, Change{Path: d.Path, From: d.Mode, To: tightened, Applied: true})
		current.Dirs[i].Mode = tightened
	}
	fileChange := Change{Path: current.Path, From: current.Mode, To: current.Mode}
	if current.Mode != ReadOnly && current.Mode != OwnerOnly {
		fileChange.To = OwnerOnly
		fileChange.Applied = true
		g.recordChange(k.Path, fileChange)
		current.Mode = OwnerOnly
	}
	if ok {
		g.files[k.Path] = current
	}
	return fileChange, nil
}

// recordChange prepends one applied change to the path history, keeping the
// newest entries first and never more than HistoryDepth of them.
func (g *Guard) recordChange(path string, c Change) {
	h := append([]Change{c}, g.history[path]...)
	if g.cfg.HistoryDepth >= 0 && len(h) > g.cfg.HistoryDepth {
		h = h[:g.cfg.HistoryDepth]
	}
	g.history[path] = h
	g.changes++
}

// Chain returns the directory chain of one registered path, root first.
func (g *Guard) Chain(path string) ([]DirState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	k, ok := g.files[path]
	if !ok {
		return nil, ErrUnknownPath
	}
	chain := make([]DirState, len(k.Dirs))
	copy(chain, k.Dirs)
	return chain, nil
}

// Deny records that one path must not be opened.
func (g *Guard) Deny(k KeyFile, why string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return ErrClosed
	}
	if k.Path == "" {
		return ErrInvalidPath
	}
	g.denied[k.Path] = true
	return nil
}

// Open returns a handle for a path that passed the audit.
func (g *Guard) Open(k KeyFile) (FileHandle, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if explicit, denied := g.denied[k.Path]; denied && explicit {
		return FileHandle{}, ErrDenied
	}
	findings := auditRules(k, g.cfg.ServiceUID)
	g.findings += len(findings)
	if len(findings) > 0 {
		// A failed open marks the path as denied, but a later clean
		// audit (for example after a repair) may still open it; only an
		// explicit Deny blocks a compliant file.
		g.denied[k.Path] = false
		return FileHandle{}, ErrDenied
	}
	return FileHandle{Path: k.Path, Mode: k.Mode, FD: -1}, nil
}

// History returns the newest changes for one file, newest first.
func (g *Guard) History(path string, n int) []Change {
	g.mu.Lock()
	defer g.mu.Unlock()
	if n <= 0 {
		return nil
	}
	h := g.history[path]
	if n > len(h) {
		n = len(h)
	}
	out := make([]Change, n)
	copy(out, h[:n])
	return out
}

// Status reports the guard counters.
func (g *Guard) Status() GuardStatus {
	g.mu.Lock()
	defer g.mu.Unlock()
	return GuardStatus{
		Registered: len(g.files),
		Denied:     len(g.denied),
		Findings:   g.findings,
		Changes:    g.changes,
		Closed:     g.closed,
	}
}

// Reset clears registered paths, denials and history.
func (g *Guard) Reset() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return ErrClosed
	}
	g.files = make(map[string]KeyFile)
	g.denied = make(map[string]bool)
	g.history = make(map[string][]Change)
	g.findings = 0
	g.changes = 0
	return nil
}

// Close seals the guard against further changes.
func (g *Guard) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = true
	return nil
}

// cloneKeyFile copies a key file record including its directory chain.
func cloneKeyFile(k KeyFile) KeyFile {
	dirs := make([]DirState, len(k.Dirs))
	copy(dirs, k.Dirs)
	k.Dirs = dirs
	return k
}

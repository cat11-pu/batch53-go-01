// Package task audits the key material files of a service account: the file
// mode, the owning account, the link count and every directory that leads to
// the file, and tightens whatever the service account is allowed to tighten.
package task

import "errors"

// errNotImplemented marks behaviour that still needs to be written.
var errNotImplemented = errors.New("not implemented")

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
	cfg Config
}

// NewGuard builds a guard for the given service account.
func NewGuard(cfg Config) *Guard { return &Guard{cfg: cfg} }

// Register adds one key file and its directory chain.
func (g *Guard) Register(k KeyFile) error { return errNotImplemented }

// Unregister drops one registered path.
func (g *Guard) Unregister(path string) error { return errNotImplemented }

// Audit checks one file against the guard rules.
func (g *Guard) Audit(k KeyFile) ([]Finding, error) { return nil, errNotImplemented }

// Repair tightens one file and its directories where the rules allow it.
func (g *Guard) Repair(k KeyFile) (Change, error) { return Change{}, errNotImplemented }

// Chain returns the directory chain of one registered path, root first.
func (g *Guard) Chain(path string) ([]DirState, error) { return nil, errNotImplemented }

// Deny records that one path must not be opened.
func (g *Guard) Deny(k KeyFile, why string) error { return errNotImplemented }

// Open returns a handle for a path that passed the audit.
func (g *Guard) Open(k KeyFile) (FileHandle, error) { return FileHandle{}, errNotImplemented }

// History returns the newest changes for one file, newest first.
func (g *Guard) History(path string, n int) []Change { return nil }

// Status reports the guard counters.
func (g *Guard) Status() GuardStatus { return GuardStatus{} }

// Reset clears registered paths, denials and history.
func (g *Guard) Reset() error { return errNotImplemented }

// Close seals the guard against further changes.
func (g *Guard) Close() error { return errNotImplemented }

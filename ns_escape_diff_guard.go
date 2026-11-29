package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidConfig      = errors.New("invalid config")
	ErrContainerUnknown   = errors.New("container unknown")
	ErrSnapshotIncomplete = errors.New("snapshot incomplete")
	ErrProfileEmpty       = errors.New("profile has no allowed links")
	ErrProfileMissing     = errors.New("profile missing")
	ErrSignatureEmpty     = errors.New("signature empty")
	ErrSuppressExpired    = errors.New("suppress deadline in the past")
)

// NsKind names one of the namespace links tracked for a container.
type NsKind string

const (
	NsInit NsKind = "init"
	NsMnt  NsKind = "mnt"
	NsPid  NsKind = "pid"
	NsUser NsKind = "user"
)

// NsLink is one namespace link and its observed target.
type NsLink struct {
	Kind   NsKind
	Target string
}

// NsSnapshot is a view of a container namespace set at one moment.
type NsSnapshot struct {
	Container string
	Seq       int64
	TakenAt   time.Time
	Links     []NsLink
}

// Link reports the target recorded for one namespace kind.
func (s NsSnapshot) Link(k NsKind) (string, bool) { return "", false }

// NsCombo is the allowed namespace combination of a container.
type NsCombo struct {
	Container string
	Allowed   []NsLink
}

// Escape is one namespace link change between two snapshots.
type Escape struct {
	Container string
	Kind      NsKind
	Prev      string
	Cur       string
	Signature string
}

// Verdict is the outcome of judging one escape.
type Verdict string

const (
	VerdictAllow      Verdict = "allow"
	VerdictAlert      Verdict = "alert"
	VerdictSuppressed Verdict = "suppressed"
)

// Config tunes the guard.
type Config struct {
	Root         string
	HistoryLimit int
	Now          func() time.Time
}

// Guard tracks namespace snapshots and judges escapes.
type Guard struct {
	cfg Config
	mu  sync.Mutex
}

// NewGuard builds a guard over the configured namespace root.
func NewGuard(cfg Config) *Guard { return &Guard{cfg: cfg} }

// Capture reads the namespace links of one container into a snapshot.
func (g *Guard) Capture(cid string) (NsSnapshot, error) { return NsSnapshot{}, errNotImplemented }

// Profile registers the allowed namespace combination of a container.
func (g *Guard) Profile(cid string, allowed NsCombo) error { return errNotImplemented }

// Diff lists the link changes of cur relative to prev.
func (g *Guard) Diff(prev, cur NsSnapshot) []Escape { return nil }

// Decide judges one escape against the profile and suppression window.
func (g *Guard) Decide(esc Escape) (Verdict, error) { return "", errNotImplemented }

// Suppress mutes one signature until the given deadline.
func (g *Guard) Suppress(cid string, sig string, until time.Time) error {
	return errNotImplemented
}

// History returns the retained snapshots of a container, oldest first.
func (g *Guard) History(cid string, n int) []NsSnapshot { return nil }

// Latest returns the most recent retained snapshot of a container.
func (g *Guard) Latest(cid string) (NsSnapshot, bool) { return NsSnapshot{}, false }

// Reconcile drops expired suppressions and reports how many were removed.
func (g *Guard) Reconcile() (int, error) { return 0, errNotImplemented }

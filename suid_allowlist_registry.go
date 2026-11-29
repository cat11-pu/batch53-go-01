package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the registry.
var (
	ErrBadPath      = errors.New("path is not absolute")
	ErrBadIdentity  = errors.New("device or inode is zero")
	ErrBadDigest    = errors.New("digest is empty")
	ErrBadEntry     = errors.New("entry timestamps are inconsistent")
	ErrEntryExists  = errors.New("entry already registered")
	ErrEntryUnknown = errors.New("entry unknown")
	ErrEntryRevoked = errors.New("entry already revoked")
	ErrCapacity     = errors.New("registry capacity reached")
	ErrEpochRegress = errors.New("epoch moved backwards")
	ErrStateInvalid = errors.New("state invalid")
)

// Decision reasons.
const (
	ReasonOK       = "ok"
	ReasonUnknown  = "unknown path"
	ReasonRevoked  = "revoked"
	ReasonExpired  = "expired"
	ReasonEpoch    = "epoch changed"
	ReasonIdentity = "device or inode mismatch"
	ReasonDigest   = "digest mismatch"
	ReasonUsed     = "single use already spent"
)

// Flip kinds reported by ScanDelta.
const (
	FlipAppeared       = "appeared"
	FlipVanished       = "vanished"
	FlipModeFlipped    = "mode_flip"
	FlipIdentityChange = "identity_change"
)

// SuidEntry is one allowlisted setuid or setgid binary.
type SuidEntry struct {
	Path      string
	Dev       uint64
	Ino       uint64
	Digest    string
	Mode      uint32
	Epoch     uint64
	GrantedAt time.Time
	ExpiresAt time.Time
	Once      bool
	Uses      int
	Revoked   bool
	RevokedAt time.Time
	Expired   bool
}

// Decision is the outcome of one privilege check.
type Decision struct {
	Allowed bool
	Reason  string
	Epoch   uint64
	Entry   SuidEntry
}

// Flip is one difference between the registry and a fresh scan.
type Flip struct {
	Path string
	Kind string
	Prev uint32
	Cur  uint32
}

// Config bounds the registry.
type Config struct {
	MaxEntries int
}

// Registry keeps the allowlisted setuid and setgid entries.
type Registry struct {
	cfg Config
	mu  sync.Mutex
}

// NewRegistry creates an empty registry at epoch 1.
func NewRegistry(cfg Config) *Registry { return &Registry{cfg: cfg} }

// Register adds one entry and returns the new version.
func (r *Registry) Register(e SuidEntry) (uint64, error) { return 0, errNotImplemented }

// Revoke marks one entry as no longer usable.
func (r *Registry) Revoke(path string, at time.Time) error { return errNotImplemented }

// Check decides whether one binary may run with elevated privileges.
func (r *Registry) Check(path string, dev, ino uint64, digest string) (Decision, error) {
	return Decision{}, errNotImplemented
}

// ScanDelta compares a fresh scan against the registry.
func (r *Registry) ScanDelta(found []SuidEntry) []Flip { return nil }

// SetEpoch moves the registry to a new incarnation.
func (r *Registry) SetEpoch(epoch uint64) error { return errNotImplemented }

// Expire marks the entries whose deadline has passed.
func (r *Registry) Expire(now time.Time) []SuidEntry { return nil }

// Snapshot returns the entries sorted by path plus the current epoch.
func (r *Registry) Snapshot() ([]SuidEntry, uint64) { return nil, 0 }

// Restore replaces the entries and the epoch with a snapshot.
func (r *Registry) Restore(entries []SuidEntry, epoch uint64) error {
	return errNotImplemented
}

// Version reports the monotonic write version of the registry.
func (r *Registry) Version() uint64 { return 0 }

// Epoch reports the current incarnation.
func (r *Registry) Epoch() uint64 { return 0 }

// Lookup returns one entry by path.
func (r *Registry) Lookup(path string) (SuidEntry, bool) { return SuidEntry{}, false }

// Entries lists all entries sorted by path.
func (r *Registry) Entries() []SuidEntry { return nil }

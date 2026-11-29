package task

import (
	"errors"
	"io/fs"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidDir     = errors.New("invalid directory")
	ErrInvalidCount   = errors.New("invalid count")
	ErrDirFull        = errors.New("directory name limit reached")
	ErrRetryExhausted = errors.New("retry budget exhausted")
	ErrEntryMismatch  = errors.New("entry identity mismatch")
	ErrEntryUnknown   = errors.New("entry not tracked")
	ErrEntryGone      = errors.New("entry missing")
	ErrEntryClosed    = errors.New("entry already closed")
	ErrOwnerInvalid   = errors.New("owner invalid")
)

// TempEntry is one temporary file or directory owned by the creator.
type TempEntry struct {
	Path   string
	Dir    bool
	Dev    uint64
	Ino    uint64
	UID    uint32
	Mode   fs.FileMode
	Ctime  time.Time
	Owner  string
	Closed bool
}

// Stats counts the work done by the creator.
type Stats struct {
	Created  int
	Retries  int
	Rejected int
	Swept    int
}

// Config tunes the creator.
type Config struct {
	MaxNames    int
	RetryBudget int
	TTL         time.Duration
}

// Creator owns the ledger of temporary entries.
type Creator struct {
	cfg Config
	mu  sync.Mutex
}

// NewCreator builds a creator with the given limits.
func NewCreator(cfg Config) *Creator { return &Creator{cfg: cfg} }

// Create makes n exclusive temporary files under dir.
func (c *Creator) Create(dir string, n int) ([]TempEntry, error) {
	return nil, errNotImplemented
}

// CreateDir makes n exclusive temporary directories under dir.
func (c *Creator) CreateDir(dir string, n int) ([]TempEntry, error) {
	return nil, errNotImplemented
}

// Reverify re-reads one entry and checks its identity.
func (c *Creator) Reverify(e TempEntry) error { return errNotImplemented }

// Close removes one entry from disk and from the ledger.
func (c *Creator) Close(e TempEntry) error { return errNotImplemented }

// CloseAll closes every tracked entry under dir.
func (c *Creator) CloseAll(dir string) (int, error) { return 0, errNotImplemented }

// Sweep reclaims tracked entries older than the TTL.
func (c *Creator) Sweep(now time.Time) []TempEntry { return nil }

// Adopt records an owner for one tracked entry.
func (c *Creator) Adopt(e TempEntry, owner string) error { return errNotImplemented }

// Names reports how many tracked entries live in dir.
func (c *Creator) Names(dir string) int { return 0 }

// Lookup returns a copy of the tracked entry at path.
func (c *Creator) Lookup(path string) (TempEntry, bool) { return TempEntry{}, false }

// Stats returns a copy of the running counters.
func (c *Creator) Stats() Stats { return Stats{} }

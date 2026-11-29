package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidRoot        = errors.New("invalid root")
	ErrConfigInvalid      = errors.New("invalid config")
	ErrPathEscape         = errors.New("path escapes root")
	ErrNotDirectory       = errors.New("component is not a directory")
	ErrSymlinkEncountered = errors.New("symlink component")
	ErrBudgetExhausted    = errors.New("hop budget exhausted")
	ErrSegmentLimit       = errors.New("segment limit reached")
	ErrInodeMismatch      = errors.New("inode mismatch")
	ErrPathGone           = errors.New("path gone")
)

// Ino is a filesystem inode number.
type Ino uint64

// Fingerprint identifies a directory by device and inode.
type Fingerprint struct {
	Dev uint64
	Ino Ino
}

// Hop is one resolved directory in the walk.
type Hop struct {
	Name string
	Dev  uint64
	Ino  Ino
}

// PathWalk is an immutable result of walking one path under the root.
type PathWalk struct {
	Root   string
	Parts  []string
	Hops   []Hop
	Budget int
	Finger Fingerprint
	Final  bool
}

// Config tunes the walker.
type Config struct {
	Root        string
	MaxSegments int
	MaxHops     int
	RetryBudget int
}

// Walker resolves paths one component at a time without following links.
type Walker struct {
	cfg Config
	mu  sync.Mutex
}

// NewWalker builds a walker rooted at the configured directory.
func NewWalker(cfg Config) *Walker { return &Walker{cfg: cfg} }

// Walk resolves a path relative to the root.
func (w *Walker) Walk(path string) (PathWalk, error) { return PathWalk{}, errNotImplemented }

// Step appends exactly one component to an existing walk.
func (w *Walker) Step(cur PathWalk, name string) (PathWalk, error) {
	return PathWalk{}, errNotImplemented
}

// Fingerprint returns the recorded identity of the walked directory.
func (w *Walker) Fingerprint(p PathWalk) Fingerprint { return Fingerprint{} }

// Revalidate re-checks the final directory once, without retrying.
func (w *Walker) Revalidate(p PathWalk) (bool, error) { return false, errNotImplemented }

// Resolve checks the final inode against the expected value.
func (w *Walker) Resolve(p PathWalk, expected Ino) error { return errNotImplemented }

// RetryBudget returns the remaining retry budget of a walk.
func (w *Walker) RetryBudget(p PathWalk) int { return 0 }

// Explain returns the resolved hops of a walk.
func (w *Walker) Explain(p PathWalk) []Hop { return nil }

// Join returns the absolute path of the walk result.
func (w *Walker) Join(p PathWalk) string { return "" }

// Depth returns how many components the walk has resolved.
func (w *Walker) Depth(p PathWalk) int { return 0 }

package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrConfigInvalid    = errors.New("invalid config")
	ErrMountsUnreadable = errors.New("mount table unreadable")
	ErrBaselineInvalid  = errors.New("baseline invalid")
	ErrAllowInvalid     = errors.New("allow entry invalid")
	ErrAllowExpired     = errors.New("allow window already expired")
	ErrMountUnknown     = errors.New("mountpoint unknown")
	ErrViolationInvalid = errors.New("violation invalid")
)

// MountState is one mount as reported by the mount table.
type MountState struct {
	Mountpoint string
	Source     string
	FSType     string
	Options    []string
}

// Violation is one writable mount that breaks the read-only baseline.
type Violation struct {
	Mountpoint string
	Options    []string
	Reason     string
}

// Config tunes the enforcer.
type Config struct {
	MountsPath string
	Now        func() time.Time
}

// Enforcer keeps a read-only baseline and rolls writable mounts back.
type Enforcer struct {
	cfg Config
	mu  sync.Mutex
}

// NewEnforcer builds an enforcer reading the configured mount table.
func NewEnforcer(cfg Config) *Enforcer { return &Enforcer{cfg: cfg} }

// Baseline records the mounts that must stay read-only.
func (e *Enforcer) Baseline(entries []MountState) error { return errNotImplemented }

// BaselineState returns a sorted copy of the recorded baseline.
func (e *Enforcer) BaselineState() []MountState { return nil }

// Inspect parses the mount table into mount states.
func (e *Enforcer) Inspect() ([]MountState, error) { return nil, errNotImplemented }

// Evaluate reports the writable mounts that are not whitelisted.
func (e *Enforcer) Evaluate(cur []MountState) []Violation { return nil }

// Enforce remounts one violated mountpoint read-only.
func (e *Enforcer) Enforce(v Violation) error { return errNotImplemented }

// Allow whitelists one writable mountpoint until a deadline.
func (e *Enforcer) Allow(path string, until time.Time, why string) error {
	return errNotImplemented
}

// AllowedAt reports whether a path is whitelisted at the given instant.
func (e *Enforcer) AllowedAt(path string, at time.Time) bool { return false }

// Fence stops sampling one shaky mountpoint.
func (e *Enforcer) Fence(mountpoint string) error { return errNotImplemented }

// Unfence resumes sampling and reports whether the mountpoint was fenced.
func (e *Enforcer) Unfence(mountpoint string) bool { return false }

// Drift reports baseline mounts that are writable in the last sample.
func (e *Enforcer) Drift() []MountState { return nil }

// Remounts reports how often one mountpoint was remounted read-only.
func (e *Enforcer) Remounts(path string) int { return 0 }

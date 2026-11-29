package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidSegment   = errors.New("invalid segment")
	ErrDuplicateSegment = errors.New("duplicate segment")
	ErrActiveExists     = errors.New("active segment already exists")
	ErrChainBroken      = errors.New("digest chain broken")
	ErrUnknownSegment   = errors.New("unknown segment")
	ErrDigestMismatch   = errors.New("digest mismatch")
	ErrNotOldest        = errors.New("segment is not the oldest")
	ErrActiveSegment    = errors.New("segment is active")
	ErrNoActiveSegment  = errors.New("no active segment")
)

// SegmentMeta describes one rotated log segment.
type SegmentMeta struct {
	ID         string
	Path       string
	Bytes      int64
	CreatedAt  time.Time
	Digest     string
	PrevDigest string
	Active     bool
	Tampered   bool
}

// RetentionPolicy carries the three retention bounds.
type RetentionPolicy struct {
	MaxAgeDays  int
	MaxBytes    int64
	MaxSegments int
}

// RotationStats counts rotation and verification activity.
type RotationStats struct {
	Segments       int
	Rotations      uint64
	Deleted        uint64
	Verifications  uint64
	TamperDetected uint64
	Rejects        uint64
}

// LogRotationGuard enforces retention and digest anchoring.
type LogRotationGuard struct {
	cfg RetentionPolicy
}

// NewLogRotationGuard builds a guard with the given retention policy.
func NewLogRotationGuard(cfg RetentionPolicy) *LogRotationGuard {
	return &LogRotationGuard{cfg: cfg}
}

// RegisterSegment appends one segment to the digest chain.
func (g *LogRotationGuard) RegisterSegment(seg SegmentMeta) error { return errNotImplemented }

// Rotate applies retention and returns deleted segment IDs.
func (g *LogRotationGuard) Rotate(now time.Time) ([]string, error) { return nil, errNotImplemented }

// Verify checks a segment digest against the registered value.
func (g *LogRotationGuard) Verify(segID string, digest string) error { return errNotImplemented }

// Delete removes the oldest segment after chain checks.
func (g *LogRotationGuard) Delete(segID string) error { return errNotImplemented }

// SetRetention replaces the three retention bounds.
func (g *LogRotationGuard) SetRetention(days, bytes, segments int) error {
	return errNotImplemented
}

// Segments returns a copy of the segment chain in registration order.
func (g *LogRotationGuard) Segments() []SegmentMeta { return nil }

// ActiveSegment returns the ID of the active segment.
func (g *LogRotationGuard) ActiveSegment() string { return "" }

// Snapshot serialises the chain, retention policy and counters.
func (g *LogRotationGuard) Snapshot() ([]byte, error) { return nil, errNotImplemented }

// Restore loads a previously captured state.
func (g *LogRotationGuard) Restore(data []byte) error { return errNotImplemented }

// Stats returns a copy of the counters.
func (g *LogRotationGuard) Stats() RotationStats { return RotationStats{} }

package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	// ErrInvalidRecord reports a record or anchor that cannot be chained.
	ErrInvalidRecord = errors.New("invalid record")

	// ErrTenantForked reports a tenant whose writes are blocked by an open fork.
	ErrTenantForked = errors.New("tenant forked")

	// ErrUnknownSegment reports a segment that the guard does not track.
	ErrUnknownSegment = errors.New("unknown segment")

	// ErrForkNotFound reports a resolve call without a matching fork.
	ErrForkNotFound = errors.New("fork not found")

	// ErrSegmentLimit reports that no new segment can be opened.
	ErrSegmentLimit = errors.New("segment limit")
)

// SegmentID identifies one audit segment.
type SegmentID string

// Record is one audit entry handed to Append.
type Record struct {
	Tenant  string
	Payload string
	At      time.Time
}

// ChainAnchor pins one chain position and the segment that holds it.
type ChainAnchor struct {
	Tenant   string
	Seq      uint64
	PrevHash string
	Hash     string
	Segment  SegmentID
	At       time.Time
}

// Verdict is the health of one segment.
type Verdict int

const (
	// VerdictHealthy means the segment is part of the accepted chain.
	VerdictHealthy Verdict = iota
	// VerdictQuarantined means the segment is held for evidence.
	VerdictQuarantined
	// VerdictForkLoser means the segment lost a resolved fork.
	VerdictForkLoser
)

// String renders the verdict name.
func (v Verdict) String() string { return "" }

// Config tunes segment rotation, retention and evidence limits.
type Config struct {
	SegmentSize int
	MaxSegments int
	MaxEvidence int
	Retention   time.Duration
}

// Guard keeps one hash chain per tenant and detects equivocation.
type Guard struct {
	cfg Config
}

// NewGuard returns a guard using the supplied limits.
func NewGuard(cfg Config) *Guard { return &Guard{cfg: cfg} }

// Append chains one record for its tenant and returns the new anchor.
func (g *Guard) Append(rec Record) (ChainAnchor, error) {
	return ChainAnchor{}, errNotImplemented
}

// Observe folds an anchor received from a peer into fork detection.
func (g *Guard) Observe(anchor ChainAnchor) error { return errNotImplemented }

// VerifySegment reports the health of one segment.
func (g *Guard) VerifySegment(seg SegmentID) (Verdict, error) {
	return VerdictHealthy, errNotImplemented
}

// Quarantine moves a segment into the quarantine area.
func (g *Guard) Quarantine(seg SegmentID, reason string) error { return errNotImplemented }

// Evidence returns the retained records of a segment.
func (g *Guard) Evidence(seg SegmentID) ([]Record, error) { return nil, errNotImplemented }

// ResolveFork closes an open fork and keeps winner as the accepted segment.
func (g *Guard) ResolveFork(seq uint64, winner SegmentID) error { return errNotImplemented }

// Head returns the newest anchor of one tenant.
func (g *Guard) Head(tenant string) (ChainAnchor, bool) { return ChainAnchor{}, false }

// Forked reports whether the tenant still has an unresolved fork.
func (g *Guard) Forked(tenant string) bool { return false }

// Segments lists all known segments in creation order.
func (g *Guard) Segments() []SegmentID { return nil }

// Collect reclaims cold healthy segments and returns how many were removed.
func (g *Guard) Collect(at time.Time) int { return 0 }

package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	// ErrUnknownProcess reports an identity that is not tracked or not usable.
	ErrUnknownProcess = errors.New("unknown process")

	// ErrDuplicateNode reports an identity that is already tracked.
	ErrDuplicateNode = errors.New("duplicate node")

	// ErrParentUnknown reports a parent identity that is not tracked.
	ErrParentUnknown = errors.New("unknown parent")

	// ErrFanoutLimit reports that a parent already has the maximum children.
	ErrFanoutLimit = errors.New("fanout limit")

	// ErrDepthLimit reports that the tree depth would exceed the limit.
	ErrDepthLimit = errors.New("depth limit")

	// ErrNodeLimit reports that the tracker holds the maximum nodes.
	ErrNodeLimit = errors.New("node limit")

	// ErrCycle reports a reparent that would create a cycle.
	ErrCycle = errors.New("cycle")

	// ErrNotReachable reports a target outside the root subtree.
	ErrNotReachable = errors.New("not reachable")
)

// ID is the process identity: pid plus start time.
type ID struct {
	Pid   int
	Start uint64
}

// ProcNode is one tracked process.
type ProcNode struct {
	ID      ID
	PPID    ID
	Cmd     string
	StartAt time.Time
	ExitAt  time.Time
	Exited  bool
	Orphan  bool
	Depth   int
}

// Edge is one parent to child link with the operation that created it.
type Edge struct {
	From ID
	To   ID
	Kind string
}

// Config tunes fanout, depth, node count and tombstone retention.
type Config struct {
	MaxChildren  int
	MaxDepth     int
	MaxNodes     int
	TombstoneTTL time.Duration
}

// Tracker maintains the lineage graph keyed by process identity.
type Tracker struct {
	cfg Config
}

// NewTracker returns a tracker using the supplied limits.
func NewTracker(cfg Config) *Tracker { return &Tracker{cfg: cfg} }

// Fork attaches child under parent, or registers a root when parent is zero.
func (t *Tracker) Fork(parent ProcNode, child ID, at time.Time) error {
	return errNotImplemented
}

// Exit marks a process as exited and keeps its tombstone.
func (t *Tracker) Exit(id ID, at time.Time) error { return errNotImplemented }

// Reparent moves child and its subtree under newParent.
func (t *Tracker) Reparent(child, newParent ID) error { return errNotImplemented }

// Ancestry returns the chain from root ancestor to id, root first.
func (t *Tracker) Ancestry(id ID) ([]ProcNode, error) { return nil, errNotImplemented }

// FromRoot returns nodes within depth levels of root in breadth-first order.
func (t *Tracker) FromRoot(root ID, depth int) ([]ProcNode, error) {
	return nil, errNotImplemented
}

// Prune reclaims expired tombstones and returns how many were removed.
func (t *Tracker) Prune(before time.Time) (int, error) { return 0, errNotImplemented }

// ExplainQuery returns the edges from root down to target.
func (t *Tracker) ExplainQuery(root, target ID) ([]Edge, error) {
	return nil, errNotImplemented
}

// Node returns one tracked process.
func (t *Tracker) Node(id ID) (ProcNode, bool) { return ProcNode{}, false }

// Children returns the direct children of id sorted by pid then start.
func (t *Tracker) Children(id ID) ([]ProcNode, error) { return nil, errNotImplemented }

// Rejected reports how many fork or reparent requests were refused.
func (t *Tracker) Rejected() int { return 0 }

// Live reports how many tracked processes have not exited.
func (t *Tracker) Live() int { return 0 }

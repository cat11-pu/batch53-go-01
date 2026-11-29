package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrBadSpec            = errors.New("bad version spec")
	ErrEmptyConstraintSet = errors.New("empty constraint set")
	ErrNameMismatch       = errors.New("package name mismatch")
	ErrEmptyRange         = errors.New("empty version range")
	ErrNoCandidate        = errors.New("no candidate version")
	ErrBacktrackBudget    = errors.New("backtrack budget exhausted")
	ErrCandidateLimit     = errors.New("candidate limit exceeded")
	ErrConflict           = errors.New("version conflict")
	ErrPinConflict        = errors.New("pin conflict")
	ErrLockOverflow       = errors.New("lock entry overflow")
	ErrNotConflict        = errors.New("not a conflict error")
	ErrStateInvalid       = errors.New("invalid solver state")
)

// Version is a semantic version without the leading v.
type Version struct {
	Major int
	Minor int
	Patch int
	Pre   string
	Build string
}

// String renders the version in canonical form.
func (v Version) String() string { return "" }

// ParseVersion parses a single semantic version.
func ParseVersion(s string) (Version, error) { return Version{}, errNotImplemented }

// VersionConstraint is a range plus an optional security floor.
type VersionConstraint struct {
	Name         string
	Min          Version
	Max          Version
	HasMin       bool
	HasMax       bool
	MinExclusive bool
	MaxExclusive bool
	Floor        Version
	HasFloor     bool
}

// String renders the constraint in canonical form.
func (c VersionConstraint) String() string { return "" }

// Parse parses a constraint expression.
func Parse(spec string) (VersionConstraint, error) { return VersionConstraint{}, errNotImplemented }

// Intersect combines constraints on the same package.
func Intersect(cs []VersionConstraint) (VersionConstraint, error) {
	return VersionConstraint{}, errNotImplemented
}

// Solution is one resolved package version.
type Solution struct {
	Name      string
	Version   Version
	Steps     int
	FromCache bool
}

// LockEntry is one pinned package version.
type LockEntry struct {
	Name    string
	Version Version
}

// Lock is an ordered set of pinned entries.
type Lock struct {
	Entries []LockEntry
}

// SolveState is the recoverable state of a Solver.
type SolveState struct {
	Jobs       int
	Backtracks int
	Cached     int
	Keys       []string
	Locks      []LockEntry
}

// SolverConfig carries the hard limits of a Solver.
type SolverConfig struct {
	BacktrackBudget int
	MaxCandidates   int
	MaxLockEntries  int
}

// Option adjusts a SolverConfig at construction time.
type Option func(*SolverConfig)

// WithBacktrackBudget sets how many candidates may be examined.
func WithBacktrackBudget(n int) Option { return func(*SolverConfig) {} }

// WithMaxCandidates sets the candidate list limit.
func WithMaxCandidates(n int) Option { return func(*SolverConfig) {} }

// WithMaxLockEntries sets the lock table limit.
func WithMaxLockEntries(n int) Option { return func(*SolverConfig) {} }

// ConflictError carries the minimal conflicting constraint set.
type ConflictError struct {
	Constraints []VersionConstraint
	Reason      string
}

// Error implements the error interface.
func (e *ConflictError) Error() string { return "version conflict" }

// Unwrap exposes the sentinel error.
func (e *ConflictError) Unwrap() error { return ErrConflict }

// Solver resolves constraint sets within a bounded search.
type Solver struct {
	cfg SolverConfig
}

// NewSolver builds a Solver with the given limits.
func NewSolver(cfg SolverConfig, opts ...Option) *Solver { return &Solver{cfg: cfg} }

// Solve picks the highest candidate satisfying every constraint.
func (s *Solver) Solve(cs []VersionConstraint, cands []Version) (Solution, error) {
	return Solution{}, errNotImplemented
}

// Pin records a resolved version in the lock table.
func (s *Solver) Pin(sol Solution) (Lock, error) { return Lock{}, errNotImplemented }

// Explain extracts the conflicting constraint set from an error.
func Explain(err error) ([]VersionConstraint, error) { return nil, errNotImplemented }

// Snapshot captures counters and lock entries.
func (s *Solver) Snapshot() (SolveState, error) { return SolveState{}, errNotImplemented }

// Restore loads a previously captured state.
func (s *Solver) Restore(st SolveState) error { return errNotImplemented }

// Jobs reports how many Solve calls were made.
func (s *Solver) Jobs() int { return 0 }

// Cached reports how many solutions were reused.
func (s *Solver) Cached() int { return 0 }

// Backtracks reports how many candidates were examined in total.
func (s *Solver) Backtracks() int { return 0 }

// Locks returns a copy of the lock entries.
func (s *Solver) Locks() []LockEntry { return nil }

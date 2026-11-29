package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidUnit        = errors.New("invalid unit name")
	ErrDuplicateUnit      = errors.New("duplicate unit")
	ErrUnitLimit          = errors.New("unit limit exceeded")
	ErrUnknownUnit        = errors.New("unknown unit")
	ErrEdgeLimit          = errors.New("edge limit exceeded")
	ErrSelfDependency     = errors.New("self dependency")
	ErrCriticalDependency = errors.New("critical unit pulled by non-critical unit")
	ErrStrongCycle        = errors.New("strong dependency cycle")
)

// EdgeKind distinguishes hard and soft dependency edges.
type EdgeKind int

const (
	EdgeRequires EdgeKind = iota
	EdgeWants
)

// String returns the canonical name of the edge kind.
func (k EdgeKind) String() string { return "" }

// ViolationKind classifies one graph problem.
type ViolationKind int

const (
	ViolationStrongCycle ViolationKind = iota
	ViolationWeakCycleBroken
	ViolationCriticalDependency
)

// String returns the canonical name of the violation kind.
func (k ViolationKind) String() string { return "" }

// UnitSpec is one unit registered with the orchestrator.
type UnitSpec struct {
	Name        string
	Critical    bool
	Description string
}

// Edge is one directed dependency between two units.
type Edge struct {
	From string
	To   string
	Kind EdgeKind
}

// Violation is one problem found while validating the graph.
type Violation struct {
	Unit   string
	Kind   ViolationKind
	Detail string
}

// UnitPolicy carries the graph limits.
type UnitPolicy struct {
	MaxUnits int
	MaxEdges int
}

// UnitStats counts graph activity.
type UnitStats struct {
	Units       int
	Edges       int
	WeakBroken  int
	Rejects     uint64
	Validations uint64
}

// UnitDependencyGuard validates and orders unit dependencies.
type UnitDependencyGuard struct {
	cfg UnitPolicy
}

// NewUnitDependencyGuard builds a guard with the given policy.
func NewUnitDependencyGuard(cfg UnitPolicy) *UnitDependencyGuard {
	return &UnitDependencyGuard{cfg: cfg}
}

// AddUnit registers one unit.
func (g *UnitDependencyGuard) AddUnit(unit UnitSpec) error { return errNotImplemented }

// AddEdge registers one dependency edge.
func (g *UnitDependencyGuard) AddEdge(from, to string, kind EdgeKind) error {
	return errNotImplemented
}

// Validate checks the graph and reports violations.
func (g *UnitDependencyGuard) Validate() ([]Violation, error) { return nil, errNotImplemented }

// StartPlan returns the units in safe start order.
func (g *UnitDependencyGuard) StartPlan() ([]string, error) { return nil, errNotImplemented }

// StopPlan returns the units to stop for the given unit, dependents first.
func (g *UnitDependencyGuard) StopPlan(unit string) ([]string, error) { return nil, errNotImplemented }

// Units returns the registered unit names sorted ascending.
func (g *UnitDependencyGuard) Units() []string { return nil }

// Edges returns a copy of the active edges in registration order.
func (g *UnitDependencyGuard) Edges() []Edge { return nil }

// Snapshot serialises units, edges and counters.
func (g *UnitDependencyGuard) Snapshot() ([]byte, error) { return nil, errNotImplemented }

// Restore loads a previously captured state.
func (g *UnitDependencyGuard) Restore(data []byte) error { return errNotImplemented }

// Stats returns a copy of the counters.
func (g *UnitDependencyGuard) Stats() UnitStats { return UnitStats{} }

package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the planner.
var (
	ErrBadPlan            = errors.New("current capability set is empty")
	ErrNothingToDo        = errors.New("no capability needs to be dropped")
	ErrCapUnknownTarget   = errors.New("target capability missing from the current set")
	ErrCapLocked          = errors.New("capability is locked")
	ErrDependencyConflict = errors.New("kept capability depends on a dropped capability")
	ErrDependencyCycle    = errors.New("capability dependency cycle")
	ErrBatchLimit         = errors.New("batch count exceeds the limit")
	ErrBatchUnknown       = errors.New("batch unknown")
	ErrBatchOutOfOrder    = errors.New("batch is not the next one")
	ErrBatchActive        = errors.New("another batch is in progress")
	ErrBatchNotActive     = errors.New("batch is not in progress")
	ErrBatchClosed        = errors.New("batch is already closed")
	ErrObservationFailed  = errors.New("privilege failure observed inside the window")
	ErrWindowShort        = errors.New("observation window is not complete")
	ErrSignalOutOfOrder   = errors.New("signal time moved backwards")
	ErrStateInvalid       = errors.New("state invalid")
)

// Stage is the planning lifecycle position.
type Stage string

// Planner stages.
const (
	StageIdle       Stage = "idle"
	StagePlanned    Stage = "planned"
	StageObserving  Stage = "observing"
	StageCommitted  Stage = "committed"
	StageRolledBack Stage = "rolled_back"
)

// CapSet is an immutable set of container capability names.
type CapSet struct {
	names []string
}

// NewCapSet builds a set from the given capability names.
func NewCapSet(names ...string) CapSet { return CapSet{} }

// Has reports whether the capability is present.
func (c CapSet) Has(name string) bool { return false }

// Names returns the capability names in ascending order.
func (c CapSet) Names() []string { return nil }

// Len reports how many capabilities the set holds.
func (c CapSet) Len() int { return 0 }

// CapBatch is one step of the convergence plan.
type CapBatch struct {
	ID        string
	Index     int
	Drop      []string
	Remaining int
}

// Signal is one observation inside the window of a batch.
type Signal struct {
	At               time.Time
	PrivilegeFailure bool
	Restart          bool
	Note             string
}

// Config bounds the plan and describes capability dependencies.
type Config struct {
	MaxDropPerBatch int
	ObserveWindow   time.Duration
	MaxBatches      int
	Locked          []string
	DependsOn       map[string][]string
}

// State is the portable form of the planner.
type State struct {
	Stage         Stage
	Current       []string
	Batches       []CapBatch
	Active        string
	Snapshot      []string
	Window        time.Duration
	WindowStarted bool
	Failures      int
	Signals       []Signal
}

// Planner turns a container from its current capability set to a target set.
type Planner struct {
	cfg Config
	mu  sync.Mutex
}

// NewPlanner creates an idle planner.
func NewPlanner(cfg Config) *Planner { return &Planner{cfg: cfg} }

// Plan splits the removals between cur and target into ordered batches.
func (p *Planner) Plan(cur, target CapSet) ([]CapBatch, error) {
	return nil, errNotImplemented
}

// Begin starts the observation window of one batch.
func (p *Planner) Begin(batchID string) error { return errNotImplemented }

// Observe records one signal inside the window of the active batch.
func (p *Planner) Observe(batchID string, sig Signal) error { return errNotImplemented }

// Commit applies the active batch once its window is clean and complete.
func (p *Planner) Commit(batchID string) (CapSet, error) {
	return CapSet{}, errNotImplemented
}

// Rollback restores the capability set captured before the batch.
func (p *Planner) Rollback(batchID string) error { return errNotImplemented }

// Window reports how long the active batch has been observed.
func (p *Planner) Window(batchID string) (time.Duration, bool) { return 0, false }

// Status reports the stage and the current capability set.
func (p *Planner) Status() (Stage, CapSet) { return StageIdle, CapSet{} }

// Batches lists the planned batches in order.
func (p *Planner) Batches() []CapBatch { return nil }

// Signals lists the signals recorded for one batch.
func (p *Planner) Signals(batchID string) []Signal { return nil }

// Snapshot captures the whole planner state.
func (p *Planner) Snapshot() State { return State{} }

// Restore replaces the planner state with a snapshot.
func (p *Planner) Restore(s State) error { return errNotImplemented }

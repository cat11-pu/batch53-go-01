package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrEmptyUnit       = errors.New("empty unit name")
	ErrEmptyDeclare    = errors.New("declaration has no entries")
	ErrInvalidInterval = errors.New("invalid interval")
	ErrDuplicateUnit   = errors.New("duplicate unit in declaration")
	ErrUnitLimit       = errors.New("declared unit limit reached")
	ErrTooManyUnits    = errors.New("tracked unit limit reached")
	ErrRunOutOfOrder   = errors.New("run observed out of order")
	ErrUnknownUnit     = errors.New("unknown unit")
	ErrRevMismatch     = errors.New("revision mismatch")
	ErrNoDrift         = errors.New("no drift recorded for unit")
	ErrStateInvalid    = errors.New("detector state invalid")
)

// DriftKind names the three drift categories.
type DriftKind string

// Drift kinds reported by Evaluate.
const (
	KindMissed    DriftKind = "missed"
	KindFrequency DriftKind = "frequency"
	KindGhost     DriftKind = "ghost"
)

// Severity grades one drift.
type Severity string

// Severity bands used by Classify.
const (
	SeverityNone   Severity = "none"
	SeverityLow    Severity = "low"
	SeverityMedium Severity = "medium"
	SeverityHigh   Severity = "high"
)

// Config bounds the detector.
type Config struct {
	MaxUnits      int
	MaxRuns       int
	MissCycles    int
	FreqWindow    int
	FreqTolerance float64
}

// CronEntry is one declared timer unit.
type CronEntry struct {
	Unit     string
	Interval time.Duration
	Grace    time.Duration
}

// Drift is one finding produced by Evaluate.
type Drift struct {
	Unit     string
	Kind     DriftKind
	Severity Severity
	Expected time.Duration
	Observed time.Duration
	Missed   int
}

// UnitRuns is the retained run history of one unit.
type UnitRuns struct {
	Unit string
	At   []time.Time
}

// DetectorState is the portable form of the detector.
type DetectorState struct {
	Rev     uint64
	Active  []CronEntry
	Pending []CronEntry
	Runs    []UnitRuns
	Acked   []string
}

// Detector compares declared timers with observed runs.
type Detector struct {
	cfg Config
}

// NewDetector creates a detector.
func NewDetector(cfg Config) *Detector { return &Detector{cfg: cfg} }

// Declare stages a declaration set and reports its revision.
func (det *Detector) Declare(entries []CronEntry) (uint64, error) { return 0, errNotImplemented }

// ObserveRun records one observed execution of a unit.
func (det *Detector) ObserveRun(unit string, at time.Time) error { return errNotImplemented }

// Evaluate reports drifts against the active declaration.
func (det *Detector) Evaluate(now time.Time) []Drift { return nil }

// Classify grades one drift.
func (det *Detector) Classify(d Drift) Severity { return SeverityNone }

// Ack acknowledges the current drift of a unit at a revision.
func (det *Detector) Ack(unit string, rev uint64) error { return errNotImplemented }

// Runs returns up to n most recent runs of a unit in time order.
func (det *Detector) Runs(unit string, n int) []time.Time { return nil }

// Ghosts lists observed units that are absent from the declaration.
func (det *Detector) Ghosts() []string { return nil }

// ActiveRev reports the revision currently in force.
func (det *Detector) ActiveRev() uint64 { return 0 }

// Interval reports the declared interval of a unit.
func (det *Detector) Interval(unit string) (time.Duration, error) { return 0, errNotImplemented }

// Declared lists the entries currently in force.
func (det *Detector) Declared() []CronEntry { return nil }

// Snapshot returns a portable copy of the detector state.
func (det *Detector) Snapshot() (DetectorState, error) { return DetectorState{}, errNotImplemented }

// Restore replaces the detector state with a snapshot.
func (det *Detector) Restore(s DetectorState) error { return errNotImplemented }

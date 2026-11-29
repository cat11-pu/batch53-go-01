package task

import (
	"errors"
	"math"
	"sort"
	"sync"
	"time"
)

var (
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

type ackState struct {
	all    bool
	levels map[Severity]struct{}
}

// Detector compares declared timers with observed runs.
type Detector struct {
	mu sync.RWMutex

	cfg Config

	rev        uint64
	active     []CronEntry
	activeByID map[string]CronEntry
	pending    []CronEntry
	pendingRev uint64
	runs       map[string][]time.Time
	acked      map[string]ackState
	lastDrifts map[string][]Drift
}

// NewDetector creates a detector.
func NewDetector(cfg Config) *Detector {
	return &Detector{
		cfg:        cfg,
		activeByID: make(map[string]CronEntry),
		runs:       make(map[string][]time.Time),
		acked:      make(map[string]ackState),
		lastDrifts: make(map[string][]Drift),
	}
}

// Declare stages a declaration set and reports its revision.
func (det *Detector) Declare(entries []CronEntry) (uint64, error) {
	if len(entries) == 0 {
		return 0, ErrEmptyDeclare
	}

	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.Unit == "" {
			return 0, ErrEmptyUnit
		}
		if entry.Interval <= 0 {
			return 0, ErrInvalidInterval
		}
		if _, ok := seen[entry.Unit]; ok {
			return 0, ErrDuplicateUnit
		}
		seen[entry.Unit] = struct{}{}
	}
	if det.cfg.MaxUnits > 0 && len(entries) > det.cfg.MaxUnits {
		return 0, ErrUnitLimit
	}

	det.mu.Lock()
	defer det.mu.Unlock()

	rev := det.rev + 1
	det.pending = cloneEntries(entries)
	det.pendingRev = rev
	return rev, nil
}

// ObserveRun records one observed execution of a unit.
func (det *Detector) ObserveRun(unit string, at time.Time) error {
	det.mu.Lock()
	defer det.mu.Unlock()

	runs := det.runs[unit]
	for _, previous := range runs {
		if previous.Equal(at) {
			return nil
		}
	}
	if len(runs) > 0 && !at.After(runs[len(runs)-1]) {
		return ErrRunOutOfOrder
	}

	runs = append(runs, at)
	if det.cfg.MaxRuns > 0 && len(runs) > det.cfg.MaxRuns {
		trimmed := make([]time.Time, det.cfg.MaxRuns)
		copy(trimmed, runs[len(runs)-det.cfg.MaxRuns:])
		runs = trimmed
	}
	det.runs[unit] = runs

	delete(det.acked, unit)
	delete(det.lastDrifts, unit)
	return nil
}

// Evaluate reports drifts against the active declaration.
func (det *Detector) Evaluate(now time.Time) []Drift {
	det.mu.Lock()
	defer det.mu.Unlock()

	det.activatePendingLocked()
	det.lastDrifts = make(map[string][]Drift)
	if det.rev == 0 {
		return nil
	}

	found := make([]Drift, 0)
	for _, entry := range det.active {
		runs := det.runs[entry.Unit]

		if len(runs) > 0 {
			elapsed := now.Sub(runs[len(runs)-1])
			cycles := det.cfg.MissCycles
			if cycles < 0 {
				cycles = 0
			}
			allowed := time.Duration(cycles)*entry.Interval + entry.Grace
			if elapsed > allowed {
				missed := int((elapsed - allowed) / entry.Interval)
				if missed < 1 {
					missed = 1
				}
				drift := Drift{
					Unit:     entry.Unit,
					Kind:     KindMissed,
					Expected: entry.Interval,
					Missed:   missed,
				}
				drift.Severity = det.Classify(drift)
				found = append(found, drift)
			}
		}

		window := det.cfg.FreqWindow
		if window > 0 && len(runs) >= window+1 {
			intervals := make([]time.Duration, window)
			start := len(runs) - window - 1
			for i := 0; i < window; i++ {
				intervals[i] = runs[start+i+1].Sub(runs[start+i])
			}
			observed := medianDuration(intervals)
			deviation := math.Abs(float64(observed-entry.Interval)) / float64(entry.Interval)
			if deviation > det.cfg.FreqTolerance {
				drift := Drift{
					Unit:     entry.Unit,
					Kind:     KindFrequency,
					Expected: entry.Interval,
					Observed: observed,
				}
				drift.Severity = det.Classify(drift)
				found = append(found, drift)
			}
		}
	}

	for unit := range det.runs {
		if _, ok := det.activeByID[unit]; ok {
			continue
		}
		found = append(found, Drift{
			Unit:     unit,
			Kind:     KindGhost,
			Severity: SeverityHigh,
		})
	}

	reported := make([]Drift, 0, len(found))
	for _, drift := range found {
		if det.isAckedLocked(drift.Unit, drift.Severity) {
			continue
		}
		reported = append(reported, drift)
		det.lastDrifts[drift.Unit] = append(det.lastDrifts[drift.Unit], drift)
	}

	sort.Slice(reported, func(i, j int) bool {
		if reported[i].Unit != reported[j].Unit {
			return reported[i].Unit < reported[j].Unit
		}
		return reported[i].Kind < reported[j].Kind
	})
	return reported
}

// Classify grades one drift.
func (det *Detector) Classify(d Drift) Severity {
	switch d.Kind {
	case KindMissed:
		if d.Missed >= 2 {
			return SeverityHigh
		}
		return SeverityMedium
	case KindFrequency:
		if d.Expected <= 0 {
			return SeverityNone
		}
		deviation := math.Abs(float64(d.Observed-d.Expected)) / float64(d.Expected)
		switch {
		case deviation <= 2*det.cfg.FreqTolerance:
			return SeverityLow
		case deviation <= 4*det.cfg.FreqTolerance:
			return SeverityMedium
		default:
			return SeverityHigh
		}
	case KindGhost:
		return SeverityHigh
	default:
		return SeverityNone
	}
}

// Ack acknowledges the current drift of a unit at a revision.
func (det *Detector) Ack(unit string, rev uint64) error {
	det.mu.Lock()
	defer det.mu.Unlock()

	if rev != det.rev {
		return ErrRevMismatch
	}
	drifts := det.lastDrifts[unit]
	if len(drifts) == 0 {
		return ErrNoDrift
	}

	ack := det.acked[unit]
	if ack.levels == nil {
		ack.levels = make(map[Severity]struct{})
	}
	for _, drift := range drifts {
		ack.levels[drift.Severity] = struct{}{}
	}
	det.acked[unit] = ack
	return nil
}

// Runs returns up to n most recent runs of a unit in time order.
func (det *Detector) Runs(unit string, n int) []time.Time {
	if n <= 0 {
		return nil
	}

	det.mu.RLock()
	defer det.mu.RUnlock()

	runs := det.runs[unit]
	if len(runs) == 0 {
		return nil
	}
	if n > len(runs) {
		n = len(runs)
	}
	out := make([]time.Time, n)
	copy(out, runs[len(runs)-n:])
	return out
}

// Ghosts lists observed units that are absent from the declaration.
func (det *Detector) Ghosts() []string {
	det.mu.RLock()
	defer det.mu.RUnlock()

	if det.rev == 0 {
		return nil
	}
	ghosts := make([]string, 0)
	for unit := range det.runs {
		if _, ok := det.activeByID[unit]; !ok {
			ghosts = append(ghosts, unit)
		}
	}
	sort.Strings(ghosts)
	return ghosts
}

// ActiveRev reports the revision currently in force.
func (det *Detector) ActiveRev() uint64 {
	det.mu.RLock()
	defer det.mu.RUnlock()
	return det.rev
}

// Interval reports the declared interval of a unit.
func (det *Detector) Interval(unit string) (time.Duration, error) {
	det.mu.RLock()
	defer det.mu.RUnlock()

	entry, ok := det.activeByID[unit]
	if !ok {
		return 0, ErrUnknownUnit
	}
	return entry.Interval, nil
}

// Declared lists the entries currently in force.
func (det *Detector) Declared() []CronEntry {
	det.mu.RLock()
	defer det.mu.RUnlock()

	out := cloneEntries(det.active)
	sort.Slice(out, func(i, j int) bool { return out[i].Unit < out[j].Unit })
	return out
}

// Snapshot returns a portable copy of the detector state.
func (det *Detector) Snapshot() (DetectorState, error) {
	det.mu.RLock()
	defer det.mu.RUnlock()

	state := DetectorState{
		Rev:     det.rev,
		Active:  cloneEntries(det.active),
		Pending: cloneEntries(det.pending),
		Runs:    make([]UnitRuns, 0, len(det.runs)),
		Acked:   make([]string, 0, len(det.acked)),
	}

	units := make([]string, 0, len(det.runs))
	for unit := range det.runs {
		units = append(units, unit)
	}
	sort.Strings(units)
	for _, unit := range units {
		state.Runs = append(state.Runs, UnitRuns{
			Unit: unit,
			At:   append([]time.Time(nil), det.runs[unit]...),
		})
	}

	for unit := range det.acked {
		state.Acked = append(state.Acked, unit)
	}
	sort.Strings(state.Acked)
	return state, nil
}

// Restore replaces the detector state with a snapshot.
func (det *Detector) Restore(s DetectorState) error {
	det.mu.Lock()
	defer det.mu.Unlock()

	if s.Rev < det.rev || !validEntries(s.Active) || !validEntries(s.Pending) {
		return ErrStateInvalid
	}

	seenUnits := make(map[string]struct{}, len(s.Runs))
	for _, unitRuns := range s.Runs {
		if _, ok := seenUnits[unitRuns.Unit]; ok {
			return ErrStateInvalid
		}
		seenUnits[unitRuns.Unit] = struct{}{}
		for i := 1; i < len(unitRuns.At); i++ {
			if !unitRuns.At[i].After(unitRuns.At[i-1]) {
				return ErrStateInvalid
			}
		}
	}
	if len(s.Pending) > 0 && s.Rev == ^uint64(0) {
		return ErrStateInvalid
	}

	active := cloneEntries(s.Active)
	sort.Slice(active, func(i, j int) bool { return active[i].Unit < active[j].Unit })
	activeByID := make(map[string]CronEntry, len(active))
	for _, entry := range active {
		activeByID[entry.Unit] = entry
	}

	pending := cloneEntries(s.Pending)
	if len(pending) == 0 {
		pending = nil
	}
	var pendingRev uint64
	if pending != nil {
		pendingRev = s.Rev + 1
	}

	runs := make(map[string][]time.Time, len(s.Runs))
	for _, unitRuns := range s.Runs {
		runs[unitRuns.Unit] = append([]time.Time(nil), unitRuns.At...)
	}

	acked := make(map[string]ackState, len(s.Acked))
	for _, unit := range s.Acked {
		acked[unit] = ackState{all: true}
	}

	det.rev = s.Rev
	det.active = active
	det.activeByID = activeByID
	det.pending = pending
	det.pendingRev = pendingRev
	det.runs = runs
	det.acked = acked
	det.lastDrifts = make(map[string][]Drift)
	return nil
}

func (det *Detector) activatePendingLocked() {
	if len(det.pending) == 0 {
		return
	}

	det.active = cloneEntries(det.pending)
	sort.Slice(det.active, func(i, j int) bool { return det.active[i].Unit < det.active[j].Unit })
	det.activeByID = make(map[string]CronEntry, len(det.active))
	for _, entry := range det.active {
		det.activeByID[entry.Unit] = entry
	}
	det.rev = det.pendingRev
	det.pending = nil
	det.pendingRev = 0

	det.acked = make(map[string]ackState)
	det.lastDrifts = make(map[string][]Drift)
}

func (det *Detector) isAckedLocked(unit string, severity Severity) bool {
	ack, ok := det.acked[unit]
	if !ok {
		return false
	}
	if ack.all {
		return true
	}
	_, ok = ack.levels[severity]
	return ok
}

func cloneEntries(entries []CronEntry) []CronEntry {
	if entries == nil {
		return nil
	}
	out := make([]CronEntry, len(entries))
	copy(out, entries)
	return out
}

func validEntries(entries []CronEntry) bool {
	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.Unit == "" || entry.Interval <= 0 {
			return false
		}
		if _, ok := seen[entry.Unit]; ok {
			return false
		}
		seen[entry.Unit] = struct{}{}
	}
	return true
}

func medianDuration(values []time.Duration) time.Duration {
	sorted := append([]time.Duration(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })

	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	return sorted[middle-1] + (sorted[middle]-sorted[middle-1])/2
}

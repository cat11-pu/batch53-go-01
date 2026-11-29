package task

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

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
func NewCapSet(names ...string) CapSet {
	seen := make(map[string]struct{}, len(names))
	unique := make([]string, 0, len(names))
	for _, name := range names {
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		unique = append(unique, name)
	}
	sort.Strings(unique)
	return CapSet{names: unique}
}

// Has reports whether the capability is present.
func (c CapSet) Has(name string) bool {
	index := sort.SearchStrings(c.names, name)
	return index < len(c.names) && c.names[index] == name
}

// Names returns the capability names in ascending order.
func (c CapSet) Names() []string {
	return append([]string(nil), c.names...)
}

// Len reports how many capabilities the set holds.
func (c CapSet) Len() int {
	return len(c.names)
}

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

	stage         Stage
	current       CapSet
	batches       []CapBatch
	active        string
	snapshot      CapSet
	window        time.Duration
	windowStarted bool
	windowAnchor  bool
	windowStart   time.Time
	failures      int
	signals       map[string][]Signal
	next          int
	rolledBack    map[string]bool
}

// NewPlanner creates an idle planner.
func NewPlanner(cfg Config) *Planner {
	cfg.Locked = append([]string(nil), cfg.Locked...)
	if cfg.DependsOn != nil {
		deps := make(map[string][]string, len(cfg.DependsOn))
		for capability, dependencies := range cfg.DependsOn {
			deps[capability] = append([]string(nil), dependencies...)
		}
		cfg.DependsOn = deps
	}
	return &Planner{
		cfg:        cfg,
		stage:      StageIdle,
		signals:    make(map[string][]Signal),
		rolledBack: make(map[string]bool),
	}
}

// Plan splits the removals between cur and target into ordered batches.
func (p *Planner) Plan(cur, target CapSet) ([]CapBatch, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.active != "" {
		return nil, ErrBatchActive
	}
	if cur.Len() == 0 {
		return nil, ErrBadPlan
	}
	for _, name := range target.Names() {
		if !cur.Has(name) {
			return nil, ErrCapUnknownTarget
		}
	}

	drop := make([]string, 0, cur.Len()-target.Len())
	dropSet := make(map[string]bool, cur.Len()-target.Len())
	for _, name := range cur.Names() {
		if target.Has(name) {
			continue
		}
		drop = append(drop, name)
		dropSet[name] = true
	}
	if len(drop) == 0 {
		return nil, ErrNothingToDo
	}

	locked := make(map[string]bool, len(p.cfg.Locked))
	for _, name := range p.cfg.Locked {
		locked[name] = true
	}
	for _, name := range drop {
		if locked[name] {
			return nil, ErrCapLocked
		}
	}

	for _, name := range cur.Names() {
		if dropSet[name] {
			continue
		}
		for _, dependency := range p.cfg.DependsOn[name] {
			if dropSet[dependency] {
				return nil, ErrDependencyConflict
			}
		}
	}
	if hasDependencyCycle(p.cfg.DependsOn, cur) {
		return nil, ErrDependencyCycle
	}

	batches, err := p.buildBatches(drop)
	if err != nil {
		return nil, err
	}
	if len(batches) > p.cfg.MaxBatches {
		return nil, ErrBatchLimit
	}

	p.stage = StagePlanned
	p.current = cur
	p.batches = cloneBatches(batches)
	p.active = ""
	p.snapshot = CapSet{}
	p.window = 0
	p.windowStarted = false
	p.windowAnchor = false
	p.windowStart = time.Time{}
	p.failures = 0
	p.signals = make(map[string][]Signal)
	p.next = 0
	p.rolledBack = make(map[string]bool)

	return cloneBatches(p.batches), nil
}

func (p *Planner) buildBatches(drop []string) ([]CapBatch, error) {
	dropSet := make(map[string]bool, len(drop))
	for _, name := range drop {
		dropSet[name] = true
	}

	incoming := make(map[string]int, len(drop))
	dependencies := make(map[string][]string, len(drop))
	for _, name := range drop {
		incoming[name] = 0
		seen := make(map[string]bool)
		for _, dependency := range p.cfg.DependsOn[name] {
			if !dropSet[dependency] || seen[dependency] {
				continue
			}
			seen[dependency] = true
			dependencies[name] = append(dependencies[name], dependency)
			incoming[dependency]++
		}
		sort.Strings(dependencies[name])
	}

	ready := make([]string, 0, len(drop))
	for name, count := range incoming {
		if count == 0 {
			ready = append(ready, name)
		}
	}
	sort.Strings(ready)

	levels := make(map[string]int, len(drop))
	processed := 0
	for len(ready) > 0 {
		name := ready[0]
		ready = ready[1:]
		processed++

		for _, dependency := range dependencies[name] {
			if levels[dependency] < levels[name]+1 {
				levels[dependency] = levels[name] + 1
			}
			incoming[dependency]--
			if incoming[dependency] == 0 {
				ready = append(ready, dependency)
				sort.Strings(ready)
			}
		}
	}
	if processed != len(drop) {
		return nil, ErrDependencyCycle
	}

	maxLevel := 0
	byLevel := make(map[int][]string)
	for _, name := range drop {
		level := levels[name]
		byLevel[level] = append(byLevel[level], name)
		if level > maxLevel {
			maxLevel = level
		}
	}

	maxDrop := p.cfg.MaxDropPerBatch
	if maxDrop <= 0 {
		maxDrop = 1
	}

	remaining := len(drop)
	batches := make([]CapBatch, 0)
	for level := 0; level <= maxLevel; level++ {
		names := byLevel[level]
		sort.Strings(names)
		for start := 0; start < len(names); start += maxDrop {
			end := start + maxDrop
			if end > len(names) {
				end = len(names)
			}
			part := append([]string(nil), names[start:end]...)
			remaining -= len(part)
			index := len(batches) + 1
			batches = append(batches, CapBatch{
				ID:        fmt.Sprintf("b%02d", index),
				Index:     index,
				Drop:      part,
				Remaining: remaining,
			})
		}
	}
	return batches, nil
}

func hasDependencyCycle(dependencies map[string][]string, cur CapSet) bool {
	nodes := make(map[string]bool)
	for _, name := range cur.Names() {
		nodes[name] = true
	}
	for capability, values := range dependencies {
		nodes[capability] = true
		for _, value := range values {
			nodes[value] = true
		}
	}

	names := make([]string, 0, len(nodes))
	for name := range nodes {
		names = append(names, name)
	}
	sort.Strings(names)

	incoming := make(map[string]int, len(names))
	edges := make(map[string][]string, len(names))
	for _, name := range names {
		seen := make(map[string]bool)
		for _, dependency := range dependencies[name] {
			if seen[dependency] {
				continue
			}
			seen[dependency] = true
			edges[name] = append(edges[name], dependency)
			incoming[dependency]++
		}
	}

	ready := make([]string, 0, len(names))
	for _, name := range names {
		if incoming[name] == 0 {
			ready = append(ready, name)
		}
	}

	processed := 0
	for len(ready) > 0 {
		name := ready[0]
		ready = ready[1:]
		processed++
		for _, dependency := range edges[name] {
			incoming[dependency]--
			if incoming[dependency] == 0 {
				ready = append(ready, dependency)
			}
		}
	}
	return processed != len(names)
}

// Begin starts the observation window of one batch.
func (p *Planner) Begin(batchID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	index, ok := p.batchIndex(batchID)
	if !ok {
		return ErrBatchUnknown
	}
	if p.active != "" {
		if p.active == batchID {
			return nil
		}
		return ErrBatchActive
	}
	if index < p.next {
		return ErrBatchClosed
	}
	if index > p.next {
		return ErrBatchOutOfOrder
	}

	p.snapshot = p.current
	p.active = batchID
	p.stage = StageObserving
	p.window = 0
	p.windowStarted = false
	p.windowAnchor = false
	p.windowStart = time.Time{}
	p.failures = 0
	delete(p.signals, batchID)
	delete(p.rolledBack, batchID)
	return nil
}

// Observe records one signal inside the window of the active batch.
func (p *Planner) Observe(batchID string, sig Signal) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if _, ok := p.batchIndex(batchID); !ok {
		return ErrBatchUnknown
	}
	if p.active != batchID {
		return ErrBatchNotActive
	}
	if p.signals == nil {
		p.signals = make(map[string][]Signal)
	}
	recorded := p.signals[batchID]
	if len(recorded) > 0 && sig.At.Before(recorded[len(recorded)-1].At) {
		return ErrSignalOutOfOrder
	}

	p.signals[batchID] = append(recorded, sig)
	if sig.Restart {
		p.window = 0
		p.windowStarted = true
		p.windowAnchor = true
		p.windowStart = sig.At
		p.failures = 0
	} else if !p.windowStarted {
		p.window = 0
		p.windowStarted = true
		p.windowAnchor = true
		p.windowStart = sig.At
	} else if !p.windowAnchor {
		p.windowStart = sig.At.Add(-p.window)
		p.windowAnchor = true
		p.window = sig.At.Sub(p.windowStart)
	} else {
		p.window = sig.At.Sub(p.windowStart)
	}
	if sig.PrivilegeFailure {
		p.failures++
	}
	return nil
}

// Commit applies the active batch once its window is clean and complete.
func (p *Planner) Commit(batchID string) (CapSet, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	index, ok := p.batchIndex(batchID)
	if !ok {
		return CapSet{}, ErrBatchUnknown
	}
	if p.active == batchID {
		if !p.windowStarted || p.window < p.cfg.ObserveWindow {
			return CapSet{}, ErrWindowShort
		}
		if p.failures != 0 {
			return CapSet{}, ErrObservationFailed
		}

		p.current = dropCapabilities(p.current, p.batches[index].Drop)
		p.active = ""
		p.stage = StageCommitted
		p.next = index + 1
		delete(p.rolledBack, batchID)
		return p.current, nil
	}
	if index < p.next {
		return p.committedResult(index), nil
	}
	if p.rolledBack[batchID] {
		return CapSet{}, ErrBatchClosed
	}
	return CapSet{}, ErrBatchNotActive
}

// Rollback restores the capability set captured before the batch.
func (p *Planner) Rollback(batchID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	index, ok := p.batchIndex(batchID)
	if !ok {
		return ErrBatchUnknown
	}
	if p.active == batchID {
		p.current = p.snapshot
		p.active = ""
		p.stage = StageRolledBack
		p.next = index
		if p.rolledBack == nil {
			p.rolledBack = make(map[string]bool)
		}
		p.rolledBack[batchID] = true
		return nil
	}
	if p.rolledBack[batchID] {
		return nil
	}
	if index < p.next {
		return ErrBatchClosed
	}
	return ErrBatchNotActive
}

func (p *Planner) committedResult(index int) CapSet {
	names := p.current.Names()
	for i := index + 1; i < p.next && i < len(p.batches); i++ {
		names = append(names, p.batches[i].Drop...)
	}
	return NewCapSet(names...)
}

// Window reports how long the active batch has been observed.
func (p *Planner) Window(batchID string) (time.Duration, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.active != batchID || !p.windowStarted {
		return 0, false
	}
	return p.window, true
}

// Status reports the stage and the current capability set.
func (p *Planner) Status() (Stage, CapSet) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stage, p.current
}

// Batches lists the planned batches in order.
func (p *Planner) Batches() []CapBatch {
	p.mu.Lock()
	defer p.mu.Unlock()
	return cloneBatches(p.batches)
}

// Signals lists the signals recorded for one batch.
func (p *Planner) Signals(batchID string) []Signal {
	p.mu.Lock()
	defer p.mu.Unlock()

	if _, ok := p.batchIndex(batchID); !ok {
		return nil
	}
	return cloneSignals(p.signals[batchID])
}

// Snapshot captures the whole planner state.
func (p *Planner) Snapshot() State {
	p.mu.Lock()
	defer p.mu.Unlock()

	signalBatch := p.signalBatch()
	return State{
		Stage:         p.stage,
		Current:       p.current.Names(),
		Batches:       cloneBatches(p.batches),
		Active:        p.active,
		Snapshot:      p.snapshot.Names(),
		Window:        p.window,
		WindowStarted: p.windowStarted,
		Failures:      p.failures,
		Signals:       cloneSignals(p.signals[signalBatch]),
	}
}

func (p *Planner) signalBatch() string {
	if p.active != "" {
		return p.active
	}
	switch p.stage {
	case StageCommitted:
		if p.next > 0 && p.next <= len(p.batches) {
			return p.batches[p.next-1].ID
		}
	case StageRolledBack:
		if p.next >= 0 && p.next < len(p.batches) {
			return p.batches[p.next].ID
		}
	}
	return ""
}

// Restore replaces the planner state with a snapshot.
func (p *Planner) Restore(s State) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !validStage(s.Stage) || s.Failures < 0 || s.Window < 0 || (!s.WindowStarted && s.Window != 0) {
		return ErrStateInvalid
	}
	batches := cloneBatches(s.Batches)
	if s.Active != "" {
		found := false
		for _, batch := range batches {
			if batch.ID == s.Active {
				found = true
				break
			}
		}
		if !found {
			return ErrStateInvalid
		}
	}

	p.stage = s.Stage
	p.current = NewCapSet(s.Current...)
	p.batches = batches
	p.active = s.Active
	p.snapshot = NewCapSet(s.Snapshot...)
	p.window = s.Window
	p.windowStarted = s.WindowStarted
	p.failures = s.Failures
	p.signals = make(map[string][]Signal)
	p.rolledBack = make(map[string]bool)
	p.windowStart = time.Time{}
	p.windowAnchor = false

	if p.active != "" {
		index, _ := p.batchIndex(p.active)
		p.next = index
	} else {
		p.next = inferNext(p.current, p.batches)
	}

	signalBatch := p.signalBatch()
	p.signals[signalBatch] = cloneSignals(s.Signals)
	if p.windowStarted && len(s.Signals) > 0 {
		last := s.Signals[len(s.Signals)-1].At
		p.windowStart = last.Add(-p.window)
		p.windowAnchor = true
	}
	if s.Stage == StageRolledBack && p.active == "" && p.next < len(p.batches) {
		p.rolledBack[p.batches[p.next].ID] = true
	}
	return nil
}

func validStage(stage Stage) bool {
	switch stage {
	case StageIdle, StagePlanned, StageObserving, StageCommitted, StageRolledBack:
		return true
	default:
		return false
	}
}

func inferNext(current CapSet, batches []CapBatch) int {
	for committed := 0; committed <= len(batches); committed++ {
		matches := true
		for i := 0; i < committed && matches; i++ {
			for _, name := range batches[i].Drop {
				if current.Has(name) {
					matches = false
					break
				}
			}
		}
		for i := committed; i < len(batches) && matches; i++ {
			for _, name := range batches[i].Drop {
				if !current.Has(name) {
					matches = false
					break
				}
			}
		}
		if matches {
			return committed
		}
	}
	return 0
}

func (p *Planner) batchIndex(batchID string) (int, bool) {
	for index, batch := range p.batches {
		if batch.ID == batchID {
			return index, true
		}
	}
	return 0, false
}

func dropCapabilities(current CapSet, drop []string) CapSet {
	dropped := make(map[string]bool, len(drop))
	for _, name := range drop {
		dropped[name] = true
	}
	names := make([]string, 0, current.Len())
	for _, name := range current.Names() {
		if !dropped[name] {
			names = append(names, name)
		}
	}
	return NewCapSet(names...)
}

func cloneBatches(batches []CapBatch) []CapBatch {
	if len(batches) == 0 {
		return nil
	}
	cloned := make([]CapBatch, len(batches))
	for index, batch := range batches {
		cloned[index] = batch
		cloned[index].Drop = append([]string(nil), batch.Drop...)
	}
	return cloned
}

func cloneSignals(signals []Signal) []Signal {
	return append([]Signal(nil), signals...)
}

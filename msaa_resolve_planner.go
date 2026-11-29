// Package task plans the resolve step of multisampled render targets: it
// validates sample counts, schedules one resolve per target and frame, and
// reuses resolved results across passes.
package task

import (
	"errors"
	"sort"
	"sync"
)

// Format is the pixel format of a render target.
type Format int

// Supported target formats.
const (
	FormatRGBA8 Format = iota + 1
	FormatRGBA16F
	FormatDepth32F
)

// Errors reported by the resolve planner.
var (
	ErrBadFormat       = errors.New("target format is unknown")
	ErrSampleMismatch  = errors.New("sample count does not match the format")
	ErrDuplicateTarget = errors.New("target id is already registered")
	ErrUnknownTarget   = errors.New("target is not registered")
	ErrTooManyTargets  = errors.New("target table is full")
	ErrInvalidPass     = errors.New("pass name is invalid")
	ErrFrameOrder      = errors.New("frame id does not advance")
	ErrBadSnapshot     = errors.New("resolve snapshot is invalid")
)

// SampleTarget is one multisampled render target.
type SampleTarget struct {
	ID      uint32
	Samples int
	Format  Format
}

// ResolveCaps bounds one planner.
type ResolveCaps struct {
	MaxTargets          int
	MaxSamples          int
	MaxResolvesPerFrame int
}

// ResolveOp is one scheduled resolve action.
type ResolveOp struct {
	Target   uint32
	Samples  int
	Format   Format
	At       int
	Deferred bool
}

// ResolveSnapshot is an independent copy of the planner state.
type ResolveSnapshot struct {
	Frame     uint64
	Targets   []SampleTarget
	Scheduled map[uint32]int
	Resolved  map[uint32]uint64
}

// ResolveStats reports planner occupancy.
type ResolveStats struct {
	Targets   int
	Scheduled int
	Resolved  int
	Deferred  int
}

// Planner decides when multisampled targets are resolved.
//
// All state transitions are serialised through one mutex so the render
// thread (Plan) and the resource thread (Invalidate, RegisterTarget, ...)
// never observe a half-updated schedule. Passes that only read the raw
// multisampled samples (needResolved == false) are folded into the explicit
// plan: they never emit implicit resolve ops, so explicit op indices stay
// stable. A target written after being resolved is handled by Invalidate,
// which drops the whole target's cached resolve state for the frame.
type Planner struct {
	mu        sync.RWMutex
	caps      ResolveCaps
	frame     uint64
	targets   map[uint32]SampleTarget
	uses      map[string]map[uint32]bool
	scheduled map[uint32]int
	resolved  map[uint32]uint64
}

// deferredAt marks a scheduled resolve that was pushed past the frame's
// explicit resolve budget to the end of the pass list.
const deferredAt = -1

// default caps applied when the caller passes non-positive limits.
const (
	defaultMaxTargets  = 32
	defaultMaxSamples  = 8
	defaultMaxResolves = 16
)

// NewPlanner returns a planner bounded by caps.
func NewPlanner(caps ResolveCaps) *Planner {
	if caps.MaxTargets <= 0 {
		caps.MaxTargets = defaultMaxTargets
	}
	if caps.MaxSamples <= 0 {
		caps.MaxSamples = defaultMaxSamples
	}
	if caps.MaxResolvesPerFrame <= 0 {
		caps.MaxResolvesPerFrame = defaultMaxResolves
	}
	return &Planner{
		caps:      caps,
		targets:   make(map[uint32]SampleTarget),
		uses:      make(map[string]map[uint32]bool),
		scheduled: make(map[uint32]int),
		resolved:  make(map[uint32]uint64),
	}
}

// validateSamples checks the format/sample-count combination against the
// fixed support table and the planner's hard sample cap.
func (p *Planner) validateSamples(samples int, format Format) error {
	var maxForFormat int
	switch format {
	case FormatRGBA8, FormatDepth32F:
		maxForFormat = 4
	case FormatRGBA16F:
		maxForFormat = 8
	default:
		return ErrBadFormat
	}
	if samples <= 0 || samples > maxForFormat || samples&(samples-1) != 0 {
		return ErrSampleMismatch
	}
	if samples > p.caps.MaxSamples {
		return ErrSampleMismatch
	}
	return nil
}

// RegisterTarget registers one multisampled render target.
func (p *Planner) RegisterTarget(id uint32, samples int, format Format) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.validateSamples(samples, format); err != nil {
		return err
	}
	if existing, ok := p.targets[id]; ok {
		if existing.Samples == samples && existing.Format == format {
			return nil
		}
		return ErrDuplicateTarget
	}
	if len(p.targets) >= p.caps.MaxTargets {
		return ErrTooManyTargets
	}
	p.targets[id] = SampleTarget{ID: id, Samples: samples, Format: format}
	return nil
}

// UnregisterTarget removes one render target.
func (p *Planner) UnregisterTarget(id uint32) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.targets[id]; !ok {
		return ErrUnknownTarget
	}
	delete(p.targets, id)
	delete(p.scheduled, id)
	delete(p.resolved, id)
	for pass := range p.uses {
		delete(p.uses[pass], id)
	}
	return nil
}

// Use declares that a pass consumes the target, optionally resolved.
func (p *Planner) Use(target uint32, pass string, needResolved bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if pass == "" {
		return ErrInvalidPass
	}
	if _, ok := p.targets[target]; !ok {
		return ErrUnknownTarget
	}
	needs, ok := p.uses[pass]
	if !ok {
		needs = make(map[uint32]bool)
		p.uses[pass] = needs
	}
	// Once a pass needs the target resolved it keeps needing it; a later
	// unresolved-only declaration must not downgrade the requirement.
	if needResolved {
		needs[target] = true
	} else if _, declared := needs[target]; !declared {
		needs[target] = false
	}
	return nil
}

// Plan returns the resolve actions for one ordered pass list.
func (p *Planner) Plan(passes []string) ([]ResolveOp, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, pass := range passes {
		if pass == "" {
			return nil, ErrInvalidPass
		}
	}
	explicit := 0
	for _, at := range p.scheduled {
		if at >= 0 {
			explicit++
		}
	}
	var ops []ResolveOp
	var deferred []ResolveOp
	for i, pass := range passes {
		needs, ok := p.uses[pass]
		if !ok {
			continue
		}
		var ids []uint32
		for id, wantResolved := range needs {
			if !wantResolved {
				continue
			}
			if _, registered := p.targets[id]; !registered {
				continue
			}
			if _, already := p.scheduled[id]; already {
				continue
			}
			ids = append(ids, id)
		}
		sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
		for _, id := range ids {
			target := p.targets[id]
			if explicit < p.caps.MaxResolvesPerFrame {
				p.scheduled[id] = i
				explicit++
				ops = append(ops, ResolveOp{
					Target:  id,
					Samples: target.Samples,
					Format:  target.Format,
					At:      i,
				})
			} else {
				p.scheduled[id] = deferredAt
				deferred = append(deferred, ResolveOp{
					Target:   id,
					Samples:  target.Samples,
					Format:   target.Format,
					At:       len(passes),
					Deferred: true,
				})
			}
		}
	}
	return append(ops, deferred...), nil
}

// MarkResolved records that one target was resolved in a frame.
func (p *Planner) MarkResolved(target uint32, frameID uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.targets[target]; !ok {
		return ErrUnknownTarget
	}
	if frameID != p.frame {
		return ErrFrameOrder
	}
	p.resolved[target] = frameID
	return nil
}

// Invalidate drops the cached resolve state of one target.
func (p *Planner) Invalidate(target uint32) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.targets[target]; !ok {
		return ErrUnknownTarget
	}
	delete(p.scheduled, target)
	delete(p.resolved, target)
	return nil
}

// BeginFrame advances the frame counter and clears per-frame planning state.
func (p *Planner) BeginFrame(frameID uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if frameID <= p.frame {
		return ErrFrameOrder
	}
	p.frame = frameID
	p.scheduled = make(map[uint32]int)
	p.resolved = make(map[uint32]uint64)
	return nil
}

// Frame reports the current frame id.
func (p *Planner) Frame() uint64 {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.frame
}

// Targets returns the registered targets ordered by id.
func (p *Planner) Targets() []SampleTarget {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.sortedTargetsLocked()
}

// sortedTargetsLocked returns the registered targets ordered by id.
// Callers must hold at least the read lock.
func (p *Planner) sortedTargetsLocked() []SampleTarget {
	targets := make([]SampleTarget, 0, len(p.targets))
	for _, target := range p.targets {
		targets = append(targets, target)
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].ID < targets[j].ID })
	return targets
}

// Snapshot returns a deep copy of the planner state.
func (p *Planner) Snapshot() ResolveSnapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	snap := ResolveSnapshot{
		Frame:     p.frame,
		Targets:   p.sortedTargetsLocked(),
		Scheduled: make(map[uint32]int, len(p.scheduled)),
		Resolved:  make(map[uint32]uint64, len(p.resolved)),
	}
	for id, at := range p.scheduled {
		snap.Scheduled[id] = at
	}
	for id, frame := range p.resolved {
		snap.Resolved[id] = frame
	}
	return snap
}

// Restore replaces the planner state with a snapshot.
func (p *Planner) Restore(snap ResolveSnapshot) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(snap.Targets) > p.caps.MaxTargets {
		return ErrBadSnapshot
	}
	ids := make(map[uint32]struct{}, len(snap.Targets))
	for _, target := range snap.Targets {
		if _, dup := ids[target.ID]; dup {
			return ErrBadSnapshot
		}
		if err := p.validateSamples(target.Samples, target.Format); err != nil {
			return ErrBadSnapshot
		}
		ids[target.ID] = struct{}{}
	}
	for id, at := range snap.Scheduled {
		if _, ok := ids[id]; !ok {
			return ErrBadSnapshot
		}
		if at < deferredAt {
			return ErrBadSnapshot
		}
	}
	for id := range snap.Resolved {
		if _, ok := ids[id]; !ok {
			return ErrBadSnapshot
		}
	}
	targets := make(map[uint32]SampleTarget, len(snap.Targets))
	for _, target := range snap.Targets {
		targets[target.ID] = target
	}
	scheduled := make(map[uint32]int, len(snap.Scheduled))
	for id, at := range snap.Scheduled {
		scheduled[id] = at
	}
	resolved := make(map[uint32]uint64, len(snap.Resolved))
	for id, frame := range snap.Resolved {
		resolved[id] = frame
	}
	p.frame = snap.Frame
	p.targets = targets
	p.scheduled = scheduled
	p.resolved = resolved
	for pass := range p.uses {
		for id := range p.uses[pass] {
			if _, ok := ids[id]; !ok {
				delete(p.uses[pass], id)
			}
		}
	}
	return nil
}

// Stats reports planner occupancy.
func (p *Planner) Stats() ResolveStats {
	p.mu.RLock()
	defer p.mu.RUnlock()
	stats := ResolveStats{
		Targets:   len(p.targets),
		Scheduled: len(p.scheduled),
		Resolved:  len(p.resolved),
	}
	for _, at := range p.scheduled {
		if at == deferredAt {
			stats.Deferred++
		}
	}
	return stats
}

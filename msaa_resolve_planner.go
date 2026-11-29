// Package task plans the resolve step of multisampled render targets: it
// validates sample counts, schedules one resolve per target and frame, and
// reuses resolved results across passes.
package task

import "errors"

// errNotImplemented marks behaviour that is still missing.
var errNotImplemented = errors.New("not implemented")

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
type Planner struct {
	caps ResolveCaps
}

// NewPlanner returns a planner bounded by caps.
func NewPlanner(caps ResolveCaps) *Planner {
	return &Planner{caps: caps}
}

// RegisterTarget registers one multisampled render target.
func (p *Planner) RegisterTarget(id uint32, samples int, format Format) error {
	return errNotImplemented
}

// UnregisterTarget removes one render target.
func (p *Planner) UnregisterTarget(id uint32) error {
	return errNotImplemented
}

// Use declares that a pass consumes the target, optionally resolved.
func (p *Planner) Use(target uint32, pass string, needResolved bool) error {
	return errNotImplemented
}

// Plan returns the resolve actions for one ordered pass list.
func (p *Planner) Plan(passes []string) ([]ResolveOp, error) {
	return nil, errNotImplemented
}

// MarkResolved records that one target was resolved in a frame.
func (p *Planner) MarkResolved(target uint32, frameID uint64) error {
	return errNotImplemented
}

// Invalidate drops the cached resolve state of one target.
func (p *Planner) Invalidate(target uint32) error {
	return errNotImplemented
}

// BeginFrame advances the frame counter and clears per-frame planning state.
func (p *Planner) BeginFrame(frameID uint64) error {
	return errNotImplemented
}

// Frame reports the current frame id.
func (p *Planner) Frame() uint64 {
	return 0
}

// Targets returns the registered targets ordered by id.
func (p *Planner) Targets() []SampleTarget {
	return nil
}

// Snapshot returns a deep copy of the planner state.
func (p *Planner) Snapshot() ResolveSnapshot {
	return ResolveSnapshot{}
}

// Restore replaces the planner state with a snapshot.
func (p *Planner) Restore(snap ResolveSnapshot) error {
	return errNotImplemented
}

// Stats reports planner occupancy.
func (p *Planner) Stats() ResolveStats {
	return ResolveStats{}
}

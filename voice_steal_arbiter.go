// Package task maintains a fixed size pool of audio voices: it allocates
// slots, steals the cheapest victim when the pool is saturated, ramps the
// victim out and only reuses the slot after the ramp has finished.
package task

import "errors"

// errNotImplemented marks behaviour that is still missing.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the voice pool.
var (
	ErrInvalidRequest      = errors.New("voice request is invalid")
	ErrInvalidRamp         = errors.New("ramp duration is invalid")
	ErrInvalidCapacity     = errors.New("pool capacity is invalid")
	ErrNoVictim            = errors.New("no voice can be stolen")
	ErrStealQuotaExhausted = errors.New("steal quota for this tick is exhausted")
	ErrVoiceBusy           = errors.New("voice is ramping out")
	ErrUnknownVoice        = errors.New("voice is unknown")
	ErrBadSnapshot         = errors.New("voice pool snapshot is invalid")
)

// VoiceID identifies one playing voice.
type VoiceID uint32

// VoiceState is the lifecycle state of one pool slot.
type VoiceState int

// Voice states.
const (
	VoiceFree VoiceState = iota
	VoiceActive
	VoiceStealing
	VoiceRamping
)

// VoiceRequest is one acquisition request.
type VoiceRequest struct {
	Priority int
	AgeMs    int64
	RampMs   int
	Volume   float64
}

// PoolCaps bounds one voice pool.
type PoolCaps struct {
	Capacity         int
	MaxStealsPerTick int
	DefaultRampMs    int
	MaxPriority      int
}

// VoiceInfo is the public record of one voice.
type VoiceInfo struct {
	ID       VoiceID
	Slot     int
	State    VoiceState
	Priority int
	AgeMs    int64
	Volume   float64
	RampEnd  int64
}

// SlotState is one slot inside a pool snapshot.
type SlotState struct {
	Slot     int
	ID       VoiceID
	State    VoiceState
	Priority int
	AgeMs    int64
	Volume   float64
	RampEnd  int64
	Pending  VoiceID
}

// PoolSnapshot is an independent copy of the pool state.
type PoolSnapshot struct {
	NowMs  int64
	NextID VoiceID
	Steals int
	Slots  []SlotState
}

// PoolStats reports pool occupancy.
type PoolStats struct {
	Capacity int
	Active   int
	Stealing int
	Ramping  int
	Free     int
	Steals   int
	Quota    int
}

// Voice is the fixed size pool of playing voices.
type Voice struct {
	caps PoolCaps
}

// NewVoice returns a pool bounded by caps.
func NewVoice(caps PoolCaps) *Voice {
	return &Voice{caps: caps}
}

// Acquire allocates a slot or steals the cheapest victim.
func (v *Voice) Acquire(req VoiceRequest) (VoiceID, error) {
	return 0, errNotImplemented
}

// Steal starts the fade-out ramp of one active voice.
func (v *Voice) Steal(victim VoiceID, rampMs int) error {
	return errNotImplemented
}

// Release frees one active voice immediately.
func (v *Voice) Release(id VoiceID) error {
	return errNotImplemented
}

// SetCapacity grows or shrinks the pool.
func (v *Voice) SetCapacity(n int) error {
	return errNotImplemented
}

// Tick advances the pool clock and completes finished ramps.
func (v *Voice) Tick(nowMs int64) int {
	return 0
}

// State reports the state of one voice.
func (v *Voice) State(id VoiceID) (VoiceState, bool) {
	return VoiceFree, false
}

// Info returns the public record of one voice.
func (v *Voice) Info(id VoiceID) (VoiceInfo, bool) {
	return VoiceInfo{}, false
}

// Snapshot returns a deep copy of the pool state.
func (v *Voice) Snapshot() PoolSnapshot {
	return PoolSnapshot{}
}

// Restore replaces the pool state with a snapshot.
func (v *Voice) Restore(snap PoolSnapshot) error {
	return errNotImplemented
}

// Stats reports pool occupancy.
func (v *Voice) Stats() PoolStats {
	return PoolStats{}
}

// Capacity reports the current slot count.
func (v *Voice) Capacity() int {
	return 0
}

// NowMs reports the pool clock.
func (v *Voice) NowMs() int64 {
	return 0
}

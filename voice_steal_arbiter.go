// Package task maintains a fixed size pool of audio voices: it allocates
// slots, steals the cheapest victim when the pool is saturated, ramps the
// victim out and only reuses the slot after the ramp has finished.
package task

import (
	"errors"
	"sync"
)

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

type voiceSlot struct {
	id      VoiceID
	state   VoiceState
	pending VoiceID

	priority int
	ageMs    int64
	volume   float64
	rampEnd  int64

	// These fields only describe the victim while an automatic steal is
	// ramping. The public slot fields below describe the pending voice in
	// that state, so it becomes active with the request metadata intact.
	victimPriority int
	victimAgeMs    int64
	victimVolume   float64
}

// Voice is the fixed size pool of playing voices.
type Voice struct {
	mu     sync.Mutex
	caps   PoolCaps
	slots  []voiceSlot
	nextID VoiceID
	nowMs  int64
	steals int
}

// NewVoice returns a pool bounded by caps.
func NewVoice(caps PoolCaps) *Voice {
	if caps.Capacity <= 0 {
		caps.Capacity = 16
	}
	if caps.MaxStealsPerTick <= 0 {
		caps.MaxStealsPerTick = 4
	}
	if caps.DefaultRampMs <= 0 {
		caps.DefaultRampMs = 50
	}
	if caps.MaxPriority <= 0 {
		caps.MaxPriority = 15
	}

	return &Voice{
		caps:   caps,
		slots:  make([]voiceSlot, caps.Capacity),
		nextID: 1,
	}
}

// Acquire allocates a slot or steals the cheapest victim.
func (v *Voice) Acquire(req VoiceRequest) (VoiceID, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if req.Priority < 0 || req.Priority > v.caps.MaxPriority ||
		req.AgeMs < 0 ||
		!(req.Volume >= 0 && req.Volume <= 1) {
		return 0, ErrInvalidRequest
	}
	if req.RampMs < 0 || req.RampMs > 5000 {
		return 0, ErrInvalidRamp
	}

	if slot := v.firstFreeLocked(); slot >= 0 {
		id, ok := v.allocateIDLocked()
		if !ok {
			return 0, ErrNoVictim
		}
		s := &v.slots[slot]
		*s = voiceSlot{
			id:       id,
			state:    VoiceActive,
			priority: req.Priority,
			ageMs:    req.AgeMs,
			volume:   req.Volume,
		}
		return id, nil
	}

	victim := v.chooseVictimLocked(req.Priority)
	if victim < 0 {
		return 0, ErrNoVictim
	}
	if v.steals >= v.caps.MaxStealsPerTick {
		return 0, ErrStealQuotaExhausted
	}

	id, ok := v.allocateIDLocked()
	if !ok {
		return 0, ErrNoVictim
	}
	rampMs := req.RampMs
	if rampMs == 0 {
		rampMs = v.caps.DefaultRampMs
	}

	s := &v.slots[victim]
	s.victimPriority = s.priority
	s.victimAgeMs = s.ageMs
	s.victimVolume = s.volume
	s.state = VoiceRamping
	s.pending = id
	s.priority = req.Priority
	s.ageMs = req.AgeMs
	s.volume = req.Volume
	s.rampEnd = v.nowMs + int64(rampMs)
	v.steals++

	return id, nil
}

// Steal starts the fade-out ramp of one active voice.
func (v *Voice) Steal(victim VoiceID, rampMs int) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	slot, ok := v.findLocked(victim)
	if !ok {
		return ErrUnknownVoice
	}
	if v.slots[slot].state != VoiceActive {
		return ErrVoiceBusy
	}
	if rampMs < 0 || rampMs > 5000 {
		return ErrInvalidRamp
	}
	if v.steals >= v.caps.MaxStealsPerTick {
		return ErrStealQuotaExhausted
	}
	if rampMs == 0 {
		rampMs = v.caps.DefaultRampMs
	}

	s := &v.slots[slot]
	s.state = VoiceStealing
	s.pending = 0
	s.rampEnd = v.nowMs + int64(rampMs)
	s.victimPriority = 0
	s.victimAgeMs = 0
	s.victimVolume = 0
	v.steals++
	return nil
}

// Release frees one active voice immediately.
func (v *Voice) Release(id VoiceID) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	slot, ok := v.findLocked(id)
	if !ok {
		return ErrUnknownVoice
	}
	if v.slots[slot].state != VoiceActive {
		return ErrVoiceBusy
	}

	v.slots[slot] = voiceSlot{}
	return nil
}

// SetCapacity grows or shrinks the pool.
func (v *Voice) SetCapacity(n int) error {
	if n < 1 || n > 256 {
		return ErrInvalidCapacity
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	switch {
	case n > len(v.slots):
		v.slots = append(v.slots, make([]voiceSlot, n-len(v.slots))...)
	case n < len(v.slots):
		v.slots = v.slots[:n]
	}
	v.caps.Capacity = n
	return nil
}

// Tick advances the pool clock and completes finished ramps.
func (v *Voice) Tick(nowMs int64) int {
	v.mu.Lock()
	defer v.mu.Unlock()

	if nowMs > v.nowMs {
		v.nowMs = nowMs
	}

	completed := 0
	for i := range v.slots {
		s := &v.slots[i]
		if (s.state != VoiceStealing && s.state != VoiceRamping) ||
			s.rampEnd > v.nowMs {
			continue
		}

		if s.state == VoiceRamping {
			s.id = s.pending
			s.pending = 0
			s.state = VoiceActive
			s.rampEnd = 0
			s.victimPriority = 0
			s.victimAgeMs = 0
			s.victimVolume = 0
		} else {
			*s = voiceSlot{}
		}
		completed++
	}

	v.steals = 0
	return completed
}

// State reports the state of one voice.
func (v *Voice) State(id VoiceID) (VoiceState, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	slot, ok := v.findLocked(id)
	if !ok {
		return VoiceFree, false
	}
	s := &v.slots[slot]
	if s.state == VoiceRamping && id == s.id {
		return VoiceStealing, true
	}
	return s.state, true
}

// Info returns the public record of one voice.
func (v *Voice) Info(id VoiceID) (VoiceInfo, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	slot, ok := v.findLocked(id)
	if !ok {
		return VoiceInfo{}, false
	}
	s := &v.slots[slot]
	info := VoiceInfo{
		ID:      id,
		Slot:    slot,
		State:   s.state,
		RampEnd: s.rampEnd,
	}

	switch s.state {
	case VoiceRamping:
		if id == s.id {
			info.State = VoiceStealing
			info.Priority = s.victimPriority
			info.AgeMs = s.victimAgeMs
			info.Volume = s.victimVolume
		} else {
			info.State = VoiceRamping
			info.Priority = s.priority
			info.AgeMs = s.ageMs
			info.Volume = s.volume
		}
	default:
		info.Priority = s.priority
		info.AgeMs = s.ageMs
		info.Volume = s.volume
	}

	return info, true
}

// Snapshot returns a deep copy of the pool state.
func (v *Voice) Snapshot() PoolSnapshot {
	v.mu.Lock()
	defer v.mu.Unlock()

	snap := PoolSnapshot{
		NowMs:  v.nowMs,
		NextID: v.nextID,
		Steals: v.steals,
		Slots:  make([]SlotState, len(v.slots)),
	}
	for i := range v.slots {
		s := &v.slots[i]
		snap.Slots[i] = SlotState{
			Slot:     i,
			ID:       s.id,
			State:    s.state,
			Priority: s.priority,
			AgeMs:    s.ageMs,
			Volume:   s.volume,
			RampEnd:  s.rampEnd,
			Pending:  s.pending,
		}
	}
	return snap
}

// Restore replaces the pool state with a snapshot.
func (v *Voice) Restore(snap PoolSnapshot) error {
	if len(snap.Slots) == 0 || snap.NextID == 0 {
		return ErrBadSnapshot
	}

	slots := make([]voiceSlot, len(snap.Slots))
	seen := make(map[VoiceID]struct{}, len(snap.Slots))
	for i, state := range snap.Slots {
		if state.Slot != i {
			return ErrBadSnapshot
		}

		switch state.State {
		case VoiceFree:
			if state.ID != 0 || state.Pending != 0 {
				return ErrBadSnapshot
			}
		case VoiceActive:
			if state.ID == 0 || state.Pending != 0 {
				return ErrBadSnapshot
			}
		case VoiceStealing:
			if state.ID == 0 || state.Pending != 0 {
				return ErrBadSnapshot
			}
		case VoiceRamping:
			if state.ID == 0 || state.Pending == 0 {
				return ErrBadSnapshot
			}
		default:
			return ErrBadSnapshot
		}

		for _, id := range [...]VoiceID{state.ID, state.Pending} {
			if id == 0 {
				continue
			}
			if id >= snap.NextID {
				return ErrBadSnapshot
			}
			if _, duplicate := seen[id]; duplicate {
				return ErrBadSnapshot
			}
			seen[id] = struct{}{}
		}

		slots[i] = voiceSlot{
			id:       state.ID,
			state:    state.State,
			pending:  state.Pending,
			priority: state.Priority,
			ageMs:    state.AgeMs,
			volume:   state.Volume,
			rampEnd:  state.RampEnd,
		}
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	v.slots = slots
	v.caps.Capacity = len(slots)
	v.nextID = snap.NextID
	v.nowMs = snap.NowMs
	v.steals = snap.Steals
	return nil
}

// Stats reports pool occupancy.
func (v *Voice) Stats() PoolStats {
	v.mu.Lock()
	defer v.mu.Unlock()

	stats := PoolStats{
		Capacity: len(v.slots),
		Steals:   v.steals,
		Quota:    v.caps.MaxStealsPerTick,
	}
	for i := range v.slots {
		switch v.slots[i].state {
		case VoiceFree:
			stats.Free++
		case VoiceActive:
			stats.Active++
		case VoiceStealing:
			stats.Stealing++
		case VoiceRamping:
			stats.Stealing++
			stats.Ramping++
		}
	}
	return stats
}

// Capacity reports the current slot count.
func (v *Voice) Capacity() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.slots)
}

// NowMs reports the pool clock.
func (v *Voice) NowMs() int64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.nowMs
}

func (v *Voice) firstFreeLocked() int {
	for i := range v.slots {
		if v.slots[i].state == VoiceFree {
			return i
		}
	}
	return -1
}

func (v *Voice) chooseVictimLocked(priority int) int {
	best := -1
	for i := range v.slots {
		s := &v.slots[i]
		if s.state != VoiceActive || s.priority >= priority {
			continue
		}
		if best < 0 ||
			s.priority < v.slots[best].priority ||
			(s.priority == v.slots[best].priority && s.ageMs > v.slots[best].ageMs) {
			best = i
		}
	}
	return best
}

func (v *Voice) allocateIDLocked() (VoiceID, bool) {
	if v.nextID == 0 {
		return 0, false
	}
	id := v.nextID
	v.nextID++
	return id, true
}

func (v *Voice) findLocked(id VoiceID) (int, bool) {
	if id == 0 {
		return 0, false
	}
	for i := range v.slots {
		s := &v.slots[i]
		if s.id == id || s.pending == id {
			return i, true
		}
	}
	return 0, false
}

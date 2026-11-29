// Package task schedules skill charges and cooldown groups for a combat
// session: registration, recharge, casting and per-character persistence.
package task

import (
	"errors"
	"sync"
)

// Errors reported by the charge book.
var (
	ErrBadSpec      = errors.New("skill spec is invalid")
	ErrSkillExists  = errors.New("skill is already registered")
	ErrUnknownSkill = errors.New("unknown skill")
	ErrNoCharge     = errors.New("skill has no charge left")
	ErrGroupLocked  = errors.New("cooldown group is locked")
	ErrSkillLimit   = errors.New("skill book is full")
	ErrBadSnapshot  = errors.New("charge snapshot is invalid")
)

// SkillID identifies one character skill.
type SkillID string

// GroupID identifies one shared cooldown group.
type GroupID string

// ChargeConfig configures one charge book.
type ChargeConfig struct {
	MaxSkills int
}

// ChargeSpec is the static definition of one skill.
type ChargeSpec struct {
	Max        int
	RechargeMS int64
	Group      GroupID
	CooldownMS int64
}

// RechargeEvent reports one charge regained by Advance.
type RechargeEvent struct {
	Skill   SkillID
	At      int64
	Charges int
}

// ChargeCost reports the settlement of one successful cast.
type ChargeCost struct {
	Skill     SkillID
	Left      int
	Group     GroupID
	LockUntil int64
}

// ChargeState is the persisted state of one skill.
type ChargeState struct {
	Skill     SkillID
	Charges   int
	AnchorMS  int64
	LockUntil int64
}

// ChargeSnapshot is the persisted state of one charge book.
type ChargeSnapshot struct {
	SettledMS int64
	States    []ChargeState
}

// chargeEntry is the mutable runtime state of one registered skill. The
// recharge anchor is zero while the skill is full and otherwise marks the
// boundary the next recharge is counted from.
type chargeEntry struct {
	id      SkillID
	spec    ChargeSpec
	charges int
	anchor  int64
}

// SkillCharge holds the skills of one character.
type SkillCharge struct {
	mu        sync.Mutex
	cfg       ChargeConfig
	entries   []*chargeEntry
	index     map[SkillID]*chargeEntry
	groupLock map[GroupID]int64
	settled   int64
	warnings  int
}

// ChargeBook is the exported name SkillCharge is published under.
type ChargeBook = SkillCharge

// NewChargeBook builds an empty charge book with the given limits.
func NewChargeBook(cfg ChargeConfig) *ChargeBook {
	return &ChargeBook{
		cfg:       cfg,
		index:     make(map[SkillID]*chargeEntry),
		groupLock: make(map[GroupID]int64),
	}
}

// Register adds one skill definition to the book.
func (b *ChargeBook) Register(skill SkillID, spec ChargeSpec) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if spec.Max <= 0 || spec.RechargeMS <= 0 || spec.CooldownMS < 0 {
		return ErrBadSpec
	}
	if _, ok := b.index[skill]; ok {
		return ErrSkillExists
	}
	if b.cfg.MaxSkills > 0 && len(b.entries) >= b.cfg.MaxSkills {
		return ErrSkillLimit
	}
	entry := &chargeEntry{
		id:      skill,
		spec:    spec,
		charges: spec.Max,
	}
	b.entries = append(b.entries, entry)
	b.index[skill] = entry
	return nil
}

// Advance settles every skill up to now and reports the charges regained.
// Recharge walks fixed period boundaries from the anchor and stops at the
// cap, so overflowing periods are dropped without queued events.
func (b *ChargeBook) Advance(now int64) []RechargeEvent {
	b.mu.Lock()
	defer b.mu.Unlock()
	events := make([]RechargeEvent, 0)
	if now < b.settled {
		b.warnings++
		return events
	}
	b.settled = now
	for _, entry := range b.entries {
		if entry.charges >= entry.spec.Max {
			continue
		}
		for entry.charges < entry.spec.Max && entry.anchor+entry.spec.RechargeMS <= now {
			entry.anchor += entry.spec.RechargeMS
			entry.charges++
			events = append(events, RechargeEvent{
				Skill:   entry.id,
				At:      entry.anchor,
				Charges: entry.charges,
			})
		}
		if entry.charges >= entry.spec.Max {
			entry.anchor = 0
		}
	}
	return events
}

// Cast spends one charge and takes the cooldown group lock in one critical
// section: a locked group or an empty charge pool rejects the request before
// any state changes, so a failed cast never consumes a charge.
func (b *ChargeBook) Cast(skill SkillID, now int64) (ChargeCost, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.index[skill]
	if !ok {
		return ChargeCost{}, ErrUnknownSkill
	}
	if entry.spec.Group != "" && b.groupLock[entry.spec.Group] > now {
		return ChargeCost{}, ErrGroupLocked
	}
	if entry.charges <= 0 {
		return ChargeCost{}, ErrNoCharge
	}
	entry.charges--
	// A cast never overwrites a running anchor; it only starts the recharge
	// timer when the skill was full (a zero anchor means no pending timer).
	if entry.anchor == 0 {
		entry.anchor = now
	}
	cost := ChargeCost{
		Skill: skill,
		Left:  entry.charges,
		Group: entry.spec.Group,
	}
	if entry.spec.Group != "" {
		lockUntil := now + entry.spec.CooldownMS
		b.groupLock[entry.spec.Group] = lockUntil
		cost.LockUntil = lockUntil
	}
	return cost, nil
}

// Charges returns the charges currently stored for one skill.
func (b *ChargeBook) Charges(skill SkillID) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if entry, ok := b.index[skill]; ok {
		return entry.charges
	}
	return 0
}

// GroupLocked reports whether one cooldown group is still locked at now.
func (b *ChargeBook) GroupLocked(group GroupID, now int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.groupLock[group] > now
}

// Reset refills one skill and clears its recharge anchor. Only the target
// skill is touched; shared group locks and other skills stay untouched.
func (b *ChargeBook) Reset(skill SkillID) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.index[skill]
	if !ok {
		return ErrUnknownSkill
	}
	entry.charges = entry.spec.Max
	entry.anchor = 0
	return nil
}

// NextRecharge returns the next recharge time of one skill. A full skill
// reports no pending recharge.
func (b *ChargeBook) NextRecharge(skill SkillID) (int64, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.index[skill]
	if !ok || entry.charges >= entry.spec.Max {
		return 0, false
	}
	return entry.anchor + entry.spec.RechargeMS, true
}

// LastSettled returns the last time settlement ran.
func (b *ChargeBook) LastSettled() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.settled
}

// Snapshot captures the book for persistence.
func (b *ChargeBook) Snapshot() ChargeSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	snap := ChargeSnapshot{
		SettledMS: b.settled,
		States:    make([]ChargeState, 0, len(b.entries)),
	}
	for _, entry := range b.entries {
		state := ChargeState{
			Skill:    entry.id,
			Charges:  entry.charges,
			AnchorMS: entry.anchor,
		}
		if entry.spec.Group != "" {
			state.LockUntil = b.groupLock[entry.spec.Group]
		}
		snap.States = append(snap.States, state)
	}
	return snap
}

// Restore loads a persisted snapshot into the book. The whole snapshot is
// validated before anything is applied, so an invalid snapshot leaves the
// book unchanged.
func (b *ChargeBook) Restore(snap ChargeSnapshot) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	seen := make(map[SkillID]struct{}, len(snap.States))
	for _, state := range snap.States {
		entry, ok := b.index[state.Skill]
		if !ok {
			return ErrBadSnapshot
		}
		if _, dup := seen[state.Skill]; dup {
			return ErrBadSnapshot
		}
		if state.Charges < 0 || state.Charges > entry.spec.Max || state.AnchorMS < 0 {
			return ErrBadSnapshot
		}
		seen[state.Skill] = struct{}{}
	}
	locks := make(map[GroupID]int64)
	for _, state := range snap.States {
		entry := b.index[state.Skill]
		entry.charges = state.Charges
		if state.Charges >= entry.spec.Max {
			entry.anchor = 0
		} else {
			entry.anchor = state.AnchorMS
		}
		if entry.spec.Group != "" && state.LockUntil > 0 {
			locks[entry.spec.Group] = state.LockUntil
		}
	}
	b.groupLock = locks
	b.settled = snap.SettledMS
	return nil
}

// Skills lists the registered skill ids in registration order.
func (b *ChargeBook) Skills() []SkillID {
	b.mu.Lock()
	defer b.mu.Unlock()
	skills := make([]SkillID, 0, len(b.entries))
	for _, entry := range b.entries {
		skills = append(skills, entry.id)
	}
	return skills
}

// Warnings returns how many time-rollback warnings were recorded.
func (b *ChargeBook) Warnings() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.warnings
}

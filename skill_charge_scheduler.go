// Package task schedules skill charges and cooldown groups for a combat
// session: registration, recharge, casting and per-character persistence.
package task

import "errors"

// errNotImplemented marks behaviour that is still missing.
var errNotImplemented = errors.New("not implemented")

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

// SkillCharge holds the skills of one character.
type SkillCharge struct {
	cfg ChargeConfig
}

// ChargeBook is the exported name SkillCharge is published under.
type ChargeBook = SkillCharge

// NewChargeBook builds an empty charge book with the given limits.
func NewChargeBook(cfg ChargeConfig) *ChargeBook {
	return &ChargeBook{cfg: cfg}
}

// Register adds one skill definition to the book.
func (b *ChargeBook) Register(skill SkillID, spec ChargeSpec) error {
	return errNotImplemented
}

// Advance settles every skill up to now and reports the charges regained.
func (b *ChargeBook) Advance(now int64) []RechargeEvent {
	return nil
}

// Cast spends one charge and takes the cooldown group lock.
func (b *ChargeBook) Cast(skill SkillID, now int64) (ChargeCost, error) {
	return ChargeCost{}, errNotImplemented
}

// Charges returns the charges currently stored for one skill.
func (b *ChargeBook) Charges(skill SkillID) int {
	return 0
}

// GroupLocked reports whether one cooldown group is still locked at now.
func (b *ChargeBook) GroupLocked(group GroupID, now int64) bool {
	return false
}

// Reset refills one skill and clears its recharge anchor.
func (b *ChargeBook) Reset(skill SkillID) error {
	return errNotImplemented
}

// NextRecharge returns the next recharge time of one skill.
func (b *ChargeBook) NextRecharge(skill SkillID) (int64, bool) {
	return 0, false
}

// LastSettled returns the last time settlement ran.
func (b *ChargeBook) LastSettled() int64 {
	return 0
}

// Snapshot captures the book for persistence.
func (b *ChargeBook) Snapshot() ChargeSnapshot {
	return ChargeSnapshot{}
}

// Restore loads a persisted snapshot into the book.
func (b *ChargeBook) Restore(snap ChargeSnapshot) error {
	return errNotImplemented
}

// Skills lists the registered skill ids in registration order.
func (b *ChargeBook) Skills() []SkillID {
	return nil
}

// Warnings returns how many time-rollback warnings were recorded.
func (b *ChargeBook) Warnings() int {
	return 0
}

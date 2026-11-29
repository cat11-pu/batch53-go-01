// Package task keeps the threat table of every mob: accumulation, decay,
// taunt windows and target selection with hysteresis.
package task

import "errors"

// errNotImplemented marks behaviour that is still missing.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the aggro board.
var (
	ErrUnknownMob    = errors.New("mob has no threat table")
	ErrUnknownSource = errors.New("source is not on the threat table")
	ErrBadRatio      = errors.New("transfer ratio is out of range")
	ErrBadSnapshot   = errors.New("threat snapshot is invalid")
)

// MobID identifies one monster.
type MobID string

// SourceID identifies one threat source: a player, pet or totem.
type SourceID string

// ThreatKind is how the threat was generated.
type ThreatKind string

// Threat kinds accepted by AddThreat.
const (
	ThreatMelee  ThreatKind = "melee"
	ThreatRanged ThreatKind = "ranged"
)

// AggroConfig configures one aggro board.
type AggroConfig struct {
	MaxPerSource       int64
	RangedFactor       float64
	Hysteresis         float64
	DecayPercentPerSec int
}

// AggroEntry is one source row of a threat table.
type AggroEntry struct {
	Source SourceID
	Threat int64
	Seq    uint64
}

// AggroBoard holds the threat tables of every engaged monster.
type AggroBoard struct {
	cfg AggroConfig
}

// NewAggroBoard builds an empty board with the given rules.
func NewAggroBoard(cfg AggroConfig) *AggroBoard {
	return &AggroBoard{cfg: cfg}
}

// AddThreat adds threat from one source and returns its new total.
func (b *AggroBoard) AddThreat(mob MobID, src SourceID, amount int64, kind ThreatKind) int64 {
	return 0
}

// Decay settles threat decay up to now and returns how many rows changed.
func (b *AggroBoard) Decay(mob MobID, now int64) int {
	return 0
}

// Taunt forces one source to be the target until the given time.
func (b *AggroBoard) Taunt(mob MobID, src SourceID, until int64) error {
	return errNotImplemented
}

// CurrentTarget returns the source the monster attacks at now.
func (b *AggroBoard) CurrentTarget(mob MobID, now int64) (SourceID, bool) {
	return "", false
}

// Transfer moves a fraction of the threat of one source to another.
func (b *AggroBoard) Transfer(from, to SourceID, ratio float64) error {
	return errNotImplemented
}

// Snapshot returns a sorted copy of one threat table.
func (b *AggroBoard) Snapshot(mob MobID) []AggroEntry {
	return nil
}

// Clear empties one threat table and returns the removed row count.
func (b *AggroBoard) Clear(mob MobID) int {
	return 0
}

// Drop removes one source from every threat table.
func (b *AggroBoard) Drop(src SourceID) int {
	return 0
}

// TauntActive reports the active taunt source at now.
func (b *AggroBoard) TauntActive(mob MobID, now int64) (SourceID, bool) {
	return "", false
}

// Restore overwrites one threat table with the given rows.
func (b *AggroBoard) Restore(mob MobID, entries []AggroEntry) error {
	return errNotImplemented
}

// Total returns the summed threat of one threat table.
func (b *AggroBoard) Total(mob MobID) int64 {
	return 0
}

// Package task keeps the threat table of every mob: accumulation, decay,
// taunt windows and target selection with hysteresis.
package task

import (
	"errors"
	"math"
	"sort"
	"sync"
)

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

const maxEntriesPerMob = 4096

type mobThreat struct {
	entries     map[SourceID]AggroEntry
	lastDecay   int64
	target      SourceID
	hasTarget   bool
	restored    bool
	tauntSource SourceID
	tauntUntil  int64
	hasTaunt    bool
}

// AggroBoard holds the threat tables of every engaged monster.
type AggroBoard struct {
	cfg  AggroConfig
	mu   sync.Mutex
	seq  uint64
	mobs map[MobID]*mobThreat
}

// NewAggroBoard builds an empty board with the given rules.
func NewAggroBoard(cfg AggroConfig) *AggroBoard {
	return &AggroBoard{
		cfg:  cfg,
		mobs: make(map[MobID]*mobThreat),
	}
}

// AddThreat adds threat from one source and returns its new total.
func (b *AggroBoard) AddThreat(mob MobID, src SourceID, amount int64, kind ThreatKind) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()

	table := b.mobs[mob]
	if amount <= 0 {
		if table == nil {
			return 0
		}
		return table.entries[src].Threat
	}

	amount = b.scaledThreat(amount, kind)
	if amount <= 0 {
		if table == nil {
			return 0
		}
		return table.entries[src].Threat
	}

	if table == nil {
		b.ensureMobsLocked()
		table = &mobThreat{entries: make(map[SourceID]AggroEntry)}
		b.mobs[mob] = table
	}

	entry, exists := table.entries[src]
	if !exists && len(table.entries) >= maxEntriesPerMob {
		return 0
	}

	next, grew := addCapped(entry.Threat, amount, b.cfg.MaxPerSource)
	if !grew {
		return entry.Threat
	}

	b.seq++
	table.entries[src] = AggroEntry{
		Source: src,
		Threat: next,
		Seq:    b.seq,
	}
	table.restored = false
	return next
}

// Decay settles threat decay up to now and returns how many rows changed.
func (b *AggroBoard) Decay(mob MobID, now int64) int {
	b.mu.Lock()
	defer b.mu.Unlock()

	table := b.mobs[mob]
	if table == nil {
		return 0
	}

	if now > table.lastDecay {
		elapsed := now - table.lastDecay
		seconds := elapsed / 1000
		if seconds > 0 {
			changed := 0
			percent := b.cfg.DecayPercentPerSec
			if percent < 0 {
				percent = 0
			}
			if percent > 100 {
				percent = 100
			}

			if percent > 0 {
				for src, entry := range table.entries {
					before := entry.Threat
					for i := int64(0); i < seconds && entry.Threat > 0; i++ {
						entry.Threat = decayOnce(entry.Threat, percent)
					}
					if entry.Threat != before {
						changed++
						table.entries[src] = entry
					}
				}
			}

			table.lastDecay += seconds * 1000
			table.restored = false
			b.reconcileTauntLocked(table, now)
			return changed
		}
	}

	b.reconcileTauntLocked(table, now)
	return 0
}

// Taunt forces one source to be the target until the given time.
func (b *AggroBoard) Taunt(mob MobID, src SourceID, until int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	table := b.mobs[mob]
	if table == nil {
		return ErrUnknownMob
	}
	if _, ok := table.entries[src]; !ok {
		return ErrUnknownSource
	}

	table.tauntSource = src
	table.tauntUntil = until
	table.hasTaunt = true
	return nil
}

// CurrentTarget returns the source the monster attacks at now.
func (b *AggroBoard) CurrentTarget(mob MobID, now int64) (SourceID, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	table := b.mobs[mob]
	if table == nil || len(table.entries) == 0 {
		return "", false
	}

	b.reconcileTauntLocked(table, now)
	if table.hasTaunt {
		return table.tauntSource, true
	}
	if table.restored {
		if _, ok := table.entries[table.target]; ok {
			return table.target, true
		}
		table.restored = false
	}

	ranked := sortedEntries(table.entries)
	leader := ranked[0]
	if !table.hasTarget {
		table.target = leader.Source
		table.hasTarget = true
		return table.target, true
	}

	current, exists := table.entries[table.target]
	if !exists {
		table.target = leader.Source
		return table.target, true
	}
	if leader.Source == table.target {
		return table.target, true
	}

	hysteresis := b.cfg.Hysteresis
	if math.IsNaN(hysteresis) || hysteresis < 0 {
		hysteresis = 0
	}
	threshold := float64(current.Threat) * (1 + hysteresis)
	if float64(leader.Threat) > threshold {
		table.target = leader.Source
	}
	return table.target, true
}

// Transfer moves a fraction of the threat of one source to another.
func (b *AggroBoard) Transfer(from, to SourceID, ratio float64) error {
	if !(ratio > 0 && ratio <= 1) {
		return ErrBadRatio
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	found := false
	for _, table := range b.mobs {
		if _, ok := table.entries[from]; ok {
			found = true
			break
		}
	}
	if !found {
		return ErrUnknownSource
	}
	if from == to {
		return nil
	}

	for _, mob := range sortedMobIDs(b.mobs) {
		table := b.mobs[mob]
		fromEntry, ok := table.entries[from]
		if !ok {
			continue
		}

		toEntry, hasTo := table.entries[to]
		moved := transferAmount(fromEntry.Threat, ratio)
		limited := moved

		capacity := int64(math.MaxInt64)
		if b.cfg.MaxPerSource > 0 {
			capacity = b.cfg.MaxPerSource
		}
		if toEntry.Threat >= capacity {
			limited = 0
		} else if limited > capacity-toEntry.Threat {
			limited = capacity - toEntry.Threat
		}

		if !hasTo && len(table.entries) >= maxEntriesPerMob {
			continue
		}

		if limited > 0 {
			fromEntry.Threat -= limited
			table.entries[from] = fromEntry

			b.seq++
			toEntry = AggroEntry{
				Source: to,
				Threat: toEntry.Threat + limited,
				Seq:    b.seq,
			}
			table.entries[to] = toEntry
		} else if !hasTo {
			toEntry = AggroEntry{Source: to, Seq: b.seq}
			table.entries[to] = toEntry
		}

		table.restored = false
		b.clearZeroTauntLocked(table)
	}
	return nil
}

// Snapshot returns a sorted copy of one threat table.
func (b *AggroBoard) Snapshot(mob MobID) []AggroEntry {
	b.mu.Lock()
	defer b.mu.Unlock()

	table := b.mobs[mob]
	if table == nil || len(table.entries) == 0 {
		return nil
	}
	return sortedEntries(table.entries)
}

// Clear empties one threat table and returns the removed row count.
func (b *AggroBoard) Clear(mob MobID) int {
	b.mu.Lock()
	defer b.mu.Unlock()

	table := b.mobs[mob]
	if table == nil {
		return 0
	}
	removed := len(table.entries)
	delete(b.mobs, mob)
	return removed
}

// Drop removes one source from every threat table.
func (b *AggroBoard) Drop(src SourceID) int {
	b.mu.Lock()
	defer b.mu.Unlock()

	touched := 0
	for _, mob := range sortedMobIDs(b.mobs) {
		table := b.mobs[mob]
		if _, ok := table.entries[src]; !ok {
			continue
		}

		delete(table.entries, src)
		touched++

		if table.hasTaunt && table.tauntSource == src {
			table.hasTaunt = false
			table.tauntSource = ""
			table.tauntUntil = 0
			b.resetTargetLocked(table)
		}
		if table.hasTarget && table.target == src {
			table.hasTarget = false
			table.restored = false
		}
		if len(table.entries) == 0 {
			delete(b.mobs, mob)
		}
	}
	return touched
}

// TauntActive reports the active taunt source at now.
func (b *AggroBoard) TauntActive(mob MobID, now int64) (SourceID, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	table := b.mobs[mob]
	if table == nil || !table.hasTaunt {
		return "", false
	}
	b.reconcileTauntLocked(table, now)
	if !table.hasTaunt {
		return "", false
	}
	return table.tauntSource, true
}

// Restore overwrites one threat table with the given rows.
func (b *AggroBoard) Restore(mob MobID, entries []AggroEntry) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(entries) > maxEntriesPerMob {
		return ErrBadSnapshot
	}

	old := b.mobs[mob]
	restored := make(map[SourceID]AggroEntry, len(entries))
	var maxSeq uint64

	for _, entry := range entries {
		if entry.Threat < 0 {
			return ErrBadSnapshot
		}
		if b.cfg.MaxPerSource > 0 && entry.Threat > b.cfg.MaxPerSource {
			return ErrBadSnapshot
		}
		if _, duplicate := restored[entry.Source]; duplicate {
			return ErrBadSnapshot
		}
		if old != nil {
			if previous, ok := old.entries[entry.Source]; ok && entry.Seq < previous.Seq {
				return ErrBadSnapshot
			}
		}

		restored[entry.Source] = entry
		if entry.Seq > maxSeq {
			maxSeq = entry.Seq
		}
	}

	if len(restored) == 0 {
		delete(b.mobs, mob)
		if maxSeq > b.seq {
			b.seq = maxSeq
		}
		return nil
	}

	table := &mobThreat{entries: restored}
	if old != nil {
		table.lastDecay = old.lastDecay
		if old.hasTaunt {
			if entry, ok := restored[old.tauntSource]; ok && entry.Threat > 0 {
				table.hasTaunt = true
				table.tauntSource = old.tauntSource
				table.tauntUntil = old.tauntUntil
			}
		}
		if old.hasTarget {
			if _, ok := restored[old.target]; ok {
				table.target = old.target
				table.hasTarget = true
			}
		}
	}
	if !table.hasTarget {
		table.target = latestSource(restored)
		table.hasTarget = true
		table.restored = true
	}

	b.ensureMobsLocked()
	b.mobs[mob] = table
	if maxSeq > b.seq {
		b.seq = maxSeq
	}
	return nil
}

// Total returns the summed threat of one threat table.
func (b *AggroBoard) Total(mob MobID) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()

	table := b.mobs[mob]
	if table == nil {
		return 0
	}

	var total int64
	for _, entry := range table.entries {
		if total > math.MaxInt64-entry.Threat {
			return math.MaxInt64
		}
		total += entry.Threat
	}
	return total
}

func (b *AggroBoard) ensureMobsLocked() {
	if b.mobs == nil {
		b.mobs = make(map[MobID]*mobThreat)
	}
}

func (b *AggroBoard) scaledThreat(amount int64, kind ThreatKind) int64 {
	if kind == ThreatMelee {
		return amount
	}

	factor := b.cfg.RangedFactor
	if math.IsNaN(factor) || factor <= 0 {
		return 0
	}
	scaled := float64(amount) * factor
	if math.IsInf(scaled, 1) || scaled >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	return int64(scaled)
}

func addCapped(current, amount, max int64) (int64, bool) {
	if amount <= 0 {
		return current, false
	}
	if max > 0 && current >= max {
		return current, false
	}

	limit := int64(math.MaxInt64)
	if max > 0 {
		limit = max
	}
	if current >= limit {
		return current, false
	}
	if amount > limit-current {
		return limit, true
	}
	return current + amount, true
}

func decayOnce(value int64, percent int) int64 {
	if value <= 0 {
		return 0
	}
	if percent >= 100 {
		return 0
	}

	p := int64(percent)
	reduction := (value/100)*p + (value%100)*p/100
	return value - reduction
}

func transferAmount(value int64, ratio float64) int64 {
	if value <= 0 {
		return 0
	}
	if ratio == 1 {
		return value
	}

	moved := math.Floor(float64(value) * ratio)
	if moved <= 0 {
		return 0
	}
	if moved >= float64(math.MaxInt64) {
		return value
	}
	return int64(moved)
}

func sortedEntries(entries map[SourceID]AggroEntry) []AggroEntry {
	rows := make([]AggroEntry, 0, len(entries))
	for _, entry := range entries {
		rows = append(rows, entry)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Threat != rows[j].Threat {
			return rows[i].Threat > rows[j].Threat
		}
		if rows[i].Seq != rows[j].Seq {
			return rows[i].Seq > rows[j].Seq
		}
		return rows[i].Source < rows[j].Source
	})
	return rows
}

func sortedMobIDs(mobs map[MobID]*mobThreat) []MobID {
	ids := make([]MobID, 0, len(mobs))
	for id := range mobs {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		return ids[i] < ids[j]
	})
	return ids
}

func latestSource(entries map[SourceID]AggroEntry) SourceID {
	var latest AggroEntry
	first := true
	for _, entry := range entries {
		if first || entry.Seq > latest.Seq ||
			(entry.Seq == latest.Seq && entry.Source < latest.Source) {
			latest = entry
			first = false
		}
	}
	return latest.Source
}

func (b *AggroBoard) reconcileTauntLocked(table *mobThreat, now int64) {
	if !table.hasTaunt {
		return
	}

	entry, exists := table.entries[table.tauntSource]
	if now >= table.tauntUntil || !exists || entry.Threat <= 0 {
		table.hasTaunt = false
		table.tauntSource = ""
		table.tauntUntil = 0
		b.resetTargetLocked(table)
	}
}

func (b *AggroBoard) clearZeroTauntLocked(table *mobThreat) {
	if !table.hasTaunt {
		return
	}
	entry, exists := table.entries[table.tauntSource]
	if !exists || entry.Threat <= 0 {
		table.hasTaunt = false
		table.tauntSource = ""
		table.tauntUntil = 0
		b.resetTargetLocked(table)
	}
}

func (b *AggroBoard) resetTargetLocked(table *mobThreat) {
	table.restored = false
	if len(table.entries) == 0 {
		table.hasTarget = false
		table.target = ""
		return
	}
	table.target = sortedEntries(table.entries)[0].Source
	table.hasTarget = true
}

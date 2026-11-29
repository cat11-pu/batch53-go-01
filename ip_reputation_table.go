package task

import (
	"errors"
	"net/netip"
	"slices"
	"sync"
	"time"
)

var (
	ErrInvalidAddr     = errors.New("invalid address")
	ErrInvalidEvent    = errors.New("invalid event")
	ErrTableFull       = errors.New("table full")
	ErrSnapshotCorrupt = errors.New("snapshot corrupt")
)

const maxEventWeight = 1000

// Tier 是信誉分的分级结果。
type Tier int

const (
	TierNeutral Tier = iota + 1
	TierSuspect
	TierBlocked
)

// Event 是一次信誉事件及其权重。
type Event struct {
	Kind   string
	Weight int
}

// ReputationLimits 描述表容量、半衰期与分级阈值。
type ReputationLimits struct {
	MaxEntries   int
	HalfLife     time.Duration
	InitialScore int
	SuspectBelow int
	BlockedBelow int
}

// ReputationEntry 是一个 IP 的信誉台账。
type ReputationEntry struct {
	Addr        netip.Addr
	Score       int
	Hits        int
	Updated     time.Time
	Whitelisted bool
}

// Table 维护 IP 到信誉分的映射。
type Table struct {
	cfg     ReputationLimits
	mu      sync.RWMutex
	entries map[netip.Addr]ReputationEntry
}

// NewTable 使用给定边界构造信誉表。
func NewTable(cfg ReputationLimits) *Table {
	return &Table{cfg: cfg, entries: make(map[netip.Addr]ReputationEntry)}
}

// Limits 返回构造时的边界配置。
func (t *Table) Limits() ReputationLimits {
	return t.cfg
}

// Observe 记录一次事件并返回更新后的条目。
func (t *Table) Observe(ip netip.Addr, ev Event, now time.Time) (ReputationEntry, error) {
	ip = ip.Unmap()
	if !ip.IsValid() {
		return ReputationEntry{}, ErrInvalidAddr
	}
	if ev.Weight > maxEventWeight || ev.Weight < -maxEventWeight {
		return ReputationEntry{}, ErrInvalidEvent
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if e, ok := t.entries[ip]; ok {
		if !e.Whitelisted {
			e.Score, _ = t.decay(e.Score, e.Updated, now)
		}
		e.Score += ev.Weight
		if e.Score < 0 {
			e.Score = 0
		}
		e.Hits++
		if now.After(e.Updated) {
			e.Updated = now
		}
		t.entries[ip] = e
		return e, nil
	}

	if len(t.entries) >= t.cfg.MaxEntries {
		victim, ok := t.evictionCandidate(now)
		if !ok {
			return ReputationEntry{}, ErrTableFull
		}
		delete(t.entries, victim)
	}

	e := ReputationEntry{
		Addr:    ip,
		Score:   t.cfg.InitialScore + ev.Weight,
		Hits:    1,
		Updated: now,
	}
	if e.Score < 0 {
		e.Score = 0
	}
	t.entries[ip] = e
	return e, nil
}

// Score 返回给定时刻的衰减后分数。
func (t *Table) Score(ip netip.Addr, now time.Time) (int, bool) {
	ip = ip.Unmap()
	if !ip.IsValid() {
		return 0, false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	e, ok := t.entries[ip]
	if !ok {
		return 0, false
	}
	if e.Whitelisted {
		return e.Score, true
	}
	s, _ := t.decay(e.Score, e.Updated, now)
	return s, true
}

// Classify 返回给定时刻的分级。
func (t *Table) Classify(ip netip.Addr, now time.Time) Tier {
	s, _ := t.Score(ip, now)
	switch {
	case s >= t.cfg.BlockedBelow:
		return TierBlocked
	case s >= t.cfg.SuspectBelow:
		return TierSuspect
	default:
		return TierNeutral
	}
}

// Decay 按半衰期推进全表并返回被淘汰的条目数。
func (t *Table) Decay(now time.Time) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	removed := 0
	for ip, e := range t.entries {
		if e.Whitelisted {
			continue
		}
		s, u := t.decay(e.Score, e.Updated, now)
		if s == 0 {
			delete(t.entries, ip)
			removed++
			continue
		}
		e.Score = s
		e.Updated = u
		t.entries[ip] = e
	}
	return removed
}

// Size 返回表中的条目数。
func (t *Table) Size() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.entries)
}

// Whitelist 把条目加入白名单。
func (t *Table) Whitelist(ip netip.Addr) error {
	ip = ip.Unmap()
	if !ip.IsValid() {
		return ErrInvalidAddr
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if e, ok := t.entries[ip]; ok {
		e.Whitelisted = true
		t.entries[ip] = e
		return nil
	}
	if len(t.entries) >= t.cfg.MaxEntries {
		victim, ok := t.evictionCandidate(time.Time{})
		if !ok {
			return ErrTableFull
		}
		delete(t.entries, victim)
	}
	t.entries[ip] = ReputationEntry{
		Addr:        ip,
		Score:       t.cfg.InitialScore,
		Whitelisted: true,
	}
	return nil
}

// Drop 删除指定条目。
func (t *Table) Drop(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.entries[ip]
	if !ok || e.Whitelisted {
		return false
	}
	delete(t.entries, ip)
	return true
}

// Snapshot 返回按地址升序排列的条目快照。
func (t *Table) Snapshot() ([]ReputationEntry, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]ReputationEntry, 0, len(t.entries))
	for _, e := range t.entries {
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b ReputationEntry) int {
		return a.Addr.Compare(b.Addr)
	})
	return out, nil
}

// Restore 用快照重建信誉表。
func (t *Table) Restore(entries []ReputationEntry) error {
	restored := make(map[netip.Addr]ReputationEntry, len(entries))
	for _, e := range entries {
		if !e.Addr.IsValid() {
			return ErrSnapshotCorrupt
		}
		if e.Score < 0 {
			return ErrSnapshotCorrupt
		}
		e.Addr = e.Addr.Unmap()
		if _, dup := restored[e.Addr]; dup {
			return ErrSnapshotCorrupt
		}
		restored[e.Addr] = e
	}
	if len(entries) > t.cfg.MaxEntries {
		return ErrTableFull
	}
	t.mu.Lock()
	t.entries = restored
	t.mu.Unlock()
	return nil
}

// decay 按半衰期闭式计算 score 在 now 时刻的衰减值，并把 Updated
// 推进整数个半衰期，保留不足一个半衰期的余量，保证结果与 Decay
// 调用次数、顺序无关。
func (t *Table) decay(score int, updated, now time.Time) (int, time.Time) {
	if t.cfg.HalfLife <= 0 || score <= 0 || !now.After(updated) {
		return score, updated
	}
	n := int(now.Sub(updated) / t.cfg.HalfLife)
	if n <= 0 {
		return score, updated
	}
	return score >> uint(n), updated.Add(time.Duration(n) * t.cfg.HalfLife)
}

// evictionCandidate 选出应被淘汰的普通条目：分数升序，分数相同按
// Updated 升序。没有可淘汰的普通条目时返回 false。
func (t *Table) evictionCandidate(now time.Time) (netip.Addr, bool) {
	var victim netip.Addr
	var victimScore int
	var victimUpdated time.Time
	found := false
	for ip, e := range t.entries {
		if e.Whitelisted {
			continue
		}
		s, _ := t.decay(e.Score, e.Updated, now)
		if !found || s < victimScore || (s == victimScore && e.Updated.Before(victimUpdated)) {
			victim, victimScore, victimUpdated = ip, s, e.Updated
			found = true
		}
	}
	return victim, found
}

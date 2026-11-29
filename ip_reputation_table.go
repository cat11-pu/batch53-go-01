package task

import (
	"errors"
	"net/netip"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidAddr     = errors.New("invalid address")
	ErrInvalidEvent    = errors.New("invalid event")
	ErrTableFull       = errors.New("table full")
	ErrSnapshotCorrupt = errors.New("snapshot corrupt")
)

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
	cfg ReputationLimits
}

// NewTable 使用给定边界构造信誉表。
func NewTable(cfg ReputationLimits) *Table {
	return &Table{cfg: cfg}
}

// Limits 返回构造时的边界配置。
func (t *Table) Limits() ReputationLimits {
	return ReputationLimits{}
}

// Observe 记录一次事件并返回更新后的条目。
func (t *Table) Observe(ip netip.Addr, ev Event, now time.Time) (ReputationEntry, error) {
	return ReputationEntry{}, errNotImplemented
}

// Score 返回给定时刻的衰减后分数。
func (t *Table) Score(ip netip.Addr, now time.Time) (int, bool) {
	return 0, false
}

// Classify 返回给定时刻的分级。
func (t *Table) Classify(ip netip.Addr, now time.Time) Tier {
	return 0
}

// Decay 按半衰期推进全表并返回被淘汰的条目数。
func (t *Table) Decay(now time.Time) int {
	return 0
}

// Size 返回表中的条目数。
func (t *Table) Size() int {
	return 0
}

// Whitelist 把条目加入白名单。
func (t *Table) Whitelist(ip netip.Addr) error {
	return errNotImplemented
}

// Drop 删除指定条目。
func (t *Table) Drop(ip netip.Addr) bool {
	return false
}

// Snapshot 返回按地址升序排列的条目快照。
func (t *Table) Snapshot() ([]ReputationEntry, error) {
	return nil, errNotImplemented
}

// Restore 用快照重建信誉表。
func (t *Table) Restore(entries []ReputationEntry) error {
	return errNotImplemented
}

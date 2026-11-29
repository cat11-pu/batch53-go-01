package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidConfig    = errors.New("invalid config")
	ErrInvalidCount     = errors.New("invalid count")
	ErrUnknownPlan      = errors.New("unknown plan")
	ErrPlanSealed       = errors.New("plan sealed")
	ErrOverflowFull     = errors.New("overflow full")
	ErrInsufficient     = errors.New("insufficient quantity")
	ErrRollbackConflict = errors.New("rollback conflict")
)

// ItemID 是物品编号。
type ItemID string

// TokenID 是入库单的回滚凭据。
type TokenID string

// Quality 是物品品质。
type Quality int

const (
	QualityCommon Quality = iota
	QualityRare
	QualityEpic
)

// ItemSpec 描述单个物品的属性；Cap 为 0 表示沿用品质或默认堆叠上限。
type ItemSpec struct {
	Quality Quality
	Cap     int64
}

// BagConfig 是背包的容量与溢出缓冲配置。
type BagConfig struct {
	Slots        int
	DefaultCap   int64
	QualityCaps  map[Quality]int64
	Items        map[ItemID]ItemSpec
	OverflowSize int
	OverflowTTL  time.Duration
}

// OverflowEntry 是溢出缓冲中的一条待取回记录。
type OverflowEntry struct {
	Seq      int
	Item     ItemID
	Count    int64
	ExpireAt int64
}

// AddResult 描述一次入库的落位结果。
type AddResult struct {
	Token      TokenID
	Placed     int64
	Overflowed int64
	NewSlots   int
}

// StackPlan 记录一张入库单的可回滚信息。
type StackPlan struct {
	Token   TokenID
	Item    ItemID
	Count   int64
	Created int64
}

// SlotState 是单个槽位的快照。
type SlotState struct {
	Slot  int
	Item  ItemID
	Count int64
	Cap   int64
	Seq   int
	Bound bool
}

// Snapshot 是背包某一时刻的完整快照。
type Snapshot struct {
	Slots    []SlotState
	Overflow []OverflowEntry
	NextSeq  int
}

// LogEntry 是增量日志中的一条记录。
type LogEntry struct {
	Kind  string
	Item  ItemID
	Count int64
	At    int64
}

// StackBag 负责物品入库、消耗、合并与溢出缓冲。
type StackBag struct {
	cfg BagConfig
}

func NewStackBag(cfg BagConfig) *StackBag {
	return &StackBag{cfg: cfg}
}

func (b *StackBag) Add(item ItemID, count int64) (AddResult, error) {
	return AddResult{}, errNotImplemented
}

func (b *StackBag) Remove(item ItemID, count int64) (int64, error) {
	return 0, errNotImplemented
}

func (b *StackBag) Merge(item ItemID) int {
	return 0
}

func (b *StackBag) Overflow() []OverflowEntry {
	return nil
}

func (b *StackBag) Commit(token TokenID) error {
	return errNotImplemented
}

func (b *StackBag) Rollback(token TokenID) error {
	return errNotImplemented
}

func (b *StackBag) Slots(item ItemID) []int64 {
	return nil
}

func (b *StackBag) SetQualityCap(q Quality, cap int64) error {
	return errNotImplemented
}

func (b *StackBag) SetBound(item ItemID, bound bool) error {
	return errNotImplemented
}

func (b *StackBag) Snapshot() Snapshot {
	return Snapshot{}
}

func (b *StackBag) Replay(entries []LogEntry) error {
	return errNotImplemented
}

func (b *StackBag) PurgeOverflow(now int64) int {
	return 0
}

func (b *StackBag) Log() []LogEntry {
	return nil
}

package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidPass    = errors.New("invalid pass")
	ErrInvalidDecl    = errors.New("invalid declaration")
	ErrUnknownPass    = errors.New("unknown pass")
	ErrOrderMismatch  = errors.New("order mismatch")
	ErrDuplicateOrder = errors.New("duplicate pass in order")
	ErrBarrierBudget  = errors.New("barrier budget exceeded")
	ErrBadSnapshot    = errors.New("bad snapshot")
)

// StateKind 是资源在通道里的可见状态。
type StateKind int

const (
	StateUndefined StateKind = iota
	StateVertexRead
	StatePixelWrite
	StateComputeRead
	StateCopySource
)

// QueueKind 是执行队列。
type QueueKind int

const (
	QueueGraphics QueueKind = iota + 1
	QueueCompute
	QueueCopy
)

// ResourceState 是一个资源在某个队列下的状态。
type ResourceState struct {
	Resource string
	State    StateKind
	Queue    QueueKind
}

// BarrierOp 是一条资源状态迁移屏障。
type BarrierOp struct {
	Pass string
	From ResourceState
	To   ResourceState
}

// BarrierLimits 是规划器的硬上限。
type BarrierLimits struct {
	MaxBarriers int
	MaxPasses   int
}

// BarrierStats 是规划器计数。
type BarrierStats struct {
	Passes   int
	Declared int
	Barriers int
	Merged   int
	Budget   int
}

// PassDecl 是一个通道的屏障声明。
type PassDecl struct {
	Pass string
	Ops  []BarrierOp
}

// BarrierSnapshot 是可导出的规划器状态。
type BarrierSnapshot struct {
	Passes []PassDecl
}

// BarrierPlanBuilder 收集声明并生成最小屏障序列。
type BarrierPlanBuilder struct {
	mu     sync.Mutex
	limits BarrierLimits
}

// NewBuilder 建立屏障规划器。
func NewBuilder(limits BarrierLimits) *BarrierPlanBuilder {
	return &BarrierPlanBuilder{limits: limits}
}

// Declare 登记一个通道对某个资源的状态迁移。
func (b *BarrierPlanBuilder) Declare(pass string, before, after ResourceState) error {
	return errNotImplemented
}

// Insert 在通道末尾追加一条显式屏障。
func (b *BarrierPlanBuilder) Insert(pass string, op BarrierOp) error {
	return errNotImplemented
}

// Plan 按给定通道顺序生成屏障序列。
func (b *BarrierPlanBuilder) Plan(order []string) ([]BarrierOp, error) {
	return nil, errNotImplemented
}

// Merge 对给定屏障序列做归并。
func (b *BarrierPlanBuilder) Merge(ops []BarrierOp) ([]BarrierOp, error) {
	return nil, errNotImplemented
}

// Clear 清空一个通道的全部声明。
func (b *BarrierPlanBuilder) Clear(pass string) error {
	return errNotImplemented
}

// Passes 按登记顺序返回通道名。
func (b *BarrierPlanBuilder) Passes() []string {
	return nil
}

// LastPlan 返回最近一次成功规划的结果。
func (b *BarrierPlanBuilder) LastPlan() []BarrierOp {
	return nil
}

// Stats 返回规划器计数。
func (b *BarrierPlanBuilder) Stats() BarrierStats {
	return BarrierStats{}
}

// Snapshot 导出声明状态。
func (b *BarrierPlanBuilder) Snapshot() BarrierSnapshot {
	return BarrierSnapshot{}
}

// Restore 用快照整份替换声明状态。
func (b *BarrierPlanBuilder) Restore(s BarrierSnapshot) error {
	return errNotImplemented
}

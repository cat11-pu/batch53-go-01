package task

import (
	"errors"
	"sync"
)

// 未完成实现时统一返回的错误；补齐实现后所有导出方法都应改写为真实语义。
var errNotImplemented = errors.New("not implemented")

// 对外错误码，测试与题面引用同一批名字。
var (
	ErrInvalidTree     = errors.New("invalid tree")
	ErrDuplicateNode   = errors.New("duplicate node id")
	ErrTreeTooDeep     = errors.New("tree too deep")
	ErrNoTree          = errors.New("tree not built")
	ErrInvalidBudget   = errors.New("invalid budget")
	ErrInvalidPlane    = errors.New("invalid plane")
	ErrNoFrame         = errors.New("frame not started")
	ErrUnknownNode     = errors.New("unknown node")
	ErrBudgetExhausted = errors.New("visit budget exhausted")
	ErrNoPreviousFrame = errors.New("no previous frame")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
)

// Plane 是平面方程 NX*x+NY*y+NZ*z+D 的系数，非负一侧算视锥内侧。
type Plane struct {
	NX float32
	NY float32
	NZ float32
	D  float32
}

// Box 是轴对齐包围盒。
type Box struct {
	MinX float32
	MinY float32
	MinZ float32
	MaxX float32
	MaxY float32
	MaxZ float32
}

// BVHNode 是层次包围体节点，Children 为空表示叶子。
type BVHNode struct {
	ID       uint32
	Bounds   Box
	Children []*BVHNode
}

// VisitState 是一次节点判定的结果。
type VisitState int

// 判定结果取值。
const (
	VisitOutside VisitState = iota
	VisitInside
	VisitCrossing
	VisitUnknown
)

// NodeVisit 是一次访问的返回值。
type NodeVisit struct {
	NodeID uint32
	State  VisitState
	Spend  int
}

// CullSnapshot 是整份可恢复的遍历状态。
type CullSnapshot struct {
	Frame     uint64
	Visible   []uint32
	Budget    int
	Remaining int
}

// CullStats 汇总逐帧统计。
type CullStats struct {
	Frames   int
	Nodes    int
	Inside   int
	Outside  int
	Crossing int
	Unknown  int
	Reused   int
}

// FrustumTraversal 在层次包围体上执行带访问预算的视锥剔除。
type FrustumTraversal struct {
	mu sync.RWMutex
}

// NewFrustumTraversal 建立一次新的遍历器。
func NewFrustumTraversal() *FrustumTraversal {
	return &FrustumTraversal{}
}

// Build 装载层次包围体。
func (f *FrustumTraversal) Build(root *BVHNode) error {
	return errNotImplemented
}

// BeginFrame 载入六个裁剪平面与每帧访问预算。
func (f *FrustumTraversal) BeginFrame(planes [6]Plane, budget int) error {
	return errNotImplemented
}

// Visit 判定单个节点并消耗一格预算。
func (f *FrustumTraversal) Visit(nodeID uint32) (NodeVisit, error) {
	return NodeVisit{}, errNotImplemented
}

// Visible 返回本帧判定为可见的节点，升序。
func (f *FrustumTraversal) Visible() []uint32 {
	return nil
}

// Pending 返回跨面但尚未下探完的节点，升序。
func (f *FrustumTraversal) Pending() []uint32 {
	return nil
}

// ReuseLastFrame 复用上一帧可见集并重新测试其祖先。
func (f *FrustumTraversal) ReuseLastFrame() error {
	return errNotImplemented
}

// Snapshot 导出本帧遍历状态。
func (f *FrustumTraversal) Snapshot() CullSnapshot {
	return CullSnapshot{}
}

// Restore 整份替换遍历状态。
func (f *FrustumTraversal) Restore(snap CullSnapshot) error {
	return errNotImplemented
}

// Stats 返回当前统计计数。
func (f *FrustumTraversal) Stats() CullStats {
	return CullStats{}
}

// BudgetLeft 返回本帧剩余可访问节点数。
func (f *FrustumTraversal) BudgetLeft() int {
	return 0
}

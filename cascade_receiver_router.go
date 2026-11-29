package task

import (
	"errors"
	"sync"
)

// 未完成实现时统一返回的错误；补齐实现后所有导出方法都应改写为真实语义。
var errNotImplemented = errors.New("not implemented")

// 对外错误码，测试与题面引用同一批名字。
var (
	ErrInvalidSplits     = errors.New("invalid splits")
	ErrInvalidHysteresis = errors.New("invalid hysteresis")
	ErrInvalidView       = errors.New("invalid view")
	ErrNoSplits          = errors.New("splits not set")
	ErrNoFrame           = errors.New("frame not started")
	ErrInvalidObject     = errors.New("invalid object")
	ErrInvalidBounds     = errors.New("invalid bounds")
	ErrCascadeFull       = errors.New("cascade full")
	ErrInvalidSnapshot   = errors.New("invalid snapshot")
)

// Sphere 是接收体的包围球，深度沿视图 Z 轴。
type Sphere struct {
	CenterZ float32
	Radius  float32
}

// CascadeLimits 是级联数量、每级配额与滞回比例的配置；零值字段按默认值处理。
type CascadeLimits struct {
	MaxCascades   int
	PerCascadeCap int
	Hysteresis    float32
}

// ViewDesc 描述一帧的视图参数。
type ViewDesc struct {
	CameraZ  float32
	FarPlane float32
	Frame    uint64
}

// CascadePick 是一个接收体的归属结果。
type CascadePick struct {
	Object   uint32
	Cascade  int
	Weight   float32
	Span     int
	Degraded bool
}

// RouterSnapshot 是整份可恢复的归属状态。
type RouterSnapshot struct {
	Frame  uint64
	Splits []float32
	Picks  map[uint32]CascadePick
}

// RouterStats 汇总分帧统计。
type RouterStats struct {
	Frames   int
	Assigned int
	Degraded int
	Switches int
	Full     int
}

// CascadeReceiverRouter 为每个接收体选择阴影级联并给出混合权重。
type CascadeReceiverRouter struct {
	limits CascadeLimits
	mu     sync.RWMutex
}

// NewRouter 建立路由器。
func NewRouter(limits CascadeLimits) *CascadeReceiverRouter {
	return &CascadeReceiverRouter{limits: limits}
}

// SetSplits 设置级联深度划分。
func (r *CascadeReceiverRouter) SetSplits(splits []float32) error {
	return errNotImplemented
}

// SetHysteresis 调整滞回比例。
func (r *CascadeReceiverRouter) SetHysteresis(ratio float32) error {
	return errNotImplemented
}

// BeginFrame 开始一帧并重置每级计数。
func (r *CascadeReceiverRouter) BeginFrame(view ViewDesc) error {
	return errNotImplemented
}

// Assign 为接收体选择级联。
func (r *CascadeReceiverRouter) Assign(objID uint32, bounds Sphere) (CascadePick, error) {
	return CascadePick{}, errNotImplemented
}

// Picks 返回某一级联内的接收体，按编号升序。
func (r *CascadeReceiverRouter) Picks(cascade int) []uint32 {
	return nil
}

// Pick 查询某个接收体本帧的归属。
func (r *CascadeReceiverRouter) Pick(objID uint32) (CascadePick, bool) {
	return CascadePick{}, false
}

// CascadeCount 返回当前级联数量。
func (r *CascadeReceiverRouter) CascadeCount() int {
	return 0
}

// Snapshot 导出整份归属状态。
func (r *CascadeReceiverRouter) Snapshot() RouterSnapshot {
	return RouterSnapshot{}
}

// Restore 整份替换归属状态。
func (r *CascadeReceiverRouter) Restore(snap RouterSnapshot) error {
	return errNotImplemented
}

// Stats 返回当前统计计数。
func (r *CascadeReceiverRouter) Stats() RouterStats {
	return RouterStats{}
}

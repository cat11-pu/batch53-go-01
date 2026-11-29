package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrEmptyBlock  = errors.New("empty audio block")
	ErrBadConfig   = errors.New("invalid aec configuration")
	ErrBadSnapshot = errors.New("inconsistent aec snapshot")
)

// AecConfig 配置参考缓冲容量、互相关搜索窗与延迟修正策略。
type AecConfig struct {
	BufferCapacity  int
	SearchWindow    int
	DriftThreshold  int
	DriftStep       int
	MaxCorrection   int
	ConfidenceFloor float64
}

// AecSnapshot 是参考缓冲与延迟估计的可恢复状态。
type AecSnapshot struct {
	Delay      int
	Confidence float64
	WrapCount  uint64
	Frozen     bool
	DoubleTalk bool
	Pending    int
	Reference  []int16
}

// EchoTap 维护参考信号环形窗口并把参考与采集对齐。
type EchoTap struct {
	cfg AecConfig
}

// NewEchoTap 按给定配置建立参考缓冲。
func NewEchoTap(cfg AecConfig) *EchoTap {
	return &EchoTap{cfg: cfg}
}

// PushReference 追加一段参考信号。
func (e *EchoTap) PushReference(pcm []int16) error {
	return errNotImplemented
}

// PushCapture 追加一段采集信号并返回对齐后的残差。
func (e *EchoTap) PushCapture(pcm []int16) ([]int16, error) {
	return nil, errNotImplemented
}

// EstimateDelay 返回当前估计的参考-采集延迟与置信度。
func (e *EchoTap) EstimateDelay() (int, float64) {
	return 0, 0
}

// SetDoubleTalk 标记当前是否处于双讲状态。
func (e *EchoTap) SetDoubleTalk(on bool) {}

// Freeze 冻结自适应，保留当前延迟估计。
func (e *EchoTap) Freeze() error {
	return errNotImplemented
}

// Unfreeze 解除冻结，并把冻结期累计的漂移受限地一次性应用。
func (e *EchoTap) Unfreeze() error {
	return errNotImplemented
}

// Capacity 返回参考缓冲的样本容量。
func (e *EchoTap) Capacity() int {
	return 0
}

// WrapCount 返回参考缓冲累计被覆盖的样本数。
func (e *EchoTap) WrapCount() uint64 {
	return 0
}

// Pending 返回参考缓冲中尚未被覆盖的有效样本数。
func (e *EchoTap) Pending() int {
	return 0
}

// Snapshot 导出一份可恢复的延迟估计状态。
func (e *EchoTap) Snapshot() AecSnapshot {
	return AecSnapshot{}
}

// Restore 用快照整体替换当前状态。
func (e *EchoTap) Restore(s AecSnapshot) error {
	return errNotImplemented
}

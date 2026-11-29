package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrBadPTS            = errors.New("timestamp out of wrap period")
	ErrOutOfOrder        = errors.New("too many out-of-order samples")
	ErrJumpTooLarge      = errors.New("timestamp jump exceeds limit")
	ErrWrapBaseExceeded  = errors.New("wrap base exceeds limit")
	ErrTimelineBackwards = errors.New("unwrapped timeline would move backwards")
	ErrBadSnapshot       = errors.New("inconsistent unwrap snapshot")
)

// TimestampConfig 配置 33 位回绕周期、跳变上限与乱序容忍。
type TimestampConfig struct {
	WrapPeriod          uint64
	MaxJump             int64
	MaxWrapBase         int64
	RegressionTolerance int
}

// UnwrapSnapshot 是展开时间线的可恢复状态。
type UnwrapSnapshot struct {
	LastRaw         uint64
	LastOutput      int64
	LastPCR         uint64
	WrapBase        int64
	Shift           int64
	Regressions     int
	Discontinuities int
	Seen            bool
	PendingReanchor bool
	Epoch           int64
	PCRBase         int64
	HasPCR          bool
}

// Timestamp 把 33 位 PTS 与 PCR 展开成单调的 64 位播放时间线。
type Timestamp struct {
	cfg TimestampConfig
}

// NewTimestamp 按给定配置建立展开器。
func NewTimestamp(cfg TimestampConfig) *Timestamp {
	return &Timestamp{cfg: cfg}
}

// Unwrap 展开一个 33 位显示时间戳。
func (t *Timestamp) Unwrap(pts33 uint64) (int64, error) {
	return 0, errNotImplemented
}

// ObserveProgramClock 观察一个 33 位节目时钟参考值。
func (t *Timestamp) ObserveProgramClock(pcr33 uint64) error {
	return errNotImplemented
}

// SetWrapEpoch 设置时间线基准。
func (t *Timestamp) SetWrapEpoch(epoch int64) error {
	return errNotImplemented
}

// MarkDiscontinuity 标记时间线不连续，下一个样本重新锚定。
func (t *Timestamp) MarkDiscontinuity() error {
	return errNotImplemented
}

// Offset 返回当前施加在原始时间戳上的偏移量。
func (t *Timestamp) Offset() int64 {
	return 0
}

// Regressions 返回累计乱序样本数。
func (t *Timestamp) Regressions() int {
	return 0
}

// Discontinuities 返回累计不连续标记数。
func (t *Timestamp) Discontinuities() int {
	return 0
}

// WrapBase 返回当前回绕基数。
func (t *Timestamp) WrapBase() int64 {
	return 0
}

// Snapshot 导出一份可恢复的展开状态。
func (t *Timestamp) Snapshot() UnwrapSnapshot {
	return UnwrapSnapshot{}
}

// Restore 用快照整体替换当前状态。
func (t *Timestamp) Restore(s UnwrapSnapshot) error {
	return errNotImplemented
}

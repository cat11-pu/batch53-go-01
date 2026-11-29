package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	// ErrInvalidConfig 表示容量、字节上限等配置不合法。
	ErrInvalidConfig = errors.New("invalid config")
	// ErrFrameLimit 表示待出队帧数或字节数超过硬上限。
	ErrFrameLimit = errors.New("frame limit exceeded")
	// ErrInvalidDepth 表示目标深度超出允许区间。
	ErrInvalidDepth = errors.New("invalid target depth")
	// ErrStalePacket 表示序号已经出队或落在可接受窗口之外。
	ErrStalePacket = errors.New("stale packet")
	// ErrDuplicate 表示同序号包已在队列中。
	ErrDuplicate = errors.New("duplicate packet")
)

const (
	// DefaultTargetDepthMs 是新建缓冲的默认目标深度。
	DefaultTargetDepthMs = 60
	// MaxTargetDepthMs 是目标深度允许的上限。
	MaxTargetDepthMs = 500
)

// JitterConfig 描述抖动缓冲的容量与初始深度。
type JitterConfig struct {
	MaxFrames     int
	MaxBytes      int
	TargetDepthMs int
}

// AudioFrame 是一个已入队的音频帧。
type AudioFrame struct {
	Seq     uint16
	Ts      uint32
	Payload []byte
}

// JitterSnapshot 是抖动缓冲的可恢复快照。
type JitterSnapshot struct {
	NextSeq       uint16
	TargetDepthMs int
	Frames        []AudioFrame
	Rebases       int
	Underruns     int
}

// JitterMetrics 是抖动缓冲的累计计数。
type JitterMetrics struct {
	Received  int
	LateDrops int
	Overflows int
	Rebases   int
	Underruns int
}

// JitterBuffer 是按 16 位序号维护的音频抖动缓冲。
type JitterBuffer struct {
	cfg JitterConfig
}

// NewJitterBuffer 按配置构造抖动缓冲。
func NewJitterBuffer(cfg JitterConfig) (*JitterBuffer, error) {
	return &JitterBuffer{cfg: cfg}, nil
}

// Push 把一个音频帧放入缓冲。
func (b *JitterBuffer) Push(seq uint16, ts uint32, payload []byte) error {
	return errNotImplemented
}

// Pop 在满足目标深度时取出最早的一帧。
func (b *JitterBuffer) Pop(now time.Time) (AudioFrame, bool) {
	return AudioFrame{}, false
}

// SetTargetDepth 设置自适应目标深度，单位毫秒。
func (b *JitterBuffer) SetTargetDepth(ms int) error {
	return errNotImplemented
}

// TargetDepth 返回当前目标深度，单位毫秒。
func (b *JitterBuffer) TargetDepth() int {
	return 0
}

// Rebase 以给定序号为新基准重新锚定缓冲。
func (b *JitterBuffer) Rebase(seq uint16) error {
	return errNotImplemented
}

// Pending 返回待出队帧数。
func (b *JitterBuffer) Pending() int {
	return 0
}

// Metrics 返回累计计数。
func (b *JitterBuffer) Metrics() JitterMetrics {
	return JitterMetrics{}
}

// Snapshot 导出缓冲状态。
func (b *JitterBuffer) Snapshot() JitterSnapshot {
	return JitterSnapshot{}
}

// Restore 用快照覆盖缓冲状态。
func (b *JitterBuffer) Restore(s JitterSnapshot) error {
	return errNotImplemented
}

// SetLimits 重设帧数与字节数上限。
func (b *JitterBuffer) SetLimits(maxFrames, maxBytes int) error {
	return errNotImplemented
}

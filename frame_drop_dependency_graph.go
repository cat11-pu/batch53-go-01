package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidFrame     = errors.New("invalid video frame")
	ErrDuplicateFrame   = errors.New("duplicate frame id")
	ErrFrameTooLarge    = errors.New("frame exceeds queue byte limit")
	ErrMissingReference = errors.New("missing reference frame")
	ErrGopTooLarge      = errors.New("gop frame limit exceeded")
	ErrQueueFull        = errors.New("queue byte limit exceeded")
	ErrUnknownGop       = errors.New("unknown gop")
	ErrUnknownFrame     = errors.New("unknown frame")
	ErrInFlightLimit    = errors.New("in-flight retransmit limit exceeded")
	ErrInvalidCapacity  = errors.New("invalid queue capacity")
	ErrBadSnapshot      = errors.New("inconsistent queue snapshot")
)

// VideoFrame 是一个待发送的视频帧及其参考关系。
type VideoFrame struct {
	ID     uint64
	GopID  uint32
	RefIDs []uint64
	IDR    bool
	Bytes  int
}

// QueueConfig 配置队列字节上限、单 GOP 帧数与在飞重传上限。
type QueueConfig struct {
	MaxBytes     int
	MaxGopFrames int
	MaxInFlight  int
}

// QueueSnapshot 是发送队列的可恢复状态。
type QueueSnapshot struct {
	Frames     []VideoFrame
	Pinned     []uint32
	Retransmit []uint64
	Dropped    int
	FreedBytes int64
}

// GopChain 按参考依赖维护发送队列与丢弃闭包。
type GopChain struct {
	cfg QueueConfig
}

// NewGopChain 按给定配置建立发送队列。
func NewGopChain(cfg QueueConfig) *GopChain {
	return &GopChain{cfg: cfg}
}

// Enqueue 把一个视频帧放入发送队列。
func (g *GopChain) Enqueue(f VideoFrame) error {
	return errNotImplemented
}

// DropToFit 按最旧 GOP 整链淘汰，直到总字节不大于目标值。
func (g *GopChain) DropToFit(bytes int) int {
	return 0
}

// Pin 保护一个 GOP 不被淘汰。
func (g *GopChain) Pin(gopID uint32) error {
	return errNotImplemented
}

// Unpin 解除一个 GOP 的保护。
func (g *GopChain) Unpin(gopID uint32) error {
	return errNotImplemented
}

// SetQueueCap 修改队列的字节上限。
func (g *GopChain) SetQueueCap(bytes int) error {
	return errNotImplemented
}

// Retransmit 把一帧标记为在飞重传。
func (g *GopChain) Retransmit(id uint64) error {
	return errNotImplemented
}

// Len 返回队列中的帧数。
func (g *GopChain) Len() int {
	return 0
}

// QueueBytes 返回队列占用的字节数。
func (g *GopChain) QueueBytes() int {
	return 0
}

// Dropped 返回累计淘汰的帧数。
func (g *GopChain) Dropped() int {
	return 0
}

// FreedBytes 返回累计释放的字节数。
func (g *GopChain) FreedBytes() int64 {
	return 0
}

// Snapshot 导出一份可恢复的队列状态。
func (g *GopChain) Snapshot() QueueSnapshot {
	return QueueSnapshot{}
}

// Restore 用快照整体替换当前队列状态。
func (g *GopChain) Restore(s QueueSnapshot) error {
	return errNotImplemented
}

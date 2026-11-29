package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidKind   = errors.New("invalid resource kind")
	ErrInvalidSize   = errors.New("invalid size")
	ErrPoolFull      = errors.New("pool full")
	ErrQuotaExceeded = errors.New("kind quota exceeded")
	ErrUnknownHandle = errors.New("unknown handle")
	ErrStaleHandle   = errors.New("stale handle")
	ErrBadSnapshot   = errors.New("bad snapshot")
)

// ResourceKind 是资源类别。
type ResourceKind int

const (
	KindBuffer ResourceKind = iota + 1
	KindTexture
	KindSampler
)

// Handle 是租借句柄，代际用于识别被回收后重借的槽位。
type Handle struct {
	ID  uint64
	Gen uint32
}

// PoolCaps 是池的硬上限。
type PoolCaps struct {
	MaxTotalBytes int
	KindQuota     map[ResourceKind]int
	RetireFrames  uint64
	LeakFrames    uint64
}

// PoolEntry 是池内一条资源记录。
type PoolEntry struct {
	Handle    Handle
	Kind      ResourceKind
	Size      int
	Refs      int
	Pinned    bool
	Pending   bool
	RetiredAt uint64
}

// PoolStats 是池的计数快照。
type PoolStats struct {
	Frame      uint64
	Live       int
	Pending    int
	Pinned     int
	TotalBytes int
	Reclaimed  int
	Skipped    int
}

// PoolSnapshot 是可导出的池状态。
type PoolSnapshot struct {
	NextID    uint64
	Frame     uint64
	Reclaimed int
	Entries   []PoolEntry
}

// GpuPool 管理 GPU 资源的租借、引用计数与延迟回收。
type GpuPool struct {
	mu   sync.Mutex
	caps PoolCaps
}

// NewPool 建立资源池。
func NewPool(caps PoolCaps) *GpuPool {
	return &GpuPool{caps: caps}
}

// SetFrame 推进池的当前帧号。
func (p *GpuPool) SetFrame(frameID uint64) {}

// Acquire 租借一份资源。
func (p *GpuPool) Acquire(kind ResourceKind, size int) (Handle, error) {
	return Handle{}, errNotImplemented
}

// Retain 增加一次引用。
func (p *GpuPool) Retain(h Handle) error {
	return errNotImplemented
}

// Release 减少一次引用。
func (p *GpuPool) Release(h Handle) error {
	return errNotImplemented
}

// Pin 让条目在回收时被跳过。
func (p *GpuPool) Pin(h Handle) error {
	return errNotImplemented
}

// Unpin 取消 Pin。
func (p *GpuPool) Unpin(h Handle) error {
	return errNotImplemented
}

// Collect 回收延迟窗口已到期的条目。
func (p *GpuPool) Collect(frameID uint64) ([]PoolEntry, error) {
	return nil, errNotImplemented
}

// Leaked 报告疑似泄漏的条目，只报告不释放。
func (p *GpuPool) Leaked(frameID uint64) []PoolEntry {
	return nil
}

// Lookup 查询句柄对应的条目。
func (p *GpuPool) Lookup(h Handle) (PoolEntry, bool) {
	return PoolEntry{}, false
}

// Stats 返回池的计数快照。
func (p *GpuPool) Stats() PoolStats {
	return PoolStats{}
}

// Snapshot 导出池状态。
func (p *GpuPool) Snapshot() PoolSnapshot {
	return PoolSnapshot{}
}

// Restore 用快照整份替换池状态。
func (p *GpuPool) Restore(s PoolSnapshot) error {
	return errNotImplemented
}

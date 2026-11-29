package task

import (
	"errors"
	"sync"
)

var (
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
	mu sync.Mutex

	cfg QueueConfig

	frames     []VideoFrame
	ids        map[uint64]struct{}
	gopCounts  map[uint32]int
	queueBytes int

	pinned   map[uint32]struct{}
	pinOrder []uint32

	inFlight      map[uint64]struct{}
	inFlightOrder []uint64

	dropped    int
	freedBytes int64
}

// NewGopChain 按给定配置建立发送队列。
func NewGopChain(cfg QueueConfig) *GopChain {
	return &GopChain{
		cfg:       cfg,
		ids:       make(map[uint64]struct{}),
		gopCounts: make(map[uint32]int),
		pinned:    make(map[uint32]struct{}),
		inFlight:  make(map[uint64]struct{}),
	}
}

// Enqueue 把一个视频帧放入发送队列。
func (g *GopChain) Enqueue(f VideoFrame) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if f.ID == 0 || f.GopID == 0 || f.Bytes <= 0 {
		return ErrInvalidFrame
	}
	if _, exists := g.ids[f.ID]; exists {
		return ErrDuplicateFrame
	}
	if f.Bytes > g.cfg.MaxBytes {
		return ErrFrameTooLarge
	}
	if g.gopCounts[f.GopID] >= g.cfg.MaxGopFrames {
		return ErrGopTooLarge
	}
	for _, refID := range f.RefIDs {
		if _, exists := g.ids[refID]; !exists {
			return ErrMissingReference
		}
	}
	if g.queueBytes > g.cfg.MaxBytes || f.Bytes > g.cfg.MaxBytes-g.queueBytes {
		return ErrQueueFull
	}

	f.RefIDs = cloneIDs(f.RefIDs)
	g.frames = append(g.frames, f)
	g.ids[f.ID] = struct{}{}
	g.gopCounts[f.GopID]++
	g.queueBytes += f.Bytes
	return nil
}

// DropToFit 按最旧 GOP 整链淘汰，直到总字节不大于目标值。
//
// Pin 只保护调用时指定的 GOP，不扩张 Pin 集合。不过淘汰闭包只要包含任何
// 被 Pin 的 GOP，就会整体跳过，因此 Pin 非关键帧所在 GOP 时，其上游参考链
// 也不会被单独淘汰。
func (g *GopChain) DropToFit(bytes int) int {
	if bytes < 0 {
		return -1
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if g.queueBytes <= bytes {
		return 0
	}

	totalDropped := 0
	skipped := make(map[uint32]struct{})
	for g.queueBytes > bytes {
		gopID, ok := g.oldestGopLocked(skipped)
		if !ok {
			break
		}
		if _, protected := g.pinned[gopID]; protected {
			skipped[gopID] = struct{}{}
			continue
		}

		closure := g.dropClosureLocked(gopID)
		if len(closure) == 0 || g.closureContainsPinnedLocked(closure) {
			skipped[gopID] = struct{}{}
			continue
		}

		dropped, freed := g.removeFramesLocked(closure)
		if dropped == 0 {
			skipped[gopID] = struct{}{}
			continue
		}
		totalDropped += dropped
		g.dropped += dropped
		g.freedBytes += int64(freed)
	}

	return totalDropped
}

// Pin 保护一个 GOP 不被淘汰。
func (g *GopChain) Pin(gopID uint32) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.gopCounts[gopID] == 0 {
		return ErrUnknownGop
	}
	if _, exists := g.pinned[gopID]; exists {
		return nil
	}
	g.pinned[gopID] = struct{}{}
	g.pinOrder = append(g.pinOrder, gopID)
	return nil
}

// Unpin 解除一个 GOP 的保护。
func (g *GopChain) Unpin(gopID uint32) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.gopCounts[gopID] == 0 {
		return ErrUnknownGop
	}
	if _, exists := g.pinned[gopID]; !exists {
		return nil
	}
	delete(g.pinned, gopID)
	g.pinOrder = removeUint32(g.pinOrder, gopID)
	return nil
}

// SetQueueCap 修改队列的字节上限，但不立即淘汰已有帧。
func (g *GopChain) SetQueueCap(bytes int) error {
	if bytes <= 0 {
		return ErrInvalidCapacity
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg.MaxBytes = bytes
	return nil
}

// Retransmit 把一帧标记为在飞重传。
func (g *GopChain) Retransmit(id uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.ids[id]; !exists {
		return ErrUnknownFrame
	}
	if _, exists := g.inFlight[id]; exists {
		return nil
	}
	if len(g.inFlight) >= g.cfg.MaxInFlight {
		return ErrInFlightLimit
	}
	g.inFlight[id] = struct{}{}
	g.inFlightOrder = append(g.inFlightOrder, id)
	return nil
}

// Len 返回队列中的帧数。
func (g *GopChain) Len() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.frames)
}

// QueueBytes 返回队列占用的字节数。
func (g *GopChain) QueueBytes() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.queueBytes
}

// Dropped 返回累计淘汰的帧数。
func (g *GopChain) Dropped() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.dropped
}

// FreedBytes 返回累计释放的字节数。
func (g *GopChain) FreedBytes() int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.freedBytes
}

// Snapshot 导出一份可恢复的队列状态。
func (g *GopChain) Snapshot() QueueSnapshot {
	g.mu.Lock()
	defer g.mu.Unlock()

	frames := make([]VideoFrame, len(g.frames))
	for i, f := range g.frames {
		f.RefIDs = cloneIDs(f.RefIDs)
		frames[i] = f
	}
	return QueueSnapshot{
		Frames:     frames,
		Pinned:     append([]uint32(nil), g.pinOrder...),
		Retransmit: append([]uint64(nil), g.inFlightOrder...),
		Dropped:    g.dropped,
		FreedBytes: g.freedBytes,
	}
}

// Restore 用快照整体替换当前队列状态。
func (g *GopChain) Restore(s QueueSnapshot) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if s.Dropped < 0 || s.FreedBytes < 0 {
		return ErrBadSnapshot
	}

	frames := make([]VideoFrame, len(s.Frames))
	ids := make(map[uint64]struct{}, len(s.Frames))
	gopCounts := make(map[uint32]int)
	queueBytes := 0
	maxInt := int(^uint(0) >> 1)
	for i, f := range s.Frames {
		if f.ID == 0 || f.GopID == 0 || f.Bytes <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := ids[f.ID]; exists {
			return ErrBadSnapshot
		}
		if f.Bytes > maxInt-queueBytes {
			return ErrBadSnapshot
		}
		gopCounts[f.GopID]++
		if gopCounts[f.GopID] > g.cfg.MaxGopFrames {
			return ErrBadSnapshot
		}
		queueBytes += f.Bytes
		ids[f.ID] = struct{}{}

		f.RefIDs = cloneIDs(f.RefIDs)
		frames[i] = f
	}

	seen := make(map[uint64]struct{}, len(frames))
	for _, f := range frames {
		for _, refID := range f.RefIDs {
			if _, exists := ids[refID]; !exists {
				return ErrBadSnapshot
			}
			if _, exists := seen[refID]; !exists {
				return ErrBadSnapshot
			}
		}
		seen[f.ID] = struct{}{}
	}

	pinned := make(map[uint32]struct{}, len(s.Pinned))
	pinOrder := make([]uint32, 0, len(s.Pinned))
	for _, gopID := range s.Pinned {
		if gopCounts[gopID] == 0 {
			return ErrBadSnapshot
		}
		if _, exists := pinned[gopID]; exists {
			return ErrBadSnapshot
		}
		pinned[gopID] = struct{}{}
		pinOrder = append(pinOrder, gopID)
	}

	inFlight := make(map[uint64]struct{}, len(s.Retransmit))
	inFlightOrder := make([]uint64, 0, len(s.Retransmit))
	for _, id := range s.Retransmit {
		if _, exists := ids[id]; !exists {
			return ErrBadSnapshot
		}
		if _, exists := inFlight[id]; exists {
			return ErrBadSnapshot
		}
		if len(inFlight) >= g.cfg.MaxInFlight {
			return ErrBadSnapshot
		}
		inFlight[id] = struct{}{}
		inFlightOrder = append(inFlightOrder, id)
	}

	g.frames = frames
	g.ids = ids
	g.gopCounts = gopCounts
	g.queueBytes = queueBytes
	g.pinned = pinned
	g.pinOrder = pinOrder
	g.inFlight = inFlight
	g.inFlightOrder = inFlightOrder
	g.dropped = s.Dropped
	g.freedBytes = s.FreedBytes
	return nil
}

func (g *GopChain) oldestGopLocked(skipped map[uint32]struct{}) (uint32, bool) {
	for _, f := range g.frames {
		if _, skip := skipped[f.GopID]; !skip {
			return f.GopID, true
		}
	}
	return 0, false
}

// dropClosureLocked 返回 GOP 自身以及所有直接、间接依赖它的帧。
func (g *GopChain) dropClosureLocked(gopID uint32) map[uint64]struct{} {
	closure := make(map[uint64]struct{})
	queue := make([]uint64, 0, g.gopCounts[gopID])
	for _, f := range g.frames {
		if f.GopID == gopID {
			closure[f.ID] = struct{}{}
			queue = append(queue, f.ID)
		}
	}

	dependents := make(map[uint64][]uint64)
	for _, f := range g.frames {
		for _, refID := range f.RefIDs {
			dependents[refID] = append(dependents[refID], f.ID)
		}
	}

	for i := 0; i < len(queue); i++ {
		for _, id := range dependents[queue[i]] {
			if _, exists := closure[id]; exists {
				continue
			}
			closure[id] = struct{}{}
			queue = append(queue, id)
		}
	}
	return closure
}

func (g *GopChain) closureContainsPinnedLocked(closure map[uint64]struct{}) bool {
	for _, f := range g.frames {
		if _, drop := closure[f.ID]; !drop {
			continue
		}
		if _, pinned := g.pinned[f.GopID]; pinned {
			return true
		}
	}
	return false
}

func (g *GopChain) removeFramesLocked(remove map[uint64]struct{}) (int, int) {
	kept := make([]VideoFrame, 0, len(g.frames)-len(remove))
	dropped := 0
	freed := 0
	for _, f := range g.frames {
		if _, shouldDrop := remove[f.ID]; shouldDrop {
			dropped++
			freed += f.Bytes
			delete(g.inFlight, f.ID)
			continue
		}
		kept = append(kept, f)
	}

	if dropped > 0 {
		g.frames = kept
		g.queueBytes -= freed
		g.inFlightOrder = filterExistingIDs(g.inFlightOrder, g.inFlight)
		g.rebuildIndexesLocked()
	}
	return dropped, freed
}

func (g *GopChain) rebuildIndexesLocked() {
	ids := make(map[uint64]struct{}, len(g.frames))
	gopCounts := make(map[uint32]int)
	for _, f := range g.frames {
		ids[f.ID] = struct{}{}
		gopCounts[f.GopID]++
	}
	g.ids = ids
	g.gopCounts = gopCounts
}

func cloneIDs(ids []uint64) []uint64 {
	if ids == nil {
		return nil
	}
	return append([]uint64(nil), ids...)
}

func removeUint32(values []uint32, target uint32) []uint32 {
	for i, value := range values {
		if value == target {
			return append(values[:i], values[i+1:]...)
		}
	}
	return values
}

func filterExistingIDs(values []uint64, existing map[uint64]struct{}) []uint64 {
	kept := values[:0]
	for _, id := range values {
		if _, ok := existing[id]; ok {
			kept = append(kept, id)
		}
	}
	return kept
}

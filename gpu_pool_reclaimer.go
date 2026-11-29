package task

import (
	"errors"
	"sort"
	"sync"
)

var (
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
	mu        sync.Mutex
	caps      PoolCaps
	nextID    uint64
	frame     uint64
	reclaimed int
	skipped   int
	entries   map[uint64]*PoolEntry
}

// NewPool 建立资源池。
func NewPool(caps PoolCaps) *GpuPool {
	quota := make(map[ResourceKind]int, len(caps.KindQuota))
	for kind, limit := range caps.KindQuota {
		quota[kind] = limit
	}
	caps.KindQuota = quota

	return &GpuPool{
		caps:    caps,
		nextID:  1,
		entries: make(map[uint64]*PoolEntry),
	}
}

// SetFrame 推进池的当前帧号。
func (p *GpuPool) SetFrame(frameID uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.frame = frameID
}

// Acquire 租借一份资源。
func (p *GpuPool) Acquire(kind ResourceKind, size int) (Handle, error) {
	if !validKind(kind) {
		return Handle{}, ErrInvalidKind
	}
	if size <= 0 {
		return Handle{}, ErrInvalidSize
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if entry := p.reusableLocked(kind, size); entry != nil {
		entry.Handle.Gen++
		entry.Refs = 1
		entry.Pinned = false
		entry.Pending = false
		entry.RetiredAt = 0
		return entry.Handle, nil
	}

	total := p.totalBytesLocked()
	kindTotal := p.kindBytesLocked(kind)
	if !fitsLimit(total, size, p.caps.MaxTotalBytes) {
		p.collectLocked(p.frame)
		total = p.totalBytesLocked()
		kindTotal = p.kindBytesLocked(kind)
	}
	if !fitsLimit(total, size, p.caps.MaxTotalBytes) {
		return Handle{}, ErrPoolFull
	}
	if !fitsQuota(kind, kindTotal, size, p.caps.KindQuota) {
		return Handle{}, ErrQuotaExceeded
	}

	handle := Handle{ID: p.nextID, Gen: 1}
	p.nextID++
	p.entries[handle.ID] = &PoolEntry{
		Handle: handle,
		Kind:   kind,
		Size:   size,
		Refs:   1,
	}
	return handle, nil
}

// Retain 增加一次引用。
func (p *GpuPool) Retain(h Handle) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, err := p.entryLocked(h)
	if err != nil {
		return err
	}
	entry.Refs++
	return nil
}

// Release 减少一次引用。
func (p *GpuPool) Release(h Handle) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, err := p.entryLocked(h)
	if err != nil {
		return err
	}
	if entry.Pending {
		if entry.Refs > 0 {
			entry.Refs--
		}
		return nil
	}
	if entry.Refs == 0 {
		entry.Pending = true
		entry.RetiredAt = addFrames(p.frame, p.caps.RetireFrames)
		return nil
	}

	entry.Refs--
	if entry.Refs == 0 {
		entry.Pending = true
		entry.RetiredAt = addFrames(p.frame, p.caps.RetireFrames)
	}
	return nil
}

// Pin 让条目在回收时被跳过。
func (p *GpuPool) Pin(h Handle) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, err := p.entryLocked(h)
	if err != nil {
		return err
	}
	entry.Pinned = true
	return nil
}

// Unpin 取消 Pin。
func (p *GpuPool) Unpin(h Handle) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, err := p.entryLocked(h)
	if err != nil {
		return err
	}
	entry.Pinned = false
	return nil
}

// Collect 回收延迟窗口已到期的条目。
func (p *GpuPool) Collect(frameID uint64) ([]PoolEntry, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.collectLocked(frameID), nil
}

// Leaked 报告疑似泄漏的条目，只报告不释放。
func (p *GpuPool) Leaked(frameID uint64) []PoolEntry {
	p.mu.Lock()
	defer p.mu.Unlock()

	leaked := make([]PoolEntry, 0)
	for _, entry := range p.entries {
		if !entry.Pending {
			continue
		}
		if addFramesOverflows(entry.RetiredAt, p.caps.LeakFrames) {
			continue
		}
		if entry.RetiredAt+p.caps.LeakFrames < frameID {
			leaked = append(leaked, *entry)
		}
	}
	sortEntries(leaked)
	return leaked
}

// Lookup 查询句柄对应的条目。
func (p *GpuPool) Lookup(h Handle) (PoolEntry, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, err := p.entryLocked(h)
	if err != nil {
		return PoolEntry{}, false
	}
	return *entry, true
}

// Stats 返回池的计数快照。
func (p *GpuPool) Stats() PoolStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	stats := PoolStats{
		Frame:      p.frame,
		Reclaimed:  p.reclaimed,
		Skipped:    p.skipped,
		TotalBytes: p.totalBytesLocked(),
	}
	for _, entry := range p.entries {
		if entry.Pending {
			stats.Pending++
		} else {
			stats.Live++
		}
		if entry.Pinned {
			stats.Pinned++
		}
	}
	return stats
}

// Snapshot 导出池状态。
func (p *GpuPool) Snapshot() PoolSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()

	snapshot := PoolSnapshot{
		NextID:    p.nextID,
		Frame:     p.frame,
		Reclaimed: p.reclaimed,
		Entries:   make([]PoolEntry, 0, len(p.entries)),
	}
	for _, entry := range p.entries {
		snapshot.Entries = append(snapshot.Entries, *entry)
	}
	sortEntries(snapshot.Entries)
	return snapshot
}

// Restore 用快照整份替换池状态。
func (p *GpuPool) Restore(s PoolSnapshot) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !validSnapshot(s) {
		return ErrBadSnapshot
	}

	entries := make(map[uint64]*PoolEntry, len(s.Entries))
	for _, item := range s.Entries {
		entry := item
		entries[entry.Handle.ID] = &entry
	}

	p.nextID = s.NextID
	p.frame = s.Frame
	p.reclaimed = s.Reclaimed
	p.skipped = 0
	p.entries = entries
	return nil
}

func validKind(kind ResourceKind) bool {
	return kind == KindBuffer || kind == KindTexture || kind == KindSampler
}

func fitsLimit(current, add, limit int) bool {
	if add <= 0 || current < 0 || limit < current {
		return false
	}
	return add <= limit-current
}

func fitsQuota(kind ResourceKind, current, add int, quotas map[ResourceKind]int) bool {
	limit, ok := quotas[kind]
	if !ok {
		return true
	}
	return fitsLimit(current, add, limit)
}

func addFrames(frame, frames uint64) uint64 {
	if frame > ^uint64(0)-frames {
		return ^uint64(0)
	}
	return frame + frames
}

func addFramesOverflows(frame, frames uint64) bool {
	return frame > ^uint64(0)-frames
}

func sortEntries(entries []PoolEntry) {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Handle.ID != entries[j].Handle.ID {
			return entries[i].Handle.ID < entries[j].Handle.ID
		}
		return entries[i].Handle.Gen < entries[j].Handle.Gen
	})
}

func (p *GpuPool) entryLocked(h Handle) (*PoolEntry, error) {
	entry, ok := p.entries[h.ID]
	if !ok {
		if h.ID > 0 && h.ID < p.nextID {
			return nil, ErrStaleHandle
		}
		return nil, ErrUnknownHandle
	}
	if entry.Handle.Gen != h.Gen {
		return nil, ErrStaleHandle
	}
	return entry, nil
}

func (p *GpuPool) reusableLocked(kind ResourceKind, size int) *PoolEntry {
	var best *PoolEntry
	for _, entry := range p.entries {
		if !entry.Pending || entry.Refs != 0 || entry.Pinned ||
			entry.Kind != kind || entry.Size < size {
			continue
		}
		if best == nil || entry.Size < best.Size ||
			(entry.Size == best.Size && entry.Handle.ID < best.Handle.ID) {
			best = entry
		}
	}
	return best
}

func (p *GpuPool) collectLocked(frameID uint64) []PoolEntry {
	collected := make([]PoolEntry, 0)
	for id, entry := range p.entries {
		if !entry.Pending || entry.Refs != 0 || entry.Pinned ||
			entry.RetiredAt > frameID {
			continue
		}
		collected = append(collected, *entry)
		delete(p.entries, id)
		p.reclaimed++
	}
	sortEntries(collected)
	return collected
}

func (p *GpuPool) totalBytesLocked() int {
	total := 0
	for _, entry := range p.entries {
		total += entry.Size
	}
	return total
}

func (p *GpuPool) kindBytesLocked(kind ResourceKind) int {
	total := 0
	for _, entry := range p.entries {
		if entry.Kind == kind {
			total += entry.Size
		}
	}
	return total
}

func validSnapshot(s PoolSnapshot) bool {
	if s.NextID == 0 {
		return false
	}

	seen := make(map[uint64]struct{}, len(s.Entries))
	for _, entry := range s.Entries {
		if entry.Handle.ID == 0 || entry.Handle.ID >= s.NextID ||
			entry.Size <= 0 || entry.Refs < 0 {
			return false
		}
		if _, ok := seen[entry.Handle.ID]; ok {
			return false
		}
		seen[entry.Handle.ID] = struct{}{}
	}
	return true
}

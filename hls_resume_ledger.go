package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	ErrInvalidPlaylist = errors.New("invalid playlist")
	ErrUnknownSegment  = errors.New("segment not tracked")
	ErrBadOffset       = errors.New("invalid partial offset")
	ErrBadDigest       = errors.New("empty segment digest")
	ErrQuota           = errors.New("quota exceeded")
	ErrBadSnapshot     = errors.New("inconsistent resume snapshot")
)

// ByteRange 是一个分片的字节区间，Length 为负表示取到分片结尾。
type ByteRange struct {
	Offset int64
	Length int64
}

// SegmentRef 是 playlist 里的一个分片引用。
type SegmentRef struct {
	URI   string
	Range ByteRange
}

// Playlist 是一个媒体序列对应的分片清单。
type Playlist struct {
	Version  int
	MediaSeq uint32
	Segments []SegmentRef
}

// SegmentState 是台账里的分片下载状态。
type SegmentState struct {
	Version  int
	MediaSeq uint32
	URI      string
	Range    ByteRange
	Length   int64
	Received int64
	Digest   string
	Done     bool
}

// LedgerConfig 配置在飞分片数、磁盘额度与跨序列保留窗。
type LedgerConfig struct {
	MaxInFlight  int
	MaxDiskBytes int64
	RetainWindow uint32
}

// ResumeSnapshot 是续传台账的可恢复状态。
type ResumeSnapshot struct {
	Entries       []SegmentState
	InFlight      int
	DiskBytes     int64
	Invalidations int
	LastSeq       uint32
}

// segmentKey 是分片的唯一口径：媒体序列、playlist 版本、URI 与字节区间
// 任一不同都视为不同分片，台账登记与 Resume 判定共用该口径。
type segmentKey struct {
	mediaSeq uint32
	version  int
	uri      string
	offset   int64
	length   int64
}

func keyOf(seg SegmentState) segmentKey {
	return segmentKey{
		mediaSeq: seg.MediaSeq,
		version:  seg.Version,
		uri:      seg.URI,
		offset:   seg.Range.Offset,
		length:   seg.Range.Length,
	}
}

// SegmentFetch 维护分片下载的续传台账。
type SegmentFetch struct {
	mu sync.Mutex

	cfg     LedgerConfig
	entries map[segmentKey]SegmentState
	// inFlight 为已收字节大于零且未完成的分片数。
	inFlight      int
	diskBytes     int64
	invalidations int
	// highSeq 只随媒体序列向前推进，回退不回退保留窗。
	highSeq uint32
}

// NewSegmentFetch 按给定配置建立台账。
func NewSegmentFetch(cfg LedgerConfig) *SegmentFetch {
	return &SegmentFetch{
		cfg:     cfg,
		entries: make(map[segmentKey]SegmentState),
	}
}

// Plan 把一个 playlist 登记成待下载分片并返回逐片状态。
func (l *SegmentFetch) Plan(pl Playlist, mediaSeq uint32) ([]SegmentState, error) {
	if pl.Version <= 0 ||
		len(pl.Segments) == 0 ||
		pl.MediaSeq != mediaSeq {
		return nil, ErrInvalidPlaylist
	}
	for _, ref := range pl.Segments {
		if ref.URI == "" || ref.Range.Offset < 0 || ref.Range.Length <= 0 {
			return nil, ErrInvalidPlaylist
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	// 只有媒体序列向前推进才滑动保留窗，重放或回退不触发淘汰。
	if mediaSeq > l.highSeq {
		l.highSeq = mediaSeq
		l.evictLocked()
	}

	states := make([]SegmentState, 0, len(pl.Segments))
	for _, ref := range pl.Segments {
		state := SegmentState{
			Version:  pl.Version,
			MediaSeq: pl.MediaSeq,
			URI:      ref.URI,
			Range:    ref.Range,
			Length:   ref.Range.Length,
		}
		key := keyOf(state)
		// 已登记（含已完成）的分片保持原状态，不重置续传点与完成态。
		if existing, ok := l.entries[key]; ok {
			state = existing
		} else {
			l.entries[key] = state
		}
		states = append(states, state)
	}
	return states, nil
}

// evictLocked 按媒体序列保留窗淘汰更旧序列的全部分片，只随窗口向前推进。
func (l *SegmentFetch) evictLocked() {
	if l.cfg.RetainWindow == 0 || l.highSeq < l.cfg.RetainWindow {
		return
	}
	cutoff := l.highSeq - l.cfg.RetainWindow + 1
	for key, entry := range l.entries {
		if entry.MediaSeq < cutoff {
			l.removeLocked(key, entry)
		}
	}
}

// removeLocked 从台账删除一个分片并同步配额计数。
func (l *SegmentFetch) removeLocked(key segmentKey, entry SegmentState) {
	if entry.Received > 0 && !entry.Done {
		l.inFlight--
	}
	l.diskBytes -= entry.Received
	delete(l.entries, key)
}

// OnPartial 记录一次部分下载的增量字节数。
func (l *SegmentFetch) OnPartial(seg SegmentState, n int) error {
	if n <= 0 {
		return ErrBadOffset
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	entry, ok := l.entries[keyOf(seg)]
	if !ok {
		return ErrUnknownSegment
	}
	if entry.Done {
		return ErrBadOffset
	}

	newReceived := entry.Received + int64(n)
	if newReceived > entry.Length {
		return ErrBadOffset
	}

	// 字节累加、在飞名额与磁盘配额检查在同一临界区内完成，
	// 超限直接返回，不留下任何中间状态。
	newInFlight := l.inFlight
	if entry.Received == 0 {
		newInFlight++
	}
	if l.cfg.MaxInFlight > 0 && newInFlight > l.cfg.MaxInFlight {
		return ErrQuota
	}
	if l.cfg.MaxDiskBytes > 0 && l.diskBytes+int64(n) > l.cfg.MaxDiskBytes {
		return ErrQuota
	}

	entry.Received = newReceived
	l.entries[keyOf(seg)] = entry
	l.inFlight = newInFlight
	l.diskBytes += int64(n)
	return nil
}

// OnComplete 记录一个分片下载完成及其内容摘要。
func (l *SegmentFetch) OnComplete(seg SegmentState, digest string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, ok := l.entries[keyOf(seg)]
	if !ok {
		return ErrUnknownSegment
	}
	if digest == "" {
		return ErrBadDigest
	}
	if entry.Done {
		return nil
	}

	wasInFlight := entry.Received > 0
	l.diskBytes += entry.Length - entry.Received
	entry.Received = entry.Length
	entry.Done = true
	entry.Digest = digest
	l.entries[keyOf(seg)] = entry
	if wasInFlight {
		l.inFlight--
	}
	return nil
}

// Resume 查询一个分片是否可以续接及其已收字节数。
func (l *SegmentFetch) Resume(seg SegmentState) (int64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, ok := l.entries[keyOf(seg)]
	if !ok || entry.Done {
		return 0, false
	}
	// 偏移恰好达到分片长度而未显式完成时，必须整片重取，
	// 与 OnComplete 的完成语义保持一致，避免挂死的“未完成”续接点。
	if entry.Received >= entry.Length {
		return 0, false
	}
	return entry.Received, true
}

// Invalidate 作废全部续传点并返回被清理的分片数。
func (l *SegmentFetch) Invalidate(reason string) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	cleared := len(l.entries)
	l.entries = make(map[segmentKey]SegmentState)
	l.inFlight = 0
	l.diskBytes = 0
	l.invalidations++
	return cleared
}

// InFlight 返回在飞分片数。
func (l *SegmentFetch) InFlight() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.inFlight
}

// DiskBytes 返回台账累计已收字节数。
func (l *SegmentFetch) DiskBytes() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.diskBytes
}

// Completed 返回某媒体序列下已完成的分片数。
func (l *SegmentFetch) Completed(mediaSeq uint32) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	count := 0
	for _, entry := range l.entries {
		if entry.MediaSeq == mediaSeq && entry.Done {
			count++
		}
	}
	return count
}

// Invalidations 返回累计作废次数。
func (l *SegmentFetch) Invalidations() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.invalidations
}

// Snapshot 导出一份可恢复的续传台账。
func (l *SegmentFetch) Snapshot() ResumeSnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()

	entries := make([]SegmentState, 0, len(l.entries))
	for _, entry := range l.entries {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		ki, kj := keyOf(entries[i]), keyOf(entries[j])
		if ki.mediaSeq != kj.mediaSeq {
			return ki.mediaSeq < kj.mediaSeq
		}
		if ki.version != kj.version {
			return ki.version < kj.version
		}
		if ki.uri != kj.uri {
			return ki.uri < kj.uri
		}
		if ki.offset != kj.offset {
			return ki.offset < kj.offset
		}
		return ki.length < kj.length
	})
	return ResumeSnapshot{
		Entries:       entries,
		InFlight:      l.inFlight,
		DiskBytes:     l.diskBytes,
		Invalidations: l.invalidations,
		LastSeq:       l.highSeq,
	}
}

// Restore 用快照整体替换当前台账。
func (l *SegmentFetch) Restore(s ResumeSnapshot) error {
	entries := make(map[segmentKey]SegmentState, len(s.Entries))
	inFlight := 0
	var diskBytes int64
	var highSeq uint32

	for _, entry := range s.Entries {
		if entry.Version <= 0 || entry.URI == "" ||
			entry.Range.Offset < 0 || entry.Range.Length <= 0 ||
			entry.Length != entry.Range.Length ||
			entry.Received < 0 || entry.Received > entry.Length {
			return ErrBadSnapshot
		}
		if entry.Done {
			if entry.Received != entry.Length || entry.Digest == "" {
				return ErrBadSnapshot
			}
		} else if entry.Received > 0 {
			inFlight++
		}
		key := keyOf(entry)
		if _, dup := entries[key]; dup {
			return ErrBadSnapshot
		}
		entries[key] = entry
		diskBytes += entry.Received
		if entry.MediaSeq > highSeq {
			highSeq = entry.MediaSeq
		}
	}

	if s.InFlight != inFlight || s.DiskBytes != diskBytes {
		return ErrBadSnapshot
	}
	if s.LastSeq > 0 && s.LastSeq < highSeq {
		return ErrBadSnapshot
	}
	if s.LastSeq > highSeq {
		highSeq = s.LastSeq
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = entries
	l.inFlight = inFlight
	l.diskBytes = diskBytes
	l.invalidations = s.Invalidations
	l.highSeq = highSeq
	return nil
}

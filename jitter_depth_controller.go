package task

import (
	"errors"
	"sort"
	"sync"
	"time"
)

var (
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
	Arrivals      []time.Time
	Received      int
	LateDrops     int
	Overflows     int
	Rebases       int
	Underruns     int

	started bool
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
	mu sync.Mutex

	cfg     JitterConfig
	frames  []queuedFrame
	queued  map[uint16]struct{}
	bytes   int
	nextSeq uint16
	started bool
	metrics JitterMetrics
}

type queuedFrame struct {
	frame   AudioFrame
	arrival time.Time
}

// NewJitterBuffer 按配置构造抖动缓冲。
func NewJitterBuffer(cfg JitterConfig) (*JitterBuffer, error) {
	if cfg.MaxFrames <= 0 || cfg.MaxBytes <= 0 ||
		cfg.TargetDepthMs < 0 || cfg.TargetDepthMs > MaxTargetDepthMs {
		return nil, ErrInvalidConfig
	}
	return &JitterBuffer{
		cfg:    cfg,
		queued: make(map[uint16]struct{}),
	}, nil
}

// Push 把一个音频帧放入缓冲。
func (b *JitterBuffer) Push(seq uint16, ts uint32, payload []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(payload) > b.cfg.MaxBytes {
		return ErrFrameLimit
	}
	if _, ok := b.queued[seq]; ok {
		return ErrDuplicate
	}

	if !b.started {
		b.started = true
		b.nextSeq = seq
	}

	// A sequence at or beyond half the 16-bit space is behind the current
	// baseline. The exact half-range point is consistently treated as stale.
	offset := uint16(seq - b.nextSeq)
	if offset >= 1<<15 {
		b.metrics.LateDrops++
		return ErrStalePacket
	}

	for len(b.frames) >= b.cfg.MaxFrames {
		b.evictOldest()
	}
	for b.bytes > b.cfg.MaxBytes-len(payload) {
		b.evictOldest()
	}

	idx := sort.Search(len(b.frames), func(i int) bool {
		return uint16(b.frames[i].frame.Seq-b.nextSeq) >= offset
	})
	frame := AudioFrame{
		Seq:     seq,
		Ts:      ts,
		Payload: append([]byte(nil), payload...),
	}
	b.frames = append(b.frames, queuedFrame{})
	copy(b.frames[idx+1:], b.frames[idx:])
	b.frames[idx] = queuedFrame{frame: frame, arrival: time.Now()}
	b.queued[seq] = struct{}{}
	b.bytes += len(frame.Payload)
	b.metrics.Received++
	return nil
}

// Pop 在满足目标深度时取出最早的一帧。
func (b *JitterBuffer) Pop(now time.Time) (AudioFrame, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(b.frames) == 0 {
		b.metrics.Underruns++
		return AudioFrame{}, false
	}

	head := b.frames[0]
	if now.Sub(head.arrival) < time.Duration(b.cfg.TargetDepthMs)*time.Millisecond {
		return AudioFrame{}, false
	}

	frame := head.frame
	b.frames[0] = queuedFrame{}
	b.frames = b.frames[1:]
	delete(b.queued, frame.Seq)
	b.bytes -= len(frame.Payload)
	b.nextSeq = frame.Seq + 1
	return frame, true
}

// SetTargetDepth 设置自适应目标深度，单位毫秒。
func (b *JitterBuffer) SetTargetDepth(ms int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if ms < 0 || ms > MaxTargetDepthMs {
		return ErrInvalidDepth
	}
	b.cfg.TargetDepthMs = ms
	return nil
}

// TargetDepth 返回当前目标深度，单位毫秒。
func (b *JitterBuffer) TargetDepth() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg.TargetDepthMs
}

// Rebase 以给定序号为新基准重新锚定缓冲。
func (b *JitterBuffer) Rebase(seq uint16) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.frames = nil
	b.queued = make(map[uint16]struct{})
	b.bytes = 0
	b.nextSeq = seq
	b.started = true
	b.metrics.Rebases++
	return nil
}

// Pending 返回待出队帧数。
func (b *JitterBuffer) Pending() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.frames)
}

// Metrics 返回累计计数。
func (b *JitterBuffer) Metrics() JitterMetrics {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.metrics
}

// Snapshot 导出缓冲状态。
func (b *JitterBuffer) Snapshot() JitterSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()

	s := JitterSnapshot{
		NextSeq:       b.nextSeq,
		TargetDepthMs: b.cfg.TargetDepthMs,
		Frames:        make([]AudioFrame, len(b.frames)),
		Arrivals:      make([]time.Time, len(b.frames)),
		Received:      b.metrics.Received,
		LateDrops:     b.metrics.LateDrops,
		Overflows:     b.metrics.Overflows,
		Rebases:       b.metrics.Rebases,
		Underruns:     b.metrics.Underruns,
		started:       b.started,
	}
	for i, qf := range b.frames {
		s.Frames[i] = AudioFrame{
			Seq:     qf.frame.Seq,
			Ts:      qf.frame.Ts,
			Payload: append([]byte(nil), qf.frame.Payload...),
		}
		s.Arrivals[i] = qf.arrival
	}
	return s
}

// Restore 用快照覆盖缓冲状态。
func (b *JitterBuffer) Restore(s JitterSnapshot) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if s.TargetDepthMs < 0 || s.TargetDepthMs > MaxTargetDepthMs {
		return ErrInvalidDepth
	}
	if len(s.Frames) > b.cfg.MaxFrames {
		return ErrFrameLimit
	}

	totalBytes := 0
	seen := make(map[uint16]struct{}, len(s.Frames))
	for _, f := range s.Frames {
		if _, ok := seen[f.Seq]; ok {
			return ErrDuplicate
		}
		seen[f.Seq] = struct{}{}
		if len(f.Payload) > b.cfg.MaxBytes-totalBytes {
			return ErrFrameLimit
		}
		totalBytes += len(f.Payload)
	}

	now := time.Now()
	frames := make([]queuedFrame, len(s.Frames))
	for i, f := range s.Frames {
		arrival := now
		if i < len(s.Arrivals) {
			arrival = s.Arrivals[i]
		}
		frames[i] = queuedFrame{
			frame: AudioFrame{
				Seq:     f.Seq,
				Ts:      f.Ts,
				Payload: append([]byte(nil), f.Payload...),
			},
			arrival: arrival,
		}
	}

	started := s.started
	if !started {
		started = len(s.Frames) > 0 || s.NextSeq != 0 || s.Received != 0 ||
			s.LateDrops != 0 || s.Overflows != 0 || s.Rebases != 0
	}

	b.frames = frames
	b.queued = seen
	b.bytes = totalBytes
	b.nextSeq = s.NextSeq
	b.started = started
	b.cfg.TargetDepthMs = s.TargetDepthMs
	b.metrics = JitterMetrics{
		Received:  s.Received,
		LateDrops: s.LateDrops,
		Overflows: s.Overflows,
		Rebases:   s.Rebases,
		Underruns: s.Underruns,
	}
	return nil
}

// SetLimits 重设帧数与字节数上限。
func (b *JitterBuffer) SetLimits(maxFrames, maxBytes int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if maxFrames <= 0 || maxBytes <= 0 {
		return ErrInvalidConfig
	}
	b.cfg.MaxFrames = maxFrames
	b.cfg.MaxBytes = maxBytes
	for len(b.frames) > b.cfg.MaxFrames {
		b.evictOldest()
	}
	for b.bytes > b.cfg.MaxBytes {
		b.evictOldest()
	}
	return nil
}

func (b *JitterBuffer) evictOldest() {
	if len(b.frames) == 0 {
		return
	}
	oldest := b.frames[0]
	b.frames[0] = queuedFrame{}
	b.frames = b.frames[1:]
	delete(b.queued, oldest.frame.Seq)
	b.bytes -= len(oldest.frame.Payload)
	b.metrics.Overflows++
}

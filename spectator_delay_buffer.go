package task

import (
	"errors"
	"sort"
	"sync"
	"time"
)

var (
	ErrInvalidConfig  = errors.New("invalid config")
	ErrInvalidDelay   = errors.New("invalid delay")
	ErrOutOfOrder     = errors.New("event seq out of order")
	ErrDuplicateEvent = errors.New("duplicate event")
	ErrBufferFull     = errors.New("buffer full")
	ErrUnknownEvent   = errors.New("unknown event")
	ErrUnknownViewer  = errors.New("unknown viewer")
)

// ViewerID 是观众编号。
type ViewerID string

// EventID 是观战事件编号。
type EventID string

// SpectateEvent 是一条观战事件。
type SpectateEvent struct {
	ID      EventID
	Seq     int64
	Kind    string
	Payload string
	At      int64
	Key     bool
}

// DelayConfig 是延迟缓冲配置。
type DelayConfig struct {
	DefaultDelay time.Duration
	MinDelay     time.Duration
	MaxDelay     time.Duration
	MaxBytes     int
	CursorTTL    time.Duration
}

// CursorInfo 是单个观众的播放游标。
type CursorInfo struct {
	Viewer ViewerID
	Head   int64
	Pos    int64
	Delay  time.Duration
	Alive  bool
}

// SpectatorFrame 是缓冲内一帧事件的视图。
type SpectatorFrame struct {
	EventID  EventID
	Seq      int64
	Bytes    int
	Key      bool
	Consumed int
}

type delayFrame struct {
	event      SpectateEvent
	bytes      int
	key        bool
	consumedBy map[ViewerID]struct{}
}

type viewerCursor struct {
	info   CursorInfo
	next   int64
	awayAt int64
}

// DelayBuffer 负责观战事件的延迟播放与缓冲裁剪。
type DelayBuffer struct {
	mu sync.RWMutex

	cfg     DelayConfig
	cfgErr  error
	frames  []*delayFrame
	bySeq   map[int64]*delayFrame
	byID    map[EventID]*delayFrame
	viewers map[ViewerID]*viewerCursor
	head    int64
	hasHead bool
	bytes   int
}

func NewDelayBuffer(cfg DelayConfig) *DelayBuffer {
	b := &DelayBuffer{
		cfg:     cfg,
		bySeq:   make(map[int64]*delayFrame),
		byID:    make(map[EventID]*delayFrame),
		viewers: make(map[ViewerID]*viewerCursor),
	}
	if cfg.MinDelay < 0 || cfg.MaxDelay < cfg.MinDelay ||
		cfg.MaxBytes < 0 || cfg.CursorTTL < 0 {
		b.cfgErr = ErrInvalidConfig
	}
	return b
}

func (b *DelayBuffer) Push(ev SpectateEvent, now int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.cfgErr != nil {
		return b.cfgErr
	}
	if b.hasHead {
		if ev.Seq < b.head {
			return ErrOutOfOrder
		}
		if ev.Seq == b.head {
			return ErrDuplicateEvent
		}
	}

	nf := &delayFrame{
		event:      ev,
		bytes:      len(ev.Payload),
		key:        ev.Key,
		consumedBy: make(map[ViewerID]struct{}),
	}
	if nf.key {
		nf.event.Key = true
	}

	// Expired viewers no longer hold back otherwise reclaimable frames.
	b.expireAwayLocked(now)

	if !b.makeRoomLocked(nf) {
		return ErrBufferFull
	}

	b.frames = append(b.frames, nf)
	b.bySeq[nf.event.Seq] = nf
	b.byID[nf.event.ID] = nf
	b.bytes += nf.bytes
	b.head = nf.event.Seq
	b.hasHead = true
	return nil
}

func (b *DelayBuffer) Poll(viewer ViewerID, now int64) []SpectateEvent {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.cfgErr != nil {
		return nil
	}
	b.expireAwayLocked(now)

	v, ok := b.viewers[viewer]
	if !ok {
		v = &viewerCursor{
			info: CursorInfo{
				Viewer: viewer,
				Delay:  b.cfg.DefaultDelay,
				Alive:  true,
			},
		}
		b.viewers[viewer] = v
		b.initCursorLocked(v, now)
	} else if !v.info.Alive {
		v.info.Alive = true
		v.awayAt = 0
	}

	v.info.Head = b.head

	var out []SpectateEvent
	for {
		f := b.bySeq[v.next]
		if f == nil || !b.dueLocked(f, v.info.Delay, now) {
			break
		}
		out = append(out, f.event)
		b.consumeLocked(v.info.Viewer, f)
		v.info.Pos = f.event.Seq
		v.next = f.event.Seq + 1
	}
	return out
}

func (b *DelayBuffer) SetDelay(viewer ViewerID, d time.Duration) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.cfgErr != nil {
		return b.cfgErr
	}
	if d < b.cfg.MinDelay || d > b.cfg.MaxDelay {
		return ErrInvalidDelay
	}
	v, ok := b.viewers[viewer]
	if !ok {
		return ErrUnknownViewer
	}
	if v.info.Delay == d {
		return nil
	}
	v.info.Delay = d
	return nil
}

func (b *DelayBuffer) MarkKey(evID EventID) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.cfgErr != nil {
		return b.cfgErr
	}
	f, ok := b.byID[evID]
	if !ok {
		return ErrUnknownEvent
	}
	f.key = true
	f.event.Key = true
	return nil
}

func (b *DelayBuffer) Trim(now int64) int {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.cfgErr != nil {
		return 0
	}
	b.expireAwayLocked(now)
	return b.removeReclaimableLocked()
}

func (b *DelayBuffer) Cursor(viewer ViewerID) CursorInfo {
	b.mu.RLock()
	defer b.mu.RUnlock()

	v, ok := b.viewers[viewer]
	if !ok {
		return CursorInfo{}
	}
	out := v.info
	out.Head = b.head
	return out
}

func (b *DelayBuffer) Cursors() []CursorInfo {
	b.mu.RLock()
	defer b.mu.RUnlock()

	out := make([]CursorInfo, 0, len(b.viewers))
	for _, v := range b.viewers {
		cur := v.info
		cur.Head = b.head
		out = append(out, cur)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Viewer < out[j].Viewer
	})
	return out
}

func (b *DelayBuffer) Leave(viewer ViewerID, now int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.cfgErr != nil {
		return b.cfgErr
	}
	v, ok := b.viewers[viewer]
	if !ok {
		return ErrUnknownViewer
	}
	if v.info.Alive {
		v.info.Alive = false
		v.awayAt = now
	}
	return nil
}

func (b *DelayBuffer) Len() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.frames)
}

func (b *DelayBuffer) Bytes() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.bytes
}

func (b *DelayBuffer) Head() int64 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.head
}

func (b *DelayBuffer) Frames() []SpectatorFrame {
	b.mu.RLock()
	defer b.mu.RUnlock()

	out := make([]SpectatorFrame, 0, len(b.frames))
	for _, f := range b.frames {
		out = append(out, SpectatorFrame{
			EventID:  f.event.ID,
			Seq:      f.event.Seq,
			Bytes:    f.bytes,
			Key:      f.key,
			Consumed: len(f.consumedBy),
		})
	}
	return out
}

func (b *DelayBuffer) initCursorLocked(v *viewerCursor, now int64) {
	v.info.Head = b.head
	v.info.Alive = true

	if len(b.frames) == 0 {
		v.info.Pos = b.head
		v.next = b.head + 1
		return
	}

	passedEnd := -1
	for i, f := range b.frames {
		if !b.dueLocked(f, v.info.Delay, now) {
			break
		}
		passedEnd = i
	}

	pos := int64(0)
	hasPos := false
	if passedEnd >= 0 {
		keyAt := -1
		for i := 0; i <= passedEnd; i++ {
			if b.frames[i].key {
				keyAt = i
				break
			}
		}

		last := passedEnd
		if keyAt >= 0 {
			// Keep the event immediately before the first skipped key event
			// as well, so playback resumes in sequence before the key.
			last = keyAt - 2
		}
		if last >= 0 {
			pos = b.frames[last].event.Seq
			hasPos = true
			for i := 0; i <= last; i++ {
				b.consumeLocked(v.info.Viewer, b.frames[i])
			}
		}
	}

	v.info.Pos = pos
	v.next = pos + 1
	for _, f := range b.frames {
		if !hasPos || f.event.Seq > pos {
			v.next = f.event.Seq
			break
		}
	}
}

func (b *DelayBuffer) dueLocked(f *delayFrame, d time.Duration, now int64) bool {
	delayMS := int64(d / time.Millisecond)
	return now-f.event.At >= delayMS
}

func (b *DelayBuffer) consumeLocked(viewer ViewerID, f *delayFrame) {
	if f.consumedBy == nil {
		f.consumedBy = make(map[ViewerID]struct{})
	}
	f.consumedBy[viewer] = struct{}{}
}

func (b *DelayBuffer) expireAwayLocked(now int64) {
	ttlMS := int64(b.cfg.CursorTTL / time.Millisecond)
	for id, v := range b.viewers {
		if !v.info.Alive && now-v.awayAt > ttlMS {
			delete(b.viewers, id)
		}
	}
}

func (b *DelayBuffer) reclaimableLocked(f *delayFrame) bool {
	if f.key || len(f.consumedBy) == 0 {
		return false
	}
	if len(b.viewers) == 0 {
		return true
	}
	for viewer := range b.viewers {
		if _, ok := f.consumedBy[viewer]; !ok {
			return false
		}
	}
	return true
}

func (b *DelayBuffer) removeReclaimableLocked() int {
	removed := 0
	kept := b.frames[:0]
	for _, f := range b.frames {
		if b.reclaimableLocked(f) {
			b.dropFrameLocked(f)
			removed++
			continue
		}
		kept = append(kept, f)
	}
	b.frames = kept
	return removed
}

func (b *DelayBuffer) makeRoomLocked(nf *delayFrame) bool {
	maxBytes := int64(b.cfg.MaxBytes)
	total := int64(b.bytes) + int64(nf.bytes)
	if total <= maxBytes {
		return true
	}

	reclaimable := make([]*delayFrame, 0)
	var reclaimableBytes int64
	for _, f := range b.frames {
		if b.reclaimableLocked(f) {
			reclaimable = append(reclaimable, f)
			reclaimableBytes += int64(f.bytes)
		}
	}

	need := total - maxBytes
	if reclaimableBytes >= need {
		for _, f := range reclaimable {
			if need <= 0 {
				break
			}
			b.dropFrameLocked(f)
			need -= int64(f.bytes)
		}
		b.compactFramesLocked()
		return true
	}

	// A key event bigger than the configured limit is retained even though it
	// cannot be made to fit. The hard stop is twice the configured limit.
	if nf.key && int64(nf.bytes) > maxBytes {
		remaining := int64(b.bytes) - reclaimableBytes
		if remaining+int64(nf.bytes) <= 2*maxBytes {
			for _, f := range reclaimable {
				b.dropFrameLocked(f)
			}
			b.compactFramesLocked()
			return true
		}
	}
	return false
}

func (b *DelayBuffer) dropFrameLocked(f *delayFrame) {
	delete(b.bySeq, f.event.Seq)
	if b.byID[f.event.ID] == f {
		delete(b.byID, f.event.ID)
	}
	b.bytes -= f.bytes
}

func (b *DelayBuffer) compactFramesLocked() {
	kept := b.frames[:0]
	for _, f := range b.frames {
		if b.bySeq[f.event.Seq] == f {
			kept = append(kept, f)
		}
	}
	b.frames = kept
}

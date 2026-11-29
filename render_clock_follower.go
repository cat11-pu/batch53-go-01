package task

import (
	"errors"
	"sort"
	"sync"
	"time"
)

var (
	ErrBadFrame       = errors.New("invalid video frame")
	ErrDuplicateFrame = errors.New("duplicate video frame")
	ErrBadTiers       = errors.New("invalid drift tiers")
	ErrBadClock       = errors.New("invalid master clock")
	ErrBadSnapshot    = errors.New("invalid snapshot")
)

// Action 是呈现槽位的一次决策结果。
type Action string

const (
	ActionRender Action = "render"
	ActionDrop   Action = "drop"
	ActionBlank  Action = "blank"
	ActionWait   Action = "wait"
)

// VideoFrame 是一帧待呈现的视频帧，PTS 与 Duration 都是时间量。
type VideoFrame struct {
	ID       string
	PTS      time.Duration
	Duration time.Duration
}

// FollowerConfig 收敛采样率、漂移阈值与队列容量。
type FollowerConfig struct {
	SampleRate  int
	TierSlow    time.Duration
	TierHard    time.Duration
	DriftBudget time.Duration
	MaxQueued   int
	MaxSpan     time.Duration
	BlankGap    time.Duration
}

// FollowerSnapshot 是跟随器可导出的全部状态。
type FollowerSnapshot struct {
	Queue         []VideoFrame
	Drift         time.Duration
	TierSlow      time.Duration
	TierHard      time.Duration
	Presented     int
	Adjusted      int
	Rebases       int
	Blanks        int
	Dropped       int
	Evicted       int
	LastPresented time.Duration
	HasLast       bool
}

// RenderClockFollower 以已播音频样本数为主时钟，为视频帧排呈现槽位。
type RenderClockFollower struct {
	mu            sync.Mutex
	cfg           FollowerConfig
	queue         []VideoFrame
	seen          map[string]struct{}
	drift         time.Duration
	presented     int
	adjusted      int
	rebases       int
	blanks        int
	dropped       int
	evicted       int
	lastPresented time.Duration
	hasLast       bool
}

// NewRenderClockFollower 建立视频帧跟随器。
func NewRenderClockFollower(cfg FollowerConfig) *RenderClockFollower {
	return &RenderClockFollower{
		cfg:  cfg,
		seen: make(map[string]struct{}),
	}
}

// masterTime 把已播音频样本数折算成主时钟时间。
func (f *RenderClockFollower) masterTime(masterSamples int64) time.Duration {
	rate := int64(f.cfg.SampleRate)
	if rate <= 0 {
		return 0
	}
	secs := masterSamples / rate
	rem := masterSamples % rate
	return time.Duration(secs)*time.Second + time.Duration(rem)*time.Second/time.Duration(rate)
}

// Enqueue 把一帧视频按 PTS 放入呈现槽位队列。
func (f *RenderClockFollower) Enqueue(frame VideoFrame) error {
	if frame.ID == "" || frame.PTS < 0 || frame.Duration <= 0 {
		return ErrBadFrame
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.seen[frame.ID]; ok {
		return ErrDuplicateFrame
	}
	f.seen[frame.ID] = struct{}{}
	f.queue = append(f.queue, frame)
	sort.SliceStable(f.queue, func(i, j int) bool {
		return f.queue[i].PTS < f.queue[j].PTS
	})
	f.evictLocked()
	return nil
}

// evictLocked 先按帧数上限、再按 PTS 跨度上限从最旧端淘汰。
func (f *RenderClockFollower) evictLocked() {
	for f.cfg.MaxQueued > 0 && len(f.queue) > f.cfg.MaxQueued &&
		f.queue[len(f.queue)-1].PTS-f.queue[0].PTS > f.cfg.TierHard {
		f.queue = f.queue[1:]
		f.dropped++
		f.evicted++
	}
	for len(f.queue) > 1 && f.queue[len(f.queue)-1].PTS-f.queue[0].PTS > f.cfg.MaxSpan {
		f.queue = f.queue[1:]
		f.dropped++
		f.evicted++
	}
}

// rebaseLocked 把累计漂移平移到未呈现帧上并清零漂移。
func (f *RenderClockFollower) rebaseLocked() {
	shift := f.drift
	for i := range f.queue {
		f.queue[i].PTS += shift
	}
	f.drift = 0
	f.rebases++
}

// Next 在主时钟推进到 masterSamples 时给出这一拍的动作。
func (f *RenderClockFollower) Next(masterSamples int64) (VideoFrame, Action, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.masterTime(masterSamples)
	if len(f.queue) > 0 {
		head := f.queue[0]
		lateness := now - head.PTS
		if lateness < 0 {
			return VideoFrame{}, ActionWait, false
		}
		f.queue = f.queue[1:]
		if lateness > f.cfg.TierHard {
			f.dropped++
			f.drift += lateness
			if f.drift > f.cfg.DriftBudget {
				f.rebaseLocked()
			}
			return head, ActionDrop, true
		}
		f.presented++
		if lateness > f.cfg.TierSlow {
			f.adjusted++
		}
		f.lastPresented = now
		f.hasLast = true
		return head, ActionRender, true
	}
	if f.hasLast && now-f.lastPresented >= f.cfg.BlankGap {
		f.blanks++
		f.lastPresented += f.cfg.BlankGap
		return VideoFrame{}, ActionBlank, true
	}
	return VideoFrame{}, ActionWait, false
}

// SetDriftTiers 替换软硬两档迟到阈值。
func (f *RenderClockFollower) SetDriftTiers(t1, t2 time.Duration) error {
	if t1 <= 0 || t2 <= t1 {
		return ErrBadTiers
	}
	f.mu.Lock()
	f.cfg.TierSlow = t1
	f.cfg.TierHard = t2
	f.mu.Unlock()
	return nil
}

// Rebase 以 masterSamples 为主时钟位置手动重锚。
func (f *RenderClockFollower) Rebase(masterSamples int64) error {
	if masterSamples < 0 {
		return ErrBadClock
	}
	f.mu.Lock()
	f.rebaseLocked()
	f.mu.Unlock()
	return nil
}

// Drift 返回自上次重锚以来累计的漂移量。
func (f *RenderClockFollower) Drift() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.drift
}

// Dropped 返回累计丢弃的帧数。
func (f *RenderClockFollower) Dropped() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dropped
}

// Evicted 返回因容量或跨度上限被淘汰的帧数。
func (f *RenderClockFollower) Evicted() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.evicted
}

// Adjusted 返回落在软阈值内被微调呈现的帧数。
func (f *RenderClockFollower) Adjusted() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.adjusted
}

// Presented 返回累计呈现的帧数。
func (f *RenderClockFollower) Presented() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.presented
}

// Blanks 返回累计补入的空白槽数量。
func (f *RenderClockFollower) Blanks() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.blanks
}

// Rebases 返回累计重锚次数。
func (f *RenderClockFollower) Rebases() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rebases
}

// Pending 返回尚未呈现的帧数。
func (f *RenderClockFollower) Pending() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.queue)
}

// Snapshot 导出跟随器状态。
func (f *RenderClockFollower) Snapshot() FollowerSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	queue := make([]VideoFrame, len(f.queue))
	copy(queue, f.queue)
	return FollowerSnapshot{
		Queue:         queue,
		Drift:         f.drift,
		TierSlow:      f.cfg.TierSlow,
		TierHard:      f.cfg.TierHard,
		Presented:     f.presented,
		Adjusted:      f.adjusted,
		Rebases:       f.rebases,
		Blanks:        f.blanks,
		Dropped:       f.dropped,
		Evicted:       f.evicted,
		LastPresented: f.lastPresented,
		HasLast:       f.hasLast,
	}
}

// Restore 用导出状态整体替换当前状态。
func (f *RenderClockFollower) Restore(s FollowerSnapshot) error {
	if s.TierSlow <= 0 || s.TierHard <= s.TierSlow {
		return ErrBadSnapshot
	}
	if s.Drift < 0 || s.LastPresented < 0 {
		return ErrBadSnapshot
	}
	counts := []int{s.Presented, s.Adjusted, s.Rebases, s.Blanks, s.Dropped, s.Evicted}
	for _, c := range counts {
		if c < 0 {
			return ErrBadSnapshot
		}
	}
	for _, fr := range s.Queue {
		if fr.ID == "" || fr.PTS < 0 || fr.Duration <= 0 {
			return ErrBadSnapshot
		}
	}
	queue := make([]VideoFrame, len(s.Queue))
	copy(queue, s.Queue)
	seen := make(map[string]struct{}, len(queue))
	for _, fr := range queue {
		seen[fr.ID] = struct{}{}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queue = queue
	f.seen = seen
	f.drift = s.Drift
	f.cfg.TierSlow = s.TierSlow
	f.cfg.TierHard = s.TierHard
	f.presented = s.Presented
	f.adjusted = s.Adjusted
	f.rebases = s.Rebases
	f.blanks = s.Blanks
	f.dropped = s.Dropped
	f.evicted = s.Evicted
	f.lastPresented = s.LastPresented
	f.hasLast = s.HasLast
	return nil
}

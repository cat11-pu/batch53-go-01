package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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
	mu sync.Mutex
}

// NewRenderClockFollower 建立视频帧跟随器。
func NewRenderClockFollower(cfg FollowerConfig) *RenderClockFollower {
	return &RenderClockFollower{}
}

// Enqueue 把一帧视频按 PTS 放入呈现槽位队列。
func (f *RenderClockFollower) Enqueue(frame VideoFrame) error {
	return errNotImplemented
}

// Next 在主时钟推进到 masterSamples 时给出这一拍的动作。
func (f *RenderClockFollower) Next(masterSamples int64) (VideoFrame, Action, bool) {
	return VideoFrame{}, ActionWait, false
}

// SetDriftTiers 替换软硬两档迟到阈值。
func (f *RenderClockFollower) SetDriftTiers(t1, t2 time.Duration) error {
	return errNotImplemented
}

// Rebase 以 masterSamples 为主时钟位置手动重锚。
func (f *RenderClockFollower) Rebase(masterSamples int64) error {
	return errNotImplemented
}

// Drift 返回自上次重锚以来累计的漂移量。
func (f *RenderClockFollower) Drift() time.Duration {
	return 0
}

// Dropped 返回累计丢弃的帧数。
func (f *RenderClockFollower) Dropped() int {
	return 0
}

// Evicted 返回因容量或跨度上限被淘汰的帧数。
func (f *RenderClockFollower) Evicted() int {
	return 0
}

// Adjusted 返回落在软阈值内被微调呈现的帧数。
func (f *RenderClockFollower) Adjusted() int {
	return 0
}

// Presented 返回累计呈现的帧数。
func (f *RenderClockFollower) Presented() int {
	return 0
}

// Blanks 返回累计补入的空白槽数量。
func (f *RenderClockFollower) Blanks() int {
	return 0
}

// Rebases 返回累计重锚次数。
func (f *RenderClockFollower) Rebases() int {
	return 0
}

// Pending 返回尚未呈现的帧数。
func (f *RenderClockFollower) Pending() int {
	return 0
}

// Snapshot 导出跟随器状态。
func (f *RenderClockFollower) Snapshot() FollowerSnapshot {
	return FollowerSnapshot{}
}

// Restore 用导出状态整体替换当前状态。
func (f *RenderClockFollower) Restore(s FollowerSnapshot) error {
	return errNotImplemented
}

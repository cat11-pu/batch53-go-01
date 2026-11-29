package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrBadCue      = errors.New("invalid cue")
	ErrBadScale    = errors.New("invalid scale factor")
	ErrBadOp       = errors.New("invalid timeline operation")
	ErrUnknownCue  = errors.New("cue not found")
	ErrOutOfRange  = errors.New("timeline out of range")
	ErrBadSnapshot = errors.New("invalid snapshot")
)

// Issue 的类别常量。
const (
	IssueNegativeStart = "negative_start"
	IssueEmptyRange    = "empty_range"
	IssueOverlap       = "overlap"
	IssueTooShort      = "too_short"
)

// Cue 是一条字幕，起止都是时间量，Locked 表示不参与批量改写。
type Cue struct {
	ID     string
	Start  time.Duration
	End    time.Duration
	Text   string
	Locked bool
}

// TimelineConfig 收敛字幕轨的容量与最小时长、最短间隔。
type TimelineConfig struct {
	MaxCues     int
	MaxSpan     time.Duration
	MinDuration time.Duration
	MinGap      time.Duration
}

// Applied 是一次批量平移的台账。
type Applied struct {
	Shifted int
	Clamped int
	Skipped int
}

// OpKind 是可重放操作的种类。
type OpKind string

const (
	OpShift   OpKind = "shift"
	OpScale   OpKind = "scale"
	OpResolve OpKind = "resolve"
)

// TimelineOp 是一条可重放的批量改写操作。
type TimelineOp struct {
	OpID   string
	Kind   OpKind
	Delta  time.Duration
	Anchor time.Duration
	Factor float64
	MinGap time.Duration
}

// Result 是一次操作回放的结果。
type Result struct {
	OpID     string
	Changed  int
	Clamped  int
	Replayed bool
}

// Issue 是校验发现的一条时间轴问题。
type Issue struct {
	CueID  string
	Kind   string
	Detail string
}

// TimelineSnapshot 是字幕轨可导出的全部状态。
type TimelineSnapshot struct {
	Cues       []Cue
	AppliedOps []string
	Clamped    int
}

// Timeline 对整条字幕轨做平移、缩放与重叠消解。
type Timeline struct {
	mu sync.Mutex
}

// NewTimeline 建立一条空字幕轨。
func NewTimeline(cfg TimelineConfig) *Timeline {
	return &Timeline{}
}

// Upsert 插入或替换一条字幕。
func (t *Timeline) Upsert(cue Cue) error {
	return errNotImplemented
}

// Remove 删除一条字幕。
func (t *Timeline) Remove(id string) error {
	return errNotImplemented
}

// Cues 返回按起点排序的字幕副本。
func (t *Timeline) Cues() []Cue {
	return nil
}

// Count 返回字幕条数。
func (t *Timeline) Count() int {
	return 0
}

// Span 返回时间轴总跨度。
func (t *Timeline) Span() time.Duration {
	return 0
}

// Shift 对整条轨做平移并钳制负起点。
func (t *Timeline) Shift(delta time.Duration) (Applied, error) {
	return Applied{}, errNotImplemented
}

// Scale 以 anchor 为锚点按 factor 缩放整条轨。
func (t *Timeline) Scale(anchor time.Duration, factor float64) error {
	return errNotImplemented
}

// ResolveOverlaps 消解重叠并返回被调整的字幕条数。
func (t *Timeline) ResolveOverlaps(minGap time.Duration) int {
	return 0
}

// Apply 按操作标识重放一条批量改写。
func (t *Timeline) Apply(op TimelineOp) (Result, error) {
	return Result{}, errNotImplemented
}

// Validate 返回时间轴上的全部问题。
func (t *Timeline) Validate() []Issue {
	return nil
}

// Clamped 返回累计被钳制的起点数。
func (t *Timeline) Clamped() int {
	return 0
}

// HasApplied 报告某个操作标识是否已经生效。
func (t *Timeline) HasApplied(opID string) bool {
	return false
}

// Snapshot 导出字幕轨状态。
func (t *Timeline) Snapshot() TimelineSnapshot {
	return TimelineSnapshot{}
}

// Restore 用导出状态整体替换当前状态。
func (t *Timeline) Restore(s TimelineSnapshot) error {
	return errNotImplemented
}

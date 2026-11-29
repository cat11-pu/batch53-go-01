package task

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"
)

var (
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

const (
	minDuration = time.Duration(-1 << 63)
	maxDuration = time.Duration(1<<63 - 1)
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
	mu      sync.Mutex
	cfg     TimelineConfig
	cues    map[string]Cue
	applied map[string]struct{}
	clamped int
}

// NewTimeline 建立一条空字幕轨。
func NewTimeline(cfg TimelineConfig) *Timeline {
	return &Timeline{
		cfg:     cfg,
		cues:    make(map[string]Cue),
		applied: make(map[string]struct{}),
	}
}

// Upsert 插入或替换一条字幕。
func (t *Timeline) Upsert(cue Cue) error {
	if cue.ID == "" || cue.Start < 0 || cue.End <= cue.Start {
		return ErrBadCue
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	next := cloneCues(t.cues)
	next[cue.ID] = cue
	if !t.withinLimits(next) {
		return ErrOutOfRange
	}
	t.cues = next
	return nil
}

// Remove 删除一条字幕。
func (t *Timeline) Remove(id string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if _, ok := t.cues[id]; !ok {
		return ErrUnknownCue
	}
	next := cloneCues(t.cues)
	delete(next, id)
	t.cues = next
	return nil
}

// Cues 返回按起点排序的字幕副本。
func (t *Timeline) Cues() []Cue {
	t.mu.Lock()
	defer t.mu.Unlock()
	return sortedCues(t.cues)
}

// Count 返回字幕条数。
func (t *Timeline) Count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.cues)
}

// Span 返回时间轴总跨度。
func (t *Timeline) Span() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()

	span, ok := spanOf(t.cues)
	if !ok {
		return maxDuration
	}
	return span
}

// Shift 对整条轨做平移并钳制负起点。
func (t *Timeline) Shift(delta time.Duration) (Applied, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	ledger, _, err := t.shiftLocked(delta)
	return ledger, err
}

// Scale 以 anchor 为锚点按 factor 缩放整条轨。
func (t *Timeline) Scale(anchor time.Duration, factor float64) error {
	if !validScale(factor) {
		return ErrBadScale
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	_, _, err := t.scaleLocked(anchor, factor)
	return err
}

// ResolveOverlaps 消解重叠并返回被调整的字幕条数。
func (t *Timeline) ResolveOverlaps(minGap time.Duration) int {
	t.mu.Lock()
	defer t.mu.Unlock()

	changed, err := t.resolveLocked(minGap)
	if err != nil {
		return 0
	}
	return changed
}

// Apply 按操作标识重放一条批量改写。
func (t *Timeline) Apply(op TimelineOp) (Result, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if op.OpID == "" || !validKind(op.Kind) {
		return Result{}, ErrBadOp
	}
	if _, ok := t.applied[op.OpID]; ok {
		return Result{OpID: op.OpID, Replayed: true}, nil
	}

	var (
		changed int
		clamped int
		err     error
	)
	switch op.Kind {
	case OpShift:
		_, changed, err = t.shiftLocked(op.Delta)
	case OpScale:
		if !validScale(op.Factor) {
			return Result{}, ErrBadScale
		}
		changed, clamped, err = t.scaleLocked(op.Anchor, op.Factor)
	case OpResolve:
		changed, err = t.resolveLocked(op.MinGap)
	default:
		return Result{}, ErrBadOp
	}
	if err != nil {
		return Result{}, err
	}

	t.applied[op.OpID] = struct{}{}
	return Result{
		OpID:    op.OpID,
		Changed: changed,
		Clamped: clamped,
	}, nil
}

// Validate 返回时间轴上的全部问题。
func (t *Timeline) Validate() []Issue {
	t.mu.Lock()
	defer t.mu.Unlock()

	cues := sortedCues(t.cues)
	var issues []Issue
	for i, cue := range cues {
		if cue.Start < 0 {
			issues = append(issues, Issue{
				CueID:  cue.ID,
				Kind:   IssueNegativeStart,
				Detail: fmt.Sprintf("start %s is negative", cue.Start),
			})
		}
		if cue.End <= cue.Start {
			issues = append(issues, Issue{
				CueID:  cue.ID,
				Kind:   IssueEmptyRange,
				Detail: fmt.Sprintf("range %s..%s is empty", cue.Start, cue.End),
			})
		} else if duration, ok := subDuration(cue.End, cue.Start); !ok || duration < t.cfg.MinDuration {
			issues = append(issues, Issue{
				CueID:  cue.ID,
				Kind:   IssueTooShort,
				Detail: fmt.Sprintf("duration is shorter than %s", t.cfg.MinDuration),
			})
		}
		if i > 0 {
			prev := cues[i-1]
			gap, ok := subDuration(cue.Start, prev.End)
			if !ok || gap < t.cfg.MinGap {
				issues = append(issues, Issue{
					CueID:  cue.ID,
					Kind:   IssueOverlap,
					Detail: fmt.Sprintf("gap to previous cue is %s, need at least %s", gap, t.cfg.MinGap),
				})
			}
		}
	}
	return issues
}

// Clamped 返回累计被钳制的起点数。
func (t *Timeline) Clamped() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.clamped
}

// HasApplied 报告某个操作标识是否已经生效。
func (t *Timeline) HasApplied(opID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	_, ok := t.applied[opID]
	return ok
}

// Snapshot 导出字幕轨状态。
func (t *Timeline) Snapshot() TimelineSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()

	ops := make([]string, 0, len(t.applied))
	for opID := range t.applied {
		ops = append(ops, opID)
	}
	sort.Strings(ops)
	return TimelineSnapshot{
		Cues:       sortedCues(t.cues),
		AppliedOps: ops,
		Clamped:    t.clamped,
	}
}

// Restore 用导出状态整体替换当前状态。
func (t *Timeline) Restore(s TimelineSnapshot) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if s.Clamped < 0 {
		return ErrBadSnapshot
	}

	next := make(map[string]Cue, len(s.Cues))
	for _, cue := range s.Cues {
		if cue.ID == "" || cue.End <= cue.Start {
			return ErrBadSnapshot
		}
		if _, exists := next[cue.ID]; exists {
			return ErrBadSnapshot
		}
		next[cue.ID] = cue
	}
	if !t.withinLimits(next) {
		return ErrOutOfRange
	}

	applied := make(map[string]struct{}, len(s.AppliedOps))
	for _, opID := range s.AppliedOps {
		applied[opID] = struct{}{}
	}

	t.cues = next
	t.applied = applied
	t.clamped = s.Clamped
	return nil
}

func (t *Timeline) shiftLocked(delta time.Duration) (Applied, int, error) {
	next := cloneCues(t.cues)
	var ledger Applied
	changed := 0

	for id, cue := range t.cues {
		if cue.Locked {
			ledger.Skipped++
			continue
		}

		start, ok := addDuration(cue.Start, delta)
		if !ok {
			return Applied{}, 0, ErrOutOfRange
		}
		end, ok := addDuration(cue.End, delta)
		if !ok {
			return Applied{}, 0, ErrOutOfRange
		}

		if start < 0 {
			start = 0
			ledger.Clamped++
		}

		shifted := cue
		shifted.Start = start
		shifted.End = end
		if shifted.Start != cue.Start || shifted.End != cue.End {
			changed++
		}
		next[id] = shifted
		ledger.Shifted++
	}

	if !t.withinLimits(next) {
		return Applied{}, 0, ErrOutOfRange
	}
	t.cues = next
	t.clamped += ledger.Clamped
	return ledger, changed, nil
}

func (t *Timeline) scaleLocked(anchor time.Duration, factor float64) (int, int, error) {
	if !validScale(factor) {
		return 0, 0, ErrBadScale
	}

	next := cloneCues(t.cues)
	changed := 0
	clamped := 0
	for id, cue := range t.cues {
		if cue.Locked {
			continue
		}

		start, ok := scaleDuration(cue.Start, anchor, factor)
		if !ok {
			return 0, 0, ErrOutOfRange
		}
		end, ok := scaleDuration(cue.End, anchor, factor)
		if !ok {
			return 0, 0, ErrOutOfRange
		}
		if start < 0 {
			start = 0
			clamped++
		}

		scaled := cue
		scaled.Start = start
		scaled.End = end
		if scaled.Start != cue.Start || scaled.End != cue.End {
			changed++
		}
		next[id] = scaled
	}

	if !t.withinLimits(next) {
		return 0, 0, ErrOutOfRange
	}
	t.cues = next
	t.clamped += clamped
	return changed, clamped, nil
}

func (t *Timeline) resolveLocked(minGap time.Duration) (int, error) {
	cues := sortedCues(t.cues)
	next := make(map[string]Cue, len(cues))
	changed := 0

	var prev Cue
	hasPrev := false
	for _, original := range cues {
		cue := original
		adjusted := false

		duration, ok := subDuration(cue.End, cue.Start)
		if !ok {
			return 0, ErrOutOfRange
		}
		if duration < t.cfg.MinDuration {
			end, ok := addDuration(cue.Start, t.cfg.MinDuration)
			if !ok {
				return 0, ErrOutOfRange
			}
			cue.End = end
			adjusted = true
		}

		if hasPrev {
			gap, ok := subDuration(cue.Start, prev.End)
			if !ok {
				return 0, ErrOutOfRange
			}
			if gap < minGap {
				start, ok := addDuration(prev.End, minGap)
				if !ok {
					return 0, ErrOutOfRange
				}
				delta, ok := subDuration(start, cue.Start)
				if !ok {
					return 0, ErrOutOfRange
				}
				end, ok := addDuration(cue.End, delta)
				if !ok {
					return 0, ErrOutOfRange
				}
				cue.Start = start
				cue.End = end
				adjusted = true
			}
		}

		if adjusted {
			changed++
		}
		next[cue.ID] = cue
		prev = cue
		hasPrev = true
	}

	if !t.withinLimits(next) {
		return 0, ErrOutOfRange
	}
	t.cues = next
	return changed, nil
}

func (t *Timeline) withinLimits(cues map[string]Cue) bool {
	if len(cues) > t.cfg.MaxCues {
		return false
	}
	span, ok := timelineExtent(cues)
	if !ok {
		return false
	}
	return span <= t.cfg.MaxSpan
}

func cloneCues(cues map[string]Cue) map[string]Cue {
	next := make(map[string]Cue, len(cues))
	for id, cue := range cues {
		next[id] = cue
	}
	return next
}

func sortedCues(cues map[string]Cue) []Cue {
	ordered := make([]Cue, 0, len(cues))
	for _, cue := range cues {
		ordered = append(ordered, cue)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Start != ordered[j].Start {
			return ordered[i].Start < ordered[j].Start
		}
		return ordered[i].ID < ordered[j].ID
	})
	return ordered
}

func spanOf(cues map[string]Cue) (time.Duration, bool) {
	if len(cues) == 0 {
		return 0, true
	}

	var (
		minStart time.Duration
		maxEnd   time.Duration
		first    = true
	)
	for _, cue := range cues {
		if first {
			minStart = cue.Start
			maxEnd = cue.End
			first = false
			continue
		}
		if cue.Start < minStart {
			minStart = cue.Start
		}
		if cue.End > maxEnd {
			maxEnd = cue.End
		}
	}
	return subDuration(maxEnd, minStart)
}

func timelineExtent(cues map[string]Cue) (time.Duration, bool) {
	if len(cues) == 0 {
		return 0, true
	}

	var (
		minStart time.Duration
		maxEnd   time.Duration
		first    = true
	)
	for _, cue := range cues {
		if first {
			minStart = cue.Start
			maxEnd = cue.End
			first = false
			continue
		}
		if cue.Start < minStart {
			minStart = cue.Start
		}
		if cue.End > maxEnd {
			maxEnd = cue.End
		}
	}
	if minStart > 0 {
		minStart = 0
	}
	if maxEnd < 0 {
		maxEnd = 0
	}
	return subDuration(maxEnd, minStart)
}

func addDuration(a, b time.Duration) (time.Duration, bool) {
	if b > 0 && a > maxDuration-b {
		return 0, false
	}
	if b < 0 && a < minDuration-b {
		return 0, false
	}
	return a + b, true
}

func subDuration(a, b time.Duration) (time.Duration, bool) {
	if b == minDuration {
		if a >= 0 {
			return 0, false
		}
		return a - b, true
	}
	return addDuration(a, -b)
}

func scaleDuration(value, anchor time.Duration, factor float64) (time.Duration, bool) {
	scaled := (float64(value)-float64(anchor))*factor + float64(anchor)
	if math.IsNaN(scaled) || math.IsInf(scaled, 0) {
		return 0, false
	}
	const durationLimit = float64(uint64(1) << 63)
	if scaled >= durationLimit || scaled < -durationLimit {
		return 0, false
	}
	return time.Duration(scaled), true
}

func validScale(factor float64) bool {
	return factor > 0 && !math.IsNaN(factor) && !math.IsInf(factor, 0)
}

func validKind(kind OpKind) bool {
	switch kind {
	case OpShift, OpScale, OpResolve:
		return true
	default:
		return false
	}
}

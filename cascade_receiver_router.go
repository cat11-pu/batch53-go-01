package task

import (
	"errors"
	"math"
	"sort"
	"sync"
)

// 对外错误码，测试与题面引用同一批名字。
var (
	ErrInvalidSplits     = errors.New("invalid splits")
	ErrInvalidHysteresis = errors.New("invalid hysteresis")
	ErrInvalidView       = errors.New("invalid view")
	ErrNoSplits          = errors.New("splits not set")
	ErrNoFrame           = errors.New("frame not started")
	ErrInvalidObject     = errors.New("invalid object")
	ErrInvalidBounds     = errors.New("invalid bounds")
	ErrCascadeFull       = errors.New("cascade full")
	ErrInvalidSnapshot   = errors.New("invalid snapshot")
)

// 零值配置字段使用的默认值。
const (
	defaultMaxCascades   = 4
	defaultPerCascadeCap = 8
)

// Sphere 是接收体的包围球，深度沿视图 Z 轴。
type Sphere struct {
	CenterZ float32
	Radius  float32
}

// CascadeLimits 是级联数量、每级配额与滞回比例的配置；零值字段按默认值处理。
type CascadeLimits struct {
	MaxCascades   int
	PerCascadeCap int
	Hysteresis    float32
}

// ViewDesc 描述一帧的视图参数。
type ViewDesc struct {
	CameraZ  float32
	FarPlane float32
	Frame    uint64
}

// CascadePick 是一个接收体的归属结果。
type CascadePick struct {
	Object   uint32
	Cascade  int
	Weight   float32
	Span     int
	Degraded bool
}

// RouterSnapshot 是整份可恢复的归属状态。
type RouterSnapshot struct {
	Frame  uint64
	Splits []float32
	Picks  map[uint32]CascadePick
}

// RouterStats 汇总分帧统计。
type RouterStats struct {
	Frames   int
	Assigned int
	Degraded int
	Switches int
	Full     int
}

// CascadeReceiverRouter 为每个接收体选择阴影级联并给出混合权重。
type CascadeReceiverRouter struct {
	limits CascadeLimits
	mu     sync.RWMutex

	splits     []float32
	hysteresis float32

	view    ViewDesc
	inFrame bool

	picks  map[uint32]CascadePick
	counts []int

	// 上一帧各接收体的级联，用于滞回；SetSplits 后仅在新边界的滞回带内生效。
	prev map[uint32]int

	stats RouterStats
}

// NewRouter 建立路由器。
func NewRouter(limits CascadeLimits) *CascadeReceiverRouter {
	if limits.MaxCascades <= 0 {
		limits.MaxCascades = defaultMaxCascades
	}
	if limits.PerCascadeCap <= 0 {
		limits.PerCascadeCap = defaultPerCascadeCap
	}
	if !isFinite(limits.Hysteresis) || limits.Hysteresis < 0 || limits.Hysteresis > 0.5 {
		limits.Hysteresis = 0
	}
	return &CascadeReceiverRouter{
		limits:     limits,
		hysteresis: limits.Hysteresis,
		picks:      make(map[uint32]CascadePick),
		prev:       make(map[uint32]int),
	}
}

// SetSplits 设置级联深度划分。
func (r *CascadeReceiverRouter) SetSplits(splits []float32) error {
	if err := validateSplits(splits, r.limits.MaxCascades); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	r.splits = append([]float32(nil), splits...)
	r.counts = make([]int, len(r.splits)+1)
	r.picks = make(map[uint32]CascadePick)
	// 滞回记忆保留，但带宽按新划分计算，旧边界上的记录自然失去压制力。
	r.inFrame = false
	return nil
}

// SetHysteresis 调整滞回比例。
func (r *CascadeReceiverRouter) SetHysteresis(ratio float32) error {
	if !isFinite(ratio) || ratio < 0 || ratio > 0.5 {
		return ErrInvalidHysteresis
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hysteresis = ratio
	return nil
}

// BeginFrame 开始一帧并重置每级计数。
func (r *CascadeReceiverRouter) BeginFrame(view ViewDesc) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.splits) == 0 {
		return ErrNoSplits
	}
	if !isFinite(view.FarPlane) || view.FarPlane <= 0 {
		return ErrInvalidView
	}

	prev := make(map[uint32]int, len(r.picks))
	for id, pick := range r.picks {
		prev[id] = pick.Cascade
	}
	r.prev = prev
	r.picks = make(map[uint32]CascadePick)
	r.counts = make([]int, len(r.splits)+1)
	r.view = view
	r.inFrame = true
	r.stats.Frames++
	return nil
}

// Assign 为接收体选择级联。
func (r *CascadeReceiverRouter) Assign(objID uint32, bounds Sphere) (CascadePick, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.inFrame {
		return CascadePick{}, ErrNoFrame
	}
	if objID == 0 {
		return CascadePick{}, ErrInvalidObject
	}
	if !isFinite(bounds.CenterZ) || bounds.CenterZ < 0 ||
		!isFinite(bounds.Radius) || bounds.Radius < 0 {
		return CascadePick{}, ErrInvalidBounds
	}

	n := len(r.splits) + 1
	near := bounds.CenterZ - bounds.Radius - r.view.CameraZ
	far := bounds.CenterZ + bounds.Radius - r.view.CameraZ

	target, span := r.chooseCascade(near, far, n)
	if prevCascade, ok := r.prev[objID]; ok && prevCascade != target && r.insideBand(near, prevCascade) {
		target = prevCascade
	}

	old, hadOld := r.picks[objID]
	placed := -1
	for cascade := target; cascade < n; cascade++ {
		// 同帧重算时，本接收体的旧槽位在提交时会被腾退，按可腾退计数。
		used := r.counts[cascade]
		if hadOld && old.Cascade == cascade {
			used--
		}
		if used < r.limits.PerCascadeCap {
			placed = cascade
			break
		}
	}
	if placed < 0 {
		r.stats.Full++
		return CascadePick{}, ErrCascadeFull
	}

	if hadOld {
		r.counts[old.Cascade]--
		if old.Degraded {
			r.stats.Degraded--
		}
		if prevCascade, ok := r.prev[objID]; ok && old.Cascade != prevCascade {
			r.stats.Switches--
		}
	}

	degraded := placed > target
	pick := CascadePick{
		Object:   objID,
		Cascade:  placed,
		Weight:   r.weightAt(near, placed, n),
		Span:     span,
		Degraded: degraded,
	}
	r.picks[objID] = pick
	r.counts[placed]++
	if degraded {
		r.stats.Degraded++
	}
	if prevCascade, ok := r.prev[objID]; ok && placed != prevCascade {
		r.stats.Switches++
	}
	return pick, nil
}

// Picks 返回某一级联内的接收体，按编号升序。
func (r *CascadeReceiverRouter) Picks(cascade int) []uint32 {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if cascade < 0 || cascade >= len(r.splits)+1 {
		return nil
	}
	ids := make([]uint32, 0, r.counts[cascade])
	for id, pick := range r.picks {
		if pick.Cascade == cascade {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// Pick 查询某个接收体本帧的归属。
func (r *CascadeReceiverRouter) Pick(objID uint32) (CascadePick, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	pick, ok := r.picks[objID]
	return pick, ok
}

// CascadeCount 返回当前级联数量。
func (r *CascadeReceiverRouter) CascadeCount() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.splits) == 0 {
		return 0
	}
	return len(r.splits) + 1
}

// Snapshot 导出整份归属状态。
func (r *CascadeReceiverRouter) Snapshot() RouterSnapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()

	snap := RouterSnapshot{
		Frame:  r.view.Frame,
		Splits: append([]float32(nil), r.splits...),
		Picks:  make(map[uint32]CascadePick, len(r.picks)),
	}
	for id, pick := range r.picks {
		snap.Picks[id] = pick
	}
	return snap
}

// Restore 整份替换归属状态。
func (r *CascadeReceiverRouter) Restore(snap RouterSnapshot) error {
	if err := validateSplits(snap.Splits, r.limits.MaxCascades); err != nil {
		return ErrInvalidSnapshot
	}
	n := len(snap.Splits) + 1
	counts := make([]int, n)
	for _, pick := range snap.Picks {
		if pick.Cascade < 0 || pick.Cascade >= n {
			return ErrInvalidSnapshot
		}
		counts[pick.Cascade]++
		if counts[pick.Cascade] > r.limits.PerCascadeCap {
			return ErrInvalidSnapshot
		}
	}

	picks := make(map[uint32]CascadePick, len(snap.Picks))
	prev := make(map[uint32]int, len(snap.Picks))
	for id, pick := range snap.Picks {
		picks[id] = pick
		prev[id] = pick.Cascade
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.splits = append([]float32(nil), snap.Splits...)
	r.counts = counts
	r.picks = picks
	r.prev = prev
	r.view = ViewDesc{Frame: snap.Frame}
	r.inFrame = true
	return nil
}

// Stats 返回当前统计计数。
func (r *CascadeReceiverRouter) Stats() RouterStats {
	r.mu.RLock()
	defer r.mu.RUnlock()
	stats := r.stats
	stats.Assigned = len(r.picks)
	return stats
}

// validateSplits 校验划分：非空、全为正有限值、严格递增、数量不超过 MaxCascades-1。
func validateSplits(splits []float32, maxCascades int) error {
	if len(splits) == 0 || len(splits) > maxCascades-1 {
		return ErrInvalidSplits
	}
	previous := float32(0)
	for index, split := range splits {
		if !isFinite(split) || split <= 0 || (index > 0 && split <= previous) {
			return ErrInvalidSplits
		}
		previous = split
	}
	return nil
}

func isFinite(value float32) bool {
	return !math.IsNaN(float64(value)) && !math.IsInf(float64(value), 0)
}

// cascadeBounds 返回第 cascade 级的深度上下界，最后一层上界取远平面。
func (r *CascadeReceiverRouter) cascadeBounds(cascade, n int) (float32, float32) {
	low := float32(0)
	if cascade > 0 {
		low = r.splits[cascade-1]
	}
	high := r.view.FarPlane
	if cascade < n-1 {
		high = r.splits[cascade]
	}
	return low, high
}

// nearCascade 按最近深度做基础定位，越过最后一条划分归入最粗一级。
func (r *CascadeReceiverRouter) nearCascade(near float32, n int) int {
	for index, split := range r.splits {
		if near < split {
			return index
		}
	}
	return n - 1
}

// chooseCascade 按包围球在各段上的覆盖深度决定归属，并报出跨越的级联数量。
func (r *CascadeReceiverRouter) chooseCascade(near, far float32, n int) (int, int) {
	coverage := make([]float32, n)
	span := 0
	maxCoverage := float32(0)
	for cascade := 0; cascade < n; cascade++ {
		low, high := r.cascadeBounds(cascade, n)
		overlapStart := near
		if overlapStart < low {
			overlapStart = low
		}
		overlapEnd := far
		if overlapEnd > high {
			overlapEnd = high
		}
		if overlapEnd > overlapStart {
			coverage[cascade] = overlapEnd - overlapStart
			span++
			if coverage[cascade] > maxCoverage {
				maxCoverage = coverage[cascade]
			}
		}
	}

	raw := r.nearCascade(near, n)
	if maxCoverage <= 0 {
		return raw, 1
	}
	if coverage[raw] == maxCoverage {
		return raw, span
	}
	for cascade, value := range coverage {
		if value == maxCoverage {
			return cascade, span
		}
	}
	return raw, span
}

// insideBand 判断最近深度是否落在与上一帧级联相邻的某条边界滞回带内。
func (r *CascadeReceiverRouter) insideBand(near float32, previous int) bool {
	if r.hysteresis <= 0 {
		return false
	}
	for _, boundary := range []int{previous - 1, previous} {
		if boundary < 0 || boundary >= len(r.splits) {
			continue
		}
		halfWidth := r.hysteresis * r.splits[boundary]
		if near >= r.splits[boundary]-halfWidth && near <= r.splits[boundary]+halfWidth {
			return true
		}
	}
	return false
}

// weightAt 按最近深度在级联上下界间的比例计算混合权重，越界截断到零或一。
func (r *CascadeReceiverRouter) weightAt(near float32, cascade, n int) float32 {
	low, high := r.cascadeBounds(cascade, n)
	width := high - low
	if !(width > 0) || !isFinite(width) {
		if near >= high {
			return 1
		}
		return 0
	}
	weight := (near - low) / width
	if !isFinite(weight) || weight < 0 {
		return 0
	}
	if weight > 1 {
		return 1
	}
	return weight
}

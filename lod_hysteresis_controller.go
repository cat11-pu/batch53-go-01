package task

import (
	"errors"
	"math"
	"sort"
	"sync"
)

// 对外错误码，测试与题面引用同一批名字。
var (
	ErrInvalidLevels   = errors.New("invalid levels")
	ErrInvalidLimits   = errors.New("invalid limits")
	ErrInvalidCoverage = errors.New("invalid coverage")
	ErrInvalidObject   = errors.New("invalid object")
	ErrInvalidLevel    = errors.New("invalid level")
	ErrLevelNotReady   = errors.New("level not ready")
	ErrNoPending       = errors.New("no pending switch")
	ErrLevelMismatch   = errors.New("level mismatch")
	ErrLevelFull       = errors.New("level quota full")
	ErrUnknownObject   = errors.New("unknown object")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
)

// LodLimits 是滞回比例与每级配额的配置。
type LodLimits struct {
	UpRatio     float32
	DownRatio   float32
	MaxPerLevel int
}

// LodSlot 是一个物体的级别决策结果。
type LodSlot struct {
	Object   uint32
	Level    int
	Target   int
	Pending  bool
	Coverage float32
}

// LodState 是单个物体可恢复的级别状态。
type LodState struct {
	Level    int
	Target   int
	Pending  bool
	Coverage float32
}

// LodSnapshot 是整份可恢复的控制器状态。
type LodSnapshot struct {
	Levels []float32
	States map[uint32]LodState
}

// LodStats 汇总评估与切换统计。
type LodStats struct {
	Evals     int
	Switches  int
	Held      int
	Pending   int
	Committed int
	Rejected  int
	Canceled  int
}

type lodObjectState struct {
	level    int
	target   int
	pending  bool
	coverage float32
}

// LodHysteresisController 按屏幕占比为每个物体选择级别并管理切换。
type LodHysteresisController struct {
	mu     sync.RWMutex
	levels []float32
	limits LodLimits
	states map[uint32]lodObjectState
	counts []int
	ready  []bool
	stats  LodStats
}

// NewController 用级别阈值与配额建立控制器。
func NewController(levels []float32, limits LodLimits) *LodHysteresisController {
	levelCopy := append([]float32(nil), levels...)
	ready := make([]bool, len(levelCopy)+1)
	for i := range ready {
		ready[i] = true
	}
	return &LodHysteresisController{
		levels: levelCopy,
		limits: limits,
		states: make(map[uint32]lodObjectState),
		counts: make([]int, len(levelCopy)+1),
		ready:  ready,
	}
}

// SetReady 标记某一级资源是否就绪。
func (c *LodHysteresisController) SetReady(level int, ready bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if level < 0 || level >= len(c.ready) {
		return ErrInvalidLevel
	}
	c.ready[level] = ready
	return nil
}

// Update 按覆盖率重新评估物体的目标级别。
func (c *LodHysteresisController) Update(objID uint32, coverage float32) (LodSlot, error) {
	if objID == 0 {
		return LodSlot{}, ErrInvalidObject
	}
	if !validCoverage(coverage) {
		return LodSlot{}, ErrInvalidCoverage
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.validateConfigLocked(); err != nil {
		return LodSlot{}, err
	}
	c.stats.Evals++

	desired := c.levelForCoverage(coverage)
	state, exists := c.states[objID]
	if !exists {
		target, fallback, ok := c.firstLevel(desired)
		if !ok {
			c.stats.Rejected++
			return LodSlot{}, ErrLevelFull
		}
		if fallback {
			c.stats.Rejected++
		}

		state = lodObjectState{
			level:    target,
			target:   target,
			coverage: coverage,
		}
		c.states[objID] = state
		c.counts[target]++
		return c.slot(objID, state), nil
	}

	target := state.level
	if desired < state.level {
		upThreshold := c.levels[desired] * (1 + c.limits.UpRatio)
		if coverage >= upThreshold {
			target = desired
		} else {
			c.stats.Held++
		}
	} else if desired > state.level {
		downBoundary := c.levels[state.level] * (1 - c.limits.DownRatio)
		if coverage < downBoundary {
			target = desired
		} else {
			c.stats.Held++
		}
	}

	if target != state.level && !c.hasCapacity(target) {
		c.stats.Rejected++
		target = state.level
	}

	state.coverage = coverage
	if target == state.level {
		state.target = state.level
		state.pending = false
	} else if c.ready[target] {
		c.counts[state.level]--
		c.counts[target]++
		state.level = target
		state.target = target
		state.pending = false
		c.stats.Switches++
	} else {
		state.target = target
		state.pending = true
	}
	c.states[objID] = state
	return c.slot(objID, state), nil
}

// Pending 返回处于挂起态的物体，按编号升序。
func (c *LodHysteresisController) Pending() []LodSlot {
	c.mu.RLock()
	defer c.mu.RUnlock()

	ids := make([]uint32, 0)
	for id, state := range c.states {
		if state.pending {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	result := make([]LodSlot, 0, len(ids))
	for _, id := range ids {
		result = append(result, c.slot(id, c.states[id]))
	}
	return result
}

// Commit 应用某个物体的挂起切换。
func (c *LodHysteresisController) Commit(objID uint32, level int) error {
	if objID == 0 {
		return ErrInvalidObject
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	state, ok := c.states[objID]
	if !ok {
		return ErrUnknownObject
	}
	if !state.pending {
		return ErrNoPending
	}
	if state.target != level {
		return ErrLevelMismatch
	}
	if !c.ready[state.target] {
		return ErrLevelNotReady
	}
	if state.target != state.level && !c.hasCapacity(state.target) {
		return ErrLevelFull
	}

	c.applyPending(objID, &state)
	return nil
}

// CommitPending 按编号升序应用全部可应用的挂起切换。
func (c *LodHysteresisController) CommitPending() ([]LodSlot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	ids := make([]uint32, 0)
	for id, state := range c.states {
		if state.pending {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	applied := make([]LodSlot, 0, len(ids))
	for _, id := range ids {
		state := c.states[id]
		if !c.ready[state.target] {
			continue
		}
		if state.target != state.level && !c.hasCapacity(state.target) {
			continue
		}
		c.applyPending(id, &state)
		applied = append(applied, c.slot(id, state))
	}
	return applied, nil
}

// Cancel 撤销某个物体的挂起切换。
func (c *LodHysteresisController) Cancel(objID uint32) error {
	if objID == 0 {
		return ErrInvalidObject
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	state, ok := c.states[objID]
	if !ok {
		return ErrUnknownObject
	}
	if !state.pending {
		return ErrNoPending
	}

	state.target = state.level
	state.pending = false
	c.states[objID] = state
	c.stats.Canceled++
	return nil
}

// Forget 销毁物体并归还其级别配额。
func (c *LodHysteresisController) Forget(objID uint32) error {
	if objID == 0 {
		return ErrInvalidObject
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	state, ok := c.states[objID]
	if !ok {
		return ErrUnknownObject
	}
	if state.level >= 0 && state.level < len(c.counts) && c.counts[state.level] > 0 {
		c.counts[state.level]--
	}
	delete(c.states, objID)
	return nil
}

// Level 查询物体当前级别。
func (c *LodHysteresisController) Level(objID uint32) (int, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	state, ok := c.states[objID]
	if !ok {
		return 0, false
	}
	return state.level, true
}

// Snapshot 导出级别阈值与全部物体状态。
func (c *LodHysteresisController) Snapshot() LodSnapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()

	states := make(map[uint32]LodState, len(c.states))
	for id, state := range c.states {
		states[id] = LodState{
			Level:    state.level,
			Target:   state.target,
			Pending:  state.pending,
			Coverage: state.coverage,
		}
	}
	return LodSnapshot{
		Levels: append([]float32(nil), c.levels...),
		States: states,
	}
}

// Restore 整份替换控制器状态。
func (c *LodHysteresisController) Restore(snap LodSnapshot) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !validLevels(snap.Levels) || !validLimits(c.limits) {
		return ErrInvalidSnapshot
	}

	levelCount := len(snap.Levels) + 1
	counts := make([]int, levelCount)
	states := make(map[uint32]lodObjectState, len(snap.States))
	for id, snapState := range snap.States {
		if id == 0 ||
			snapState.Level < 0 || snapState.Level >= levelCount ||
			snapState.Target < 0 || snapState.Target >= levelCount ||
			!validCoverage(snapState.Coverage) {
			return ErrInvalidSnapshot
		}
		counts[snapState.Level]++
		if counts[snapState.Level] > c.limits.MaxPerLevel {
			return ErrInvalidSnapshot
		}
		states[id] = lodObjectState{
			level:    snapState.Level,
			target:   snapState.Target,
			pending:  snapState.Pending,
			coverage: snapState.Coverage,
		}
	}

	ready := make([]bool, levelCount)
	for i := range ready {
		ready[i] = true
		if i < len(c.ready) {
			ready[i] = c.ready[i]
		}
	}

	c.levels = append([]float32(nil), snap.Levels...)
	c.states = states
	c.counts = counts
	c.ready = ready
	return nil
}

// Stats 返回当前统计计数。
func (c *LodHysteresisController) Stats() LodStats {
	c.mu.RLock()
	defer c.mu.RUnlock()

	stats := c.stats
	stats.Pending = 0
	for _, state := range c.states {
		if state.pending {
			stats.Pending++
		}
	}
	return stats
}

func (c *LodHysteresisController) validateConfigLocked() error {
	if !validLevels(c.levels) {
		return ErrInvalidLevels
	}
	if !validLimits(c.limits) {
		return ErrInvalidLimits
	}
	return nil
}

func validLevels(levels []float32) bool {
	if len(levels) == 0 {
		return false
	}
	for i, level := range levels {
		value := float64(level)
		if math.IsNaN(value) || math.IsInf(value, 0) || level <= 0 || level >= 1 {
			return false
		}
		if i > 0 && level >= levels[i-1] {
			return false
		}
	}
	return true
}

func validLimits(limits LodLimits) bool {
	up := float64(limits.UpRatio)
	down := float64(limits.DownRatio)
	return !math.IsNaN(up) && !math.IsInf(up, 0) &&
		!math.IsNaN(down) && !math.IsInf(down, 0) &&
		down > 0 && down < up && up < 1 &&
		limits.MaxPerLevel > 0
}

func validCoverage(coverage float32) bool {
	value := float64(coverage)
	return !math.IsNaN(value) && !math.IsInf(value, 0) &&
		coverage >= 0 && coverage <= 1
}

func (c *LodHysteresisController) levelForCoverage(coverage float32) int {
	for level, threshold := range c.levels {
		if coverage >= threshold {
			return level
		}
	}
	return len(c.levels)
}

func (c *LodHysteresisController) firstLevel(desired int) (int, bool, bool) {
	if c.hasCapacity(desired) {
		return desired, false, true
	}
	for level := desired + 1; level < len(c.counts); level++ {
		if c.hasCapacity(level) {
			return level, true, true
		}
	}
	return 0, false, false
}

func (c *LodHysteresisController) hasCapacity(level int) bool {
	return level >= 0 && level < len(c.counts) &&
		c.counts[level] < c.limits.MaxPerLevel
}

func (c *LodHysteresisController) applyPending(objID uint32, state *lodObjectState) {
	if state.target != state.level {
		c.counts[state.level]--
		c.counts[state.target]++
		c.stats.Switches++
	}
	state.level = state.target
	state.pending = false
	c.states[objID] = *state
	c.stats.Committed++
}

func (c *LodHysteresisController) slot(objID uint32, state lodObjectState) LodSlot {
	target := state.level
	if state.pending {
		target = state.target
	}
	return LodSlot{
		Object:   objID,
		Level:    state.level,
		Target:   target,
		Pending:  state.pending,
		Coverage: state.coverage,
	}
}

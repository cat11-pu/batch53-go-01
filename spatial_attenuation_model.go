package task

import (
	"errors"
	"math"
	"sort"
	"sync"
)

var (
	ErrNoListener     = errors.New("listener not configured")
	ErrBadListener    = errors.New("invalid listener")
	ErrBadSource      = errors.New("invalid source")
	ErrTooManySources = errors.New("too many sources")
	ErrBadModel       = errors.New("invalid rolloff model")
	ErrBadTick        = errors.New("invalid tick")
	ErrBadSmoothing   = errors.New("invalid smoothing limit")
	ErrBadSnapshot    = errors.New("invalid snapshot")
)

// Vec3 是三维世界坐标或方向。
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// RolloffKind 是距离衰减的分段方式。
type RolloffKind string

const (
	RolloffLinear  RolloffKind = "linear"
	RolloffInverse RolloffKind = "inverse"
)

// RolloffModel 描述单个声源的衰减区间与滚降方式。
type RolloffModel struct {
	Kind          RolloffKind
	MinDistance   float64
	MaxDistance   float64
	RolloffFactor float64
}

// SpatialGain 是单个声源在一拍里的增益与声像。
type SpatialGain struct {
	ID    string
	Gain  float64
	Pan   float64
	Left  float64
	Right float64
	Stale bool
}

// SpatialConfig 收敛声源数、单拍重算预算、平滑上限与下限增益。
type SpatialConfig struct {
	MaxSources       int
	MaxRecalcPerTick int
	SmoothingDelta   float64
	FloorGain        float64
}

// SourceState 是单个声源的可导出状态。
type SourceState struct {
	ID    string
	Pos   Vec3
	Model RolloffModel
	Gain  float64
	Pan   float64
	Left  float64
	Right float64
	Dirty bool
	Known bool
}

// SpatialSnapshot 是衰减器可导出的全部状态。
type SpatialSnapshot struct {
	ListenerPos     Vec3
	ListenerForward Vec3
	HasListener     bool
	Sources         []SourceState
	Smoothing       float64
	Stale           int
	LastTick        int
}

// sourceState 是声源的内部可变状态。
type sourceState struct {
	pos   Vec3
	model RolloffModel
	gain  float64
	pan   float64
	left  float64
	right float64
	dirty bool
	known bool
}

// Attenuation 按声源与听者的世界坐标计算增益与左右声像。
type Attenuation struct {
	mu          sync.Mutex
	cfg         SpatialConfig
	listenerPos Vec3
	forward     Vec3
	hasListener bool
	sources     map[string]*sourceState
	lastGain    map[string]SpatialGain
	smoothing   float64
	staleCount  int
	lastTick    int
}

// NewAttenuation 建立距离衰减与声像计算器。
func NewAttenuation(cfg SpatialConfig) *Attenuation {
	return &Attenuation{
		cfg:       cfg,
		sources:   make(map[string]*sourceState),
		lastGain:  make(map[string]SpatialGain),
		smoothing: cfg.SmoothingDelta,
		lastTick:  -1,
	}
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func vecFinite(v Vec3) bool {
	return isFinite(v.X) && isFinite(v.Y) && isFinite(v.Z)
}

func validForward(forward Vec3) bool {
	if !vecFinite(forward) {
		return false
	}
	if forward.X == 0 && forward.Y == 0 && forward.Z == 0 {
		return false
	}
	// right = forward x (0,1,0) = (-forward.Z, 0, forward.X)；为零即与上方向平行。
	if forward.X == 0 && forward.Z == 0 {
		return false
	}
	return true
}

func validModel(m RolloffModel) bool {
	if m.Kind != RolloffLinear && m.Kind != RolloffInverse {
		return false
	}
	if !(m.MinDistance > 0) {
		return false
	}
	if !(m.MaxDistance > m.MinDistance) {
		return false
	}
	if !(m.RolloffFactor > 0) {
		return false
	}
	return true
}

// SetListener 设置听者位置与朝向，并把全部声源标记为待重算。
func (a *Attenuation) SetListener(pos, forward Vec3) error {
	if !validForward(forward) {
		return ErrBadListener
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.listenerPos = pos
	a.forward = forward
	a.hasListener = true
	for _, src := range a.sources {
		src.dirty = true
	}
	return nil
}

// UpsertSource 插入或更新一个声源。
func (a *Attenuation) UpsertSource(id string, pos Vec3, model RolloffModel) error {
	if id == "" || !vecFinite(pos) {
		return ErrBadSource
	}
	if !validModel(model) {
		return ErrBadModel
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	src, ok := a.sources[id]
	if !ok {
		if a.cfg.MaxSources > 0 && len(a.sources) >= a.cfg.MaxSources {
			return ErrTooManySources
		}
		src = &sourceState{}
		a.sources[id] = src
	}
	src.pos = pos
	src.model = model
	src.dirty = true
	return nil
}

// RemoveSource 移除一个声源，未知标识按幂等成功处理。
func (a *Attenuation) RemoveSource(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.sources, id)
	delete(a.lastGain, id)
	return nil
}

// targetGainPan 计算声源在当前听者下的目标增益与声像。
func (a *Attenuation) targetGainPan(src *sourceState) (gain, pan float64) {
	dx := src.pos.X - a.listenerPos.X
	dy := src.pos.Y - a.listenerPos.Y
	dz := src.pos.Z - a.listenerPos.Z
	d := math.Sqrt(dx*dx + dy*dy + dz*dz)

	m := src.model
	floor := a.cfg.FloorGain
	switch {
	case d <= m.MinDistance:
		gain = 1
	case d >= m.MaxDistance:
		gain = floor
	case m.Kind == RolloffLinear:
		gain = 1 - (1-floor)*(d-m.MinDistance)/(m.MaxDistance-m.MinDistance)
	default:
		gain = m.MinDistance / (m.MinDistance + m.RolloffFactor*(d-m.MinDistance))
		if gain < floor {
			gain = floor
		}
	}

	if d == 0 {
		return 1, 0
	}
	// right = normalize(forward x (0,1,0))
	rx, rz := -a.forward.Z, a.forward.X
	rl := math.Hypot(rx, rz)
	rx, rz = rx/rl, rz/rl
	lateral := (dx*rx + dz*rz) / d
	if lateral > 1 {
		lateral = 1
	} else if lateral < -1 {
		lateral = -1
	}
	return gain, lateral
}

func panToLR(gain, pan float64) (left, right float64) {
	angle := (pan + 1) * math.Pi / 4
	return gain * math.Cos(angle), gain * math.Sin(angle)
}

// Mix 按 tick 计算这一拍的全部声源增益。
func (a *Attenuation) Mix(tick int) ([]SpatialGain, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.hasListener {
		return nil, ErrNoListener
	}
	if tick < 0 || tick < a.lastTick {
		return nil, ErrBadTick
	}
	a.lastTick = tick

	ids := make([]string, 0, len(a.sources))
	for id := range a.sources {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	budget := len(ids)
	if a.cfg.MaxRecalcPerTick > 0 && a.cfg.MaxRecalcPerTick < budget {
		budget = a.cfg.MaxRecalcPerTick
	}

	out := make([]SpatialGain, 0, len(ids))
	recalculated := 0
	for _, id := range ids {
		src := a.sources[id]
		g := SpatialGain{ID: id}
		switch {
		case !src.dirty:
			g.Gain, g.Pan, g.Left, g.Right = src.gain, src.pan, src.left, src.right
		case recalculated < budget:
			recalculated++
			gain, pan := a.targetGainPan(src)
			target := gain
			if src.known && a.smoothing > 0 {
				if delta := target - src.gain; delta > a.smoothing {
					gain = src.gain + a.smoothing
				} else if delta < -a.smoothing {
					gain = src.gain - a.smoothing
				}
			}
			left, right := panToLR(gain, pan)
			src.gain, src.pan, src.left, src.right = gain, pan, left, right
			src.dirty = gain != target
			src.known = true
			g.Gain, g.Pan, g.Left, g.Right = gain, pan, left, right
		default:
			g.Gain, g.Pan, g.Left, g.Right = src.gain, src.pan, src.left, src.right
			g.Stale = true
			a.staleCount++
		}
		a.lastGain[id] = g
		out = append(out, g)
	}
	return out, nil
}

// SetSmoothing 设置每拍增益变化量上限，零表示不限制。
func (a *Attenuation) SetSmoothing(maxDelta float64) error {
	if math.IsNaN(maxDelta) || maxDelta < 0 || math.IsInf(maxDelta, 1) {
		return ErrBadSmoothing
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.smoothing = maxDelta
	return nil
}

// SourceCount 返回当前声源数量。
func (a *Attenuation) SourceCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.sources)
}

// StaleCount 返回累计沿用缓存的声源次数。
func (a *Attenuation) StaleCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.staleCount
}

// Sources 返回按标识升序的声源列表。
func (a *Attenuation) Sources() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	ids := make([]string, 0, len(a.sources))
	for id := range a.sources {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Gain 返回某个声源最近一拍的增益结果。
func (a *Attenuation) Gain(id string) (SpatialGain, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	g, ok := a.lastGain[id]
	return g, ok
}

// Snapshot 导出衰减器状态。
func (a *Attenuation) Snapshot() SpatialSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	snap := SpatialSnapshot{
		ListenerPos:     a.listenerPos,
		ListenerForward: a.forward,
		HasListener:     a.hasListener,
		Smoothing:       a.smoothing,
		Stale:           a.staleCount,
		LastTick:        a.lastTick,
	}
	ids := make([]string, 0, len(a.sources))
	for id := range a.sources {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	snap.Sources = make([]SourceState, 0, len(ids))
	for _, id := range ids {
		src := a.sources[id]
		snap.Sources = append(snap.Sources, SourceState{
			ID:    id,
			Pos:   src.pos,
			Model: src.model,
			Gain:  src.gain,
			Pan:   src.pan,
			Left:  src.left,
			Right: src.right,
			Dirty: src.dirty,
			Known: src.known,
		})
	}
	return snap
}

// Restore 用导出状态整体替换当前状态。
func (a *Attenuation) Restore(s SpatialSnapshot) error {
	if !s.HasListener && len(s.Sources) > 0 {
		return ErrBadSnapshot
	}
	if s.HasListener && !validForward(s.ListenerForward) {
		return ErrBadSnapshot
	}
	if s.Stale < 0 || s.LastTick < -1 {
		return ErrBadSnapshot
	}
	if math.IsNaN(s.Smoothing) || s.Smoothing < 0 || math.IsInf(s.Smoothing, 1) {
		return ErrBadSnapshot
	}
	seen := make(map[string]struct{}, len(s.Sources))
	for _, src := range s.Sources {
		if src.ID == "" || !vecFinite(src.Pos) {
			return ErrBadSnapshot
		}
		if !validModel(src.Model) {
			return ErrBadSnapshot
		}
		if !isFinite(src.Gain) || !isFinite(src.Pan) || !isFinite(src.Left) || !isFinite(src.Right) {
			return ErrBadSnapshot
		}
		if _, dup := seen[src.ID]; dup {
			return ErrBadSnapshot
		}
		seen[src.ID] = struct{}{}
	}

	sources := make(map[string]*sourceState, len(s.Sources))
	lastGain := make(map[string]SpatialGain, len(s.Sources))
	for _, ss := range s.Sources {
		sources[ss.ID] = &sourceState{
			pos:   ss.Pos,
			model: ss.Model,
			gain:  ss.Gain,
			pan:   ss.Pan,
			left:  ss.Left,
			right: ss.Right,
			dirty: ss.Dirty,
			known: ss.Known,
		}
		lastGain[ss.ID] = SpatialGain{
			ID:    ss.ID,
			Gain:  ss.Gain,
			Pan:   ss.Pan,
			Left:  ss.Left,
			Right: ss.Right,
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.listenerPos = s.ListenerPos
	a.forward = s.ListenerForward
	a.hasListener = s.HasListener
	a.sources = sources
	a.lastGain = lastGain
	a.smoothing = s.Smoothing
	a.staleCount = s.Stale
	a.lastTick = s.LastTick
	return nil
}

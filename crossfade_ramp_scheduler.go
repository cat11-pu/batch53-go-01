package task

import (
	"errors"
	"math"
	"sort"
	"sync"
)

var (
	ErrBadVoices    = errors.New("invalid voice pair")
	ErrBadDuration  = errors.New("invalid ramp duration")
	ErrBadCurve     = errors.New("invalid curve kind")
	ErrTooManyRamps = errors.New("too many active ramps")
	ErrUnknownRamp  = errors.New("ramp not found")
	ErrBadAdvance   = errors.New("invalid advance step")
	ErrBadSnapshot  = errors.New("invalid snapshot")
)

// VoiceID 标识一个参与交叉淡变的声部。
type VoiceID string

// CurveKind 是斜坡包络的进度曲线。
type CurveKind string

const (
	CurveLinear     CurveKind = "linear"
	CurveEqualPower CurveKind = "equal_power"
)

// RampID 是斜坡的标识，从 1 开始递增。
type RampID int

// RampConfig 收敛同时存活斜坡数、单斜坡样本数与默认曲线。
type RampConfig struct {
	MaxActive     int
	MaxDurSamples int
	Curve         CurveKind
}

// RampState 是单个斜坡的可导出状态，相位以弧度计。
type RampState struct {
	ID    RampID
	From  VoiceID
	To    VoiceID
	Dur   int
	Pos   int
	Curve CurveKind
	Phi0  float64
	Phi1  float64
}

// GainPair 是某一拍两条声部的增益。
type GainPair struct {
	ID       RampID
	From     VoiceID
	To       VoiceID
	FromGain float64
	ToGain   float64
	Pos      int
	Done     bool
}

// RampSnapshot 是调度器可导出的全部状态。
type RampSnapshot struct {
	Ramps     []RampState
	NextID    int
	Curve     CurveKind
	Completed int
	Canceled  int
}

// Ramp 为声部切换调度交叉淡入淡出斜坡。
type Ramp struct {
	mu        sync.Mutex
	maxActive int
	maxDur    int
	curve     CurveKind
	nextID    RampID
	active    map[RampID]*rampState
	current   map[RampID]struct{}
	advanced  bool
	completed int
	canceled  int
}

type rampState struct {
	id      RampID
	from    VoiceID
	to      VoiceID
	dur     int
	pos     int
	curve   CurveKind
	phi0    float64
	phi1    float64
	reverse bool
}

type voicePair struct {
	a VoiceID
	b VoiceID
}

// NewRamp 建立交叉淡变调度器。
func NewRamp(cfg RampConfig) *Ramp {
	curve := cfg.Curve
	if !validCurve(curve) {
		curve = CurveLinear
	}
	maxActive := cfg.MaxActive
	if maxActive < 0 {
		maxActive = 0
	}
	maxDur := cfg.MaxDurSamples
	if maxDur < 0 {
		maxDur = 0
	}
	return &Ramp{
		maxActive: maxActive,
		maxDur:    maxDur,
		curve:     curve,
		nextID:    1,
		active:    make(map[RampID]*rampState),
		current:   make(map[RampID]struct{}),
	}
}

// Begin 为 from 到 to 的切换开一条斜坡。
func (r *Ramp) Begin(from, to VoiceID, durSamples int, curve CurveKind) (RampID, error) {
	if from == "" || to == "" || from == to {
		return 0, ErrBadVoices
	}
	if durSamples < 0 || durSamples > r.maxDur {
		return 0, ErrBadDuration
	}
	if !validCurve(curve) {
		return 0, ErrBadCurve
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	old := r.findPairLocked(from, to)
	if durSamples == 0 {
		if r.advanced {
			r.current = make(map[RampID]struct{})
			r.advanced = false
		}
		id := r.allocateIDLocked()
		if old != nil {
			delete(r.active, old.id)
			delete(r.current, old.id)
		}
		r.completed++
		return id, nil
	}
	if old == nil && len(r.active) >= r.maxActive {
		return 0, ErrTooManyRamps
	}
	if r.advanced {
		r.current = make(map[RampID]struct{})
		r.advanced = false
	}

	startPhase := 0.0
	if old != nil {
		startPhase = handoverPhase(old, from, to)
		delete(r.active, old.id)
		delete(r.current, old.id)
	}
	id := r.allocateIDLocked()
	r.active[id] = &rampState{
		id:    id,
		from:  from,
		to:    to,
		dur:   durSamples,
		curve: curve,
		phi0:  startPhase,
		phi1:  math.Pi / 2,
	}
	r.current[id] = struct{}{}
	return id, nil
}

// Advance 推进 n 个样本并返回各斜坡的增益。
func (r *Ramp) Advance(n int) ([]GainPair, error) {
	if n < 0 {
		return nil, ErrBadAdvance
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	ids := r.sortedCurrentIDsLocked()
	if n == 0 {
		ids = r.sortedIDsLocked()
	} else if len(ids) == 0 && len(r.active) > 0 {
		for id := range r.active {
			r.current[id] = struct{}{}
		}
		ids = r.sortedCurrentIDsLocked()
	}
	pairs := make([]GainPair, 0, len(ids))
	for _, id := range ids {
		ramp := r.active[id]
		done := false
		if n > 0 {
			if n >= ramp.dur-ramp.pos {
				ramp.pos = ramp.dur
				done = true
			} else {
				ramp.pos += n
			}
		}

		fromGain, toGain := gainsAtPhase(ramp.phaseAt(ramp.pos))
		pairs = append(pairs, GainPair{
			ID:       ramp.id,
			From:     ramp.from,
			To:       ramp.to,
			FromGain: fromGain,
			ToGain:   toGain,
			Pos:      ramp.pos,
			Done:     done,
		})
		if done {
			delete(r.active, id)
			delete(r.current, id)
			if ramp.reverse {
				r.canceled++
			} else {
				r.completed++
			}
		}
	}
	if n > 0 && len(ids) > 0 {
		r.advanced = true
	}
	return pairs, nil
}

// Cancel 取消一条斜坡并让 From 增益从当前值接回 1。
func (r *Ramp) Cancel(id RampID) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	ramp, ok := r.active[id]
	if !ok {
		return ErrUnknownRamp
	}
	if ramp.reverse {
		return nil
	}
	if _, current := r.current[id]; !current {
		r.current[id] = struct{}{}
	}

	currentPhase := ramp.phaseAt(ramp.pos)
	if ramp.pos == 0 {
		if currentPhase == 0 {
			delete(r.active, id)
			delete(r.current, id)
			r.canceled++
			return nil
		}
	} else {
		ramp.dur = ramp.pos
	}
	ramp.pos = 0
	ramp.phi0 = currentPhase
	ramp.phi1 = 0
	ramp.reverse = true
	return nil
}

// SetCurve 设置之后新建斜坡使用的曲线。
func (r *Ramp) SetCurve(k CurveKind) error {
	if !validCurve(k) {
		return ErrBadCurve
	}
	r.mu.Lock()
	r.curve = k
	r.mu.Unlock()
	return nil
}

// Active 返回当前存活的斜坡数。
func (r *Ramp) Active() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.active)
}

// Completed 返回正常走完的斜坡数。
func (r *Ramp) Completed() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.completed
}

// Canceled 返回取消后回退完成的斜坡数。
func (r *Ramp) Canceled() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.canceled
}

// Position 返回斜坡已推进的样本数。
func (r *Ramp) Position(id RampID) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ramp, ok := r.active[id]
	if !ok {
		return 0, false
	}
	return ramp.pos, true
}

// Ramps 返回按标识升序的存活斜坡状态。
func (r *Ramp) Ramps() []RampState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.statesLocked()
}

// Snapshot 导出调度器状态。
func (r *Ramp) Snapshot() RampSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	return RampSnapshot{
		Ramps:     r.statesLocked(),
		NextID:    int(r.nextID),
		Curve:     r.curve,
		Completed: r.completed,
		Canceled:  r.canceled,
	}
}

// Restore 用导出状态整体替换当前状态。
func (r *Ramp) Restore(s RampSnapshot) error {
	if !validCurve(s.Curve) || s.NextID <= 0 || s.Completed < 0 || s.Canceled < 0 {
		return ErrBadSnapshot
	}
	if len(s.Ramps) > r.maxActive {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	restored := make(map[RampID]*rampState, len(s.Ramps))
	seenIDs := make(map[RampID]struct{}, len(s.Ramps))
	seenPairs := make(map[voicePair]struct{}, len(s.Ramps))
	nextID := RampID(s.NextID)
	maxID := RampID(0)
	for _, state := range s.Ramps {
		if state.ID <= 0 || state.ID >= nextID ||
			state.From == "" || state.To == "" || state.From == state.To ||
			state.Dur <= 0 || state.Dur > r.maxDur ||
			state.Pos < 0 || state.Pos >= state.Dur ||
			!validCurve(state.Curve) {
			return ErrBadSnapshot
		}
		if _, exists := seenIDs[state.ID]; exists {
			return ErrBadSnapshot
		}
		pair := makePair(state.From, state.To)
		if _, exists := seenPairs[pair]; exists {
			return ErrBadSnapshot
		}
		if state.ID > maxID {
			maxID = state.ID
		}

		phi0, phi1 := state.Phi0, state.Phi1
		if phi0 == 0 && phi1 == 0 {
			phi1 = math.Pi / 2
		}
		if math.IsNaN(phi0) || math.IsNaN(phi1) ||
			math.IsInf(phi0, 0) || math.IsInf(phi1, 0) ||
			phi0 < 0 || phi1 < 0 || phi0 > math.Pi/2 || phi1 > math.Pi/2 {
			return ErrBadSnapshot
		}

		seenIDs[state.ID] = struct{}{}
		seenPairs[pair] = struct{}{}
		restored[state.ID] = &rampState{
			id:      state.ID,
			from:    state.From,
			to:      state.To,
			dur:     state.Dur,
			pos:     state.Pos,
			curve:   state.Curve,
			phi0:    phi0,
			phi1:    phi1,
			reverse: phi1 == 0,
		}
	}

	r.active = restored
	r.current = make(map[RampID]struct{}, len(restored))
	for id := range restored {
		r.current[id] = struct{}{}
	}
	r.advanced = false
	r.nextID = RampID(s.NextID)
	r.curve = s.Curve
	r.completed = s.Completed
	r.canceled = s.Canceled
	return nil
}

func validCurve(curve CurveKind) bool {
	return curve == CurveLinear || curve == CurveEqualPower
}

func makePair(from, to VoiceID) voicePair {
	if from > to {
		from, to = to, from
	}
	return voicePair{a: from, b: to}
}

func gainsAtPhase(phase float64) (float64, float64) {
	return math.Cos(phase), math.Sin(phase)
}

func handoverPhase(old *rampState, from, to VoiceID) float64 {
	phase := old.phaseAt(old.pos)
	oldFromGain, oldToGain := gainsAtPhase(phase)
	var fromGain, toGain float64
	if from == old.from && to == old.to {
		fromGain, toGain = oldFromGain, oldToGain
	} else {
		fromGain, toGain = oldToGain, oldFromGain
	}
	startPhase := math.Atan2(toGain, fromGain)
	if startPhase < 0 {
		return 0
	}
	if startPhase > math.Pi/2 {
		return math.Pi / 2
	}
	return startPhase
}

func (r *Ramp) allocateIDLocked() RampID {
	id := r.nextID
	r.nextID++
	return id
}

func (r *Ramp) findPairLocked(from, to VoiceID) *rampState {
	pair := makePair(from, to)
	for _, ramp := range r.active {
		if makePair(ramp.from, ramp.to) == pair {
			return ramp
		}
	}
	return nil
}

func (r *Ramp) sortedIDsLocked() []RampID {
	ids := make([]RampID, 0, len(r.active))
	for id := range r.active {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (r *Ramp) sortedCurrentIDsLocked() []RampID {
	ids := make([]RampID, 0, len(r.current))
	for id := range r.current {
		if _, ok := r.active[id]; ok {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (r *Ramp) statesLocked() []RampState {
	ids := r.sortedIDsLocked()
	states := make([]RampState, 0, len(ids))
	for _, id := range ids {
		ramp := r.active[id]
		states = append(states, RampState{
			ID:    ramp.id,
			From:  ramp.from,
			To:    ramp.to,
			Dur:   ramp.dur,
			Pos:   ramp.pos,
			Curve: ramp.curve,
			Phi0:  ramp.phi0,
			Phi1:  ramp.phi1,
		})
	}
	return states
}

func (ramp *rampState) phaseAt(pos int) float64 {
	t := float64(pos) / float64(ramp.dur)
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	if ramp.reverse {
		return ramp.phi0 + (ramp.phi1-ramp.phi0)*t
	}

	progress := t
	if ramp.curve == CurveEqualPower {
		progress = math.Sin(t * math.Pi / 2)
	}
	return ramp.phi0 + (ramp.phi1-ramp.phi0)*progress
}

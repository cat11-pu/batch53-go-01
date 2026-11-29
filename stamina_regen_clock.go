package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	ErrInsufficientStamina = errors.New("insufficient stamina")
	ErrInvalidAmount       = errors.New("invalid amount")
	ErrInvalidCap          = errors.New("invalid stamina cap")
)

// PlayerID 标识一名玩家。
type PlayerID string

// UnixMilli 是毫秒时间戳。
type UnixMilli int64

// StaminaConfig 控制体力上限、恢复间隔与单次补算上限。
type StaminaConfig struct {
	Max          int
	RegenSeconds int64
	MaxCatchUp   int
}

// StaminaState 是一个玩家的体力状态。
type StaminaState struct {
	Player   PlayerID
	Current  int
	Cap      int
	Anchor   UnixMilli
	Warnings int
}

// RegenEvent 是一次恢复结算的结果。
type RegenEvent struct {
	Player  PlayerID
	Gained  int
	At      UnixMilli
	Current int
}

// StaminaPool 管理所有玩家的体力。
type StaminaPool struct {
	mu     sync.RWMutex
	cfg    StaminaConfig
	states map[PlayerID]StaminaState
}

// NewStaminaPool 建立体力池。
func NewStaminaPool(cfg StaminaConfig) *StaminaPool {
	return &StaminaPool{cfg: cfg, states: make(map[PlayerID]StaminaState)}
}

// Current 返回玩家在 now 时刻的体力。
func (p *StaminaPool) Current(player PlayerID, now UnixMilli) int {
	p.mu.RLock()
	state, ok := p.states[player]
	cfg := p.cfg
	p.mu.RUnlock()
	if !ok {
		return cfg.Max
	}
	return projectState(state, cfg, now)
}

// Consume 扣除体力，余额不足时整笔拒绝。
func (p *StaminaPool) Consume(player PlayerID, amount int, now UnixMilli) error {
	if amount <= 0 {
		return ErrInvalidAmount
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	state := p.ensure(player)
	settleLocked(&state, p.cfg, now)

	if state.Current < amount {
		p.states[player] = state
		return ErrInsufficientStamina
	}
	state.Current -= amount
	p.states[player] = state
	return nil
}

// Grant 把体力抬到上限并返回新的当前值。
func (p *StaminaPool) Grant(player PlayerID, amount int) (int, error) {
	if amount <= 0 {
		return 0, ErrInvalidAmount
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	state := p.ensure(player)
	capValue := p.effectiveCap(state.Cap)
	state.Current += amount
	if state.Current > capValue {
		state.Current = capValue
	}
	p.states[player] = state
	return state.Current, nil
}

// Advance 结算到 now 并返回每个玩家的恢复事件。
func (p *StaminaPool) Advance(now UnixMilli) []RegenEvent {
	p.mu.Lock()
	defer p.mu.Unlock()

	ids := make([]PlayerID, 0, len(p.states))
	for id := range p.states {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	events := make([]RegenEvent, 0)
	for _, id := range ids {
		state := p.states[id]
		before := state.Current
		settleLocked(&state, p.cfg, now)
		p.states[id] = state
		if gained := state.Current - before; gained > 0 {
			events = append(events, RegenEvent{
				Player:  id,
				Gained:  gained,
				At:      now,
				Current: state.Current,
			})
		}
	}
	return events
}

// SetCap 调整单个玩家的体力上限。
func (p *StaminaPool) SetCap(player PlayerID, limit int) error {
	if limit <= 0 {
		return ErrInvalidCap
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	state := p.ensure(player)
	state.Cap = limit
	// 下调时允许当前值暂时高于新上限，超额部分保留，不立即回填也不截断；
	// 锚点不动，在当前值消耗回新上限之前不会继续恢复，避免抖动。
	p.states[player] = state
	return nil
}

// Snapshot 返回玩家的体力状态。
func (p *StaminaPool) Snapshot(player PlayerID) StaminaState {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.states[player]
}

// Restore 载入一份体力状态。
func (p *StaminaPool) Restore(state StaminaState) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.states[state.Player] = state
	return nil
}

// Anchor 返回玩家的恢复锚点。
func (p *StaminaPool) Anchor(player PlayerID) UnixMilli {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if state, ok := p.states[player]; ok {
		return state.Anchor
	}
	return 0
}

// Cap 返回玩家当前的体力上限。
func (p *StaminaPool) Cap(player PlayerID) int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if state, ok := p.states[player]; ok {
		return p.effectiveCap(state.Cap)
	}
	return p.cfg.Max
}

// Warnings 返回玩家的时钟告警次数。
func (p *StaminaPool) Warnings(player PlayerID) int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if state, ok := p.states[player]; ok {
		return state.Warnings
	}
	return 0
}

// Players 返回已登记状态的玩家。
func (p *StaminaPool) Players() []PlayerID {
	p.mu.RLock()
	defer p.mu.RUnlock()
	ids := make([]PlayerID, 0, len(p.states))
	for id := range p.states {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (p *StaminaPool) effectiveCap(capValue int) int {
	if capValue > 0 {
		return capValue
	}
	return p.cfg.Max
}

// ensure 必须在持有写锁时调用；新玩家以配置上限满体力开始。
func (p *StaminaPool) ensure(player PlayerID) StaminaState {
	if state, ok := p.states[player]; ok {
		return state
	}
	return StaminaState{
		Player:  player,
		Current: p.cfg.Max,
		Cap:     p.cfg.Max,
		Anchor:  0,
	}
}

// settleLocked 在持有写锁时把状态结算到 now，是消耗与恢复共用的唯一结算入口，
// 保证读改写在同一原子操作内完成。
func settleLocked(state *StaminaState, cfg StaminaConfig, now UnixMilli) {
	capValue := state.Cap
	if capValue <= 0 {
		capValue = cfg.Max
	}

	// 时间回拨：零恢复，累计告警，锚点回退到回拨后的时刻。
	if now < state.Anchor {
		state.Warnings++
		state.Anchor = now
		return
	}

	// 已满（或因下调上限而暂时超额）：不产生恢复，锚点跟随到结算时刻。
	if state.Current >= capValue {
		state.Anchor = now
		return
	}

	interval := UnixMilli(cfg.RegenSeconds * 1000)
	if interval <= 0 {
		state.Anchor = now
		return
	}

	elapsed := now - state.Anchor
	rawTicks := int(elapsed / interval)
	if rawTicks <= 0 {
		return
	}

	room := capValue - state.Current
	ticks := rawTicks
	if ticks > room {
		ticks = room
	}
	if cfg.MaxCatchUp > 0 && ticks > cfg.MaxCatchUp {
		ticks = cfg.MaxCatchUp
	}

	state.Current += ticks
	if ticks < rawTicks {
		// 被单次补算预算或上限截断：超出部分直接丢弃，锚点推到 now，不留到下次。
		state.Anchor = now
	} else {
		// 完整结算的周期推进锚点，不足一个周期的余量保留。
		state.Anchor += UnixMilli(ticks) * interval
	}

	if state.Current >= capValue {
		state.Current = capValue
		state.Anchor = now
	}
}

// projectState 只读推算 now 时刻的体力，不写入任何状态、不产生事件。
func projectState(state StaminaState, cfg StaminaConfig, now UnixMilli) int {
	capValue := state.Cap
	if capValue <= 0 {
		capValue = cfg.Max
	}

	if now < state.Anchor {
		return state.Current
	}
	if state.Current >= capValue {
		// 满体力返回上限；因下调上限而暂时超额时，超额部分按契约保留。
		return state.Current
	}

	interval := UnixMilli(cfg.RegenSeconds * 1000)
	if interval <= 0 {
		return state.Current
	}

	ticks := int((now - state.Anchor) / interval)
	if ticks <= 0 {
		return state.Current
	}
	if room := capValue - state.Current; ticks > room {
		ticks = room
	}
	if cfg.MaxCatchUp > 0 && ticks > cfg.MaxCatchUp {
		ticks = cfg.MaxCatchUp
	}
	return state.Current + ticks
}

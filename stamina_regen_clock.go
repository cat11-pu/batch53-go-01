package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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
	cfg StaminaConfig
}

// NewStaminaPool 建立体力池。
func NewStaminaPool(cfg StaminaConfig) *StaminaPool {
	return &StaminaPool{cfg: cfg}
}

// Current 返回玩家在 now 时刻的体力。
func (p *StaminaPool) Current(player PlayerID, now UnixMilli) int {
	return 0
}

// Consume 扣除体力，余额不足时整笔拒绝。
func (p *StaminaPool) Consume(player PlayerID, amount int, now UnixMilli) error {
	return errNotImplemented
}

// Grant 把体力抬到上限并返回新的当前值。
func (p *StaminaPool) Grant(player PlayerID, amount int) (int, error) {
	return 0, errNotImplemented
}

// Advance 结算到 now 并返回每个玩家的恢复事件。
func (p *StaminaPool) Advance(now UnixMilli) []RegenEvent {
	return nil
}

// SetCap 调整单个玩家的体力上限。
func (p *StaminaPool) SetCap(player PlayerID, limit int) error {
	return errNotImplemented
}

// Snapshot 返回玩家的体力状态。
func (p *StaminaPool) Snapshot(player PlayerID) StaminaState {
	return StaminaState{}
}

// Restore 载入一份体力状态。
func (p *StaminaPool) Restore(state StaminaState) error {
	return errNotImplemented
}

// Anchor 返回玩家的恢复锚点。
func (p *StaminaPool) Anchor(player PlayerID) UnixMilli {
	return 0
}

// Cap 返回玩家当前的体力上限。
func (p *StaminaPool) Cap(player PlayerID) int {
	return 0
}

// Warnings 返回玩家的时钟告警次数。
func (p *StaminaPool) Warnings(player PlayerID) int {
	return 0
}

// Players 返回已登记状态的玩家。
func (p *StaminaPool) Players() []PlayerID {
	return nil
}

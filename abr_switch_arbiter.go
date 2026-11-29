package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrNoLadder    = errors.New("ladder not configured")
	ErrBadLadder   = errors.New("invalid ladder")
	ErrBadSample   = errors.New("invalid sample")
	ErrBadStall    = errors.New("invalid stall duration")
	ErrBadSnapshot = errors.New("invalid snapshot")
)

// Reason 标记一次裁决的成因。
type Reason string

const (
	ReasonHold   Reason = "hold"
	ReasonUp     Reason = "up"
	ReasonBuffer Reason = "buffer"
	ReasonStall  Reason = "stall"
)

// AbrConfig 收敛切换裁决的时间窗、水位与容量参数。
type AbrConfig struct {
	MinDwell         time.Duration
	Cooldown         time.Duration
	BufferGuardMs    int
	BufferLowMs      int
	ThroughputMargin float64
	EmergencyMargin  float64
	StallThreshold   time.Duration
	MaxRungs         int
}

// Rung 是档位表里的一档，Level 为档位编号，BitrateKbps 为目标码率。
type Rung struct {
	Level       int
	BitrateKbps int
}

// AbrSample 是外部采集到的一次吞吐与缓冲观测。
type AbrSample struct {
	At             time.Time
	ThroughputKbps float64
	BufferMs       int
}

// Decision 是一次档位裁决的结果，From 与 To 都是档位表内的下标。
type Decision struct {
	From   int
	To     int
	Reason Reason
	At     time.Time
}

// AbrSnapshot 是裁决器可导出的全部状态。
type AbrSnapshot struct {
	Ladder        []Rung
	Level         int
	Now           time.Time
	CooldownUntil time.Time
	StallCount    int
	Samples       int
	BufferMs      int
	LastSwitch    time.Time
}

// SwitchDecision 消费吞吐与缓冲观测，裁决档位升降。
type SwitchDecision struct {
	mu sync.Mutex
}

// NewSwitchDecision 建立档位裁决器，初始档位为档位表的最低一档。
func NewSwitchDecision(cfg AbrConfig) *SwitchDecision {
	return &SwitchDecision{}
}

// SetLadder 设置档位表并校正当前档位落点。
func (d *SwitchDecision) SetLadder(rungs []Rung) error {
	return errNotImplemented
}

// Ladder 返回当前档位表的副本。
func (d *SwitchDecision) Ladder() []Rung {
	return nil
}

// Level 返回当前档位在档位表中的下标。
func (d *SwitchDecision) Level() int {
	return 0
}

// Observe 记录一次吞吐与缓冲观测。
func (d *SwitchDecision) Observe(sample AbrSample) error {
	return errNotImplemented
}

// OnBufferLevel 单独更新缓冲水位毫秒数。
func (d *SwitchDecision) OnBufferLevel(ms int) {
}

// OnStall 上报一次卡顿，持续时间达到阈值时进入冷却期。
func (d *SwitchDecision) OnStall(dur time.Duration) error {
	return errNotImplemented
}

// Decide 执行一次档位裁决，发生切换时返回结果与 true。
func (d *SwitchDecision) Decide() (Decision, bool) {
	return Decision{}, false
}

// Cooldown 返回当前冷却期的剩余时长。
func (d *SwitchDecision) Cooldown() time.Duration {
	return 0
}

// StallCount 返回累计计入冷却的卡顿次数。
func (d *SwitchDecision) StallCount() int {
	return 0
}

// Samples 返回累计接受的观测条数。
func (d *SwitchDecision) Samples() int {
	return 0
}

// Reset 清空运行期状态并回到最低档，档位表保留。
func (d *SwitchDecision) Reset() {
}

// Snapshot 导出裁决器状态。
func (d *SwitchDecision) Snapshot() AbrSnapshot {
	return AbrSnapshot{}
}

// Restore 用导出状态整体替换当前状态。
func (d *SwitchDecision) Restore(s AbrSnapshot) error {
	return errNotImplemented
}

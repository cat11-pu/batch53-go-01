package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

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
	mu sync.Mutex
}

// NewRamp 建立交叉淡变调度器。
func NewRamp(cfg RampConfig) *Ramp {
	return &Ramp{}
}

// Begin 为 from 到 to 的切换开一条斜坡。
func (r *Ramp) Begin(from, to VoiceID, durSamples int, curve CurveKind) (RampID, error) {
	return 0, errNotImplemented
}

// Advance 推进 n 个样本并返回各斜坡的增益。
func (r *Ramp) Advance(n int) ([]GainPair, error) {
	return nil, errNotImplemented
}

// Cancel 取消一条斜坡并让 From 增益从当前值接回 1。
func (r *Ramp) Cancel(id RampID) error {
	return errNotImplemented
}

// SetCurve 设置之后新建斜坡使用的曲线。
func (r *Ramp) SetCurve(k CurveKind) error {
	return errNotImplemented
}

// Active 返回当前存活的斜坡数。
func (r *Ramp) Active() int {
	return 0
}

// Completed 返回正常走完的斜坡数。
func (r *Ramp) Completed() int {
	return 0
}

// Canceled 返回取消后回退完成的斜坡数。
func (r *Ramp) Canceled() int {
	return 0
}

// Position 返回斜坡已推进的样本数。
func (r *Ramp) Position(id RampID) (int, bool) {
	return 0, false
}

// Ramps 返回按标识升序的存活斜坡状态。
func (r *Ramp) Ramps() []RampState {
	return nil
}

// Snapshot 导出调度器状态。
func (r *Ramp) Snapshot() RampSnapshot {
	return RampSnapshot{}
}

// Restore 用导出状态整体替换当前状态。
func (r *Ramp) Restore(s RampSnapshot) error {
	return errNotImplemented
}

package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	// ErrInvalidConfig 表示配置或参数取值不被接受。
	ErrInvalidConfig = errors.New("invalid config")
	// ErrUnknownBus 表示总线名未在链路中登记。
	ErrUnknownBus = errors.New("unknown bus")
	// ErrLatencyBudget 表示延迟样本或缓冲字节超出硬上限。
	ErrLatencyBudget = errors.New("latency budget exceeded")
	// ErrSidechainCycle 表示旁链挂接会形成环。
	ErrSidechainCycle = errors.New("sidechain cycle")
)

const (
	// DefaultThresholdDB 是新建总线的默认阈值。
	DefaultThresholdDB = 0.0
	// DefaultAttackMs 是新建总线的默认前瞻时间。
	DefaultAttackMs = 5
	// DefaultReleaseMs 是新建总线的默认释放时间。
	DefaultReleaseMs = 50
)

// Config 描述串联限幅链的全局约束。
type Config struct {
	SampleRate      int
	MaxLatencyTotal int
	MaxBusBuffer    int
}

// BusState 是单条总线在快照中的可恢复状态。
type BusState struct {
	ThresholdDB float64
	AttackMs    int
	ReleaseMs   int
	Envelope    float64
	DelayFill   int
}

// ChainSnapshot 是整条串联链的可恢复快照。
type ChainSnapshot struct {
	Buses        map[string]BusState
	Links        map[string]string
	TotalLatency int
}

// Limiter 是按总线串联的限幅链。
type Limiter struct {
	cfg Config
}

// NewLimiter 按配置和总线名列表构造限幅链。
func NewLimiter(cfg Config, buses ...string) (*Limiter, error) {
	return &Limiter{cfg: cfg}, nil
}

// PushBlock 向指定总线推送一块样本，返回同长度的处理结果。
func (l *Limiter) PushBlock(bus string, in []float32) ([]float32, error) {
	return nil, errNotImplemented
}

// SetThreshold 设置指定总线的限幅阈值，单位 dBFS。
func (l *Limiter) SetThreshold(bus string, db float64) error {
	return errNotImplemented
}

// SetAttackRelease 设置指定总线的前瞻与释放时间，单位毫秒。
func (l *Limiter) SetAttackRelease(bus string, attackMs, releaseMs int) error {
	return errNotImplemented
}

// LinkSidechain 把从属总线挂到主总线旁链上。
func (l *Limiter) LinkSidechain(master, slave string) error {
	return errNotImplemented
}

// UnlinkSidechain 解除主从总线之间的旁链。
func (l *Limiter) UnlinkSidechain(master, slave string) error {
	return errNotImplemented
}

// LatencySamples 返回指定总线当前引入的延迟样本数。
func (l *Limiter) LatencySamples(bus string) int {
	return 0
}

// GainReduction 返回指定总线最近一块的增益缩减量，单位 dB，非负。
func (l *Limiter) GainReduction(bus string) float64 {
	return 0
}

// TotalLatency 返回所有总线延迟样本数之和。
func (l *Limiter) TotalLatency() int {
	return 0
}

// Reset 清空指定总线的延迟线与包络。
func (l *Limiter) Reset(bus string) error {
	return errNotImplemented
}

// Snapshot 导出当前链路状态。
func (l *Limiter) Snapshot() ChainSnapshot {
	return ChainSnapshot{}
}

// Restore 用快照覆盖当前链路状态。
func (l *Limiter) Restore(s ChainSnapshot) error {
	return errNotImplemented
}

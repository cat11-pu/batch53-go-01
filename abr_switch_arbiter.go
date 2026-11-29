package task

import (
	"errors"
	"sync"
	"time"
)

var (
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

	cfg AbrConfig

	ladder  []Rung
	level   int
	now     time.Time
	hasTime bool

	throughput float64
	bufferMs   int

	lastSwitch    time.Time
	cooldownUntil time.Time
	stallArmed    bool

	stallCount int
	samples    int
}

// NewSwitchDecision 建立档位裁决器，初始档位为档位表的最低一档。
func NewSwitchDecision(cfg AbrConfig) *SwitchDecision {
	return &SwitchDecision{cfg: cfg}
}

// validateLadder 校验档位表：非空、码率为正、编号与码率同时严格递增且不超过容量上限。
func validateLadder(cfg AbrConfig, rungs []Rung) error {
	if len(rungs) == 0 {
		return ErrBadLadder
	}
	if cfg.MaxRungs > 0 && len(rungs) > cfg.MaxRungs {
		return ErrBadLadder
	}
	for i, rung := range rungs {
		if rung.BitrateKbps <= 0 {
			return ErrBadLadder
		}
		if i > 0 {
			prev := rungs[i-1]
			if rung.Level <= prev.Level || rung.BitrateKbps <= prev.BitrateKbps {
				return ErrBadLadder
			}
		}
	}
	return nil
}

// repositionLevel 在新表中定位当前档位编号：保留同编号，否则退到不超过原编号的最高档，再否则落到最低档。
func repositionLevel(rungs []Rung, currentLevel int) int {
	for i := len(rungs) - 1; i >= 0; i-- {
		if rungs[i].Level <= currentLevel {
			return i
		}
	}
	return 0
}

// copyRungs 返回档位表的独立副本。
func copyRungs(rungs []Rung) []Rung {
	if len(rungs) == 0 {
		return nil
	}
	out := make([]Rung, len(rungs))
	copy(out, rungs)
	return out
}

// SetLadder 设置档位表并校正当前档位落点。
func (d *SwitchDecision) SetLadder(rungs []Rung) error {
	if err := validateLadder(d.cfg, rungs); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	installed := copyRungs(rungs)
	if len(d.ladder) == 0 {
		d.level = 0
	} else {
		d.level = repositionLevel(installed, d.ladder[d.level].Level)
	}
	d.ladder = installed
	return nil
}

// Ladder 返回当前档位表的副本。
func (d *SwitchDecision) Ladder() []Rung {
	d.mu.Lock()
	defer d.mu.Unlock()
	return copyRungs(d.ladder)
}

// Level 返回当前档位在档位表中的下标。
func (d *SwitchDecision) Level() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.level
}

// Observe 记录一次吞吐与缓冲观测。
func (d *SwitchDecision) Observe(sample AbrSample) error {
	if sample.At.IsZero() || sample.ThroughputKbps <= 0 || sample.BufferMs < 0 {
		return ErrBadSample
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.hasTime && sample.At.Before(d.now) {
		return ErrBadSample
	}

	d.now = sample.At
	d.hasTime = true
	d.throughput = sample.ThroughputKbps
	d.bufferMs = sample.BufferMs
	d.samples++
	return nil
}

// OnBufferLevel 单独更新缓冲水位毫秒数。
func (d *SwitchDecision) OnBufferLevel(ms int) {
	if ms < 0 {
		ms = 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.bufferMs = ms
}

// OnStall 上报一次卡顿，持续时间达到阈值时进入冷却期。
func (d *SwitchDecision) OnStall(dur time.Duration) error {
	if dur <= 0 {
		return ErrBadStall
	}
	if dur < d.cfg.StallThreshold {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	d.stallCount++
	d.cooldownUntil = d.now.Add(d.cfg.Cooldown)
	d.stallArmed = true
	return nil
}

// Decide 执行一次档位裁决，发生切换时返回结果与 true。
func (d *SwitchDecision) Decide() (Decision, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if len(d.ladder) == 0 || !d.hasTime {
		return Decision{}, false
	}

	from := d.level
	at := d.now
	inCooldown := d.now.Before(d.cooldownUntil)

	// 冷却期内的第一次裁决无条件降一档（最低档保持），之后只允许继续降档、禁止升档。
	if d.stallArmed && inCooldown {
		d.stallArmed = false
		if d.level > 0 {
			d.level--
			d.lastSwitch = at
			return Decision{From: from, To: d.level, Reason: ReasonStall, At: at}, true
		}
		return Decision{}, false
	}
	if !inCooldown {
		d.stallArmed = false
	}

	// 缓冲低于低水位，立即降一档。
	if d.level > 0 && d.bufferMs < d.cfg.BufferLowMs {
		d.level--
		d.lastSwitch = at
		return Decision{From: from, To: d.level, Reason: ReasonBuffer, At: at}, true
	}

	// 吞吐硬性跌破当前档位，即使最小驻留期未满也强制降一档。
	currentBitrate := float64(d.ladder[d.level].BitrateKbps)
	if d.level > 0 && d.throughput < currentBitrate*(1-d.cfg.EmergencyMargin) {
		d.level--
		d.lastSwitch = at
		return Decision{From: from, To: d.level, Reason: ReasonStall, At: at}, true
	}

	// 冷却期内禁止升档；每次裁决最多升一档，且必须同时满足驻留、吞吐与缓冲条件。
	if inCooldown || d.level == len(d.ladder)-1 {
		return Decision{}, false
	}
	if !d.lastSwitch.IsZero() && !d.now.After(d.lastSwitch) {
		return Decision{}, false
	}
	if d.cfg.MinDwell > 0 && d.now.Sub(d.lastSwitch) < d.cfg.MinDwell {
		return Decision{}, false
	}
	nextBitrate := float64(d.ladder[d.level+1].BitrateKbps)
	if d.throughput < nextBitrate*(1+d.cfg.ThroughputMargin) {
		return Decision{}, false
	}
	if d.bufferMs < d.cfg.BufferGuardMs {
		return Decision{}, false
	}

	d.level++
	d.lastSwitch = at
	return Decision{From: from, To: d.level, Reason: ReasonUp, At: at}, true
}

// Cooldown 返回当前冷却期的剩余时长。
func (d *SwitchDecision) Cooldown() time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.hasTime || !d.now.Before(d.cooldownUntil) {
		return 0
	}
	remaining := d.cooldownUntil.Sub(d.now)
	if remaining < 0 {
		return 0
	}
	return remaining
}

// StallCount 返回累计计入冷却的卡顿次数。
func (d *SwitchDecision) StallCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stallCount
}

// Samples 返回累计接受的观测条数。
func (d *SwitchDecision) Samples() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.samples
}

// Reset 清空运行期状态并回到最低档，档位表保留。
func (d *SwitchDecision) Reset() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.level = 0
	d.now = time.Time{}
	d.hasTime = false
	d.throughput = 0
	d.bufferMs = 0
	d.lastSwitch = time.Time{}
	d.cooldownUntil = time.Time{}
	d.stallArmed = false
	d.stallCount = 0
	d.samples = 0
}

// Snapshot 导出裁决器状态。
func (d *SwitchDecision) Snapshot() AbrSnapshot {
	d.mu.Lock()
	defer d.mu.Unlock()
	return AbrSnapshot{
		Ladder:        copyRungs(d.ladder),
		Level:         d.level,
		Now:           d.now,
		CooldownUntil: d.cooldownUntil,
		StallCount:    d.stallCount,
		Samples:       d.samples,
		BufferMs:      d.bufferMs,
		LastSwitch:    d.lastSwitch,
	}
}

// Restore 用导出状态整体替换当前状态。
func (d *SwitchDecision) Restore(s AbrSnapshot) error {
	if len(s.Ladder) == 0 || s.Level < 0 || s.Level >= len(s.Ladder) ||
		s.StallCount < 0 || s.Samples < 0 {
		return ErrBadSnapshot
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	d.ladder = copyRungs(s.Ladder)
	d.level = s.Level
	d.now = s.Now
	d.hasTime = !s.Now.IsZero()
	d.cooldownUntil = s.CooldownUntil
	d.stallCount = s.StallCount
	d.samples = s.Samples
	d.bufferMs = s.BufferMs
	d.lastSwitch = s.LastSwitch
	d.throughput = 0
	d.stallArmed = false
	return nil
}

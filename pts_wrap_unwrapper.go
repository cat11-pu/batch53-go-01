package task

import (
	"errors"
	"sync"
)

var (
	ErrBadPTS            = errors.New("timestamp out of wrap period")
	ErrOutOfOrder        = errors.New("too many out-of-order samples")
	ErrJumpTooLarge      = errors.New("timestamp jump exceeds limit")
	ErrWrapBaseExceeded  = errors.New("wrap base exceeds limit")
	ErrTimelineBackwards = errors.New("unwrapped timeline would move backwards")
	ErrBadSnapshot       = errors.New("inconsistent unwrap snapshot")
)

// TimestampConfig 配置 33 位回绕周期、跳变上限与乱序容忍。
type TimestampConfig struct {
	WrapPeriod          uint64
	MaxJump             int64
	MaxWrapBase         int64
	RegressionTolerance int
}

// UnwrapSnapshot 是展开时间线的可恢复状态。
type UnwrapSnapshot struct {
	LastRaw         uint64
	LastOutput      int64
	LastPCR         uint64
	WrapBase        int64
	Shift           int64
	Regressions     int
	Discontinuities int
	Seen            bool
	PendingReanchor bool
	Epoch           int64
	PCRBase         int64
	HasPCR          bool
}

// Timestamp 把 33 位 PTS 与 PCR 展开成单调的 64 位播放时间线。
type Timestamp struct {
	mu sync.RWMutex

	cfg    TimestampConfig
	last   uint64
	output int64
	base   int64
	shift  int64

	regressions     int
	discontinuities int

	seen              bool
	pendingReanchor   bool
	epochShiftPending bool

	epoch   int64
	pcrBase int64
	lastPCR uint64
	hasPCR  bool
}

// NewTimestamp 按给定配置建立展开器。
func NewTimestamp(cfg TimestampConfig) *Timestamp {
	return &Timestamp{cfg: cfg}
}

// Unwrap 展开一个 33 位显示时间戳。
func (t *Timestamp) Unwrap(pts33 uint64) (int64, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if pts33 >= t.cfg.WrapPeriod {
		return 0, ErrBadPTS
	}

	half := int64(t.cfg.WrapPeriod / 2)
	offset := t.unwrapOffsetLocked()

	// 第一个样本（或重建后尚未见过样本）直接作为时间线锚点，不做跳变检查。
	if !t.seen {
		out := int64(pts33) + offset
		t.commit(pts33, out)
		t.pendingReanchor = false
		t.epochShiftPending = false
		return out, nil
	}

	// 不连续之后的第一样本：重新锚定，只取重锚修正一次。
	if t.pendingReanchor {
		raw := int64(pts33) + t.base + t.shift - t.epoch - t.pcrBaseLocked()
		out := raw
		if min := t.output + 1; min > out {
			t.shift += min - out
			out = min
		}
		t.commit(pts33, out)
		t.pendingReanchor = false
		t.epochShiftPending = false
		return out, nil
	}

	diff := int64(pts33) - int64(t.last)

	// 差值不大于负半周期：计数器回绕，回绕基数加一个周期。
	// 差值恰好为负半周期固定归入回绕分支；正半周期固定归入普通分支。
	if diff <= -half {
		newBase := t.base + int64(t.cfg.WrapPeriod)
		if newBase > t.cfg.MaxWrapBase {
			return 0, ErrWrapBaseExceeded
		}
		out := int64(pts33) + newBase + t.shift - t.epoch - t.pcrBaseLocked()
		if out-t.output > t.cfg.MaxJump {
			// 状态保持不变：不提交新的回绕基数与输出。
			return 0, ErrJumpTooLarge
		}
		t.base = newBase
		t.commit(pts33, out)
		t.epochShiftPending = false
		return out, nil
	}

	// 普通样本：展开值必须严格大于上一次输出，否则按乱序处理。
	out := int64(pts33) + offset

	// SetWrapEpoch 之后的第一样本若不能让时间线严格前进，跳过并显式报错。
	if t.epochShiftPending {
		t.epochShiftPending = false
		if out <= t.output {
			return 0, ErrTimelineBackwards
		}
	}

	if out <= t.output {
		return t.regressLocked()
	}

	if out-t.output > t.cfg.MaxJump {
		return 0, ErrJumpTooLarge
	}

	t.commit(pts33, out)
	return out, nil
}

// ObserveProgramClock 观察一个 33 位节目时钟参考值。
func (t *Timestamp) ObserveProgramClock(pcr33 uint64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if pcr33 >= t.cfg.WrapPeriod {
		return ErrBadPTS
	}

	t.lastPCR = pcr33
	if !t.hasPCR {
		t.hasPCR = true
		t.pcrBase = int64(pcr33)
	}
	return nil
}

// SetWrapEpoch 设置时间线基准。
func (t *Timestamp) SetWrapEpoch(epoch int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.epoch = epoch
	// 立即改变偏移；下一样本若不严格前进则按时间线倒退处理并跳过。
	t.epochShiftPending = true
	return nil
}

// MarkDiscontinuity 标记时间线不连续，下一个样本重新锚定。
func (t *Timestamp) MarkDiscontinuity() error {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.pendingReanchor = true
	t.discontinuities++
	return nil
}

// Offset 返回当前施加在原始时间戳上的偏移量。
func (t *Timestamp) Offset() int64 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.offsetLocked()
}

// Regressions 返回累计乱序样本数。
func (t *Timestamp) Regressions() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.regressions
}

// Discontinuities 返回累计不连续标记数。
func (t *Timestamp) Discontinuities() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.discontinuities
}

// WrapBase 返回当前回绕基数。
func (t *Timestamp) WrapBase() int64 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.base
}

// Snapshot 导出一份可恢复的展开状态。
func (t *Timestamp) Snapshot() UnwrapSnapshot {
	t.mu.RLock()
	defer t.mu.RUnlock()

	return UnwrapSnapshot{
		LastRaw:         t.last,
		LastOutput:      t.output,
		LastPCR:         t.lastPCR,
		WrapBase:        t.base,
		Shift:           t.shift,
		Regressions:     t.regressions,
		Discontinuities: t.discontinuities,
		Seen:            t.seen,
		PendingReanchor: t.pendingReanchor,
		Epoch:           t.epoch,
		PCRBase:         t.pcrBase,
		HasPCR:          t.hasPCR,
	}
}

// Restore 用快照整体替换当前状态。
func (t *Timestamp) Restore(s UnwrapSnapshot) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if s.Regressions < 0 || s.Discontinuities < 0 {
		return ErrBadSnapshot
	}
	if s.LastRaw >= t.cfg.WrapPeriod {
		return ErrBadSnapshot
	}
	if s.HasPCR {
		if s.LastPCR >= t.cfg.WrapPeriod || s.PCRBase < 0 || s.PCRBase >= int64(t.cfg.WrapPeriod) {
			return ErrBadSnapshot
		}
	}

	// 校验通过后整份替换，失败路径不会触碰现有状态。
	t.last = s.LastRaw
	t.output = s.LastOutput
	t.lastPCR = s.LastPCR
	t.base = s.WrapBase
	t.shift = s.Shift
	t.regressions = s.Regressions
	t.discontinuities = s.Discontinuities
	t.seen = s.Seen
	t.pendingReanchor = s.PendingReanchor
	t.epoch = s.Epoch
	t.pcrBase = s.PCRBase
	t.hasPCR = s.HasPCR
	t.epochShiftPending = false
	return nil
}

// offsetLocked 是所有分支共用的偏移计算：回绕基数减 Epoch 再减 PCR 基准。
func (t *Timestamp) offsetLocked() int64 {
	return t.base - t.epoch - t.pcrBaseLocked()
}

// unwrapOffsetLocked 在对外偏移之上叠加重锚修正，是展开公式实际使用的完整偏移。
func (t *Timestamp) unwrapOffsetLocked() int64 {
	return t.offsetLocked() + t.shift
}

func (t *Timestamp) pcrBaseLocked() int64 {
	if t.hasPCR {
		return t.pcrBase
	}
	return 0
}

// commit 是唯一的状态提交路径，保证输出时间线严格单调。
func (t *Timestamp) commit(raw uint64, output int64) {
	t.last = raw
	t.output = output
	t.seen = true
}

// regressLocked 处理乱序样本：沿用上一次输出，累计超过容忍度后显式报错。
func (t *Timestamp) regressLocked() (int64, error) {
	t.regressions++
	if t.regressions > t.cfg.RegressionTolerance {
		return t.output, ErrOutOfOrder
	}
	return t.output, nil
}

// Package task keeps the mirror sampling rate of a traffic mirror link between
// fixed bounds while losses and deliveries drive the rate up and down.
package task

import (
	"errors"
	"hash/fnv"
	"strconv"
	"sync"
	"time"
)

// Errors reported by Autoscaler.
var (
	ErrBadFlow     = errors.New("flow key is incomplete")
	ErrBadCeiling  = errors.New("ceiling is out of range")
	ErrBadSnapshot = errors.New("auto state snapshot is invalid")
)

// SampleRate is a sampling ratio inside the closed interval [0,1].
type SampleRate float64

// Fraction reads the ratio as a plain fraction.
func (r SampleRate) Fraction() float64 {
	return float64(r)
}

// Permille reads the ratio in thousandths.
func (r SampleRate) Permille() int {
	return int(float64(r) * 1000)
}

// Valid reports whether the ratio sits inside [0,1].
func (r SampleRate) Valid() bool {
	return r >= 0 && r <= 1
}

// FlowKey identifies one mirrored flow.
type FlowKey struct {
	Src      string `json:"src"`
	Dst      string `json:"dst"`
	Proto    string `json:"proto"`
	Priority int    `json:"priority"`
}

// AutoLimits configures one autoscaler instance.
type AutoLimits struct {
	MinRate        SampleRate `json:"min_rate"`
	MaxRate        SampleRate `json:"max_rate"`
	InitialRate    SampleRate `json:"initial_rate"`
	IncreaseStep   SampleRate `json:"increase_step"`
	DecreaseFactor float64    `json:"decrease_factor"`
	MaxStep        SampleRate `json:"max_step"`
	DegradeAfter   int        `json:"degrade_after"`
	RecoverWindow  int        `json:"recover_window"`
	DegradedTarget int        `json:"degraded_target"`
}

// AutoState is the restorable state of one autoscaler.
type AutoState struct {
	Rate       SampleRate `json:"rate"`
	Ceiling    SampleRate `json:"ceiling"`
	LossStreak int        `json:"loss_streak"`
	OKWindow   int        `json:"ok_window"`
	Degraded   bool       `json:"degraded"`
	BudgetUsed int        `json:"budget_used"`
	Decisions  int        `json:"decisions"`
	Updated    int64      `json:"updated"`
}

// Autoscaler owns the mirror sampling rate of one link.
type Autoscaler struct {
	mu sync.Mutex

	cfg        AutoLimits
	rate       SampleRate
	ceiling    SampleRate
	lossStreak int
	okWindow   int
	degraded   bool
	budgetUsed int
	decisions  int
	updated    time.Time

	// seenPriorities tracks the priority levels of hash-hit flows observed
	// during the current degraded episode so the budget can be trimmed from
	// the lowest priority level while still letting a single priority class
	// consume the full budget when it is the only contender.
	seenPriorities map[int]bool
}

// NewAutoscaler builds an autoscaler with the given limits.
func NewAutoscaler(cfg AutoLimits) *Autoscaler {
	return &Autoscaler{
		cfg:            cfg,
		rate:           cfg.InitialRate,
		ceiling:        cfg.MaxRate,
		seenPriorities: map[int]bool{},
	}
}

// Decide reports whether one flow is mirrored right now.
func (a *Autoscaler) Decide(flow FlowKey, now time.Time) (bool, SampleRate, error) {
	if flow.Src == "" || flow.Dst == "" || flow.Proto == "" {
		a.mu.Lock()
		current := a.rate
		a.mu.Unlock()
		return false, current, ErrBadFlow
	}

	bucket := flowBucket(flow)

	a.mu.Lock()
	defer a.mu.Unlock()

	a.decisions++
	a.updated = now

	hit := bucket < uint64(a.rate.Permille())
	if !hit || !a.degraded {
		return hit, a.rate, nil
	}

	if a.budgetUsed >= a.cfg.DegradedTarget {
		return false, a.rate, nil
	}

	a.seenPriorities[flow.Priority] = true
	higher := 0
	for prio := range a.seenPriorities {
		if prio > flow.Priority {
			higher++
		}
	}
	levels := len(a.seenPriorities)
	reservedForHigher := (higher*a.cfg.DegradedTarget + levels - 1) / levels
	available := a.cfg.DegradedTarget - reservedForHigher
	if a.budgetUsed >= available {
		return false, a.rate, nil
	}

	a.budgetUsed++
	return true, a.rate, nil
}

// OnLoss folds one loss report into the sampling rate.
func (a *Autoscaler) OnLoss(now time.Time) SampleRate {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.updated = now
	a.okWindow = 0
	a.lossStreak++

	current := a.rate
	multiplicative := SampleRate(float64(current) * a.cfg.DecreaseFactor)
	additive := current - a.cfg.MaxStep
	next := multiplicative
	if additive > next {
		next = additive
	}
	if next < a.cfg.MinRate {
		next = a.cfg.MinRate
	}
	if next > a.ceiling {
		next = a.ceiling
	}
	if next > a.cfg.MaxRate {
		next = a.cfg.MaxRate
	}
	a.rate = next

	if a.cfg.DegradeAfter > 0 && a.lossStreak >= a.cfg.DegradeAfter && !a.degraded {
		a.degraded = true
		a.budgetUsed = 0
		a.seenPriorities = map[int]bool{}
	}

	return a.rate
}

// OnDelivered folds one delivery report into the sampling rate.
func (a *Autoscaler) OnDelivered(n int, now time.Time) SampleRate {
	if n <= 0 {
		a.mu.Lock()
		current := a.rate
		a.mu.Unlock()
		return current
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.updated = now

	if a.degraded {
		a.okWindow++
		a.lossStreak = 0
		if a.cfg.RecoverWindow > 0 && a.okWindow >= a.cfg.RecoverWindow {
			a.degraded = false
			a.okWindow = 0
			a.budgetUsed = 0
			a.seenPriorities = map[int]bool{}
		}
	}

	step := a.cfg.IncreaseStep
	if step > a.cfg.MaxStep {
		step = a.cfg.MaxStep
	}
	next := a.rate + step
	cap := a.cfg.MaxRate
	if a.ceiling < cap {
		cap = a.ceiling
	}
	if next > cap {
		next = cap
	}
	if next < a.cfg.MinRate {
		next = a.cfg.MinRate
	}
	a.rate = next

	return a.rate
}

// SetCeiling lowers or raises the hard cap of the sampling rate.
func (a *Autoscaler) SetCeiling(r SampleRate) error {
	if !r.Valid() || r < a.cfg.MinRate || r > a.cfg.MaxRate {
		return ErrBadCeiling
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.ceiling = r
	if a.rate > r {
		a.rate = r
	}
	return nil
}

// Rate reports the current sampling rate.
func (a *Autoscaler) Rate() SampleRate {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.rate
}

// Ceiling reports the current hard cap.
func (a *Autoscaler) Ceiling() SampleRate {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ceiling
}

// Degraded reports whether the link sits in the degraded state.
func (a *Autoscaler) Degraded() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.degraded
}

// Budget reports how many more flows may be sampled in the degraded state.
func (a *Autoscaler) Budget() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	remaining := a.cfg.DegradedTarget - a.budgetUsed
	if remaining < 0 {
		return 0
	}
	return remaining
}

// Reset returns the autoscaler to its initial rate.
func (a *Autoscaler) Reset(now time.Time) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.rate = a.cfg.InitialRate
	a.ceiling = a.cfg.MaxRate
	a.lossStreak = 0
	a.okWindow = 0
	a.degraded = false
	a.budgetUsed = 0
	a.decisions = 0
	a.updated = now
	a.seenPriorities = map[int]bool{}
	return nil
}

// Snapshot copies the current state.
func (a *Autoscaler) Snapshot() (AutoState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	return AutoState{
		Rate:       a.rate,
		Ceiling:    a.ceiling,
		LossStreak: a.lossStreak,
		OKWindow:   a.okWindow,
		Degraded:   a.degraded,
		BudgetUsed: a.budgetUsed,
		Decisions:  a.decisions,
		Updated:    a.updated.UnixNano(),
	}, nil
}

// Restore replaces the state with a snapshot, all or nothing.
func (a *Autoscaler) Restore(state AutoState) error {
	if !state.Rate.Valid() || state.Rate < a.cfg.MinRate || state.Rate > a.cfg.MaxRate {
		return ErrBadSnapshot
	}
	if !state.Ceiling.Valid() || state.Ceiling < a.cfg.MinRate || state.Ceiling > a.cfg.MaxRate {
		return ErrBadSnapshot
	}
	if state.Rate > state.Ceiling {
		return ErrBadSnapshot
	}
	if state.LossStreak < 0 || state.OKWindow < 0 || state.BudgetUsed < 0 || state.Decisions < 0 {
		return ErrBadSnapshot
	}
	if state.BudgetUsed > a.cfg.DegradedTarget {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.rate = state.Rate
	a.ceiling = state.Ceiling
	a.lossStreak = state.LossStreak
	a.okWindow = state.OKWindow
	a.degraded = state.Degraded
	a.budgetUsed = state.BudgetUsed
	a.decisions = state.Decisions
	a.updated = time.Unix(0, state.Updated)
	a.seenPriorities = map[int]bool{}
	return nil
}

// Limits returns the limits this autoscaler was built with.
func (a *Autoscaler) Limits() AutoLimits {
	return a.cfg
}

// flowBucket maps a flow key to a stable bucket in [0,1000). The same flow
// always lands on the same bucket, and the comparison against the permille
// threshold is performed entirely with integers so the boundary bucket has
// one deterministic outcome.
func flowBucket(flow FlowKey) uint64 {
	h := fnv.New64a()
	var buf []byte
	buf = append(buf, flow.Src...)
	buf = append(buf, 0)
	buf = append(buf, flow.Dst...)
	buf = append(buf, 0)
	buf = append(buf, flow.Proto...)
	buf = append(buf, 0)
	buf = strconv.AppendInt(buf, int64(flow.Priority), 10)
	h.Write(buf)
	return h.Sum64() % 1000
}

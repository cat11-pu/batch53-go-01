// Package task keeps the mirror sampling rate of a traffic mirror link between
// fixed bounds while losses and deliveries drive the rate up and down.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that is still missing.
var errNotImplemented = errors.New("not implemented")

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
	return 0
}

// Permille reads the ratio in thousandths.
func (r SampleRate) Permille() int {
	return 0
}

// Valid reports whether the ratio sits inside [0,1].
func (r SampleRate) Valid() bool {
	return false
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
	cfg AutoLimits
}

// NewAutoscaler builds an autoscaler with the given limits.
func NewAutoscaler(cfg AutoLimits) *Autoscaler {
	return &Autoscaler{cfg: cfg}
}

// Decide reports whether one flow is mirrored right now.
func (a *Autoscaler) Decide(flow FlowKey, now time.Time) (bool, SampleRate, error) {
	return false, 0, errNotImplemented
}

// OnLoss folds one loss report into the sampling rate.
func (a *Autoscaler) OnLoss(now time.Time) SampleRate {
	return 0
}

// OnDelivered folds one delivery report into the sampling rate.
func (a *Autoscaler) OnDelivered(n int, now time.Time) SampleRate {
	return 0
}

// SetCeiling lowers or raises the hard cap of the sampling rate.
func (a *Autoscaler) SetCeiling(r SampleRate) error {
	return errNotImplemented
}

// Rate reports the current sampling rate.
func (a *Autoscaler) Rate() SampleRate {
	return 0
}

// Ceiling reports the current hard cap.
func (a *Autoscaler) Ceiling() SampleRate {
	return 0
}

// Degraded reports whether the link sits in the degraded state.
func (a *Autoscaler) Degraded() bool {
	return false
}

// Budget reports how many more flows may be sampled in the degraded state.
func (a *Autoscaler) Budget() int {
	return 0
}

// Reset returns the autoscaler to its initial rate.
func (a *Autoscaler) Reset(now time.Time) error {
	return errNotImplemented
}

// Snapshot copies the current state.
func (a *Autoscaler) Snapshot() (AutoState, error) {
	return AutoState{}, errNotImplemented
}

// Restore replaces the state with a snapshot, all or nothing.
func (a *Autoscaler) Restore(state AutoState) error {
	return errNotImplemented
}

// Limits returns the limits this autoscaler was built with.
func (a *Autoscaler) Limits() AutoLimits {
	return AutoLimits{}
}

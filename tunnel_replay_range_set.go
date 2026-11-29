// Package task keeps the set of tunnel sequence numbers already accepted, so
// replayed frames are dropped and out of order holes stay bounded.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that is still missing.
var errNotImplemented = errors.New("not implemented")

// Errors reported by ReplayWindow.
var (
	ErrStaleEpoch  = errors.New("epoch is not newer than the current one")
	ErrBadSnapshot = errors.New("window snapshot is invalid")
)

// WindowLimits configures one replay window.
type WindowLimits struct {
	RetainSpan   uint64 `json:"retain_span"`
	MaxIntervals int    `json:"max_intervals"`
}

// SeqRange is one closed interval of accepted sequence numbers.
type SeqRange struct {
	Lo uint64 `json:"lo"`
	Hi uint64 `json:"hi"`
}

// WindowState is the restorable state of one window.
type WindowState struct {
	Epoch     uint32     `json:"epoch"`
	LowerEdge uint64     `json:"lower_edge"`
	Top       uint64     `json:"top"`
	Ranges    []SeqRange `json:"ranges"`
	Accepted  uint64     `json:"accepted"`
	LastSeen  int64      `json:"last_seen"`
}

// ReplayWindow tracks the accepted sequence numbers of one tunnel peer.
type ReplayWindow struct {
	cfg WindowLimits
}

// NewWindow builds an empty window with the given limits.
func NewWindow(cfg WindowLimits) *ReplayWindow {
	return &ReplayWindow{cfg: cfg}
}

// Accept judges one received sequence number.
func (w *ReplayWindow) Accept(seq uint64, now time.Time) (bool, error) {
	return false, errNotImplemented
}

// Advance moves the lower edge forward and reports how many accepted
// sequence numbers were dropped.
func (w *ReplayWindow) Advance(seq uint64) int {
	return 0
}

// GapBelow reports how many sequence numbers below the top are still missing.
func (w *ReplayWindow) GapBelow() uint64 {
	return 0
}

// Reset starts a new epoch and drops every tracked sequence number.
func (w *ReplayWindow) Reset(epoch uint32) error {
	return errNotImplemented
}

// Snapshot copies the window state.
func (w *ReplayWindow) Snapshot() (WindowState, error) {
	return WindowState{}, errNotImplemented
}

// Restore replaces the window state with a snapshot, all or nothing.
func (w *ReplayWindow) Restore(state WindowState) error {
	return errNotImplemented
}

// Coverage reports the ratio of accepted sequence numbers inside the window.
func (w *ReplayWindow) Coverage() float64 {
	return 0
}

// Seen reports whether one sequence number is already accepted.
func (w *ReplayWindow) Seen(seq uint64) bool {
	return false
}

// LowerEdge reports the smallest sequence number that can still be accepted.
func (w *ReplayWindow) LowerEdge() uint64 {
	return 0
}

// Top reports one past the highest accepted sequence number.
func (w *ReplayWindow) Top() uint64 {
	return 0
}

// IntervalCount reports how many disjoint ranges are tracked.
func (w *ReplayWindow) IntervalCount() int {
	return 0
}

// Epoch reports the current epoch.
func (w *ReplayWindow) Epoch() uint32 {
	return 0
}

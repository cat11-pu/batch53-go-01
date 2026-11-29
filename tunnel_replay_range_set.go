// Package task keeps the set of tunnel sequence numbers already accepted, so
// replayed frames are dropped and out of order holes stay bounded.
package task

import (
	"errors"
	"sort"
	"sync"
	"time"
)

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
	mu        sync.Mutex
	cfg       WindowLimits
	epoch     uint32
	lowerEdge uint64
	top       uint64
	ranges    []SeqRange
	accepted  uint64
	lastSeen  int64
}

// NewWindow builds an empty window with the given limits.
func NewWindow(cfg WindowLimits) *ReplayWindow {
	return &ReplayWindow{cfg: cfg}
}

// Accept judges one received sequence number.
func (w *ReplayWindow) Accept(seq uint64, now time.Time) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.seenLocked(seq) {
		return false, nil
	}
	if seq < w.lowerEdge {
		return false, nil
	}
	if seq < w.top && w.top-seq > w.cfg.RetainSpan {
		return false, nil
	}

	// i is the insertion point: every range before i ends below seq and
	// every range from i on starts above seq, because seq is not seen.
	i := sort.Search(len(w.ranges), func(j int) bool { return w.ranges[j].Lo > seq })

	lo, hi := seq, seq
	start, end := i, i
	if i > 0 && w.ranges[i-1].Hi+1 == seq {
		lo = w.ranges[i-1].Lo
		start = i - 1
	}
	if i < len(w.ranges) && seq+1 == w.ranges[i].Lo {
		hi = w.ranges[i].Hi
		end = i + 1
	}
	merged := append([]SeqRange{{Lo: lo, Hi: hi}}, w.ranges[end:]...)
	w.ranges = append(w.ranges[:start], merged...)
	w.accepted++
	if seq >= w.top {
		w.top = seq + 1
	}
	w.lastSeen = now.UnixNano()

	// The interval count is a hard cap: push the lower edge forward and
	// drop the oldest ranges instead of growing the table without bound.
	if w.cfg.MaxIntervals > 0 {
		for len(w.ranges) > w.cfg.MaxIntervals {
			drop := w.ranges[0]
			w.accepted -= drop.Hi - drop.Lo + 1
			if edge := drop.Hi + 1; edge > w.lowerEdge {
				w.lowerEdge = edge
			}
			w.ranges = w.ranges[1:]
		}
	}
	return true, nil
}

// Advance moves the lower edge forward and reports how many accepted
// sequence numbers were dropped.
func (w *ReplayWindow) Advance(seq uint64) int {
	w.mu.Lock()
	defer w.mu.Unlock()

	edge := seq + 1
	if edge <= w.lowerEdge {
		return 0
	}
	dropped := uint64(0)
	kept := w.ranges[:0]
	for _, r := range w.ranges {
		if r.Lo >= edge {
			kept = append(kept, r)
			continue
		}
		if r.Hi < edge {
			dropped += r.Hi - r.Lo + 1
			continue
		}
		dropped += edge - r.Lo
		kept = append(kept, SeqRange{Lo: edge, Hi: r.Hi})
	}
	w.ranges = kept
	w.accepted -= dropped
	w.lowerEdge = edge
	return int(dropped)
}

// GapBelow reports how many sequence numbers below the top are still missing.
func (w *ReplayWindow) GapBelow() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.top - w.lowerEdge - w.accepted
}

// Reset starts a new epoch and drops every tracked sequence number.
func (w *ReplayWindow) Reset(epoch uint32) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if epoch <= w.epoch {
		return ErrStaleEpoch
	}
	w.epoch = epoch
	w.lowerEdge = 0
	w.top = 0
	w.ranges = nil
	w.accepted = 0
	w.lastSeen = 0
	return nil
}

// Snapshot copies the window state.
func (w *ReplayWindow) Snapshot() (WindowState, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	ranges := make([]SeqRange, len(w.ranges))
	copy(ranges, w.ranges)
	return WindowState{
		Epoch:     w.epoch,
		LowerEdge: w.lowerEdge,
		Top:       w.top,
		Ranges:    ranges,
		Accepted:  w.accepted,
		LastSeen:  w.lastSeen,
	}, nil
}

// Restore replaces the window state with a snapshot, all or nothing.
func (w *ReplayWindow) Restore(state WindowState) error {
	var total uint64
	for i, r := range state.Ranges {
		if r.Lo > r.Hi {
			return ErrBadSnapshot
		}
		if i > 0 && r.Lo <= state.Ranges[i-1].Hi {
			return ErrBadSnapshot
		}
		total += r.Hi - r.Lo + 1
	}
	if total != state.Accepted {
		return ErrBadSnapshot
	}
	if state.LowerEdge > state.Top {
		return ErrBadSnapshot
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	ranges := make([]SeqRange, len(state.Ranges))
	copy(ranges, state.Ranges)
	w.epoch = state.Epoch
	w.lowerEdge = state.LowerEdge
	w.top = state.Top
	w.ranges = ranges
	w.accepted = state.Accepted
	w.lastSeen = state.LastSeen
	return nil
}

// Coverage reports the ratio of accepted sequence numbers inside the window.
func (w *ReplayWindow) Coverage() float64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	span := w.top - w.lowerEdge
	if span == 0 {
		return 0
	}
	return float64(w.accepted) / float64(span)
}

// Seen reports whether one sequence number is already accepted.
func (w *ReplayWindow) Seen(seq uint64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.seenLocked(seq)
}

// seenLocked reports whether seq falls inside one tracked range.
func (w *ReplayWindow) seenLocked(seq uint64) bool {
	i := sort.Search(len(w.ranges), func(j int) bool { return w.ranges[j].Hi >= seq })
	return i < len(w.ranges) && w.ranges[i].Lo <= seq
}

// LowerEdge reports the smallest sequence number that can still be accepted.
func (w *ReplayWindow) LowerEdge() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lowerEdge
}

// Top reports one past the highest accepted sequence number.
func (w *ReplayWindow) Top() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.top
}

// IntervalCount reports how many disjoint ranges are tracked.
func (w *ReplayWindow) IntervalCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.ranges)
}

// Epoch reports the current epoch.
func (w *ReplayWindow) Epoch() uint32 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.epoch
}

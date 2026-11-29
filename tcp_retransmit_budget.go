// Package task accounts the retransmission credit of every TCP connection,
// backs the retransmit timer off on timeouts and trims the budget when the
// peer signals congestion.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that still has to be written.
var errNotImplemented = errors.New("not implemented")

// Errors returned by the tracker.
var (
	ErrBadLimits       = errors.New("retransmit limits are invalid")
	ErrNoConn          = errors.New("connection is not tracked")
	ErrDuplicateSeq    = errors.New("segment sequence is already outstanding")
	ErrBudgetExhausted = errors.New("retransmit credit is exhausted")
	ErrConnFailed      = errors.New("connection exceeded its retransmit allowance")
	ErrBadSnapshot     = errors.New("retransmit snapshot is invalid")
)

// ConnID identifies one tracked TCP connection.
type ConnID string

// RetransmitLimits is the static policy of the tracker.
type RetransmitLimits struct {
	Credit         int
	BaseRTO        time.Duration
	MaxRTO         time.Duration
	MinRetransmits int
	MaxConns       int
}

// Signal is one congestion notification delivered by the stack.
type Signal struct {
	Kind  string
	Level uint8
}

// Release reports what one cumulative acknowledgement released.
type Release struct {
	Conn        ConnID
	Acked       uint32
	Segments    int
	Credits     int
	Outstanding int
}

// Backoff reports the retransmit timer state after one timeout.
type Backoff struct {
	Conn      ConnID
	Attempts  int
	RTO       time.Duration
	Credits   int
	Exhausted bool
}

// ConnBudget is the exported view of one connection budget.
type ConnBudget struct {
	Conn        ConnID    `json:"conn"`
	Credits     int       `json:"credits"`
	Outstanding int       `json:"outstanding"`
	Attempts    int       `json:"attempts"`
	LastActive  time.Time `json:"last_active"`
}

// BudgetStats is the aggregate view of the connection table.
type BudgetStats struct {
	Conns       int `json:"conns"`
	Outstanding int `json:"outstanding"`
	Credits     int `json:"credits"`
	Failed      int `json:"failed"`
}

// RetransmitBudget owns the per connection retransmit credit table.
type RetransmitBudget struct {
	cfg RetransmitLimits
}

// NewRetransmitBudget builds a tracker over the given limits.
func NewRetransmitBudget(cfg RetransmitLimits) *RetransmitBudget {
	return &RetransmitBudget{cfg: cfg}
}

// OnSegment registers one sent segment and consumes one credit unit.
func (b *RetransmitBudget) OnSegment(conn ConnID, seq uint32, sent time.Time) error {
	return errNotImplemented
}

// OnAck releases the credit of every segment covered by a cumulative ack.
func (b *RetransmitBudget) OnAck(conn ConnID, ack uint32, now time.Time) (Release, error) {
	return Release{}, errNotImplemented
}

// OnTimeout advances the retransmit timer and consumes one credit unit.
func (b *RetransmitBudget) OnTimeout(conn ConnID, now time.Time) (Backoff, error) {
	return Backoff{}, errNotImplemented
}

// OnCongestion trims the remaining credit according to the signal.
func (b *RetransmitBudget) OnCongestion(conn ConnID, signal Signal) int {
	return 0
}

// Conn reads one connection budget.
func (b *RetransmitBudget) Conn(conn ConnID) (ConnBudget, bool) {
	return ConnBudget{}, false
}

// Remove drops one connection from the table.
func (b *RetransmitBudget) Remove(conn ConnID) bool {
	return false
}

// Len reports how many connections are tracked.
func (b *RetransmitBudget) Len() int {
	return 0
}

// Stats aggregates the whole connection table.
func (b *RetransmitBudget) Stats() BudgetStats {
	return BudgetStats{}
}

// Snapshot serialises the table ordered by connection identifier.
func (b *RetransmitBudget) Snapshot() ([]ConnBudget, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole table with a snapshot, all or nothing.
func (b *RetransmitBudget) Restore(cs []ConnBudget) error {
	return errNotImplemented
}

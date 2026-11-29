// Package task accounts the retransmission credit of every TCP connection,
// backs the retransmit timer off on timeouts and trims the budget when the
// peer signals congestion.
package task

import (
	"errors"
	"sort"
	"sync"
	"time"
)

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

type connState struct {
	credits             int
	outstanding         map[uint32]struct{}
	restoredOutstanding int
	attempts            int
	lastActive          time.Time
}

func (c *connState) outstandingCount() int {
	return len(c.outstanding) + c.restoredOutstanding
}

// RetransmitBudget owns the per connection retransmit credit table.
type RetransmitBudget struct {
	cfg RetransmitLimits

	mu     sync.RWMutex
	conns  map[ConnID]*connState
	failed int
}

// NewRetransmitBudget builds a tracker over the given limits.
func NewRetransmitBudget(cfg RetransmitLimits) *RetransmitBudget {
	return &RetransmitBudget{
		cfg:   cfg,
		conns: make(map[ConnID]*connState),
	}
}

// OnSegment registers one sent segment and consumes one credit unit.
func (b *RetransmitBudget) OnSegment(conn ConnID, seq uint32, sent time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validLimits(b.cfg) {
		return ErrBadLimits
	}

	if c, ok := b.conns[conn]; ok {
		if _, duplicate := c.outstanding[seq]; duplicate {
			return ErrDuplicateSeq
		}
		if c.credits <= 0 {
			return ErrBudgetExhausted
		}
		c.credits--
		c.outstanding[seq] = struct{}{}
		c.lastActive = sent
		return nil
	}

	if len(b.conns) >= b.cfg.MaxConns {
		b.evictOldestLocked()
	}

	c := &connState{
		credits:     b.cfg.Credit,
		outstanding: make(map[uint32]struct{}),
		lastActive:  sent,
	}
	c.credits--
	c.outstanding[seq] = struct{}{}
	b.conns[conn] = c
	return nil
}

// OnAck releases the credit of every segment covered by a cumulative ack.
func (b *RetransmitBudget) OnAck(conn ConnID, ack uint32, now time.Time) (Release, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validLimits(b.cfg) {
		return Release{}, ErrBadLimits
	}

	c, ok := b.conns[conn]
	if !ok {
		return Release{}, ErrNoConn
	}

	c.lastActive = now

	segments := 0
	for seq := range c.outstanding {
		if sequenceLE(seq, ack) {
			delete(c.outstanding, seq)
			segments++
		}
	}

	credits := segments
	if available := b.cfg.Credit - c.credits; credits > available {
		credits = available
	}
	c.credits += credits

	return Release{
		Conn:        conn,
		Acked:       ack,
		Segments:    segments,
		Credits:     credits,
		Outstanding: c.outstandingCount(),
	}, nil
}

// OnTimeout advances the retransmit timer and consumes one credit unit.
func (b *RetransmitBudget) OnTimeout(conn ConnID, now time.Time) (Backoff, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validLimits(b.cfg) {
		return Backoff{}, ErrBadLimits
	}

	c, ok := b.conns[conn]
	if !ok {
		return Backoff{}, ErrNoConn
	}

	c.attempts++
	c.lastActive = now
	hadCredit := c.credits > 0
	if hadCredit {
		c.credits--
	}

	result := Backoff{
		Conn:      conn,
		Attempts:  c.attempts,
		RTO:       backoffRTO(b.cfg.BaseRTO, b.cfg.MaxRTO, c.attempts),
		Credits:   c.credits,
		Exhausted: c.credits == 0,
	}

	if c.credits == 0 && c.attempts >= b.cfg.MinRetransmits {
		delete(b.conns, conn)
		b.failed++
		return result, ErrConnFailed
	}
	if !hadCredit {
		return result, ErrBudgetExhausted
	}
	return result, nil
}

// OnCongestion trims the remaining credit according to the signal.
func (b *RetransmitBudget) OnCongestion(conn ConnID, signal Signal) int {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validLimits(b.cfg) {
		return 0
	}

	c, ok := b.conns[conn]
	if !ok {
		return 0
	}

	switch signal.Kind {
	case "loss":
		c.credits /= 2
	case "ecn":
		c.credits -= int(signal.Level)
		if c.credits < 0 {
			c.credits = 0
		}
	case "delay":
		if c.credits > 0 {
			c.credits--
		}
	default:
		return c.credits
	}

	c.lastActive = time.Now()
	return c.credits
}

// Conn reads one connection budget.
func (b *RetransmitBudget) Conn(conn ConnID) (ConnBudget, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	c, ok := b.conns[conn]
	if !ok {
		return ConnBudget{}, false
	}
	return budgetView(conn, c), true
}

// Remove drops one connection from the table.
func (b *RetransmitBudget) Remove(conn ConnID) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	if _, ok := b.conns[conn]; !ok {
		return false
	}
	delete(b.conns, conn)
	return true
}

// Len reports how many connections are tracked.
func (b *RetransmitBudget) Len() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.conns)
}

// Stats aggregates the whole connection table.
func (b *RetransmitBudget) Stats() BudgetStats {
	b.mu.RLock()
	defer b.mu.RUnlock()

	stats := BudgetStats{
		Conns:  len(b.conns),
		Failed: b.failed,
	}
	for _, c := range b.conns {
		stats.Outstanding += c.outstandingCount()
		stats.Credits += c.credits
	}
	return stats
}

// Snapshot serialises the table ordered by connection identifier.
func (b *RetransmitBudget) Snapshot() ([]ConnBudget, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	if !validLimits(b.cfg) {
		return nil, ErrBadLimits
	}

	snapshot := make([]ConnBudget, 0, len(b.conns))
	for conn, c := range b.conns {
		snapshot = append(snapshot, budgetView(conn, c))
	}
	sort.Slice(snapshot, func(i, j int) bool {
		return snapshot[i].Conn < snapshot[j].Conn
	})
	return snapshot, nil
}

// Restore replaces the whole table with a snapshot, all or nothing.
func (b *RetransmitBudget) Restore(cs []ConnBudget) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !validLimits(b.cfg) {
		return ErrBadLimits
	}
	if len(cs) > b.cfg.MaxConns {
		return ErrBadSnapshot
	}

	next := make(map[ConnID]*connState, len(cs))
	for _, entry := range cs {
		if _, duplicate := next[entry.Conn]; duplicate {
			return ErrBadSnapshot
		}
		if entry.Credits < 0 || entry.Credits > b.cfg.Credit {
			return ErrBadSnapshot
		}
		if entry.Outstanding < 0 || entry.Attempts < 0 {
			return ErrBadSnapshot
		}
		if entry.Outstanding > b.cfg.Credit-entry.Credits {
			return ErrBadSnapshot
		}

		next[entry.Conn] = &connState{
			credits:             entry.Credits,
			outstanding:         make(map[uint32]struct{}),
			restoredOutstanding: entry.Outstanding,
			attempts:            entry.Attempts,
			lastActive:          entry.LastActive,
		}
	}

	b.conns = next
	return nil
}

func validLimits(cfg RetransmitLimits) bool {
	return cfg.Credit >= 1 &&
		cfg.BaseRTO > 0 &&
		cfg.MaxRTO >= cfg.BaseRTO &&
		cfg.MinRetransmits >= 1 &&
		cfg.MaxConns >= 1
}

func (b *RetransmitBudget) evictOldestLocked() {
	var victim ConnID
	var oldest *connState
	for conn, c := range b.conns {
		if oldest == nil || c.lastActive.Before(oldest.lastActive) ||
			(c.lastActive.Equal(oldest.lastActive) && conn < victim) {
			victim = conn
			oldest = c
		}
	}
	if oldest != nil {
		delete(b.conns, victim)
	}
}

func budgetView(conn ConnID, c *connState) ConnBudget {
	return ConnBudget{
		Conn:        conn,
		Credits:     c.credits,
		Outstanding: c.outstandingCount(),
		Attempts:    c.attempts,
		LastActive:  c.lastActive,
	}
}

func sequenceLE(a, b uint32) bool {
	return int32(a-b) <= 0
}

func backoffRTO(base, maximum time.Duration, attempts int) time.Duration {
	if attempts <= 1 {
		return base
	}

	rto := base
	for i := 1; i < attempts && rto < maximum; i++ {
		if rto > maximum/2 {
			return maximum
		}
		rto *= 2
	}
	if rto > maximum {
		return maximum
	}
	return rto
}

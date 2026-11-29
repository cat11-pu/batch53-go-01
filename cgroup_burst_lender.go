package task

import (
	"errors"
	"sort"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	// ErrInvalidCgroup reports an empty cgroup name.
	ErrInvalidCgroup = errors.New("invalid cgroup")

	// ErrNotEnsured reports a cgroup without a registered reserve.
	ErrNotEnsured = errors.New("cgroup not ensured")

	// ErrInvalidAmount reports a zero borrow amount.
	ErrInvalidAmount = errors.New("invalid amount")

	// ErrPoolExhausted reports that the parent pool has no room.
	ErrPoolExhausted = errors.New("pool exhausted")

	// ErrShrinkBlocked reports a reserve or burst shrink below outstanding borrows.
	ErrShrinkBlocked = errors.New("shrink blocked")

	// ErrBurstExceeded reports that the cgroup burst cap would be exceeded.
	ErrBurstExceeded = errors.New("burst exceeded")

	// ErrTicketUnknown reports a ticket that was never issued.
	ErrTicketUnknown = errors.New("unknown ticket")
)

// Reason explains the last refusal seen by a cgroup.
type Reason int

const (
	// ReasonNone means the last operation succeeded.
	ReasonNone Reason = iota
	// ReasonNotEnsured means the cgroup has no reserve.
	ReasonNotEnsured
	// ReasonInvalidAmount means the amount was zero.
	ReasonInvalidAmount
	// ReasonBurstExceeded means the cgroup burst cap was hit.
	ReasonBurstExceeded
	// ReasonPoolExhausted means the parent pool had no reclaimable room.
	ReasonPoolExhausted
	// ReasonShrinkBlocked means the change would invalidate outstanding tickets.
	ReasonShrinkBlocked
)

// String renders the reason name.
func (r Reason) String() string {
	switch r {
	case ReasonNone:
		return "none"
	case ReasonNotEnsured:
		return "not ensured"
	case ReasonInvalidAmount:
		return "invalid amount"
	case ReasonBurstExceeded:
		return "burst exceeded"
	case ReasonPoolExhausted:
		return "pool exhausted"
	case ReasonShrinkBlocked:
		return "shrink blocked"
	default:
		return "unknown reason"
	}
}

// Config tunes the parent pool and the ticket lifetime.
type Config struct {
	PoolLimit uint64
	TTL       time.Duration
}

// BorrowTicket is one outstanding burst loan.
type BorrowTicket struct {
	ID         uint64
	Cgroup     string
	Amount     uint64
	BorrowedAt time.Time
	ExpiresAt  time.Time
}

// Lender hands out burst loans under a shared parent pool.
type Lender struct {
	mu      sync.Mutex
	cfg     Config
	nextID  uint64
	groups  map[string]*group
	tickets map[uint64]*ticketRecord
	reasons map[string]Reason
}

// NewLender returns a lender using the supplied pool and TTL.
func NewLender(cfg Config) *Lender {
	if cfg.TTL <= 0 {
		cfg.TTL = time.Minute
	}
	return &Lender{
		cfg:     cfg,
		groups:  make(map[string]*group),
		tickets: make(map[uint64]*ticketRecord),
		reasons: make(map[string]Reason),
	}
}

type group struct {
	reserve uint64
	burst   uint64
}

type ticketRecord struct {
	ticket BorrowTicket
	active bool
}

// Ensure registers or updates the reserve and burst cap of a cgroup.
func (l *Lender) Ensure(cg string, reserve, burst uint64) error {
	if cg == "" {
		return ErrInvalidCgroup
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	reserved, ok := addUint64(l.reservedLocked(cg), reserve)
	if !ok || reserved > l.cfg.PoolLimit {
		l.reasons[cg] = ReasonPoolExhausted
		return ErrPoolExhausted
	}

	borrowed := l.borrowedLocked(cg)
	if burst < borrowed {
		l.reasons[cg] = ReasonShrinkBlocked
		return ErrShrinkBlocked
	}

	if allocated, ok := addUint64(reserved, l.borrowedLocked("")); !ok || allocated > l.cfg.PoolLimit {
		l.reasons[cg] = ReasonPoolExhausted
		return ErrPoolExhausted
	}

	l.groups[cg] = &group{reserve: reserve, burst: burst}
	l.reasons[cg] = ReasonNone
	return nil
}

// Borrow takes n units of burst capacity for cg and returns a ticket.
func (l *Lender) Borrow(cg string, n uint64) (BorrowTicket, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	g, ok := l.groups[cg]
	if !ok {
		l.reasons[cg] = ReasonNotEnsured
		return BorrowTicket{}, ErrNotEnsured
	}
	if n == 0 {
		l.reasons[cg] = ReasonInvalidAmount
		return BorrowTicket{}, ErrInvalidAmount
	}
	borrowed := l.borrowedLocked(cg)
	if borrowed > g.burst || n > g.burst-borrowed {
		l.reasons[cg] = ReasonBurstExceeded
		return BorrowTicket{}, ErrBurstExceeded
	}

	free := l.poolFreeLocked()
	if free < n {
		need := n - free
		candidates := l.reclaimCandidatesLocked(cg)
		var reclaimed uint64
		var enough bool
		for _, t := range candidates {
			var ok bool
			reclaimed, ok = addUint64(reclaimed, t.Amount)
			if !ok {
				reclaimed = ^uint64(0)
			}
			if reclaimed >= need {
				enough = true
				break
			}
		}
		if !enough {
			l.reasons[cg] = ReasonPoolExhausted
			return BorrowTicket{}, ErrPoolExhausted
		}
		reclaimed = 0
		for _, t := range candidates {
			l.tickets[t.ID].active = false
			reclaimed += t.Amount
			if reclaimed >= need {
				break
			}
		}
	}

	now := time.Now()
	l.nextID++
	ticket := BorrowTicket{
		ID:         l.nextID,
		Cgroup:     cg,
		Amount:     n,
		BorrowedAt: now,
		ExpiresAt:  now.Add(l.cfg.TTL),
	}
	l.tickets[ticket.ID] = &ticketRecord{ticket: ticket, active: true}
	l.reasons[cg] = ReasonNone
	return ticket, nil
}

// Repay returns the borrowed amount of one ticket.
func (l *Lender) Repay(t BorrowTicket) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	rec, ok := l.tickets[t.ID]
	if !ok {
		return ErrTicketUnknown
	}
	rec.active = false
	l.reasons[rec.ticket.Cgroup] = ReasonNone
	return nil
}

// Sweep force-reclaims every ticket expired at time at.
func (l *Lender) Sweep(at time.Time) []BorrowTicket {
	l.mu.Lock()
	defer l.mu.Unlock()

	var swept []BorrowTicket
	for _, rec := range l.tickets {
		if rec.active && !rec.ticket.ExpiresAt.After(at) {
			rec.active = false
			swept = append(swept, rec.ticket)
			l.reasons[rec.ticket.Cgroup] = ReasonNone
		}
	}
	sort.Slice(swept, func(i, j int) bool { return swept[i].ID < swept[j].ID })
	return swept
}

// Usage reports the current reserve and borrowed amount of a cgroup.
func (l *Lender) Usage(cg string) (reserve, borrowed uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()

	g, ok := l.groups[cg]
	if !ok {
		return 0, 0
	}
	return g.reserve, l.borrowedLocked(cg)
}

// ExplainDenied reports why the last operation on cg was refused.
func (l *Lender) ExplainDenied(cg string) Reason {
	l.mu.Lock()
	defer l.mu.Unlock()
	if reason, ok := l.reasons[cg]; ok {
		return reason
	}
	return ReasonNone
}

// Remove drops the cgroup configuration while keeping outstanding tickets.
func (l *Lender) Remove(cg string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if _, ok := l.groups[cg]; !ok {
		l.reasons[cg] = ReasonNotEnsured
		return ErrNotEnsured
	}
	delete(l.groups, cg)
	l.reasons[cg] = ReasonNone
	return nil
}

// Tickets lists outstanding tickets in issue order.
func (l *Lender) Tickets() []BorrowTicket {
	l.mu.Lock()
	defer l.mu.Unlock()

	tickets := make([]BorrowTicket, 0, len(l.tickets))
	for _, rec := range l.tickets {
		if rec.active {
			tickets = append(tickets, rec.ticket)
		}
	}
	sort.Slice(tickets, func(i, j int) bool { return tickets[i].ID < tickets[j].ID })
	return tickets
}

// PoolFree reports the unallocated pool capacity.
func (l *Lender) PoolFree() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.poolFreeLocked()
}

func (l *Lender) reservedLocked(except string) uint64 {
	var total uint64
	for cg, g := range l.groups {
		if cg == except {
			continue
		}
		total += g.reserve
	}
	return total
}

func (l *Lender) borrowedLocked(only string) uint64 {
	var total uint64
	for _, rec := range l.tickets {
		if !rec.active {
			continue
		}
		if only != "" && rec.ticket.Cgroup != only {
			continue
		}
		total += rec.ticket.Amount
	}
	return total
}

func (l *Lender) poolFreeLocked() uint64 {
	allocated := l.borrowedLocked("")
	for _, g := range l.groups {
		allocated += g.reserve
	}
	if allocated >= l.cfg.PoolLimit {
		return 0
	}
	return l.cfg.PoolLimit - allocated
}

func (l *Lender) reclaimCandidatesLocked(except string) []BorrowTicket {
	candidates := make([]BorrowTicket, 0, len(l.tickets))
	for _, rec := range l.tickets {
		if rec.active && rec.ticket.Cgroup != except {
			candidates = append(candidates, rec.ticket)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].BorrowedAt.Equal(candidates[j].BorrowedAt) {
			return candidates[i].ID > candidates[j].ID
		}
		return candidates[i].BorrowedAt.After(candidates[j].BorrowedAt)
	})
	return candidates
}

func addUint64(a, b uint64) (uint64, bool) {
	if b > ^uint64(0)-a {
		return 0, false
	}
	return a + b, true
}

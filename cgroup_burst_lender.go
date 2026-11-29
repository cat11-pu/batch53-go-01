package task

import (
	"errors"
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
func (r Reason) String() string { return "" }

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
	cfg Config
}

// NewLender returns a lender using the supplied pool and TTL.
func NewLender(cfg Config) *Lender { return &Lender{cfg: cfg} }

// Ensure registers or updates the reserve and burst cap of a cgroup.
func (l *Lender) Ensure(cg string, reserve, burst uint64) error { return errNotImplemented }

// Borrow takes n units of burst capacity for cg and returns a ticket.
func (l *Lender) Borrow(cg string, n uint64) (BorrowTicket, error) {
	return BorrowTicket{}, errNotImplemented
}

// Repay returns the borrowed amount of one ticket.
func (l *Lender) Repay(t BorrowTicket) error { return errNotImplemented }

// Sweep force-reclaims every ticket expired at time at.
func (l *Lender) Sweep(at time.Time) []BorrowTicket { return nil }

// Usage reports the current reserve and borrowed amount of a cgroup.
func (l *Lender) Usage(cg string) (reserve, borrowed uint64) { return 0, 0 }

// ExplainDenied reports why the last operation on cg was refused.
func (l *Lender) ExplainDenied(cg string) Reason { return ReasonNone }

// Remove drops the cgroup configuration while keeping outstanding tickets.
func (l *Lender) Remove(cg string) error { return errNotImplemented }

// Tickets lists outstanding tickets in issue order.
func (l *Lender) Tickets() []BorrowTicket { return nil }

// PoolFree reports the unallocated pool capacity.
func (l *Lender) PoolFree() uint64 { return 0 }

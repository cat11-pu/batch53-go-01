package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidInput = errors.New("invalid input")
	ErrInvalidTTL   = errors.New("invalid ttl")
	ErrTTLTooLong   = errors.New("ttl exceeds hold limit")
	ErrLockBusy     = errors.New("path locked by another lease")
	ErrRenewalLimit = errors.New("renewal limit reached")
	ErrHoldLimit    = errors.New("hold time limit reached")
	ErrUnknownLease = errors.New("unknown lease")
	ErrLeaseRevoked = errors.New("lease revoked")
	ErrLeaseExpired = errors.New("lease expired")
	ErrWriteTimeout = errors.New("write request still waiting")
)

// LockMode distinguishes shared read leases from exclusive write leases.
type LockMode int

const (
	LockRead LockMode = iota
	LockWrite
)

// String returns the canonical name of the lock mode.
func (m LockMode) String() string { return "" }

// LeasePolicy carries the lease limits and clock.
type LeasePolicy struct {
	DefaultTTL  time.Duration
	MaxRenewals int
	MaxHold     time.Duration
	WriteWait   time.Duration
	Now         func() time.Time
}

// Lease is one file lock lease.
type Lease struct {
	ID        string
	Path      string
	Owner     string
	Mode      LockMode
	TTL       time.Duration
	CreatedAt time.Time
	ExpiresAt time.Time
	Renewals  int
}

// WriteVerdict is the outcome of a write request.
type WriteVerdict struct {
	Granted   bool
	Reclaimed []string
	Reason    string
}

// LockLeaseStats counts lease activity.
type LockLeaseStats struct {
	Acquired  uint64
	Renewed   uint64
	Released  uint64
	Revoked   uint64
	Denied    uint64
	Reclaimed uint64
	Expired   uint64
}

// LeaseLockGuard arbitrates file lock leases and downgrade reclaim.
type LeaseLockGuard struct {
	cfg LeasePolicy
}

// NewLeaseLockGuard builds a guard with the given policy.
func NewLeaseLockGuard(cfg LeasePolicy) *LeaseLockGuard { return &LeaseLockGuard{cfg: cfg} }

// Acquire takes a read or write lease on a path.
func (g *LeaseLockGuard) Acquire(path, owner string, mode LockMode, ttl time.Duration) (Lease, error) {
	return Lease{}, errNotImplemented
}

// Renew extends a live lease until its renewal or hold limit.
func (g *LeaseLockGuard) Renew(lease Lease) (Lease, error) { return Lease{}, errNotImplemented }

// Release drops a live lease.
func (g *LeaseLockGuard) Release(lease Lease) error { return errNotImplemented }

// RequestWrite requests a write lock, reclaiming stale read leases after waiting.
func (g *LeaseLockGuard) RequestWrite(path, owner string) (WriteVerdict, error) {
	return WriteVerdict{}, errNotImplemented
}

// Revoke invalidates a lease immediately.
func (g *LeaseLockGuard) Revoke(leaseID, reason string) error { return errNotImplemented }

// Expire removes every lease that is past its deadline.
func (g *LeaseLockGuard) Expire(now time.Time) []Lease { return nil }

// ActiveLeases lists the live leases of a path in acquisition order.
func (g *LeaseLockGuard) ActiveLeases(path string) []Lease { return nil }

// Lookup returns a copy of one live lease.
func (g *LeaseLockGuard) Lookup(leaseID string) (Lease, bool) { return Lease{}, false }

// Snapshot serialises leases, revocations and counters.
func (g *LeaseLockGuard) Snapshot() ([]byte, error) { return nil, errNotImplemented }

// Restore loads a previously captured state.
func (g *LeaseLockGuard) Restore(data []byte) error { return errNotImplemented }

// Stats returns a copy of the counters.
func (g *LeaseLockGuard) Stats() LockLeaseStats { return LockLeaseStats{} }

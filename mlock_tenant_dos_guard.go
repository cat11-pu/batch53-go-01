package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidInput    = errors.New("invalid input")
	ErrInvalidRange    = errors.New("invalid locked range")
	ErrQuotaExceeded   = errors.New("tenant lock quota exceeded")
	ErrRangeLimit      = errors.New("tenant range limit exceeded")
	ErrQuotaBelowUsage = errors.New("quota below current usage")
	ErrUnknownGrant    = errors.New("unknown lock grant")
)

// LockPolicy carries the per-tenant defaults.
type LockPolicy struct {
	DefaultQuota int
	MaxRanges    int
}

// LockGrant is one locked address range held by an owner.
type LockGrant struct {
	ID     string
	Tenant string
	Owner  string
	Start  uintptr
	End    uintptr
}

// LockStats counts lock accounting activity.
type LockStats struct {
	Grants    uint64
	Releases  uint64
	Reclaimed uint64
	Rejects   uint64
	Ranges    int
	Owners    int
	Bytes     int
}

// MlockTenantGuard enforces per-tenant locked memory budgets.
type MlockTenantGuard struct {
	cfg LockPolicy
}

// NewMlockTenantGuard builds a guard with the given policy.
func NewMlockTenantGuard(cfg LockPolicy) *MlockTenantGuard { return &MlockTenantGuard{cfg: cfg} }

// Reserve books a locked range for an owner.
func (g *MlockTenantGuard) Reserve(tenant, owner string, start, end uintptr) (LockGrant, error) {
	return LockGrant{}, errNotImplemented
}

// Release drops one previously issued grant.
func (g *MlockTenantGuard) Release(grant LockGrant) error { return errNotImplemented }

// Merge compacts the tenant ranges and returns the remaining range count.
func (g *MlockTenantGuard) Merge(tenant string) (int, error) { return 0, errNotImplemented }

// SetQuota replaces the locked byte quota of a tenant.
func (g *MlockTenantGuard) SetQuota(tenant string, bytes int) error { return errNotImplemented }

// OnOwnerExit reclaims every grant owned by the given owner.
func (g *MlockTenantGuard) OnOwnerExit(owner string) []LockGrant { return nil }

// Usage returns the merged locked bytes of a tenant.
func (g *MlockTenantGuard) Usage(tenant string) (int, error) { return 0, errNotImplemented }

// Grants returns a copy of the tenant grants sorted by start address.
func (g *MlockTenantGuard) Grants(tenant string) []LockGrant { return nil }

// Snapshot serialises quotas, grants and counters.
func (g *MlockTenantGuard) Snapshot() ([]byte, error) { return nil, errNotImplemented }

// Restore loads a previously captured state.
func (g *MlockTenantGuard) Restore(data []byte) error { return errNotImplemented }

// Stats returns a copy of the counters.
func (g *MlockTenantGuard) Stats() LockStats { return LockStats{} }

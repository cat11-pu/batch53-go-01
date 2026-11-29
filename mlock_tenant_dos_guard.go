package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"sync"
)

var (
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

type lockedRange struct {
	start uintptr
	end   uintptr
}

type tenantState struct {
	quota  int
	grants map[string]LockGrant
	merged []lockedRange
}

// MlockTenantGuard enforces per-tenant locked memory budgets.
type MlockTenantGuard struct {
	mu      sync.Mutex
	cfg     LockPolicy
	tenants map[string]*tenantState
	byID    map[string]string
	nextID  uint64
	stats   LockStats
}

// NewMlockTenantGuard builds a guard with the given policy.
func NewMlockTenantGuard(cfg LockPolicy) *MlockTenantGuard {
	return &MlockTenantGuard{
		cfg:     cfg,
		tenants: make(map[string]*tenantState),
		byID:    make(map[string]string),
	}
}

// Reserve books a locked range for an owner.
func (g *MlockTenantGuard) Reserve(tenant, owner string, start, end uintptr) (LockGrant, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if tenant == "" || owner == "" {
		g.stats.Rejects++
		return LockGrant{}, ErrInvalidInput
	}
	if start >= end {
		g.stats.Rejects++
		return LockGrant{}, ErrInvalidRange
	}

	state := g.tenants[tenant]
	if state != nil {
		for _, grant := range state.grants {
			if grant.Owner == owner && grant.Start == start && grant.End == end {
				return grant, nil
			}
		}
	}

	isNewTenant := state == nil
	if isNewTenant {
		state = &tenantState{
			quota:  g.cfg.DefaultQuota,
			grants: make(map[string]LockGrant),
		}
	}
	if len(state.grants) >= g.cfg.MaxRanges {
		g.stats.Rejects++
		return LockGrant{}, ErrRangeLimit
	}

	merged := mergeRangesWith(state.merged, lockedRange{start: start, end: end})
	if overQuota(unionBytes(merged), state.quota) {
		g.stats.Rejects++
		return LockGrant{}, ErrQuotaExceeded
	}

	grant := LockGrant{
		ID:     g.newGrantIDLocked(),
		Tenant: tenant,
		Owner:  owner,
		Start:  start,
		End:    end,
	}
	state.grants[grant.ID] = grant
	state.merged = merged
	if isNewTenant {
		g.tenants[tenant] = state
	}
	g.byID[grant.ID] = tenant
	g.stats.Grants++
	g.recalculateLocked()
	return grant, nil
}

// Release drops one previously issued grant.
func (g *MlockTenantGuard) Release(grant LockGrant) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	tenant, ok := g.byID[grant.ID]
	if !ok {
		g.stats.Rejects++
		return ErrUnknownGrant
	}
	state := g.tenants[tenant]
	if state == nil {
		delete(g.byID, grant.ID)
		g.stats.Rejects++
		return ErrUnknownGrant
	}
	if _, ok := state.grants[grant.ID]; !ok {
		delete(g.byID, grant.ID)
		g.stats.Rejects++
		return ErrUnknownGrant
	}

	delete(state.grants, grant.ID)
	delete(g.byID, grant.ID)
	state.merged = mergedGrants(state.grants)
	g.stats.Releases++
	g.recalculateLocked()
	return nil
}

// Merge compacts the tenant ranges and returns the remaining range count.
func (g *MlockTenantGuard) Merge(tenant string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.tenants[tenant]
	if state == nil {
		return 0, nil
	}
	state.merged = mergedGrants(state.grants)
	return len(state.merged), nil
}

// SetQuota replaces the locked byte quota of a tenant.
func (g *MlockTenantGuard) SetQuota(tenant string, bytes int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if tenant == "" {
		g.stats.Rejects++
		return ErrInvalidInput
	}

	state := g.tenants[tenant]
	usage := 0
	if state != nil {
		usage = int(unionBytes(state.merged))
	}
	if bytes < usage {
		g.stats.Rejects++
		return ErrQuotaBelowUsage
	}

	if state == nil {
		state = &tenantState{
			grants: make(map[string]LockGrant),
			merged: nil,
		}
		g.tenants[tenant] = state
	}
	state.quota = bytes
	return nil
}

// OnOwnerExit reclaims every grant owned by the given owner.
func (g *MlockTenantGuard) OnOwnerExit(owner string) []LockGrant {
	g.mu.Lock()
	defer g.mu.Unlock()

	var removed []LockGrant
	for _, state := range g.tenants {
		for id, grant := range state.grants {
			if grant.Owner == owner {
				removed = append(removed, grant)
				delete(state.grants, id)
				delete(g.byID, id)
			}
		}
	}
	if len(removed) == 0 {
		return []LockGrant{}
	}

	sort.Slice(removed, func(i, j int) bool {
		if removed[i].Tenant != removed[j].Tenant {
			return removed[i].Tenant < removed[j].Tenant
		}
		if removed[i].Start != removed[j].Start {
			return removed[i].Start < removed[j].Start
		}
		if removed[i].End != removed[j].End {
			return removed[i].End < removed[j].End
		}
		return removed[i].ID < removed[j].ID
	})

	for _, state := range g.tenants {
		state.merged = mergedGrants(state.grants)
	}
	g.stats.Reclaimed += uint64(len(removed))
	g.recalculateLocked()
	return removed
}

// Usage returns the merged locked bytes of a tenant.
func (g *MlockTenantGuard) Usage(tenant string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.tenants[tenant]
	if state == nil {
		return 0, nil
	}
	return int(unionBytes(state.merged)), nil
}

// Grants returns a copy of the tenant grants sorted by start address.
func (g *MlockTenantGuard) Grants(tenant string) []LockGrant {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.tenants[tenant]
	if state == nil || len(state.grants) == 0 {
		return nil
	}

	grants := make([]LockGrant, 0, len(state.grants))
	for _, grant := range state.grants {
		grants = append(grants, grant)
	}
	sort.Slice(grants, func(i, j int) bool {
		if grants[i].Start != grants[j].Start {
			return grants[i].Start < grants[j].Start
		}
		if grants[i].End != grants[j].End {
			return grants[i].End < grants[j].End
		}
		return grants[i].ID < grants[j].ID
	})
	return grants
}

const snapshotVersion = 1

type guardSnapshot struct {
	Version int              `json:"version"`
	Policy  LockPolicy       `json:"policy"`
	NextID  uint64           `json:"next_id"`
	Stats   LockStats        `json:"stats"`
	Tenants []tenantSnapshot `json:"tenants"`
}

type tenantSnapshot struct {
	Name   string      `json:"name"`
	Quota  int         `json:"quota"`
	Grants []LockGrant `json:"grants"`
}

// Snapshot serialises quotas, grants and counters.
func (g *MlockTenantGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	names := make([]string, 0, len(g.tenants))
	for name := range g.tenants {
		names = append(names, name)
	}
	sort.Strings(names)

	tenants := make([]tenantSnapshot, 0, len(names))
	for _, name := range names {
		state := g.tenants[name]
		grants := make([]LockGrant, 0, len(state.grants))
		for _, grant := range state.grants {
			grants = append(grants, grant)
		}
		sort.Slice(grants, func(i, j int) bool {
			if grants[i].Start != grants[j].Start {
				return grants[i].Start < grants[j].Start
			}
			if grants[i].End != grants[j].End {
				return grants[i].End < grants[j].End
			}
			return grants[i].ID < grants[j].ID
		})
		tenants = append(tenants, tenantSnapshot{
			Name:   name,
			Quota:  state.quota,
			Grants: grants,
		})
	}

	payload := guardSnapshot{
		Version: snapshotVersion,
		Policy:  g.cfg,
		NextID:  g.nextID,
		Stats:   g.stats,
		Tenants: tenants,
	}
	return json.Marshal(payload)
}

// Restore loads a previously captured state.
func (g *MlockTenantGuard) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var payload guardSnapshot
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: malformed snapshot: %v", ErrInvalidInput, err)
	}
	if payload.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrInvalidInput, payload.Version)
	}

	tenants := make(map[string]*tenantState, len(payload.Tenants))
	byID := make(map[string]string)
	for _, saved := range payload.Tenants {
		if saved.Name == "" {
			return fmt.Errorf("%w: empty tenant name in snapshot", ErrInvalidInput)
		}
		if _, exists := tenants[saved.Name]; exists {
			return fmt.Errorf("%w: duplicate tenant %q in snapshot", ErrInvalidInput, saved.Name)
		}

		state := &tenantState{
			quota:  saved.Quota,
			grants: make(map[string]LockGrant, len(saved.Grants)),
		}
		for _, grant := range saved.Grants {
			if grant.ID == "" || grant.Tenant != saved.Name || grant.Owner == "" || grant.Start >= grant.End {
				return fmt.Errorf("%w: invalid grant in snapshot", ErrInvalidInput)
			}
			if _, exists := byID[grant.ID]; exists {
				return fmt.Errorf("%w: duplicate grant ID %q in snapshot", ErrInvalidInput, grant.ID)
			}
			state.grants[grant.ID] = grant
			byID[grant.ID] = saved.Name
		}
		state.merged = mergedGrants(state.grants)
		usage := unionBytes(state.merged)
		if overQuota(usage, state.quota) {
			return fmt.Errorf("%w: quota below usage in snapshot", ErrInvalidInput)
		}
		tenants[saved.Name] = state
	}

	g.cfg = payload.Policy
	g.tenants = tenants
	g.byID = byID
	g.nextID = payload.NextID
	g.stats = payload.Stats
	g.recalculateLocked()
	return nil
}

// Stats returns a copy of the counters.
func (g *MlockTenantGuard) Stats() LockStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

func (g *MlockTenantGuard) newGrantIDLocked() string {
	for {
		g.nextID++
		id := "g-" + strconv.FormatUint(g.nextID, 16)
		if _, exists := g.byID[id]; !exists {
			return id
		}
	}
}

func (g *MlockTenantGuard) recalculateLocked() {
	var ranges int
	var bytes uint64
	owners := make(map[string]struct{})
	for _, state := range g.tenants {
		ranges += len(state.grants)
		bytes += unionBytes(state.merged)
		for _, grant := range state.grants {
			owners[grant.Owner] = struct{}{}
		}
	}
	g.stats.Ranges = ranges
	g.stats.Owners = len(owners)
	g.stats.Bytes = int(bytes)
}

func mergedGrants(grants map[string]LockGrant) []lockedRange {
	ranges := make([]lockedRange, 0, len(grants))
	for _, grant := range grants {
		ranges = append(ranges, lockedRange{start: grant.Start, end: grant.End})
	}
	return mergeRanges(ranges)
}

func mergeRanges(ranges []lockedRange) []lockedRange {
	if len(ranges) < 2 {
		return append([]lockedRange(nil), ranges...)
	}
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].start != ranges[j].start {
			return ranges[i].start < ranges[j].start
		}
		return ranges[i].end < ranges[j].end
	})

	merged := make([]lockedRange, 0, len(ranges))
	for _, current := range ranges {
		if len(merged) == 0 {
			merged = append(merged, current)
			continue
		}
		last := &merged[len(merged)-1]
		if current.start < last.end {
			if current.end > last.end {
				last.end = current.end
			}
			continue
		}
		merged = append(merged, current)
	}
	return merged
}

func mergeRangesWith(ranges []lockedRange, extra lockedRange) []lockedRange {
	combined := make([]lockedRange, 0, len(ranges)+1)
	combined = append(combined, ranges...)
	combined = append(combined, extra)
	return mergeRanges(combined)
}

func unionBytes(ranges []lockedRange) uint64 {
	var total uint64
	for _, r := range ranges {
		size := uint64(r.end - r.start)
		if ^uint64(0)-total < size {
			return ^uint64(0)
		}
		total += size
	}
	return total
}

func overQuota(usage uint64, quota int) bool {
	return quota < 0 || usage > uint64(quota)
}

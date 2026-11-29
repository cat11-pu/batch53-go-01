package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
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
func (m LockMode) String() string {
	switch m {
	case LockRead:
		return "read"
	case LockWrite:
		return "write"
	default:
		return "unknown"
	}
}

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

type leaseStatus uint8

const (
	leaseLive leaseStatus = iota
	leaseExpired
	leaseRevoked
	leaseReclaimed
	leaseReleased
)

const (
	statusLive      = "live"
	statusExpired   = "expired"
	statusRevoked   = "revoked"
	statusReclaimed = "reclaimed"
	statusReleased  = "released"
)

type leaseRecord struct {
	Lease
	status leaseStatus
	reason string
}

// LeaseLockGuard arbitrates file lock leases and downgrade reclaim.
type LeaseLockGuard struct {
	mu             sync.Mutex
	cfg            LeasePolicy
	records        map[string]*leaseRecord
	revoked        map[string]string
	waitStarts     map[string]time.Time
	stats          LockLeaseStats
	restoredNow    time.Time
	hasRestoredNow bool
}

// NewLeaseLockGuard builds a guard with the given policy.
func NewLeaseLockGuard(cfg LeasePolicy) *LeaseLockGuard {
	return &LeaseLockGuard{
		cfg:        cfg,
		records:    make(map[string]*leaseRecord),
		revoked:    make(map[string]string),
		waitStarts: make(map[string]time.Time),
	}
}

// Acquire takes a read or write lease on a path.
func (g *LeaseLockGuard) Acquire(path, owner string, mode LockMode, ttl time.Duration) (Lease, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	now := g.now()
	g.cleanupExpiredLocked(now)

	if strings.TrimSpace(path) == "" || strings.TrimSpace(owner) == "" {
		return Lease{}, ErrInvalidInput
	}
	if mode != LockRead && mode != LockWrite {
		return Lease{}, ErrInvalidInput
	}
	if ttl <= 0 {
		return Lease{}, ErrInvalidTTL
	}
	if ttl > g.cfg.MaxHold {
		return Lease{}, ErrTTLTooLong
	}

	active := g.liveLeasesLocked(path)
	for _, lease := range active {
		if lease.Mode == LockWrite {
			return Lease{}, ErrLockBusy
		}
	}
	if _, waiting := g.waitStarts[path]; waiting {
		return Lease{}, ErrLockBusy
	}
	if mode == LockWrite && len(active) != 0 {
		return Lease{}, ErrLockBusy
	}

	lease := Lease{
		ID:        newLeaseID(),
		Path:      path,
		Owner:     owner,
		Mode:      mode,
		TTL:       ttl,
		CreatedAt: now,
		ExpiresAt: now.Add(ttl),
	}
	g.records[lease.ID] = &leaseRecord{Lease: lease, status: leaseLive}
	g.stats.Acquired++
	return lease, nil
}

// Renew extends a live lease until its renewal or hold limit.
func (g *LeaseLockGuard) Renew(lease Lease) (Lease, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	now := g.now()
	g.cleanupExpiredLocked(now)

	record, ok := g.records[lease.ID]
	if !ok {
		return Lease{}, ErrUnknownLease
	}
	switch record.status {
	case leaseLive, leaseExpired:
	case leaseRevoked, leaseReclaimed:
		return Lease{}, ErrLeaseRevoked
	case leaseReleased:
		return Lease{}, ErrUnknownLease
	default:
		return Lease{}, ErrUnknownLease
	}

	nextExpiry := now.Add(record.TTL)
	if record.status == leaseExpired {
		if nextExpiry.Sub(record.CreatedAt) > g.cfg.MaxHold {
			return Lease{}, ErrHoldLimit
		}
		return Lease{}, ErrLeaseExpired
	}

	if record.Renewals >= g.cfg.MaxRenewals {
		return Lease{}, ErrRenewalLimit
	}
	if nextExpiry.Sub(record.CreatedAt) > g.cfg.MaxHold {
		return Lease{}, ErrHoldLimit
	}

	record.ExpiresAt = nextExpiry
	record.Renewals++
	g.stats.Renewed++
	return record.Lease, nil
}

// Release drops a live lease.
func (g *LeaseLockGuard) Release(lease Lease) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	now := g.now()
	g.cleanupExpiredLocked(now)

	record, ok := g.records[lease.ID]
	if !ok {
		return ErrUnknownLease
	}
	switch record.status {
	case leaseLive:
		record.status = leaseReleased
		record.reason = "released"
		g.stats.Released++
		return nil
	case leaseExpired:
		return ErrLeaseExpired
	case leaseRevoked, leaseReclaimed:
		return ErrLeaseRevoked
	case leaseReleased:
		return ErrUnknownLease
	default:
		return ErrUnknownLease
	}
}

// RequestWrite requests a write lock, reclaiming stale read leases after waiting.
func (g *LeaseLockGuard) RequestWrite(path, owner string) (WriteVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	now := g.now()
	g.cleanupExpiredLocked(now)

	if strings.TrimSpace(path) == "" || strings.TrimSpace(owner) == "" {
		return WriteVerdict{}, ErrInvalidInput
	}

	active := g.liveLeasesLocked(path)
	for _, lease := range active {
		if lease.Mode == LockWrite {
			g.stats.Denied++
			return WriteVerdict{Reason: "write lease already active"}, ErrLockBusy
		}
	}

	if len(active) == 0 {
		delete(g.waitStarts, path)
		return WriteVerdict{Granted: true, Reason: "path is free"}, nil
	}

	waitStart, waiting := g.waitStarts[path]
	if !waiting {
		waitStart = now
		g.waitStarts[path] = waitStart
	}
	if now.Sub(waitStart) < g.cfg.WriteWait {
		return WriteVerdict{Reason: "waiting for read leases"}, ErrWriteTimeout
	}

	reclaimed := g.reclaimReadLeasesLocked(path)
	delete(g.waitStarts, path)
	return WriteVerdict{
		Granted:   true,
		Reclaimed: reclaimed,
		Reason:    "read leases reclaimed after write wait",
	}, nil
}

// Revoke invalidates a lease immediately.
func (g *LeaseLockGuard) Revoke(leaseID, reason string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	now := g.now()
	g.cleanupExpiredLocked(now)

	if _, ok := g.revoked[leaseID]; ok {
		return nil
	}

	record, ok := g.records[leaseID]
	if !ok {
		return ErrUnknownLease
	}
	switch record.status {
	case leaseLive:
		record.status = leaseRevoked
		record.reason = reason
		g.revoked[leaseID] = reason
		g.stats.Revoked++
		return nil
	case leaseRevoked, leaseReclaimed:
		if _, ok := g.revoked[leaseID]; !ok {
			g.revoked[leaseID] = record.reason
		}
		return nil
	case leaseExpired:
		return ErrLeaseExpired
	case leaseReleased:
		return ErrUnknownLease
	default:
		return ErrUnknownLease
	}
}

// Expire removes every lease that is past its deadline.
func (g *LeaseLockGuard) Expire(now time.Time) []Lease {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()
	return g.expireLocked(now)
}

// ActiveLeases lists the live leases of a path in acquisition order.
func (g *LeaseLockGuard) ActiveLeases(path string) []Lease {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	g.cleanupExpiredLocked(g.now())
	return g.liveLeasesLocked(path)
}

// Lookup returns a copy of one live lease.
func (g *LeaseLockGuard) Lookup(leaseID string) (Lease, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	g.cleanupExpiredLocked(g.now())
	record, ok := g.records[leaseID]
	if !ok || record.status != leaseLive {
		return Lease{}, false
	}
	return record.Lease, true
}

type snapshotLease struct {
	ID        string        `json:"id"`
	Path      string        `json:"path"`
	Owner     string        `json:"owner"`
	Mode      LockMode      `json:"mode"`
	TTL       time.Duration `json:"ttl"`
	CreatedAt time.Time     `json:"created_at"`
	ExpiresAt time.Time     `json:"expires_at"`
	Renewals  int           `json:"renewals"`
	Status    string        `json:"status"`
	Reason    string        `json:"reason,omitempty"`
}

type snapshotData struct {
	Version    int                  `json:"version"`
	Now        time.Time            `json:"now"`
	Leases     []snapshotLease      `json:"leases"`
	Revoked    map[string]string    `json:"revoked"`
	WaitStarts map[string]time.Time `json:"wait_starts"`
	Stats      LockLeaseStats       `json:"stats"`
}

const snapshotVersion = 1

// Snapshot serialises leases, revocations and counters.
func (g *LeaseLockGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	now := g.now()
	g.cleanupExpiredLocked(now)
	records := make([]*leaseRecord, 0, len(g.records))
	for _, record := range g.records {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].CreatedAt.Equal(records[j].CreatedAt) {
			return records[i].ID < records[j].ID
		}
		return records[i].CreatedAt.Before(records[j].CreatedAt)
	})

	leases := make([]snapshotLease, 0, len(records))
	for _, record := range records {
		leases = append(leases, snapshotLease{
			ID:        record.ID,
			Path:      record.Path,
			Owner:     record.Owner,
			Mode:      record.Mode,
			TTL:       record.TTL,
			CreatedAt: record.CreatedAt,
			ExpiresAt: record.ExpiresAt,
			Renewals:  record.Renewals,
			Status:    statusString(record.status),
			Reason:    record.reason,
		})
	}

	revoked := make(map[string]string, len(g.revoked))
	for id, reason := range g.revoked {
		revoked[id] = reason
	}
	waitStarts := make(map[string]time.Time, len(g.waitStarts))
	for path, start := range g.waitStarts {
		waitStarts[path] = start
	}

	data, err := json.Marshal(snapshotData{
		Version:    snapshotVersion,
		Now:        now,
		Leases:     leases,
		Revoked:    revoked,
		WaitStarts: waitStarts,
		Stats:      g.stats,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: snapshot: %v", ErrInvalidInput, err)
	}
	return data, nil
}

// Restore loads a previously captured state.
func (g *LeaseLockGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("%w: empty snapshot", ErrInvalidInput)
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: invalid snapshot: %v", ErrInvalidInput, err)
	}
	if snapshot.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrInvalidInput, snapshot.Version)
	}

	records := make(map[string]*leaseRecord, len(snapshot.Leases))
	for _, item := range snapshot.Leases {
		if item.ID == "" {
			return fmt.Errorf("%w: lease id is empty", ErrInvalidInput)
		}
		if _, exists := records[item.ID]; exists {
			return fmt.Errorf("%w: duplicate lease id %q", ErrInvalidInput, item.ID)
		}
		if item.Mode != LockRead && item.Mode != LockWrite {
			return fmt.Errorf("%w: invalid lock mode for %q", ErrInvalidInput, item.ID)
		}
		status, err := parseStatus(item.Status)
		if err != nil {
			return fmt.Errorf("%w: lease %q: %v", ErrInvalidInput, item.ID, err)
		}
		records[item.ID] = &leaseRecord{
			Lease: Lease{
				ID:        item.ID,
				Path:      item.Path,
				Owner:     item.Owner,
				Mode:      item.Mode,
				TTL:       item.TTL,
				CreatedAt: item.CreatedAt,
				ExpiresAt: item.ExpiresAt,
				Renewals:  item.Renewals,
			},
			status: status,
			reason: item.Reason,
		}
	}

	revoked := make(map[string]string, len(snapshot.Revoked))
	for id, reason := range snapshot.Revoked {
		if id == "" {
			return fmt.Errorf("%w: revoked lease id is empty", ErrInvalidInput)
		}
		revoked[id] = reason
		record, ok := records[id]
		if !ok {
			records[id] = &leaseRecord{
				Lease:  Lease{ID: id},
				status: leaseRevoked,
				reason: reason,
			}
			continue
		}
		switch record.status {
		case leaseRevoked, leaseReclaimed:
			if reason != "" {
				record.reason = reason
			}
		default:
			record.status = leaseRevoked
			record.reason = reason
		}
	}

	waitStarts := make(map[string]time.Time, len(snapshot.WaitStarts))
	for path, start := range snapshot.WaitStarts {
		if strings.TrimSpace(path) == "" {
			return fmt.Errorf("%w: wait path is empty", ErrInvalidInput)
		}
		waitStarts[path] = start
	}
	for id, record := range records {
		if record.status == leaseRevoked || record.status == leaseReclaimed {
			if _, ok := revoked[id]; !ok {
				revoked[id] = record.reason
			}
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.records = records
	g.revoked = revoked
	g.waitStarts = waitStarts
	g.stats = snapshot.Stats
	g.restoredNow = snapshot.Now
	g.hasRestoredNow = true
	g.cleanupExpiredLocked(g.now())
	return nil
}

// Stats returns a copy of the counters.
func (g *LeaseLockGuard) Stats() LockLeaseStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	g.cleanupExpiredLocked(g.now())
	return g.stats
}

func (g *LeaseLockGuard) ensureLocked() {
	if g.records == nil {
		g.records = make(map[string]*leaseRecord)
	}
	if g.revoked == nil {
		g.revoked = make(map[string]string)
	}
	if g.waitStarts == nil {
		g.waitStarts = make(map[string]time.Time)
	}
}

func (g *LeaseLockGuard) now() time.Time {
	if g.cfg.Now != nil {
		return g.cfg.Now()
	}
	if g.hasRestoredNow {
		return g.restoredNow
	}
	return time.Now()
}

func (g *LeaseLockGuard) cleanupExpiredLocked(now time.Time) {
	g.expireLocked(now)
}

func (g *LeaseLockGuard) expireLocked(now time.Time) []Lease {
	expired := make([]Lease, 0)
	for _, record := range g.records {
		if record.status != leaseLive || record.ExpiresAt.After(now) {
			continue
		}
		record.status = leaseExpired
		record.reason = "expired"
		expired = append(expired, record.Lease)
	}
	g.stats.Expired += uint64(len(expired))
	sort.Slice(expired, func(i, j int) bool {
		if expired[i].ExpiresAt.Equal(expired[j].ExpiresAt) {
			return expired[i].ID < expired[j].ID
		}
		return expired[i].ExpiresAt.Before(expired[j].ExpiresAt)
	})
	return expired
}

func (g *LeaseLockGuard) liveLeasesLocked(path string) []Lease {
	leases := make([]Lease, 0)
	for _, record := range g.records {
		if record.status == leaseLive && record.Path == path {
			leases = append(leases, record.Lease)
		}
	}
	sort.Slice(leases, func(i, j int) bool {
		if leases[i].CreatedAt.Equal(leases[j].CreatedAt) {
			return leases[i].ID < leases[j].ID
		}
		return leases[i].CreatedAt.Before(leases[j].CreatedAt)
	})
	return leases
}

func (g *LeaseLockGuard) reclaimReadLeasesLocked(path string) []string {
	active := g.liveLeasesLocked(path)
	reclaimed := make([]string, 0, len(active))
	for _, lease := range active {
		if lease.Mode != LockRead {
			continue
		}
		record := g.records[lease.ID]
		record.status = leaseReclaimed
		record.reason = "reclaimed after write wait"
		g.revoked[lease.ID] = record.reason
		g.stats.Reclaimed++
		reclaimed = append(reclaimed, lease.ID)
	}
	return reclaimed
}

func statusString(status leaseStatus) string {
	switch status {
	case leaseLive:
		return statusLive
	case leaseExpired:
		return statusExpired
	case leaseRevoked:
		return statusRevoked
	case leaseReclaimed:
		return statusReclaimed
	case leaseReleased:
		return statusReleased
	default:
		return "unknown"
	}
}

func parseStatus(status string) (leaseStatus, error) {
	switch status {
	case statusLive:
		return leaseLive, nil
	case statusExpired:
		return leaseExpired, nil
	case statusRevoked:
		return leaseRevoked, nil
	case statusReclaimed:
		return leaseReclaimed, nil
	case statusReleased:
		return leaseReleased, nil
	default:
		return leaseLive, fmt.Errorf("unknown lease status %q", status)
	}
}

var fallbackLeaseID uint64

func newLeaseID() string {
	var random [16]byte
	if _, err := rand.Read(random[:]); err == nil {
		return "lease-" + hex.EncodeToString(random[:])
	}
	return fmt.Sprintf("lease-%d-%d", time.Now().UnixNano(), atomic.AddUint64(&fallbackLeaseID, 1))
}

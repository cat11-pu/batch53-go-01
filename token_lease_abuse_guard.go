package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidInput    = errors.New("invalid input")
	ErrInvalidTTL      = errors.New("invalid ttl")
	ErrLeaseLimit      = errors.New("lease limit reached")
	ErrLeaseUnknown    = errors.New("lease unknown")
	ErrLeaseMismatch   = errors.New("lease binding mismatch")
	ErrLeaseExpired    = errors.New("lease expired")
	ErrLeaseRevoked    = errors.New("lease revoked")
	ErrNonceUsed       = errors.New("nonce already used")
	ErrQuotaExhausted  = errors.New("lease quota exhausted")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
)

// LeaseConfig 定义租约额度、同一主体可持有的租约数与最长有效期。
type LeaseConfig struct {
	DefaultQuota        int
	MaxLeasesPerSubject int
	MaxTTL              time.Duration
}

// Lease 是一份绑定租户与主体的限流令牌租约。
type Lease struct {
	ID         string
	Tenant     string
	Subject    string
	Quota      int
	ExpiresAt  time.Time
	Generation int
}

// RedeemResult 是一次成功兑换的结果。
type RedeemResult struct {
	LeaseID   string
	Nonce     string
	Cost      int
	Remaining int
}

// LeaseState 描述租约当前状态。
type LeaseState string

const (
	LeaseActive  LeaseState = "active"
	LeaseRevoked LeaseState = "revoked"
	LeaseExpired LeaseState = "expired"
)

// LeaseStats 是防护器的累计计数。
type LeaseStats struct {
	ActiveLeases  int
	IssuedTotal   int
	RedeemedTotal int
	RevokedTotal  int
	ExpiredTotal  int
	RejectedTotal int
}

type leaseRecord struct {
	Lease        Lease
	TTL          time.Duration
	Remaining    int
	UsedNonces   map[string]struct{}
	Revoked      bool
	Expired      bool
	RevokeReason string
}

// LeaseAbuseGuard 负责令牌租约的绑定、兑换与撤销。
type LeaseAbuseGuard struct {
	mu     sync.Mutex
	cfg    LeaseConfig
	now    time.Time
	nextID uint64
	leases map[string]*leaseRecord

	issuedTotal   int
	redeemedTotal int
	revokedTotal  int
	expiredTotal  int
	rejectedTotal int
}

var leaseEpoch = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

// NewLeaseAbuseGuard 按配置建立防护器，逻辑时钟从 2024-01-01T00:00:00Z 起。
func NewLeaseAbuseGuard(cfg LeaseConfig) *LeaseAbuseGuard {
	return &LeaseAbuseGuard{
		cfg:    cfg,
		now:    leaseEpoch,
		nextID: 1,
		leases: make(map[string]*leaseRecord),
	}
}

// Issue 为一对租户与主体签发租约。
func (g *LeaseAbuseGuard) Issue(tenant, subject string, ttl time.Duration) (Lease, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(tenant) == "" || strings.TrimSpace(subject) == "" {
		return Lease{}, ErrInvalidInput
	}
	if ttl <= 0 || ttl > g.cfg.MaxTTL {
		return Lease{}, ErrInvalidTTL
	}

	g.expireDueLocked()

	active := 0
	for _, record := range g.leases {
		if record.Lease.Tenant == tenant &&
			record.Lease.Subject == subject &&
			g.isActiveLocked(record) {
			active++
		}
	}
	if active >= g.cfg.MaxLeasesPerSubject {
		return Lease{}, ErrLeaseLimit
	}

	lease := Lease{
		ID:         g.newLeaseIDLocked(),
		Tenant:     tenant,
		Subject:    subject,
		Quota:      g.cfg.DefaultQuota,
		ExpiresAt:  g.now.Add(ttl),
		Generation: 1,
	}
	g.leases[lease.ID] = &leaseRecord{
		Lease:      lease,
		TTL:        ttl,
		Remaining:  lease.Quota,
		UsedNonces: make(map[string]struct{}),
	}
	g.issuedTotal++
	return lease, nil
}

// Redeem 用一次性 nonce 消耗租约额度。
func (g *LeaseAbuseGuard) Redeem(lease Lease, nonce string, cost int) (RedeemResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if nonce == "" || cost <= 0 {
		return RedeemResult{}, g.rejectLocked(ErrInvalidInput)
	}

	record := g.leases[lease.ID]
	if record == nil {
		return RedeemResult{}, g.rejectLocked(ErrLeaseUnknown)
	}
	if lease.Tenant != record.Lease.Tenant || lease.Subject != record.Lease.Subject {
		return RedeemResult{}, g.rejectLocked(ErrLeaseMismatch)
	}
	if record.Revoked {
		return RedeemResult{}, g.rejectLocked(ErrLeaseRevoked)
	}
	if g.markExpiredLocked(record) {
		return RedeemResult{}, g.rejectLocked(ErrLeaseExpired)
	}
	if _, ok := record.UsedNonces[nonce]; ok {
		return RedeemResult{}, g.rejectLocked(ErrNonceUsed)
	}
	if cost > record.Remaining {
		return RedeemResult{}, g.rejectLocked(ErrQuotaExhausted)
	}

	record.UsedNonces[nonce] = struct{}{}
	record.Remaining -= cost
	g.redeemedTotal++
	return RedeemResult{
		LeaseID:   record.Lease.ID,
		Nonce:     nonce,
		Cost:      cost,
		Remaining: record.Remaining,
	}, nil
}

// Revoke 撤销一份租约。
func (g *LeaseAbuseGuard) Revoke(leaseID, reason string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(leaseID) == "" {
		return ErrInvalidInput
	}
	record := g.leases[leaseID]
	if record == nil {
		return ErrLeaseUnknown
	}
	if record.Revoked {
		return nil
	}

	expiredBeforeRevoke := g.markExpiredLocked(record)
	record.Revoked = true
	record.RevokeReason = reason
	if !expiredBeforeRevoke {
		g.revokedTotal++
	}
	return nil
}

// Renew 在原有效期结束前续期。
func (g *LeaseAbuseGuard) Renew(lease Lease) (Lease, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record := g.leases[lease.ID]
	if record == nil {
		return Lease{}, ErrLeaseUnknown
	}
	if lease.Tenant != record.Lease.Tenant || lease.Subject != record.Lease.Subject {
		return Lease{}, ErrLeaseMismatch
	}
	if record.Revoked {
		return Lease{}, ErrLeaseRevoked
	}
	if g.markExpiredLocked(record) {
		return Lease{}, ErrLeaseExpired
	}

	record.Lease.ExpiresAt = g.now.Add(record.TTL)
	record.Lease.Generation++
	return record.Lease, nil
}

// Advance 推进逻辑时钟。
func (g *LeaseAbuseGuard) Advance(now time.Time) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if now.IsZero() || now.Before(g.now) {
		return ErrInvalidInput
	}
	g.now = now
	g.expireDueLocked()
	return nil
}

// Balance 返回租约剩余额度及租约是否存在。
func (g *LeaseAbuseGuard) Balance(leaseID string) (int, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record := g.leases[leaseID]
	if record == nil {
		return 0, false
	}
	return record.Remaining, true
}

// State 返回租约当前状态。
func (g *LeaseAbuseGuard) State(leaseID string) (LeaseState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record := g.leases[leaseID]
	if record == nil {
		return "", false
	}
	if record.Revoked {
		return LeaseRevoked, true
	}
	if g.markExpiredLocked(record) {
		return LeaseExpired, true
	}
	return LeaseActive, true
}

// Leases 返回某租户名下全部租约标识，按字典序排列。
func (g *LeaseAbuseGuard) Leases(tenant string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	ids := make([]string, 0)
	for id, record := range g.leases {
		if record.Lease.Tenant == tenant {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

type leaseSnapshot struct {
	ID           string        `json:"id"`
	Tenant       string        `json:"tenant"`
	Subject      string        `json:"subject"`
	Quota        int           `json:"quota"`
	ExpiresAt    time.Time     `json:"expires_at"`
	Generation   int           `json:"generation"`
	TTL          time.Duration `json:"ttl"`
	Remaining    int           `json:"remaining"`
	UsedNonces   []string      `json:"used_nonces"`
	Revoked      bool          `json:"revoked"`
	Expired      bool          `json:"expired"`
	RevokeReason string        `json:"revoke_reason,omitempty"`
}

type guardSnapshot struct {
	Version int             `json:"version"`
	Config  LeaseConfig     `json:"config"`
	Now     time.Time       `json:"now"`
	NextID  uint64          `json:"next_id"`
	Leases  []leaseSnapshot `json:"leases"`
	Stats   LeaseStats      `json:"stats"`
}

const snapshotVersion = 1

// Snapshot 导出租约、nonce、额度与计数。
func (g *LeaseAbuseGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.expireDueLocked()

	doc := guardSnapshot{
		Version: snapshotVersion,
		Config:  g.cfg,
		Now:     g.now,
		NextID:  g.nextID,
		Leases:  make([]leaseSnapshot, 0, len(g.leases)),
		Stats:   g.statsLocked(),
	}
	for _, record := range g.leases {
		nonces := make([]string, 0, len(record.UsedNonces))
		for nonce := range record.UsedNonces {
			nonces = append(nonces, nonce)
		}
		sort.Strings(nonces)
		doc.Leases = append(doc.Leases, leaseSnapshot{
			ID:           record.Lease.ID,
			Tenant:       record.Lease.Tenant,
			Subject:      record.Lease.Subject,
			Quota:        record.Lease.Quota,
			ExpiresAt:    record.Lease.ExpiresAt,
			Generation:   record.Lease.Generation,
			TTL:          record.TTL,
			Remaining:    record.Remaining,
			UsedNonces:   nonces,
			Revoked:      record.Revoked,
			Expired:      record.Expired,
			RevokeReason: record.RevokeReason,
		})
	}
	sort.Slice(doc.Leases, func(i, j int) bool {
		return doc.Leases[i].ID < doc.Leases[j].ID
	})

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}
	return data, nil
}

// Restore 用快照重建状态。
func (g *LeaseAbuseGuard) Restore(data []byte) error {
	var doc guardSnapshot
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrInvalidSnapshot
	}
	if err := validateSnapshot(doc); err != nil {
		return err
	}

	leases := make(map[string]*leaseRecord, len(doc.Leases))
	for _, item := range doc.Leases {
		nonces := make(map[string]struct{}, len(item.UsedNonces))
		for _, nonce := range item.UsedNonces {
			nonces[nonce] = struct{}{}
		}
		leases[item.ID] = &leaseRecord{
			Lease: Lease{
				ID:         item.ID,
				Tenant:     item.Tenant,
				Subject:    item.Subject,
				Quota:      item.Quota,
				ExpiresAt:  item.ExpiresAt,
				Generation: item.Generation,
			},
			TTL:          item.TTL,
			Remaining:    item.Remaining,
			UsedNonces:   nonces,
			Revoked:      item.Revoked,
			Expired:      item.Expired,
			RevokeReason: item.RevokeReason,
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = doc.Config
	g.now = doc.Now
	if g.nextID < doc.NextID {
		g.nextID = doc.NextID
	}
	g.leases = leases
	g.issuedTotal = doc.Stats.IssuedTotal
	g.redeemedTotal = doc.Stats.RedeemedTotal
	g.revokedTotal = doc.Stats.RevokedTotal
	g.expiredTotal = doc.Stats.ExpiredTotal
	g.rejectedTotal = doc.Stats.RejectedTotal
	return nil
}

// Stats 返回累计计数。
func (g *LeaseAbuseGuard) Stats() LeaseStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.expireDueLocked()
	return g.statsLocked()
}

func (g *LeaseAbuseGuard) statsLocked() LeaseStats {
	active := 0
	for _, record := range g.leases {
		if g.isActiveLocked(record) {
			active++
		}
	}
	return LeaseStats{
		ActiveLeases:  active,
		IssuedTotal:   g.issuedTotal,
		RedeemedTotal: g.redeemedTotal,
		RevokedTotal:  g.revokedTotal,
		ExpiredTotal:  g.expiredTotal,
		RejectedTotal: g.rejectedTotal,
	}
}

func (g *LeaseAbuseGuard) isActiveLocked(record *leaseRecord) bool {
	return !record.Revoked && !record.Expired && g.now.Before(record.Lease.ExpiresAt)
}

// markExpiredLocked records the lease's single invalidation transition. A
// revoked lease has already consumed that transition and is never counted as
// expired later.
func (g *LeaseAbuseGuard) markExpiredLocked(record *leaseRecord) bool {
	if record.Revoked || record.Expired {
		return record.Expired
	}
	if g.now.Before(record.Lease.ExpiresAt) {
		return false
	}
	record.Expired = true
	g.expiredTotal++
	return true
}

func (g *LeaseAbuseGuard) expireDueLocked() {
	for _, record := range g.leases {
		g.markExpiredLocked(record)
	}
}

func (g *LeaseAbuseGuard) rejectLocked(err error) error {
	g.rejectedTotal++
	return err
}

func (g *LeaseAbuseGuard) newLeaseIDLocked() string {
	for {
		id := fmt.Sprintf("lease-%d", g.nextID)
		g.nextID++
		if _, exists := g.leases[id]; !exists {
			return id
		}
	}
}

func validateSnapshot(doc guardSnapshot) error {
	if doc.Version != snapshotVersion || doc.Now.IsZero() || doc.NextID == 0 {
		return ErrInvalidSnapshot
	}
	if doc.Config.DefaultQuota < 0 ||
		doc.Config.MaxLeasesPerSubject < 0 ||
		doc.Config.MaxTTL < 0 {
		return ErrInvalidSnapshot
	}
	if doc.Stats.IssuedTotal < 0 ||
		doc.Stats.RedeemedTotal < 0 ||
		doc.Stats.RevokedTotal < 0 ||
		doc.Stats.ExpiredTotal < 0 ||
		doc.Stats.RejectedTotal < 0 ||
		doc.Stats.ActiveLeases < 0 {
		return ErrInvalidSnapshot
	}
	if doc.Stats.IssuedTotal < len(doc.Leases) ||
		doc.Stats.RevokedTotal+doc.Stats.ExpiredTotal > len(doc.Leases) {
		return ErrInvalidSnapshot
	}

	seenLeases := make(map[string]struct{}, len(doc.Leases))
	for _, item := range doc.Leases {
		if item.ID == "" ||
			strings.TrimSpace(item.Tenant) == "" ||
			strings.TrimSpace(item.Subject) == "" ||
			item.Quota < 0 ||
			item.Remaining < 0 ||
			item.Remaining > item.Quota ||
			item.Generation < 1 ||
			item.ExpiresAt.IsZero() ||
			item.TTL <= 0 {
			return ErrInvalidSnapshot
		}
		if _, exists := seenLeases[item.ID]; exists {
			return ErrInvalidSnapshot
		}
		seenLeases[item.ID] = struct{}{}

		seenNonces := make(map[string]struct{}, len(item.UsedNonces))
		for _, nonce := range item.UsedNonces {
			if nonce == "" {
				return ErrInvalidSnapshot
			}
			if _, exists := seenNonces[nonce]; exists {
				return ErrInvalidSnapshot
			}
			seenNonces[nonce] = struct{}{}
		}
	}
	return nil
}

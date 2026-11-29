package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"
)

var (
	ErrInvalidInput    = errors.New("invalid input")
	ErrPeerQuota       = errors.New("peer connection quota reached")
	ErrLeaseUnknown    = errors.New("connection lease unknown")
	ErrLeaseExpired    = errors.New("connection lease expired")
	ErrInvalidStage    = errors.New("invalid connection stage")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
)

// QuotaConfig 定义全局与按来源的连接配额和分阶段超时。
type QuotaConfig struct {
	GlobalLimit      int
	DefaultPeerLimit int
	HeaderTimeout    time.Duration
	BodyTimeout      time.Duration
}

// ConnLease 是一条被接纳连接的租约。
type ConnLease struct {
	ConnID     string
	Peer       string
	Stage      string
	AcquiredAt time.Time
	LastSeen   time.Time
}

// Eviction 描述一次过期或配额驱逐。
type Eviction struct {
	ConnID string
	Peer   string
	Reason string
	Age    time.Duration
}

// QuotaStats 是配额器的累计计数。
type QuotaStats struct {
	Active   int
	Peers    int
	Acquired int
	Rejected int
	Evicted  int
	Expired  int
	Released int
}

// SlowlorisQuota 负责入口网关的半开连接配额与超时治理。
type SlowlorisQuota struct {
	mu sync.Mutex

	cfg     QuotaConfig
	now     time.Time
	leases  map[string]ConnLease
	peerCap map[string]int

	evictions []Eviction
	acquired  int
	rejected  int
	evicted   int
	expired   int
	released  int
}

// NewSlowlorisQuota 按配置建立配额器。
func NewSlowlorisQuota(cfg QuotaConfig) *SlowlorisQuota {
	return &SlowlorisQuota{
		cfg:     cfg,
		leases:  make(map[string]ConnLease),
		peerCap: make(map[string]int),
	}
}

// Acquire 为一条新连接申请租约。
func (q *SlowlorisQuota) Acquire(peer, connID string) (ConnLease, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.initLocked()

	if peer == "" || connID == "" {
		return ConnLease{}, ErrInvalidInput
	}
	if _, exists := q.leases[connID]; exists {
		return ConnLease{}, ErrInvalidInput
	}

	limit := q.cfg.DefaultPeerLimit
	if override, ok := q.peerCap[peer]; ok {
		limit = override
	}
	if q.peerCountLocked(peer) >= limit {
		q.rejected++
		return ConnLease{}, ErrPeerQuota
	}

	if q.cfg.GlobalLimit > 0 && len(q.leases) >= q.cfg.GlobalLimit {
		victimID, victim, ok := q.evictionCandidateLocked()
		if ok {
			delete(q.leases, victimID)
			q.evictions = append(q.evictions, Eviction{
				ConnID: victim.ConnID,
				Peer:   victim.Peer,
				Reason: "quota",
				Age:    q.now.Sub(victim.LastSeen),
			})
			q.evicted++
		}
	}

	lease := ConnLease{
		ConnID:     connID,
		Peer:       peer,
		Stage:      "header",
		AcquiredAt: q.now,
		LastSeen:   q.now,
	}
	q.leases[connID] = lease
	q.acquired++
	return lease, nil
}

// Touch 更新租约所处阶段与最近活动时间。
func (q *SlowlorisQuota) Touch(lease ConnLease, stage string) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	current, ok := q.leases[lease.ConnID]
	if !ok || !sameLease(current, lease) {
		return ErrLeaseUnknown
	}
	if stage != "header" && stage != "body" {
		return ErrInvalidInput
	}

	if _, expired := q.expirationLocked(current, q.now); expired {
		delete(q.leases, current.ConnID)
		q.expired++
		return ErrLeaseExpired
	}
	if current.Stage == "body" && stage == "header" {
		return ErrInvalidStage
	}

	current.Stage = stage
	current.LastSeen = q.now
	q.leases[current.ConnID] = current
	return nil
}

// Release 释放租约，重复释放按幂等处理。
func (q *SlowlorisQuota) Release(lease ConnLease) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	if lease.ConnID == "" {
		return ErrInvalidInput
	}
	current, ok := q.leases[lease.ConnID]
	if !ok || !sameLease(current, lease) {
		return nil
	}

	delete(q.leases, current.ConnID)
	q.released++
	return nil
}

// Advance 只推进逻辑时间，不做过期清理。
func (q *SlowlorisQuota) Advance(now time.Time) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.advanceLocked(now)
}

// Sweep 按逻辑时间清理过期租约并返回驱逐明细。
func (q *SlowlorisQuota) Sweep(now time.Time) []Eviction {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.initLocked()

	if err := q.advanceLocked(now); err != nil {
		return nil
	}

	result := make([]Eviction, 0)
	for connID, lease := range q.leases {
		reason, expired := q.expirationLocked(lease, now)
		if !expired {
			continue
		}
		delete(q.leases, connID)
		q.expired++
		result = append(result, Eviction{
			ConnID: lease.ConnID,
			Peer:   lease.Peer,
			Reason: reason,
			Age:    now.Sub(lease.AcquiredAt),
		})
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].ConnID < result[j].ConnID
	})
	return result
}

// SetPeerLimit 覆盖某个来源的连接上限。
func (q *SlowlorisQuota) SetPeerLimit(peer string, limit int) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.initLocked()

	if peer == "" || limit <= 0 {
		return ErrInvalidInput
	}
	q.peerCap[peer] = limit
	return nil
}

// PeerActive 返回来源当前占用的连接数。
func (q *SlowlorisQuota) PeerActive(peer string) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.peerCountLocked(peer)
}

// GlobalActive 返回全局当前占用的连接数。
func (q *SlowlorisQuota) GlobalActive() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.leases)
}

// Evictions 返回配额驱逐明细，按发生顺序排列。
func (q *SlowlorisQuota) Evictions() []Eviction {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(q.evictions) == 0 {
		return nil
	}
	result := make([]Eviction, len(q.evictions))
	copy(result, q.evictions)
	return result
}

// Snapshot 导出配额、租约与累计计数。
func (q *SlowlorisQuota) Snapshot() ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	leases := make([]ConnLease, 0, len(q.leases))
	for _, lease := range q.leases {
		leases = append(leases, lease)
	}
	sort.Slice(leases, func(i, j int) bool {
		return leases[i].ConnID < leases[j].ConnID
	})

	overrides := make(map[string]int, len(q.peerCap))
	for peer, limit := range q.peerCap {
		overrides[peer] = limit
	}
	evictions := make([]Eviction, len(q.evictions))
	copy(evictions, q.evictions)

	snapshot := quotaSnapshot{
		Version:   snapshotVersion,
		Config:    q.cfg,
		Now:       q.now,
		Leases:    leases,
		PeerCaps:  overrides,
		Evictions: evictions,
		Stats:     q.statsLocked(),
	}
	return json.Marshal(snapshot)
}

// Restore 用快照重建状态。
func (q *SlowlorisQuota) Restore(data []byte) error {
	var snapshot quotaSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	if snapshot.Stats.Acquired < 0 ||
		snapshot.Stats.Rejected < 0 ||
		snapshot.Stats.Evicted < 0 ||
		snapshot.Stats.Expired < 0 ||
		snapshot.Stats.Released < 0 {
		return ErrInvalidSnapshot
	}

	leases := make(map[string]ConnLease, len(snapshot.Leases))
	for _, lease := range snapshot.Leases {
		if lease.ConnID == "" || lease.Peer == "" ||
			(lease.Stage != "header" && lease.Stage != "body") {
			return ErrInvalidSnapshot
		}
		if _, exists := leases[lease.ConnID]; exists {
			return ErrInvalidSnapshot
		}
		leases[lease.ConnID] = lease
	}

	overrides := make(map[string]int, len(snapshot.PeerCaps))
	for peer, limit := range snapshot.PeerCaps {
		if peer == "" || limit <= 0 {
			return ErrInvalidSnapshot
		}
		overrides[peer] = limit
	}

	evictions := make([]Eviction, len(snapshot.Evictions))
	copy(evictions, snapshot.Evictions)

	q.mu.Lock()
	defer q.mu.Unlock()
	q.cfg = snapshot.Config
	q.now = snapshot.Now
	q.leases = leases
	q.peerCap = overrides
	q.evictions = evictions
	q.acquired = snapshot.Stats.Acquired
	q.rejected = snapshot.Stats.Rejected
	q.evicted = snapshot.Stats.Evicted
	q.expired = snapshot.Stats.Expired
	q.released = snapshot.Stats.Released
	return nil
}

// Stats 返回累计计数。
func (q *SlowlorisQuota) Stats() QuotaStats {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.statsLocked()
}

const snapshotVersion = 1

type quotaSnapshot struct {
	Version   int            `json:"version"`
	Config    QuotaConfig    `json:"config"`
	Now       time.Time      `json:"now"`
	Leases    []ConnLease    `json:"leases"`
	PeerCaps  map[string]int `json:"peer_caps,omitempty"`
	Evictions []Eviction     `json:"evictions,omitempty"`
	Stats     QuotaStats     `json:"stats"`
}

func (q *SlowlorisQuota) initLocked() {
	if q.leases == nil {
		q.leases = make(map[string]ConnLease)
	}
	if q.peerCap == nil {
		q.peerCap = make(map[string]int)
	}
}

func (q *SlowlorisQuota) advanceLocked(now time.Time) error {
	if now.IsZero() {
		return ErrInvalidInput
	}
	if !q.now.IsZero() && now.Before(q.now) {
		return ErrInvalidInput
	}
	q.now = now
	return nil
}

func (q *SlowlorisQuota) peerCountLocked(peer string) int {
	count := 0
	for _, lease := range q.leases {
		if lease.Peer == peer {
			count++
		}
	}
	return count
}

func (q *SlowlorisQuota) evictionCandidateLocked() (string, ConnLease, bool) {
	var candidate ConnLease
	found := false
	for connID, lease := range q.leases {
		if !found ||
			lease.LastSeen.After(candidate.LastSeen) ||
			(lease.LastSeen.Equal(candidate.LastSeen) && connID < candidate.ConnID) {
			candidate = lease
			found = true
		}
	}
	return candidate.ConnID, candidate, found
}

func (q *SlowlorisQuota) expirationLocked(lease ConnLease, now time.Time) (string, bool) {
	if lease.Stage == "header" {
		if !now.Before(lease.AcquiredAt.Add(q.cfg.HeaderTimeout)) {
			return "header-timeout", true
		}
	}
	if !now.Before(lease.AcquiredAt.Add(q.cfg.BodyTimeout)) {
		return "body-timeout", true
	}
	return "", false
}

func (q *SlowlorisQuota) statsLocked() QuotaStats {
	peers := make(map[string]struct{})
	for _, lease := range q.leases {
		peers[lease.Peer] = struct{}{}
	}
	return QuotaStats{
		Active:   len(q.leases),
		Peers:    len(peers),
		Acquired: q.acquired,
		Rejected: q.rejected,
		Evicted:  q.evicted,
		Expired:  q.expired,
		Released: q.released,
	}
}

func sameLease(current, provided ConnLease) bool {
	if provided.Peer != "" && provided.Peer != current.Peer {
		return false
	}
	if !provided.AcquiredAt.IsZero() && !provided.AcquiredAt.Equal(current.AcquiredAt) {
		return false
	}
	return true
}

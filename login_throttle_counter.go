// Package task counts login failures per account, source subnet and device in a
// sliding window, derives exponential backoff lockouts and keeps the three
// dimensions independent of each other.
package task

import (
	"encoding/json"
	"errors"
	"net"
	"sort"
	"sync"
	"time"
)

// Dimension names accepted by the counter.
const (
	DimAccount = "account"
	DimSubnet  = "subnet"
	DimDevice  = "device"
)

// Errors returned by the counter.
var (
	ErrBadKey        = errors.New("failure key is invalid")
	ErrDimensionFull = errors.New("dimension entry limit reached")
	ErrBadSnapshot   = errors.New("snapshot payload is invalid")
)

// FailureKey names the three dimensions one login attempt belongs to.
type FailureKey struct {
	Account string `json:"account"`
	Subnet  string `json:"subnet"`
	Device  string `json:"device"`
}

// ThrottleState is the aggregated view of one failure key.
type ThrottleState struct {
	Key         FailureKey    `json:"key"`
	Account     int           `json:"account"`
	Subnet      int           `json:"subnet"`
	Device      int           `json:"device"`
	Locked      bool          `json:"locked"`
	Level       int           `json:"level"`
	Backoff     time.Duration `json:"backoff"`
	LockedUntil time.Time     `json:"locked_until"`
}

// FailureWindow is one counted entry of a single dimension.
type FailureWindow struct {
	Dimension   string    `json:"dimension"`
	ID          string    `json:"id"`
	Count       int       `json:"count"`
	FirstAt     time.Time `json:"first_at"`
	LastAt      time.Time `json:"last_at"`
	Level       int       `json:"level"`
	Locked      bool      `json:"locked"`
	LockedUntil time.Time `json:"locked_until"`
}

// ThrottleConfig tunes window length, thresholds and dimension capacity.
type ThrottleConfig struct {
	Window           time.Duration `json:"window"`
	Threshold        int           `json:"threshold"`
	BaseBackoff      time.Duration `json:"base_backoff"`
	MaxBackoff       time.Duration `json:"max_backoff"`
	MaxEntriesPerDim int           `json:"max_entries_per_dim"`
}

// LoginThrottleCounter owns the three counting dimensions.
type LoginThrottleCounter struct {
	mu   sync.RWMutex
	cfg  ThrottleConfig
	dims map[string]map[string]*dimensionEntry
}

type dimensionEntry struct {
	id          string
	events      []time.Time
	level       int
	lockedUntil time.Time
}

// NewLoginThrottleCounter builds a counter with the given policy.
func NewLoginThrottleCounter(cfg ThrottleConfig) *LoginThrottleCounter {
	return &LoginThrottleCounter{
		cfg: cfg,
		dims: map[string]map[string]*dimensionEntry{
			DimAccount: {},
			DimSubnet:  {},
			DimDevice:  {},
		},
	}
}

// RecordFailure adds one failure to every dimension of the key.
func (c *LoginThrottleCounter) RecordFailure(key FailureKey, now time.Time) (ThrottleState, error) {
	subnetID, _, err := parseSubnet(key.Subnet)
	if err != nil || key.Account == "" || key.Device == "" {
		return ThrottleState{}, ErrBadKey
	}

	ids := map[string]string{
		DimAccount: key.Account,
		DimSubnet:  subnetID,
		DimDevice:  key.Device,
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.expireEntries(now)
	for _, dim := range []string{DimAccount, DimSubnet, DimDevice} {
		if _, exists := c.dims[dim][ids[dim]]; exists {
			continue
		}
		if len(c.dims[dim]) >= c.cfg.MaxEntriesPerDim {
			return ThrottleState{}, ErrDimensionFull
		}
	}

	for _, dim := range []string{DimAccount, DimSubnet, DimDevice} {
		c.recordEntry(dim, ids[dim], now)
	}
	return c.stateLocked(key, subnetID, now), nil
}

// RecordSuccess clears the account dimension of the key.
func (c *LoginThrottleCounter) RecordSuccess(key FailureKey, now time.Time) error {
	if _, _, err := parseSubnet(key.Subnet); err != nil || key.Account == "" || key.Device == "" {
		return ErrBadKey
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	entry := c.dims[DimAccount][key.Account]
	if entry == nil {
		return nil
	}
	entry.events = nil
	if !now.Before(entry.lockedUntil) {
		delete(c.dims[DimAccount], key.Account)
	}
	return nil
}

// Check reads the current state of a key without changing any count.
func (c *LoginThrottleCounter) Check(key FailureKey, now time.Time) (ThrottleState, error) {
	subnetID, _, err := parseSubnet(key.Subnet)
	if err != nil || key.Account == "" || key.Device == "" {
		return ThrottleState{}, ErrBadKey
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.stateLocked(key, subnetID, now), nil
}

// ResetDimension drops one entry of one dimension and reports how many went away.
func (c *LoginThrottleCounter) ResetDimension(dim, id string) int {
	if !validDimension(dim) {
		return 0
	}
	if dim == DimSubnet {
		canonical, _, err := parseSubnet(id)
		if err != nil {
			return 0
		}
		id = canonical
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.dims[dim][id]; !ok {
		return 0
	}
	delete(c.dims[dim], id)
	return 1
}

// Top lists the busiest entries across all dimensions.
func (c *LoginThrottleCounter) Top(n int) []FailureWindow {
	if n <= 0 {
		return []FailureWindow{}
	}

	c.mu.RLock()
	defer c.mu.RUnlock()

	entries := make([]FailureWindow, 0)
	for _, dim := range []string{DimAccount, DimSubnet, DimDevice} {
		for _, entry := range c.dims[dim] {
			entries = append(entries, entry.window(dim))
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Count != entries[j].Count {
			return entries[i].Count > entries[j].Count
		}
		if entries[i].Dimension != entries[j].Dimension {
			return entries[i].Dimension < entries[j].Dimension
		}
		return entries[i].ID < entries[j].ID
	})
	if n < len(entries) {
		entries = entries[:n]
	}
	return entries
}

// Entry reads one dimension entry.
func (c *LoginThrottleCounter) Entry(dim, id string) (FailureWindow, bool) {
	if !validDimension(dim) {
		return FailureWindow{}, false
	}
	if dim == DimSubnet {
		canonical, _, err := parseSubnet(id)
		if err != nil {
			return FailureWindow{}, false
		}
		id = canonical
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.dims[dim][id]
	if !ok {
		return FailureWindow{}, false
	}
	return entry.window(dim), true
}

// Count reports how many entries a dimension currently holds.
func (c *LoginThrottleCounter) Count(dim string) int {
	if !validDimension(dim) {
		return 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.dims[dim])
}

// LockedUntil reports the lockout deadline that applies to the key.
func (c *LoginThrottleCounter) LockedUntil(key FailureKey, now time.Time) (time.Time, bool) {
	state, err := c.Check(key, now)
	if err != nil || !state.Locked {
		return time.Time{}, false
	}
	return state.LockedUntil, true
}

// Reset drops every entry and reports how many were removed.
func (c *LoginThrottleCounter) Reset(now time.Time) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	removed := 0
	for dim := range c.dims {
		removed += len(c.dims[dim])
		c.dims[dim] = map[string]*dimensionEntry{}
	}
	return removed
}

// Snapshot serialises all dimension entries.
func (c *LoginThrottleCounter) Snapshot() ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	payload := snapshotPayload{
		Version:    1,
		Dimensions: make(map[string][]snapshotEntry, len(c.dims)),
	}
	for dim := range c.dims {
		ids := make([]string, 0, len(c.dims[dim]))
		for id := range c.dims[dim] {
			ids = append(ids, id)
		}
		sort.Strings(ids)

		entries := make([]snapshotEntry, 0, len(ids))
		for _, id := range ids {
			entry := c.dims[dim][id]
			events := append([]time.Time(nil), entry.events...)
			entries = append(entries, snapshotEntry{
				ID:          entry.id,
				Events:      events,
				Level:       entry.level,
				LockedUntil: entry.lockedUntil,
			})
		}
		payload.Dimensions[dim] = entries
	}
	return json.Marshal(payload)
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (c *LoginThrottleCounter) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != 1 || len(payload.Dimensions) != 3 {
		return ErrBadSnapshot
	}

	restored := map[string]map[string]*dimensionEntry{
		DimAccount: {},
		DimSubnet:  {},
		DimDevice:  {},
	}
	for dim := range restored {
		entries, ok := payload.Dimensions[dim]
		if !ok {
			return ErrBadSnapshot
		}
		for _, entry := range entries {
			id := entry.ID
			if id == "" || entry.Level < 0 {
				return ErrBadSnapshot
			}
			if dim == DimSubnet {
				canonical, _, err := parseSubnet(id)
				if err != nil || canonical != id {
					return ErrBadSnapshot
				}
			}
			if _, duplicate := restored[dim][id]; duplicate {
				return ErrBadSnapshot
			}

			events := append([]time.Time(nil), entry.Events...)
			sort.Slice(events, func(i, j int) bool {
				return events[i].Before(events[j])
			})
			restored[dim][id] = &dimensionEntry{
				id:          id,
				events:      events,
				level:       entry.Level,
				lockedUntil: entry.LockedUntil,
			}
		}
	}

	c.mu.Lock()
	c.dims = restored
	c.mu.Unlock()
	return nil
}

type snapshotPayload struct {
	Version    int                        `json:"version"`
	Dimensions map[string][]snapshotEntry `json:"dimensions"`
}

type snapshotEntry struct {
	ID          string      `json:"id"`
	Events      []time.Time `json:"events"`
	Level       int         `json:"level"`
	LockedUntil time.Time   `json:"locked_until"`
}

func validDimension(dim string) bool {
	switch dim {
	case DimAccount, DimSubnet, DimDevice:
		return true
	default:
		return false
	}
}

func parseSubnet(id string) (string, *net.IPNet, error) {
	_, network, err := net.ParseCIDR(id)
	if err != nil {
		return "", nil, err
	}
	return network.String(), network, nil
}

func (c *LoginThrottleCounter) recordEntry(dim, id string, now time.Time) {
	entries := c.dims[dim]
	entry := entries[id]
	if entry == nil {
		entry = &dimensionEntry{id: id}
		entries[id] = entry
	}

	cutoff := now.Add(-c.cfg.Window)
	first := sort.Search(len(entry.events), func(i int) bool {
		return !entry.events[i].Before(cutoff)
	})
	if first > 0 {
		entry.events = append([]time.Time(nil), entry.events[first:]...)
	}

	position := sort.Search(len(entry.events), func(i int) bool {
		return entry.events[i].After(now)
	})
	entry.events = append(entry.events, time.Time{})
	copy(entry.events[position+1:], entry.events[position:])
	entry.events[position] = now

	if entry.level > 0 {
		entry.level++
		if entry.level < 1 {
			entry.level = 1
		}
		until := now.Add(c.backoff(entry.level))
		if until.After(entry.lockedUntil) {
			entry.lockedUntil = until
		}
		return
	}

	if len(entry.events) >= c.cfg.Threshold {
		entry.level = 1
		entry.lockedUntil = now.Add(c.backoff(entry.level))
		return
	}
	entry.level = 0
	entry.lockedUntil = time.Time{}
}

func (c *LoginThrottleCounter) expireEntries(now time.Time) {
	cutoff := now.Add(-c.cfg.Window)
	for _, entries := range c.dims {
		for id, entry := range entries {
			first := sort.Search(len(entry.events), func(i int) bool {
				return !entry.events[i].Before(cutoff)
			})
			if first > 0 {
				entry.events = append([]time.Time(nil), entry.events[first:]...)
			}
			if len(entry.events) == 0 && !now.Before(entry.lockedUntil) {
				delete(entries, id)
			}
		}
	}
}

func (c *LoginThrottleCounter) backoff(level int) time.Duration {
	if level <= 0 || c.cfg.BaseBackoff <= 0 {
		return 0
	}
	backoff := c.cfg.BaseBackoff
	if c.cfg.MaxBackoff > 0 && backoff > c.cfg.MaxBackoff {
		return c.cfg.MaxBackoff
	}
	const maxDuration = time.Duration(1<<63 - 1)
	for i := 1; i < level; i++ {
		if c.cfg.MaxBackoff > 0 && backoff >= c.cfg.MaxBackoff/2 {
			return c.cfg.MaxBackoff
		}
		if backoff > maxDuration/2 {
			return maxDuration
		}
		backoff *= 2
	}
	if c.cfg.MaxBackoff > 0 && backoff > c.cfg.MaxBackoff {
		return c.cfg.MaxBackoff
	}
	return backoff
}

func (c *LoginThrottleCounter) stateLocked(key FailureKey, subnetID string, now time.Time) ThrottleState {
	account := c.dims[DimAccount][key.Account]
	subnet := c.dims[DimSubnet][subnetID]
	if subnet == nil {
		subnet = c.enclosingSubnet(subnetID)
	}
	device := c.dims[DimDevice][key.Device]

	state := ThrottleState{
		Key:     key,
		Account: c.windowCount(account, now),
		Subnet:  c.windowCount(subnet, now),
		Device:  c.windowCount(device, now),
	}
	c.applyStrictestLock(&state, now, account, subnet, device)
	return state
}

func (c *LoginThrottleCounter) windowCount(entry *dimensionEntry, now time.Time) int {
	if entry == nil {
		return 0
	}
	cutoff := now.Add(-c.cfg.Window)
	first := sort.Search(len(entry.events), func(i int) bool {
		return !entry.events[i].Before(cutoff)
	})
	return len(entry.events) - first
}

func (c *LoginThrottleCounter) enclosingSubnet(id string) *dimensionEntry {
	_, query, err := net.ParseCIDR(id)
	if err != nil {
		return nil
	}
	queryBits, _ := query.Mask.Size()

	var best *dimensionEntry
	bestBits := -1
	for _, entry := range c.dims[DimSubnet] {
		_, candidate, err := net.ParseCIDR(entry.id)
		if err != nil || !candidate.Contains(query.IP) {
			continue
		}
		candidateBits, _ := candidate.Mask.Size()
		if candidateBits > queryBits {
			continue
		}
		if candidateBits > bestBits ||
			(candidateBits == bestBits && (best == nil || entry.id < best.id)) {
			best = entry
			bestBits = candidateBits
		}
	}
	return best
}

func (c *LoginThrottleCounter) applyStrictestLock(state *ThrottleState, now time.Time, entries ...*dimensionEntry) {
	var strictest *dimensionEntry
	for _, entry := range entries {
		if entry == nil || !now.Before(entry.lockedUntil) {
			continue
		}
		if strictest == nil ||
			entry.level > strictest.level ||
			(entry.level == strictest.level && entry.lockedUntil.After(strictest.lockedUntil)) {
			strictest = entry
		}
	}
	if strictest == nil {
		return
	}
	state.Locked = true
	state.Level = strictest.level
	state.Backoff = c.backoff(strictest.level)
	state.LockedUntil = strictest.lockedUntil
}

func (e *dimensionEntry) window(dim string) FailureWindow {
	result := FailureWindow{
		Dimension:   dim,
		ID:          e.id,
		Count:       len(e.events),
		Level:       e.level,
		Locked:      !e.lockedUntil.IsZero(),
		LockedUntil: e.lockedUntil,
	}
	if len(e.events) > 0 {
		result.FirstAt = e.events[0]
		result.LastAt = e.events[len(e.events)-1]
	}
	return result
}

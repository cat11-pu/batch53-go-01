// Package task decides whether a recursive DNS answer may enter the cache,
// enforcing bailiwick ownership, 0x20 case echo and per zone capacity.
package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors returned by the guard.
var (
	ErrBadLimits      = errors.New("bailiwick limits are invalid")
	ErrBadMsg         = errors.New("dns message is invalid")
	ErrBadAdmission   = errors.New("cache admission is invalid")
	ErrBailiwick      = errors.New("record is outside the bailiwick")
	ErrCaseEcho       = errors.New("0x20 case echo does not match")
	ErrTTLExceeded    = errors.New("ttl exceeds the configured maximum")
	ErrZoneLimit      = errors.New("zone cache limit is reached")
	ErrStaleAdmission = errors.New("cache admission generation is stale")
	ErrBadStats       = errors.New("guard statistics are invalid")
)

// Question is the query a resolver sent upstream.
type Question struct {
	Name string `json:"name"`
	Type uint16 `json:"type"`
}

// RR is one resource record of an upstream answer.
type RR struct {
	Name string `json:"name"`
	Type uint16 `json:"type"`
	TTL  uint32 `json:"ttl"`
	Data string `json:"data"`
}

// Msg is the upstream response under inspection.
type Msg struct {
	Question   Question `json:"question"`
	Answer     []RR     `json:"answer"`
	Authority  []RR     `json:"authority"`
	Additional []RR     `json:"additional"`
	CaseEcho   string   `json:"case_echo"`
}

// RejectCode names one rejection reason.
type RejectCode string

// Rejection reasons counted by the guard.
const (
	RejectBailiwick  RejectCode = "bailiwick"
	RejectCaseEcho   RejectCode = "case_echo"
	RejectMalformed  RejectCode = "malformed"
	RejectCapacity   RejectCode = "capacity"
	RejectTTL        RejectCode = "ttl"
	RejectGeneration RejectCode = "generation"
)

// BailiwickLimits is the static admission policy.
type BailiwickLimits struct {
	MaxPerZone int
	MaxTTL     uint32
	MinTTL     uint32
	CaseEcho   bool
}

// CacheAdmission is one accepted answer ready for the cache.
type CacheAdmission struct {
	Name       string `json:"name"`
	Type       uint16 `json:"type"`
	Zone       string `json:"zone"`
	TTL        uint32 `json:"ttl"`
	Records    []RR   `json:"records"`
	Generation uint64 `json:"generation"`
	Protected  bool   `json:"protected"`
}

// GuardStats is the full exported state of the guard.
type GuardStats struct {
	Entries    []CacheAdmission `json:"entries"`
	Rejected   map[string]int64 `json:"rejected"`
	Generation uint64           `json:"generation"`
}

// Guard decides cache admission for one recursive resolver.
type Guard struct {
	cfg        BailiwickLimits
	mu         sync.RWMutex
	entries    map[entryKey]*cacheEntry
	rejected   map[string]int64
	generation uint64
	seq        uint64
}

// entryKey identifies one cached admission by normalized name and type.
type entryKey struct {
	name string
	typ  uint16
}

// cacheEntry is one stored admission with eviction metadata.
type cacheEntry struct {
	adm        CacheAdmission
	zone       string
	admittedAt time.Time
	seq        uint64
}

// NewGuard builds a guard over the given limits.
func NewGuard(cfg BailiwickLimits) *Guard {
	return &Guard{
		cfg:      cfg,
		entries:  make(map[entryKey]*cacheEntry),
		rejected: make(map[string]int64),
	}
}

// valid reports whether the configured limits are usable.
func (l BailiwickLimits) valid() bool {
	return l.MaxPerZone >= 1 && l.MaxTTL > 0 && l.MinTTL <= l.MaxTTL
}

// normalizeName canonicalises a DNS name for comparison and storage.
func normalizeName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.TrimRight(name, ".")
	return strings.ToLower(name)
}

// inBailiwick reports whether name equals zone or sits below it.
func inBailiwick(name, zone string) bool {
	if zone == "" {
		return true
	}
	return name == zone || strings.HasSuffix(name, "."+zone)
}

// cnameType is the DNS type code for CNAME records.
const cnameType = 5

// zoneCut computes the most specific authority zone covering qname.
func zoneCut(qname string, authority []RR) string {
	zone := qname
	found := false
	for _, rr := range authority {
		name := normalizeName(rr.Name)
		if name == "" {
			continue
		}
		if inBailiwick(qname, name) && (!found || len(name) > len(zone)) {
			zone = name
			found = true
		}
	}
	return zone
}

// Check inspects an upstream answer and builds a cache admission.
func (g *Guard) Check(query Question, resp *Msg) (CacheAdmission, error) {
	if !g.cfg.valid() {
		return CacheAdmission{}, ErrBadLimits
	}
	if resp == nil {
		return CacheAdmission{}, ErrBadMsg
	}
	if normalizeName(resp.Question.Name) != normalizeName(query.Name) ||
		resp.Question.Type != query.Type {
		return CacheAdmission{}, ErrBadMsg
	}
	if len(resp.Answer) == 0 {
		return CacheAdmission{}, ErrBadMsg
	}
	if g.cfg.CaseEcho && resp.CaseEcho != query.Name {
		return CacheAdmission{}, ErrCaseEcho
	}

	qname := normalizeName(query.Name)
	zone := zoneCut(qname, resp.Authority)

	checkRecord := func(rr RR) error {
		if !inBailiwick(normalizeName(rr.Name), zone) {
			return ErrBailiwick
		}
		if rr.Type == cnameType && !inBailiwick(normalizeName(rr.Data), zone) {
			return ErrBailiwick
		}
		if rr.TTL > g.cfg.MaxTTL {
			return ErrTTLExceeded
		}
		return nil
	}

	records := make([]RR, 0, len(resp.Answer))
	var ttl uint32
	for i, rr := range resp.Answer {
		if err := checkRecord(rr); err != nil {
			return CacheAdmission{}, err
		}
		if rr.TTL < g.cfg.MinTTL {
			rr.TTL = g.cfg.MinTTL
		}
		if i == 0 || rr.TTL < ttl {
			ttl = rr.TTL
		}
		rr.Name = normalizeName(rr.Name)
		records = append(records, rr)
	}
	for _, rr := range resp.Authority {
		if err := checkRecord(rr); err != nil {
			return CacheAdmission{}, err
		}
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].Name != records[j].Name {
			return records[i].Name < records[j].Name
		}
		return records[i].Type < records[j].Type
	})

	g.mu.RLock()
	generation := g.generation
	g.mu.RUnlock()

	return CacheAdmission{
		Name:       qname,
		Type:       query.Type,
		Zone:       qname,
		TTL:        ttl,
		Records:    records,
		Generation: generation,
	}, nil
}

// Admit stores one admission, honouring generation and zone capacity.
func (g *Guard) Admit(adm CacheAdmission, now time.Time) error {
	if !g.cfg.valid() {
		return ErrBadLimits
	}
	name := normalizeName(adm.Name)
	if name == "" || len(adm.Records) == 0 {
		return ErrBadAdmission
	}
	zone := normalizeName(adm.Zone)
	if zone == "" {
		zone = name
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if adm.Generation != g.generation {
		return ErrStaleAdmission
	}

	key := entryKey{name: name, typ: adm.Type}
	adm.Name = name
	adm.Zone = zone
	if existing, ok := g.entries[key]; ok {
		existing.adm = adm
		existing.zone = zone
		existing.admittedAt = now
		g.seq++
		existing.seq = g.seq
		return nil
	}

	count := 0
	var oldestKey entryKey
	var oldest *cacheEntry
	for k, e := range g.entries {
		if e.zone != zone {
			continue
		}
		count++
		if e.adm.Protected {
			continue
		}
		if oldest == nil || e.admittedAt.Before(oldest.admittedAt) ||
			(e.admittedAt.Equal(oldest.admittedAt) && e.seq < oldest.seq) {
			oldest, oldestKey = e, k
		}
	}
	if count >= g.cfg.MaxPerZone {
		if oldest == nil {
			return ErrZoneLimit
		}
		delete(g.entries, oldestKey)
	}

	g.seq++
	g.entries[key] = &cacheEntry{adm: adm, zone: zone, admittedAt: now, seq: g.seq}
	return nil
}

// Reject counts one rejection reason and returns the new count.
func (g *Guard) Reject(reason RejectCode) int64 {
	if reason == "" {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.rejected[string(reason)]++
	return g.rejected[string(reason)]
}

// Purge drops every cached name inside a zone and returns the count.
func (g *Guard) Purge(zone string) int {
	zone = normalizeName(zone)
	g.mu.Lock()
	defer g.mu.Unlock()
	removed := 0
	for k := range g.entries {
		if inBailiwick(k.name, zone) {
			delete(g.entries, k)
			removed++
		}
	}
	g.generation++
	return removed
}

// Lookup reads one cached admission.
func (g *Guard) Lookup(name string, typ uint16) (CacheAdmission, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	e, ok := g.entries[entryKey{name: normalizeName(name), typ: typ}]
	if !ok {
		return CacheAdmission{}, false
	}
	adm := e.adm
	adm.Records = append([]RR(nil), adm.Records...)
	return adm, true
}

// Size reports how many entries are cached.
func (g *Guard) Size() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.entries)
}

// Zones lists the cached zones in ascending order.
func (g *Guard) Zones() []string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	seen := make(map[string]struct{})
	zones := make([]string, 0, len(g.entries))
	for _, e := range g.entries {
		if _, ok := seen[e.zone]; ok {
			continue
		}
		seen[e.zone] = struct{}{}
		zones = append(zones, e.zone)
	}
	sort.Strings(zones)
	return zones
}

// Generation reports the current invalidation generation.
func (g *Guard) Generation() uint64 {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.generation
}

// Snapshot serialises the cache and the rejection counters.
func (g *Guard) Snapshot() (GuardStats, error) {
	if !g.cfg.valid() {
		return GuardStats{}, ErrBadLimits
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	stats := GuardStats{
		Entries:    make([]CacheAdmission, 0, len(g.entries)),
		Rejected:   make(map[string]int64, len(g.rejected)),
		Generation: g.generation,
	}
	for _, e := range g.entries {
		adm := e.adm
		adm.Records = append([]RR(nil), adm.Records...)
		stats.Entries = append(stats.Entries, adm)
	}
	sort.Slice(stats.Entries, func(i, j int) bool {
		if stats.Entries[i].Name != stats.Entries[j].Name {
			return stats.Entries[i].Name < stats.Entries[j].Name
		}
		return stats.Entries[i].Type < stats.Entries[j].Type
	})
	for reason, count := range g.rejected {
		stats.Rejected[reason] = count
	}
	return stats, nil
}

// Restore replaces the whole guard state with a snapshot, all or nothing.
func (g *Guard) Restore(stats GuardStats) error {
	entries := make(map[entryKey]*cacheEntry, len(stats.Entries))
	now := time.Now()
	seq := uint64(0)
	for _, adm := range stats.Entries {
		name := normalizeName(adm.Name)
		if name == "" || len(adm.Records) == 0 {
			return ErrBadStats
		}
		key := entryKey{name: name, typ: adm.Type}
		if _, dup := entries[key]; dup {
			return ErrBadStats
		}
		zone := normalizeName(adm.Zone)
		if zone == "" {
			zone = name
		}
		adm.Name = name
		adm.Zone = zone
		adm.Records = append([]RR(nil), adm.Records...)
		seq++
		entries[key] = &cacheEntry{adm: adm, zone: zone, admittedAt: now, seq: seq}
	}
	rejected := make(map[string]int64, len(stats.Rejected))
	for reason, count := range stats.Rejected {
		rejected[reason] = count
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.entries = entries
	g.rejected = rejected
	g.generation = stats.Generation
	g.seq = seq
	return nil
}

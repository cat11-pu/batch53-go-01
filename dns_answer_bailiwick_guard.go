// Package task decides whether a recursive DNS answer may enter the cache,
// enforcing bailiwick ownership, 0x20 case echo and per zone capacity.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that still has to be written.
var errNotImplemented = errors.New("not implemented")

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
	cfg BailiwickLimits
}

// NewGuard builds a guard over the given limits.
func NewGuard(cfg BailiwickLimits) *Guard {
	return &Guard{cfg: cfg}
}

// Check inspects an upstream answer and builds a cache admission.
func (g *Guard) Check(query Question, resp *Msg) (CacheAdmission, error) {
	return CacheAdmission{}, errNotImplemented
}

// Admit stores one admission, honouring generation and zone capacity.
func (g *Guard) Admit(adm CacheAdmission, now time.Time) error {
	return errNotImplemented
}

// Reject counts one rejection reason and returns the new count.
func (g *Guard) Reject(reason RejectCode) int64 {
	return 0
}

// Purge drops every cached name inside a zone and returns the count.
func (g *Guard) Purge(zone string) int {
	return 0
}

// Lookup reads one cached admission.
func (g *Guard) Lookup(name string, typ uint16) (CacheAdmission, bool) {
	return CacheAdmission{}, false
}

// Size reports how many entries are cached.
func (g *Guard) Size() int {
	return 0
}

// Zones lists the cached zones in ascending order.
func (g *Guard) Zones() []string {
	return nil
}

// Generation reports the current invalidation generation.
func (g *Guard) Generation() uint64 {
	return 0
}

// Snapshot serialises the cache and the rejection counters.
func (g *Guard) Snapshot() (GuardStats, error) {
	return GuardStats{}, errNotImplemented
}

// Restore replaces the whole guard state with a snapshot, all or nothing.
func (g *Guard) Restore(stats GuardStats) error {
	return errNotImplemented
}

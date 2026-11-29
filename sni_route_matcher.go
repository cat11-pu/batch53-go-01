// Package task routes TLS handshakes to origin backends by the SNI carried in
// the ClientHello, with exact, wildcard and default precedence.
package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Errors reported by RouteTarget.
var (
	ErrBadPattern      = errors.New("route pattern is invalid")
	ErrPatternConflict = errors.New("route pattern is bound to another backend")
	ErrTooManyRules    = errors.New("route table is full")
	ErrBadTarget       = errors.New("backend target is invalid")
	ErrBadSnapshot     = errors.New("route snapshot is invalid")
)

// Backend is one origin that terminates matching handshakes.
type Backend struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	TLS13   bool   `json:"tls13"`
}

// RouteRule binds one pattern to one backend.
type RouteRule struct {
	Pattern string  `json:"pattern"`
	Target  Backend `json:"target"`
}

// RouteLimits configures one route table.
type RouteLimits struct {
	MaxRules      int `json:"max_rules"`
	MaxLabels     int `json:"max_labels"`
	MaxPatternLen int `json:"max_pattern_len"`
}

type routeEntry struct {
	pattern  string
	target   Backend
	labels   []string
	wildcard bool
}

type routeTable struct {
	byKey     map[string]routeEntry
	wildcards []routeEntry
	count     int
}

// RouteTarget is the SNI routing table shared by the TLS front ends.
type RouteTarget struct {
	cfg RouteLimits

	mu     sync.RWMutex
	table  routeTable
	def    Backend
	hasDef bool
}

// Matcher is the exported name RouteTarget is published under.
type Matcher = RouteTarget

// NewMatcher builds an empty route table with the given limits.
func NewMatcher(cfg RouteLimits) *Matcher {
	return &RouteTarget{
		cfg: cfg,
		table: routeTable{
			byKey: make(map[string]routeEntry),
		},
	}
}

// AddRule binds one pattern to a backend.
func (m *RouteTarget) AddRule(pattern string, target Backend) error {
	if !validBackend(target) {
		return ErrBadTarget
	}
	labels, wildcard, err := m.parsePattern(pattern)
	if err != nil {
		return err
	}

	key := strings.ToLower(pattern)
	m.mu.Lock()
	defer m.mu.Unlock()

	if existing, ok := m.table.byKey[key]; ok {
		if existing.target == target {
			return nil
		}
		return ErrPatternConflict
	}
	if m.table.count >= m.cfg.MaxRules {
		return ErrTooManyRules
	}

	m.ensureTableLocked()
	entry := routeEntry{
		pattern:  pattern,
		target:   target,
		labels:   labels,
		wildcard: wildcard,
	}
	m.table.byKey[key] = entry
	m.table.count++
	if wildcard {
		m.insertWildcardLocked(entry)
	}
	return nil
}

// Remove deletes one pattern and reports whether it existed.
func (m *RouteTarget) Remove(pattern string) bool {
	key := strings.ToLower(pattern)

	m.mu.Lock()
	defer m.mu.Unlock()

	entry, ok := m.table.byKey[key]
	if !ok {
		return false
	}
	delete(m.table.byKey, key)
	m.table.count--
	if entry.wildcard {
		m.rebuildWildcardsLocked()
	}
	return true
}

// Match resolves the SNI of a handshake to a backend.
func (m *RouteTarget) Match(sni string) (Backend, bool) {
	name, ok := normalizeSNI(sni)
	if !ok {
		return Backend{}, false
	}
	labels := strings.Split(name, ".")

	m.mu.RLock()
	defer m.mu.RUnlock()

	if entry, ok := m.table.byKey[name]; ok {
		return entry.target, true
	}

	for _, entry := range m.table.wildcards {
		if len(entry.labels) != len(labels) {
			continue
		}
		if wildcardMatches(entry.labels, labels) {
			return entry.target, true
		}
	}

	if m.hasDef {
		return m.def, true
	}
	return Backend{}, false
}

// Lookup reads the backend bound to one stored pattern.
func (m *RouteTarget) Lookup(pattern string) (Backend, bool) {
	key := strings.ToLower(pattern)

	m.mu.RLock()
	defer m.mu.RUnlock()

	entry, ok := m.table.byKey[key]
	if !ok {
		return Backend{}, false
	}
	return entry.target, true
}

// SetDefault installs the backend used when no pattern matches.
func (m *RouteTarget) SetDefault(target Backend) error {
	if !validBackend(target) {
		return ErrBadTarget
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.def = target
	m.hasDef = true
	return nil
}

// Default reads the current default backend.
func (m *RouteTarget) Default() (Backend, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if !m.hasDef {
		return Backend{}, false
	}
	return m.def, true
}

// Reload replaces the whole rule set with the given rules.
func (m *RouteTarget) Reload(rules []RouteRule) error {
	next, err := m.buildTable(rules)
	if err != nil {
		return err
	}

	m.mu.Lock()
	m.table = next
	m.mu.Unlock()
	return nil
}

// Rules lists the stored rules in pattern order.
func (m *RouteTarget) Rules() []RouteRule {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snapshotLocked()
}

// Len reports how many rules are stored.
func (m *RouteTarget) Len() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.table.count
}

// Wildcards reports how many stored rules use a wildcard label.
func (m *RouteTarget) Wildcards() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.table.wildcards)
}

// Snapshot copies the rule set.
func (m *RouteTarget) Snapshot() ([]RouteRule, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snapshotLocked(), nil
}

// Restore replaces the rule set with a snapshot, all or nothing.
func (m *RouteTarget) Restore(rules []RouteRule) error {
	next, err := m.buildTable(rules)
	if err != nil {
		return ErrBadSnapshot
	}

	m.mu.Lock()
	m.table = next
	m.mu.Unlock()
	return nil
}

func validBackend(target Backend) bool {
	return target.ID != "" && target.Address != ""
}

func (m *RouteTarget) parsePattern(pattern string) ([]string, bool, error) {
	if pattern == "" || len(pattern) > m.cfg.MaxPatternLen {
		return nil, false, ErrBadPattern
	}
	if strings.HasPrefix(pattern, ".") || strings.HasSuffix(pattern, ".") {
		return nil, false, ErrBadPattern
	}

	labels := strings.Split(pattern, ".")
	if len(labels) > m.cfg.MaxLabels {
		return nil, false, ErrBadPattern
	}

	wildcard := false
	for i, label := range labels {
		if label == "" {
			return nil, false, ErrBadPattern
		}
		if strings.Contains(label, "*") {
			if label != "*" || i != 0 || wildcard {
				return nil, false, ErrBadPattern
			}
			wildcard = true
		}
	}

	lowered := make([]string, len(labels))
	for i, label := range labels {
		lowered[i] = strings.ToLower(label)
	}
	return lowered, wildcard, nil
}

func normalizeSNI(sni string) (string, bool) {
	if sni == "" {
		return "", false
	}
	for _, r := range sni {
		if unicode.IsSpace(r) || r == '/' {
			return "", false
		}
	}

	name := strings.ToLower(strings.TrimSuffix(sni, "."))
	if name == "" ||
		strings.HasPrefix(name, ".") ||
		strings.HasSuffix(name, ".") ||
		strings.Contains(name, "..") {
		return "", false
	}
	return name, true
}

func wildcardMatches(patternLabels, sniLabels []string) bool {
	for i := 1; i < len(patternLabels); i++ {
		if patternLabels[i] != sniLabels[i] {
			return false
		}
	}
	return true
}

func (m *RouteTarget) ensureTableLocked() {
	if m.table.byKey == nil {
		m.table.byKey = make(map[string]routeEntry)
	}
}

func (m *RouteTarget) insertWildcardLocked(entry routeEntry) {
	at := sort.Search(len(m.table.wildcards), func(i int) bool {
		cur := m.table.wildcards[i]
		if len(cur.labels) != len(entry.labels) {
			return len(cur.labels) < len(entry.labels)
		}
		return cur.pattern > entry.pattern
	})
	m.table.wildcards = append(m.table.wildcards, routeEntry{})
	copy(m.table.wildcards[at+1:], m.table.wildcards[at:])
	m.table.wildcards[at] = entry
}

func (m *RouteTarget) rebuildWildcardsLocked() {
	wildcards := make([]routeEntry, 0, len(m.table.wildcards))
	for _, entry := range m.table.byKey {
		if entry.wildcard {
			wildcards = append(wildcards, entry)
		}
	}
	sort.Slice(wildcards, func(i, j int) bool {
		if len(wildcards[i].labels) != len(wildcards[j].labels) {
			return len(wildcards[i].labels) > len(wildcards[j].labels)
		}
		return wildcards[i].pattern < wildcards[j].pattern
	})
	m.table.wildcards = wildcards
}

func (m *RouteTarget) snapshotLocked() []RouteRule {
	rules := make([]RouteRule, 0, len(m.table.byKey))
	for _, entry := range m.table.byKey {
		rules = append(rules, RouteRule{Pattern: entry.pattern, Target: entry.target})
	}
	sort.Slice(rules, func(i, j int) bool {
		return rules[i].Pattern < rules[j].Pattern
	})
	return rules
}

func (m *RouteTarget) buildTable(rules []RouteRule) (routeTable, error) {
	if len(rules) > m.cfg.MaxRules {
		return routeTable{}, ErrTooManyRules
	}

	table := routeTable{byKey: make(map[string]routeEntry, len(rules))}
	for _, rule := range rules {
		if !validBackend(rule.Target) {
			return routeTable{}, ErrBadTarget
		}
		labels, wildcard, err := m.parsePattern(rule.Pattern)
		if err != nil {
			return routeTable{}, err
		}
		key := strings.ToLower(rule.Pattern)
		if _, exists := table.byKey[key]; exists {
			return routeTable{}, ErrPatternConflict
		}
		entry := routeEntry{
			pattern:  rule.Pattern,
			target:   rule.Target,
			labels:   labels,
			wildcard: wildcard,
		}
		table.byKey[key] = entry
		table.count++
		if wildcard {
			table.wildcards = append(table.wildcards, entry)
		}
	}

	sort.Slice(table.wildcards, func(i, j int) bool {
		if len(table.wildcards[i].labels) != len(table.wildcards[j].labels) {
			return len(table.wildcards[i].labels) > len(table.wildcards[j].labels)
		}
		return table.wildcards[i].pattern < table.wildcards[j].pattern
	})
	return table, nil
}

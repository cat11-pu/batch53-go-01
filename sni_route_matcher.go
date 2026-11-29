// Package task routes TLS handshakes to origin backends by the SNI carried in
// the ClientHello, with exact, wildcard and default precedence.
package task

import "errors"

// errNotImplemented marks behaviour that is still missing.
var errNotImplemented = errors.New("not implemented")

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

// RouteTarget is the SNI routing table shared by the TLS front ends.
type RouteTarget struct {
	cfg RouteLimits
}

// Matcher is the exported name RouteTarget is published under.
type Matcher = RouteTarget

// NewMatcher builds an empty route table with the given limits.
func NewMatcher(cfg RouteLimits) *Matcher {
	return &RouteTarget{cfg: cfg}
}

// AddRule binds one pattern to a backend.
func (m *RouteTarget) AddRule(pattern string, target Backend) error {
	return errNotImplemented
}

// Remove deletes one pattern and reports whether it existed.
func (m *RouteTarget) Remove(pattern string) bool {
	return false
}

// Match resolves the SNI of a handshake to a backend.
func (m *RouteTarget) Match(sni string) (Backend, bool) {
	return Backend{}, false
}

// Lookup reads the backend bound to one stored pattern.
func (m *RouteTarget) Lookup(pattern string) (Backend, bool) {
	return Backend{}, false
}

// SetDefault installs the backend used when no pattern matches.
func (m *RouteTarget) SetDefault(target Backend) error {
	return errNotImplemented
}

// Default reads the current default backend.
func (m *RouteTarget) Default() (Backend, bool) {
	return Backend{}, false
}

// Reload replaces the whole rule set with the given rules.
func (m *RouteTarget) Reload(rules []RouteRule) error {
	return errNotImplemented
}

// Rules lists the stored rules in pattern order.
func (m *RouteTarget) Rules() []RouteRule {
	return nil
}

// Len reports how many rules are stored.
func (m *RouteTarget) Len() int {
	return 0
}

// Wildcards reports how many stored rules use a wildcard label.
func (m *RouteTarget) Wildcards() int {
	return 0
}

// Snapshot copies the rule set.
func (m *RouteTarget) Snapshot() ([]RouteRule, error) {
	return nil, errNotImplemented
}

// Restore replaces the rule set with a snapshot, all or nothing.
func (m *RouteTarget) Restore(rules []RouteRule) error {
	return errNotImplemented
}

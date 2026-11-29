package task

import (
	"crypto/x509"
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrEmptyChain    = errors.New("empty certificate chain")
	ErrInvalidHello  = errors.New("invalid client hello")
	ErrUnknownTenant = errors.New("unknown tenant")
	ErrEmptyAnchors  = errors.New("empty anchor set")
	ErrAnchorLimit   = errors.New("anchor limit exceeded")
	ErrStateInvalid  = errors.New("invalid engine state")
)

// Grade classifies the outcome of a peer evaluation.
type Grade int

const (
	GradeOK Grade = iota
	GradeExpired
	GradeRevoked
	GradeUnknownCA
	GradeNameMismatch
	GradeChainBroken
)

// String returns the canonical name of the grade.
func (g Grade) String() string { return "" }

// CertRef identifies one trusted anchor.
type CertRef struct {
	Subject     string
	Fingerprint string
}

// PolicyConfig carries the limits and clock of the engine.
type PolicyConfig struct {
	MaxAnchorsPerTenant int
	MaxCacheEntries     int
	MaxChainLen         int
	ClockSkew           time.Duration
	Now                 func() time.Time
}

// Option adjusts a PolicyConfig at construction time.
type Option func(*PolicyConfig)

// WithMaxAnchorsPerTenant sets the per-tenant anchor limit.
func WithMaxAnchorsPerTenant(n int) Option { return func(*PolicyConfig) {} }

// WithMaxCacheEntries sets the handshake cache limit.
func WithMaxCacheEntries(n int) Option { return func(*PolicyConfig) {} }

// WithClock replaces the clock used for expiry checks.
func WithClock(now func() time.Time) Option { return func(*PolicyConfig) {} }

// ClientHello is the client-supplied part of the handshake.
type ClientHello struct {
	Tenant          string
	ServerName      string
	PeerFingerprint string
	Attempt         int
}

// Verdict is the admission decision for one handshake.
type Verdict struct {
	Allowed bool
	Grade   Grade
	Reason  string
	Cached  bool
}

// TenantAnchors is one tenant entry in a snapshot.
type TenantAnchors struct {
	Tenant  string
	Anchors []CertRef
}

// Revocation is one revoked serial in a snapshot.
type Revocation struct {
	Serial string
	At     time.Time
}

// CacheEntry is one cached handshake conclusion in a snapshot.
type CacheEntry struct {
	Key     string
	Allowed bool
	Grade   Grade
}

// EngineStats counts handshake activity.
type EngineStats struct {
	Handshakes  uint64
	CacheHits   uint64
	Deduped     uint64
	Evictions   uint64
	Revocations int
}

// State is the recoverable state of a PeerPolicy.
type State struct {
	Tenants []TenantAnchors
	Revoked []Revocation
	Cache   []CacheEntry
	Stats   EngineStats
}

// PeerPolicy evaluates client certificates during the handshake.
type PeerPolicy struct {
	cfg PolicyConfig
}

// NewEngine builds a PeerPolicy with the given policy.
func NewEngine(policy PolicyConfig, opts ...Option) *PeerPolicy { return &PeerPolicy{cfg: policy} }

// Fingerprint returns the stable fingerprint of a certificate.
func Fingerprint(cert *x509.Certificate) string { return "" }

// BindTenant registers the trusted anchors of a tenant.
func (e *PeerPolicy) BindTenant(tenant string, anchors []CertRef) error { return errNotImplemented }

// AnchorCount reports how many anchors a tenant has.
func (e *PeerPolicy) AnchorCount(tenant string) int { return 0 }

// Anchors returns a copy of the tenant anchors.
func (e *PeerPolicy) Anchors(tenant string) []CertRef { return nil }

// Revoke marks a serial as revoked and reports whether it was new.
func (e *PeerPolicy) Revoke(serial string, at time.Time) bool { return false }

// IsRevoked reports whether a serial was revoked at the given time.
func (e *PeerPolicy) IsRevoked(serial string, at time.Time) bool { return false }

// Evaluate runs the policy for one handshake.
func (e *PeerPolicy) Evaluate(hello *ClientHello, chain []*x509.Certificate) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// Stats returns a copy of the counters.
func (e *PeerPolicy) Stats() EngineStats { return EngineStats{} }

// Snapshot captures tenants, revocations, cache and counters.
func (e *PeerPolicy) Snapshot() (State, error) { return State{}, errNotImplemented }

// Restore loads a previously captured state.
func (e *PeerPolicy) Restore(st State) error { return errNotImplemented }

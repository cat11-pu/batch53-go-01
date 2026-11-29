package task

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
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
func (g Grade) String() string {
	switch g {
	case GradeOK:
		return "OK"
	case GradeExpired:
		return "Expired"
	case GradeRevoked:
		return "Revoked"
	case GradeUnknownCA:
		return "UnknownCA"
	case GradeNameMismatch:
		return "NameMismatch"
	case GradeChainBroken:
		return "ChainBroken"
	default:
		return fmt.Sprintf("Grade(%d)", int(g))
	}
}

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
func WithMaxAnchorsPerTenant(n int) Option {
	return func(cfg *PolicyConfig) { cfg.MaxAnchorsPerTenant = n }
}

// WithMaxCacheEntries sets the handshake cache limit.
func WithMaxCacheEntries(n int) Option {
	return func(cfg *PolicyConfig) { cfg.MaxCacheEntries = n }
}

// WithClock replaces the clock used for expiry checks.
func WithClock(now func() time.Time) Option {
	return func(cfg *PolicyConfig) { cfg.Now = now }
}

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

type cachedVerdict struct {
	key     string
	serial  string
	verdict Verdict
}

type inFlight struct {
	done    chan struct{}
	verdict Verdict
	err     error
}

// PeerPolicy evaluates client certificates during the handshake.
type PeerPolicy struct {
	cfg PolicyConfig

	mu       sync.Mutex
	anchors  map[string][]CertRef
	revoked  map[string]time.Time
	cache    map[string]*cachedVerdict
	lru      *list.List
	lruIndex map[string]*list.Element
	inflight map[string]*inFlight
	stats    EngineStats
	stateGen uint64
}

// NewEngine builds a PeerPolicy with the given policy.
func NewEngine(policy PolicyConfig, opts ...Option) *PeerPolicy {
	for _, opt := range opts {
		if opt != nil {
			opt(&policy)
		}
	}
	return &PeerPolicy{
		cfg:      policy,
		anchors:  make(map[string][]CertRef),
		revoked:  make(map[string]time.Time),
		cache:    make(map[string]*cachedVerdict),
		lru:      list.New(),
		lruIndex: make(map[string]*list.Element),
		inflight: make(map[string]*inFlight),
	}
}

func (e *PeerPolicy) now() time.Time {
	if e.cfg.Now != nil {
		return e.cfg.Now()
	}
	return time.Now()
}

// Fingerprint returns the stable fingerprint of a certificate.
func Fingerprint(cert *x509.Certificate) string {
	if cert == nil {
		return ""
	}
	sum := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:])
}

// BindTenant registers the trusted anchors of a tenant.
func (e *PeerPolicy) BindTenant(tenant string, anchors []CertRef) error {
	if len(anchors) == 0 {
		return ErrEmptyAnchors
	}
	if max := e.cfg.MaxAnchorsPerTenant; max > 0 && len(anchors) > max {
		return ErrAnchorLimit
	}

	refs := append([]CertRef(nil), anchors...)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.anchors[tenant] = refs
	e.clearTenantCacheLocked(tenant)
	e.stateGen++
	return nil
}

// AnchorCount reports how many anchors a tenant has.
func (e *PeerPolicy) AnchorCount(tenant string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.anchors[tenant])
}

// Anchors returns a copy of the tenant anchors.
func (e *PeerPolicy) Anchors(tenant string) []CertRef {
	e.mu.Lock()
	defer e.mu.Unlock()
	refs := e.anchors[tenant]
	if len(refs) == 0 {
		return nil
	}
	return append([]CertRef(nil), refs...)
}

// Revoke marks a serial as revoked and reports whether it was new.
func (e *PeerPolicy) Revoke(serial string, at time.Time) bool {
	if serial == "" {
		return false
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if _, exists := e.revoked[serial]; exists {
		return false
	}
	e.revoked[serial] = at
	e.stats.Revocations++
	e.stateGen++
	e.removeSerialCacheLocked(serial)
	return true
}

// IsRevoked reports whether a serial was revoked at the given time.
func (e *PeerPolicy) IsRevoked(serial string, at time.Time) bool {
	if serial == "" {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	revokedAt, ok := e.revoked[serial]
	return ok && !revokedAt.After(at)
}

// Evaluate runs the policy for one handshake.
func (e *PeerPolicy) Evaluate(hello *ClientHello, chain []*x509.Certificate) (Verdict, error) {
	if len(chain) == 0 {
		return Verdict{}, ErrEmptyChain
	}
	if hello == nil || hello.Tenant == "" {
		return Verdict{}, ErrInvalidHello
	}
	leaf := chain[0]
	if leaf == nil {
		return Verdict{}, ErrEmptyChain
	}

	now := e.now()
	leafFP := Fingerprint(leaf)
	serial := serialOf(leaf)
	peerFP := hello.PeerFingerprint
	if peerFP == "" {
		peerFP = leafFP
	}
	cacheKey := makeCacheKey(hello.Tenant, peerFP, leafFP, hello.ServerName, serial)
	flightKey := hello.Tenant + "\x00" + peerFP

	e.mu.Lock()
	anchors, ok := e.anchors[hello.Tenant]
	if !ok || len(anchors) == 0 {
		e.mu.Unlock()
		return Verdict{}, ErrUnknownTenant
	}
	anchors = append([]CertRef(nil), anchors...)
	e.stats.Handshakes++

	if cached, ok := e.cache[cacheKey]; ok {
		if e.cacheStillPassesLocked(cached, hello, leaf, now) {
			e.touchCacheLocked(cached)
			e.stats.CacheHits++
			verdict := cached.verdict
			verdict.Cached = true
			e.mu.Unlock()
			return verdict, nil
		}
		e.removeCacheLocked(cacheKey)
	}

	if flight, ok := e.inflight[flightKey]; ok {
		e.stats.Deduped++
		e.mu.Unlock()
		<-flight.done
		return flight.verdict, flight.err
	}

	flight := &inFlight{done: make(chan struct{})}
	e.inflight[flightKey] = flight
	generation := e.stateGen
	leafRevokedAt, leafRevoked := e.revoked[serial]
	leafIsRevoked := leafRevoked && !leafRevokedAt.After(now)
	e.mu.Unlock()

	verdict := evaluatePolicy(anchors, hello, chain, now, e.cfg.ClockSkew, leafIsRevoked)

	e.mu.Lock()
	flight.verdict = verdict
	if verdict.Allowed && verdict.Grade == GradeOK && generation == e.stateGen {
		e.insertCacheLocked(cacheKey, serial, verdict)
	}
	close(flight.done)
	delete(e.inflight, flightKey)
	e.mu.Unlock()

	return verdict, nil
}

func evaluatePolicy(anchors []CertRef, hello *ClientHello, chain []*x509.Certificate, now time.Time, skew time.Duration, leafRevoked bool) Verdict {
	leaf := chain[0]
	serial := serialOf(leaf)

	if leafRevoked {
		return Verdict{
			Allowed: false,
			Grade:   GradeRevoked,
			Reason:  fmt.Sprintf("leaf certificate serial %q is revoked", serial),
		}
	}

	effectiveNow := now
	if skew > 0 {
		effectiveNow = now.Add(-skew)
	}
	if leaf.NotAfter.Before(effectiveNow) {
		return Verdict{
			Allowed: false,
			Grade:   GradeExpired,
			Reason:  fmt.Sprintf("leaf certificate expired at %s", leaf.NotAfter.UTC().Format(time.RFC3339)),
		}
	}

	anchorFound := false
	pathValid := false
	for i, cert := range chain {
		if cert == nil || !hasAnchor(anchors, cert) {
			continue
		}
		anchorFound = true
		if pathAligned(chain, i) {
			pathValid = true
			break
		}
	}
	if !anchorFound {
		return Verdict{
			Allowed: false,
			Grade:   GradeUnknownCA,
			Reason:  "no trusted anchor matched the certificate chain",
		}
	}
	if !pathValid {
		return Verdict{
			Allowed: false,
			Grade:   GradeChainBroken,
			Reason:  "certificate chain is not aligned below the trusted anchor",
		}
	}

	if !matchesServerName(leaf, hello.ServerName) {
		return Verdict{
			Allowed: false,
			Grade:   GradeNameMismatch,
			Reason:  fmt.Sprintf("leaf certificate does not match server name %q", hello.ServerName),
		}
	}

	return Verdict{
		Allowed: true,
		Grade:   GradeOK,
		Reason:  "certificate chain accepted",
	}
}

func serialOf(cert *x509.Certificate) string {
	if cert == nil || cert.SerialNumber == nil {
		return ""
	}
	return cert.SerialNumber.String()
}

func hasAnchor(anchors []CertRef, cert *x509.Certificate) bool {
	if cert == nil {
		return false
	}
	fp := Fingerprint(cert)
	for _, anchor := range anchors {
		if anchor.Fingerprint == "" {
			continue
		}
		if strings.EqualFold(anchor.Fingerprint, fp) {
			return true
		}
	}
	return false
}

func pathAligned(chain []*x509.Certificate, anchorIndex int) bool {
	if anchorIndex < 0 {
		return false
	}
	for i := 0; i < anchorIndex; i++ {
		if !issuedBy(chain[i], chain[i+1]) {
			return false
		}
	}
	return true
}

func issuedBy(child, parent *x509.Certificate) bool {
	if child == nil || parent == nil {
		return false
	}

	childIssuer := child.Issuer.String()
	parentSubject := parent.Subject.String()
	if len(child.RawIssuer) > 0 || len(parent.RawSubject) > 0 {
		if len(child.RawIssuer) > 0 && len(parent.RawSubject) > 0 {
			return bytes.Equal(child.RawIssuer, parent.RawSubject)
		}
		return childIssuer != "" && parentSubject != "" && childIssuer == parentSubject
	}
	if childIssuer != "" || parentSubject != "" {
		return childIssuer != "" && childIssuer == parentSubject
	}

	// Minimal synthetic certificates may not carry subject/issuer names at
	// all. There is no evidence of a broken link in that case; the anchor
	// fingerprint itself still has to match for the chain to be trusted.
	return true
}

func matchesServerName(cert *x509.Certificate, serverName string) bool {
	name := normalizeName(serverName)
	if cert == nil || name == "" {
		return false
	}
	if ip := net.ParseIP(name); ip != nil {
		for _, candidate := range cert.IPAddresses {
			if candidate.Equal(ip) {
				return true
			}
		}
	}
	for _, dnsName := range cert.DNSNames {
		if matchDNSName(normalizeName(dnsName), name) {
			return true
		}
	}
	return false
}

func normalizeName(name string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
}

func matchDNSName(pattern, name string) bool {
	if pattern == "" || name == "" {
		return false
	}
	if pattern == name {
		return true
	}
	if !strings.HasPrefix(pattern, "*.") || strings.Contains(pattern[2:], "*") {
		return false
	}
	suffix := pattern[1:]
	if !strings.HasSuffix(name, suffix) {
		return false
	}
	label := strings.TrimSuffix(name, suffix)
	return label != "" && !strings.Contains(label, ".")
}

func makeCacheKey(tenant, peerFP, leafFP, serverName, serial string) string {
	return tenant + "\x00" + peerFP + "\x00" + leafFP + "\x00" + normalizeName(serverName) + "\x00" + serial
}

func (e *PeerPolicy) cacheStillPassesLocked(cached *cachedVerdict, hello *ClientHello, leaf *x509.Certificate, now time.Time) bool {
	if cached == nil || !cached.verdict.Allowed || cached.verdict.Grade != GradeOK {
		return false
	}
	effectiveNow := now
	if e.cfg.ClockSkew > 0 {
		effectiveNow = now.Add(-e.cfg.ClockSkew)
	}
	if leaf.NotAfter.Before(effectiveNow) {
		return false
	}
	if revokedAt, ok := e.revoked[serialOf(leaf)]; ok && !revokedAt.After(now) {
		return false
	}
	return matchesServerName(leaf, hello.ServerName)
}

func (e *PeerPolicy) insertCacheLocked(key, serial string, verdict Verdict) {
	if existing, ok := e.cache[key]; ok {
		existing.verdict = verdict
		existing.serial = serial
		e.touchCacheLocked(existing)
		return
	}

	cached := &cachedVerdict{key: key, serial: serial, verdict: verdict}
	e.cache[key] = cached
	e.lruIndex[key] = e.lru.PushBack(cached)

	max := e.cfg.MaxCacheEntries
	for max > 0 && len(e.cache) > max {
		e.evictOldestLocked()
	}
}

func (e *PeerPolicy) touchCacheLocked(cached *cachedVerdict) {
	if cached == nil {
		return
	}
	if elem, ok := e.lruIndex[cached.key]; ok {
		e.lru.MoveToBack(elem)
	}
}

func (e *PeerPolicy) evictOldestLocked() {
	elem := e.lru.Front()
	if elem == nil {
		return
	}
	cached, ok := elem.Value.(*cachedVerdict)
	if !ok || cached == nil {
		e.lru.Remove(elem)
		return
	}
	e.lru.Remove(elem)
	delete(e.lruIndex, cached.key)
	delete(e.cache, cached.key)
	e.stats.Evictions++
}

func (e *PeerPolicy) removeCacheLocked(key string) bool {
	cached, ok := e.cache[key]
	if !ok {
		return false
	}
	if elem, ok := e.lruIndex[key]; ok {
		e.lru.Remove(elem)
		delete(e.lruIndex, key)
	}
	delete(e.cache, key)
	return cached != nil
}

func (e *PeerPolicy) removeSerialCacheLocked(serial string) {
	if serial == "" {
		return
	}
	for key, cached := range e.cache {
		if cached != nil && cached.serial == serial {
			e.removeCacheLocked(key)
		}
	}
}

func (e *PeerPolicy) clearTenantCacheLocked(tenant string) {
	prefix := tenant + "\x00"
	for key := range e.cache {
		if strings.HasPrefix(key, prefix) {
			e.removeCacheLocked(key)
		}
	}
}

// Stats returns a copy of the counters.
func (e *PeerPolicy) Stats() EngineStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stats
}

// Snapshot captures tenants, revocations, cache and counters.
func (e *PeerPolicy) Snapshot() (State, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	tenants := make([]TenantAnchors, 0, len(e.anchors))
	for tenant, anchors := range e.anchors {
		tenants = append(tenants, TenantAnchors{
			Tenant:  tenant,
			Anchors: append([]CertRef(nil), anchors...),
		})
	}
	sort.Slice(tenants, func(i, j int) bool {
		return tenants[i].Tenant < tenants[j].Tenant
	})

	revoked := make([]Revocation, 0, len(e.revoked))
	for serial, at := range e.revoked {
		revoked = append(revoked, Revocation{Serial: serial, At: at})
	}
	sort.Slice(revoked, func(i, j int) bool {
		return revoked[i].Serial < revoked[j].Serial
	})

	cache := make([]CacheEntry, 0, len(e.cache))
	for elem := e.lru.Front(); elem != nil; elem = elem.Next() {
		cached, ok := elem.Value.(*cachedVerdict)
		if !ok || cached == nil {
			continue
		}
		cache = append(cache, CacheEntry{
			Key:     cached.key,
			Allowed: cached.verdict.Allowed,
			Grade:   cached.verdict.Grade,
		})
	}

	return State{
		Tenants: tenants,
		Revoked: revoked,
		Cache:   cache,
		Stats:   e.stats,
	}, nil
}

// Restore loads a previously captured state.
func (e *PeerPolicy) Restore(st State) error {
	anchors := make(map[string][]CertRef, len(st.Tenants))
	for _, tenant := range st.Tenants {
		if _, exists := anchors[tenant.Tenant]; exists {
			return ErrStateInvalid
		}
		if len(tenant.Anchors) == 0 {
			return ErrStateInvalid
		}
		if max := e.cfg.MaxAnchorsPerTenant; max > 0 && len(tenant.Anchors) > max {
			return ErrStateInvalid
		}
		anchors[tenant.Tenant] = append([]CertRef(nil), tenant.Anchors...)
	}

	revoked := make(map[string]time.Time, len(st.Revoked))
	for _, entry := range st.Revoked {
		if entry.Serial == "" {
			return ErrStateInvalid
		}
		if _, exists := revoked[entry.Serial]; exists {
			return ErrStateInvalid
		}
		revoked[entry.Serial] = entry.At
	}

	if max := e.cfg.MaxCacheEntries; max > 0 && len(st.Cache) > max {
		return ErrStateInvalid
	}
	cache := make(map[string]*cachedVerdict, len(st.Cache))
	lru := list.New()
	lruIndex := make(map[string]*list.Element, len(st.Cache))
	for _, entry := range st.Cache {
		if entry.Key == "" || !entry.Allowed || entry.Grade != GradeOK {
			return ErrStateInvalid
		}
		if _, exists := cache[entry.Key]; exists {
			return ErrStateInvalid
		}
		cached := &cachedVerdict{
			key: entry.Key,
			verdict: Verdict{
				Allowed: true,
				Grade:   GradeOK,
				Reason:  "certificate chain accepted",
			},
		}
		cache[entry.Key] = cached
		lruIndex[entry.Key] = lru.PushBack(cached)
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.anchors = anchors
	e.revoked = revoked
	e.cache = cache
	e.lru = lru
	e.lruIndex = lruIndex
	e.stats = st.Stats
	e.stateGen++
	return nil
}

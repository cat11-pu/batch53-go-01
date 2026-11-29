// Package task keeps subject keys of several tenants apart: a subject key is
// the pair of tenant and folded canonical name, attributes are only visible
// inside their tenant, and a cross tenant lookup needs an explicit grant that
// dies with the tenant tombstone.
package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Errors returned by the registry.
var (
	ErrInvalidKey       = errors.New("tenant or canonical name is empty")
	ErrDuplicateSubject = errors.New("subject already registered in this tenant")
	ErrUnknownSubject   = errors.New("subject is not registered in this tenant")
	ErrTenantSealed     = errors.New("tenant is sealed")
	ErrTenantFull       = errors.New("tenant reached its subject cap")
	ErrGrantLimit       = errors.New("tenant pair reached its grant cap")
	ErrGrantScope       = errors.New("grant does not cover this subject")
	ErrGrantRevoked     = errors.New("grant is no longer usable")
	ErrGrantExpired     = errors.New("grant has expired")
	ErrUnknownGrant     = errors.New("grant was never issued")
	ErrUnknownTenant    = errors.New("tenant was never seen")
	ErrNotSealed        = errors.New("tenant is not sealed")
	ErrBadGrace         = errors.New("grace window must be positive")
	ErrSnapshotCorrupt  = errors.New("snapshot payload is invalid")
	ErrClosed           = errors.New("registry is closed")
)

const (
	tenantActive = "active"
	tenantSealed = "sealed"

	snapshotMagic   = "TNS1"
	snapshotVersion = 1
	snapshotHeader  = len(snapshotMagic) + 4
	hashSize        = sha256.Size
)

// TenantID is the namespace a subject belongs to.
type TenantID string

// Attrs are the attributes carried by one subject inside its tenant.
type Attrs map[string]string

// SubjectKey is the composite identity of one subject: the tenant plus the
// folded canonical name. The same canonical name under two tenants is two
// different keys.
type SubjectKey struct {
	Tenant    string `json:"tenant"`
	Canonical string `json:"canonical"`
}

// String renders the key as tenant/canonical.
func (k SubjectKey) String() string {
	return k.Tenant + "/" + k.Canonical
}

// GrantRef is one explicit cross tenant access grant.
type GrantRef struct {
	ID        string     `json:"id"`
	From      TenantID   `json:"from"`
	To        TenantID   `json:"to"`
	Subject   SubjectKey `json:"subject"`
	ExpiresAt time.Time  `json:"expires_at"`
}

// NamespaceConfig bounds the subjects per tenant and the grants per pair.
type NamespaceConfig struct {
	MaxSubjectsPerTenant int           `json:"max_subjects_per_tenant"`
	MaxGrantsPerPair     int           `json:"max_grants_per_pair"`
	GrantTTL             time.Duration `json:"grant_ttl"`
}

type tenantRecord struct {
	sealed   bool
	sealedAt time.Time
	subjects map[string]Attrs
}

type grantRecord struct {
	ref     GrantRef
	revoked bool
}

type grantPair struct {
	from TenantID
	to   TenantID
}

// TenantNamespace owns the per tenant subject tables and the grant table.
type TenantNamespace struct {
	mu sync.RWMutex

	cfg NamespaceConfig

	tenants     map[string]*tenantRecord
	grants      map[string]*grantRecord
	grantCounts map[grantPair]int
	nextGrantID uint64
	closed      bool
}

// NewTenantNamespace builds an empty registry with the given bounds.
func NewTenantNamespace(cfg NamespaceConfig) *TenantNamespace {
	return &TenantNamespace{
		cfg:         cfg,
		tenants:     make(map[string]*tenantRecord),
		grants:      make(map[string]*grantRecord),
		grantCounts: make(map[grantPair]int),
	}
}

func foldCanonical(canonical string) string {
	return strings.ToLower(strings.TrimSpace(canonical))
}

func cleanTenant(tenantID string) string {
	return strings.TrimSpace(tenantID)
}

func cleanSubject(subject SubjectKey) SubjectKey {
	return SubjectKey{
		Tenant:    cleanTenant(subject.Tenant),
		Canonical: foldCanonical(subject.Canonical),
	}
}

func cloneAttrs(attrs Attrs) Attrs {
	if attrs == nil {
		return nil
	}
	copied := make(Attrs, len(attrs))
	for key, value := range attrs {
		copied[key] = value
	}
	return copied
}

func (n *TenantNamespace) tenantLocked(tenantID string) (*tenantRecord, bool) {
	tenant, ok := n.tenants[tenantID]
	return tenant, ok
}

func (n *TenantNamespace) ensureTenantLocked(tenantID string) *tenantRecord {
	if tenant, ok := n.tenants[tenantID]; ok {
		return tenant
	}
	tenant := &tenantRecord{subjects: make(map[string]Attrs)}
	n.tenants[tenantID] = tenant
	return tenant
}

// Register adds one subject to a tenant namespace.
func (n *TenantNamespace) Register(tenantID, canonical string, attrs Attrs) (SubjectKey, error) {
	tenantID = cleanTenant(tenantID)
	folded := foldCanonical(canonical)
	if tenantID == "" || folded == "" {
		return SubjectKey{}, ErrInvalidKey
	}

	n.mu.Lock()
	defer n.mu.Unlock()

	if n.closed {
		return SubjectKey{}, ErrClosed
	}

	tenant, exists := n.tenantLocked(tenantID)
	if exists && tenant.sealed {
		return SubjectKey{}, ErrTenantSealed
	}
	if exists {
		if _, duplicate := tenant.subjects[folded]; duplicate {
			return SubjectKey{}, ErrDuplicateSubject
		}
	}

	count := 0
	if exists {
		count = len(tenant.subjects)
	}
	if count >= n.cfg.MaxSubjectsPerTenant {
		return SubjectKey{}, ErrTenantFull
	}

	if !exists {
		tenant = n.ensureTenantLocked(tenantID)
	}
	tenant.subjects[folded] = cloneAttrs(attrs)
	return SubjectKey{Tenant: tenantID, Canonical: folded}, nil
}

// Resolve looks one subject up inside its own tenant.
func (n *TenantNamespace) Resolve(tenantID, canonical string) (SubjectKey, bool) {
	tenantID = cleanTenant(tenantID)
	folded := foldCanonical(canonical)
	if tenantID == "" || folded == "" {
		return SubjectKey{}, false
	}

	n.mu.RLock()
	defer n.mu.RUnlock()

	tenant, ok := n.tenantLocked(tenantID)
	if !ok {
		return SubjectKey{}, false
	}
	if _, ok := tenant.subjects[folded]; !ok {
		return SubjectKey{}, false
	}
	return SubjectKey{Tenant: tenantID, Canonical: folded}, true
}

// ResolveAttrs returns the attributes of one subject inside its own tenant.
func (n *TenantNamespace) ResolveAttrs(tenantID, canonical string) (Attrs, bool) {
	tenantID = cleanTenant(tenantID)
	folded := foldCanonical(canonical)
	if tenantID == "" || folded == "" {
		return nil, false
	}

	n.mu.RLock()
	defer n.mu.RUnlock()

	tenant, ok := n.tenantLocked(tenantID)
	if !ok {
		return nil, false
	}
	attrs, ok := tenant.subjects[folded]
	if !ok {
		return nil, false
	}
	return cloneAttrs(attrs), true
}

func (n *TenantNamespace) nextGrantIDLocked() string {
	for {
		n.nextGrantID++
		id := "grant-" + strconv.FormatUint(n.nextGrantID, 10)
		if _, exists := n.grants[id]; !exists {
			return id
		}
	}
}

// GrantCrossTenant issues an explicit grant for one subject of the source
// tenant towards another tenant.
func (n *TenantNamespace) GrantCrossTenant(from, to TenantID, subject SubjectKey) (GrantRef, error) {
	from = TenantID(cleanTenant(string(from)))
	to = TenantID(cleanTenant(string(to)))
	if from == "" || to == "" {
		return GrantRef{}, ErrInvalidKey
	}
	if from == to {
		return GrantRef{}, ErrGrantScope
	}

	n.mu.Lock()
	defer n.mu.Unlock()

	if n.closed {
		return GrantRef{}, ErrClosed
	}

	normalized := cleanSubject(subject)
	source, ok := n.tenantLocked(string(from))
	if !ok || normalized.Tenant != string(from) {
		return GrantRef{}, ErrGrantScope
	}
	if _, ok := source.subjects[normalized.Canonical]; !ok {
		return GrantRef{}, ErrGrantScope
	}
	if source.sealed {
		return GrantRef{}, ErrTenantSealed
	}
	if target, ok := n.tenantLocked(string(to)); ok && target.sealed {
		return GrantRef{}, ErrTenantSealed
	}

	pair := grantPair{from: from, to: to}
	if n.grantCounts[pair] >= n.cfg.MaxGrantsPerPair {
		return GrantRef{}, ErrGrantLimit
	}

	ref := GrantRef{
		ID:        n.nextGrantIDLocked(),
		From:      from,
		To:        to,
		Subject:   normalized,
		ExpiresAt: time.Now().Add(n.cfg.GrantTTL),
	}
	n.grants[ref.ID] = &grantRecord{ref: ref}
	n.grantCounts[pair]++
	return ref, nil
}

// ResolveWithGrant resolves a subject of another tenant through a grant.
func (n *TenantNamespace) ResolveWithGrant(grant GrantRef, subject SubjectKey) (SubjectKey, error) {
	n.mu.RLock()
	defer n.mu.RUnlock()

	record, ok := n.grants[grant.ID]
	if !ok {
		return SubjectKey{}, ErrUnknownGrant
	}
	if record.revoked {
		return SubjectKey{}, ErrGrantRevoked
	}

	if source, ok := n.tenantLocked(string(record.ref.From)); ok && source.sealed {
		return SubjectKey{}, ErrGrantRevoked
	}
	if target, ok := n.tenantLocked(string(record.ref.To)); ok && target.sealed {
		return SubjectKey{}, ErrGrantRevoked
	}
	if !time.Now().Before(record.ref.ExpiresAt) {
		return SubjectKey{}, ErrGrantExpired
	}
	if cleanSubject(grant.Subject) != record.ref.Subject || cleanSubject(subject) != record.ref.Subject {
		return SubjectKey{}, ErrGrantScope
	}
	return record.ref.Subject, nil
}

// RevokeGrant retires one grant.
func (n *TenantNamespace) RevokeGrant(grant GrantRef) error {
	n.mu.Lock()
	defer n.mu.Unlock()

	if n.closed {
		return ErrClosed
	}
	record, ok := n.grants[grant.ID]
	if !ok {
		return ErrUnknownGrant
	}
	record.revoked = true
	return nil
}

// SealTenant tombstones a tenant: no new subjects, grants stop working.
func (n *TenantNamespace) SealTenant(tenantID string) error {
	tenantID = cleanTenant(tenantID)
	if tenantID == "" {
		return ErrInvalidKey
	}

	n.mu.Lock()
	defer n.mu.Unlock()

	if n.closed {
		return ErrClosed
	}
	tenant := n.ensureTenantLocked(tenantID)
	if tenant.sealed {
		return nil
	}
	tenant.sealed = true
	tenant.sealedAt = time.Now()
	return nil
}

// UnsealTenant lifts the tombstone within the given grace window.
func (n *TenantNamespace) UnsealTenant(tenantID string, grace time.Duration) error {
	tenantID = cleanTenant(tenantID)
	if tenantID == "" {
		return ErrInvalidKey
	}
	if grace <= 0 {
		return ErrBadGrace
	}

	n.mu.Lock()
	defer n.mu.Unlock()

	if n.closed {
		return ErrClosed
	}
	tenant, ok := n.tenantLocked(tenantID)
	if !ok {
		return ErrUnknownTenant
	}
	if !tenant.sealed {
		return ErrNotSealed
	}
	tenant.sealed = false
	tenant.sealedAt = time.Time{}
	return nil
}

// TenantState reports "active" or "sealed" for one tenant.
func (n *TenantNamespace) TenantState(tenantID string) (string, error) {
	tenantID = cleanTenant(tenantID)
	if tenantID == "" {
		return "", ErrInvalidKey
	}

	n.mu.RLock()
	defer n.mu.RUnlock()

	tenant, ok := n.tenantLocked(tenantID)
	if !ok {
		return "", ErrUnknownTenant
	}
	if tenant.sealed {
		return tenantSealed, nil
	}
	return tenantActive, nil
}

// Count reports how many subjects a tenant holds.
func (n *TenantNamespace) Count(tenantID string) int {
	tenantID = cleanTenant(tenantID)
	if tenantID == "" {
		return 0
	}

	n.mu.RLock()
	defer n.mu.RUnlock()

	tenant, ok := n.tenantLocked(tenantID)
	if !ok {
		return 0
	}
	return len(tenant.subjects)
}

type snapshotSubject struct {
	Canonical string `json:"canonical"`
	Attrs     Attrs  `json:"attrs"`
}

type snapshotTenant struct {
	ID       string            `json:"id"`
	Sealed   bool              `json:"sealed"`
	SealedAt time.Time         `json:"sealed_at"`
	Subjects []snapshotSubject `json:"subjects"`
}

type snapshotGrant struct {
	Ref     GrantRef `json:"ref"`
	Revoked bool     `json:"revoked"`
}

type snapshotState struct {
	Version     int              `json:"version"`
	Tenants     []snapshotTenant `json:"tenants"`
	Grants      []snapshotGrant  `json:"grants"`
	NextGrantID uint64           `json:"next_grant_id"`
}

// Snapshot serialises the subjects, the tenant tombstones and the grants.
func (n *TenantNamespace) Snapshot() ([]byte, error) {
	n.mu.RLock()
	defer n.mu.RUnlock()

	state := snapshotState{
		Version:     snapshotVersion,
		NextGrantID: n.nextGrantID,
	}

	tenantIDs := make([]string, 0, len(n.tenants))
	for tenantID := range n.tenants {
		tenantIDs = append(tenantIDs, tenantID)
	}
	sort.Strings(tenantIDs)
	state.Tenants = make([]snapshotTenant, 0, len(tenantIDs))
	for _, tenantID := range tenantIDs {
		tenant := n.tenants[tenantID]
		canonicals := make([]string, 0, len(tenant.subjects))
		for canonical := range tenant.subjects {
			canonicals = append(canonicals, canonical)
		}
		sort.Strings(canonicals)
		subjects := make([]snapshotSubject, 0, len(canonicals))
		for _, canonical := range canonicals {
			subjects = append(subjects, snapshotSubject{
				Canonical: canonical,
				Attrs:     cloneAttrs(tenant.subjects[canonical]),
			})
		}
		state.Tenants = append(state.Tenants, snapshotTenant{
			ID:       tenantID,
			Sealed:   tenant.sealed,
			SealedAt: tenant.sealedAt,
			Subjects: subjects,
		})
	}

	grantIDs := make([]string, 0, len(n.grants))
	for grantID := range n.grants {
		grantIDs = append(grantIDs, grantID)
	}
	sort.Strings(grantIDs)
	state.Grants = make([]snapshotGrant, 0, len(grantIDs))
	for _, grantID := range grantIDs {
		record := n.grants[grantID]
		state.Grants = append(state.Grants, snapshotGrant{
			Ref:     record.ref,
			Revoked: record.revoked,
		})
	}

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	if uint64(len(payload)) > uint64(^uint32(0)) {
		return nil, errors.New("snapshot payload is too large")
	}

	data := make([]byte, snapshotHeader+len(payload)+hashSize)
	copy(data, snapshotMagic)
	binary.BigEndian.PutUint32(data[len(snapshotMagic):snapshotHeader], uint32(len(payload)))
	copy(data[snapshotHeader:], payload)
	sum := sha256.Sum256(data[:snapshotHeader+len(payload)])
	copy(data[snapshotHeader+len(payload):], sum[:])
	return data, nil
}

func decodeSnapshot(data []byte) (snapshotState, error) {
	if len(data) < snapshotHeader+hashSize {
		return snapshotState{}, ErrSnapshotCorrupt
	}
	if string(data[:len(snapshotMagic)]) != snapshotMagic {
		return snapshotState{}, ErrSnapshotCorrupt
	}
	payloadLen := int(binary.BigEndian.Uint32(data[len(snapshotMagic):snapshotHeader]))
	if payloadLen != len(data)-snapshotHeader-hashSize {
		return snapshotState{}, ErrSnapshotCorrupt
	}
	payloadEnd := snapshotHeader + payloadLen
	sum := sha256.Sum256(data[:payloadEnd])
	if !bytes.Equal(sum[:], data[payloadEnd:]) {
		return snapshotState{}, ErrSnapshotCorrupt
	}

	var state snapshotState
	if err := json.Unmarshal(data[snapshotHeader:payloadEnd], &state); err != nil {
		return snapshotState{}, ErrSnapshotCorrupt
	}
	if state.Version != snapshotVersion {
		return snapshotState{}, ErrSnapshotCorrupt
	}
	return state, nil
}

func rebuildState(state snapshotState) (map[string]*tenantRecord, map[string]*grantRecord, map[grantPair]int, uint64, error) {
	tenants := make(map[string]*tenantRecord, len(state.Tenants))
	for _, snapshotTenant := range state.Tenants {
		if snapshotTenant.ID == "" || cleanTenant(snapshotTenant.ID) != snapshotTenant.ID {
			return nil, nil, nil, 0, ErrSnapshotCorrupt
		}
		if _, duplicate := tenants[snapshotTenant.ID]; duplicate {
			return nil, nil, nil, 0, ErrSnapshotCorrupt
		}
		tenant := &tenantRecord{
			sealed:   snapshotTenant.Sealed,
			sealedAt: snapshotTenant.SealedAt,
			subjects: make(map[string]Attrs, len(snapshotTenant.Subjects)),
		}
		for _, snapshotSubject := range snapshotTenant.Subjects {
			canonical := snapshotSubject.Canonical
			if canonical == "" || foldCanonical(canonical) != canonical {
				return nil, nil, nil, 0, ErrSnapshotCorrupt
			}
			if _, duplicate := tenant.subjects[canonical]; duplicate {
				return nil, nil, nil, 0, ErrSnapshotCorrupt
			}
			tenant.subjects[canonical] = cloneAttrs(snapshotSubject.Attrs)
		}
		tenants[snapshotTenant.ID] = tenant
	}

	grants := make(map[string]*grantRecord, len(state.Grants))
	counts := make(map[grantPair]int)
	maxID := state.NextGrantID
	for _, snapshotGrant := range state.Grants {
		ref := snapshotGrant.Ref
		if ref.ID == "" {
			return nil, nil, nil, 0, ErrSnapshotCorrupt
		}
		if _, duplicate := grants[ref.ID]; duplicate {
			return nil, nil, nil, 0, ErrSnapshotCorrupt
		}
		from := string(ref.From)
		to := string(ref.To)
		if from == "" || to == "" || cleanTenant(from) != from || cleanTenant(to) != to || from == to {
			return nil, nil, nil, 0, ErrSnapshotCorrupt
		}
		if ref.Subject.Tenant != from || ref.Subject.Canonical == "" || foldCanonical(ref.Subject.Canonical) != ref.Subject.Canonical {
			return nil, nil, nil, 0, ErrSnapshotCorrupt
		}
		source, ok := tenants[from]
		if !ok {
			return nil, nil, nil, 0, ErrSnapshotCorrupt
		}
		if _, ok := source.subjects[ref.Subject.Canonical]; !ok {
			return nil, nil, nil, 0, ErrSnapshotCorrupt
		}

		grants[ref.ID] = &grantRecord{ref: ref, revoked: snapshotGrant.Revoked}
		counts[grantPair{from: ref.From, to: ref.To}]++

		if strings.HasPrefix(ref.ID, "grant-") {
			if id, err := strconv.ParseUint(strings.TrimPrefix(ref.ID, "grant-"), 10, 64); err == nil && id > maxID {
				maxID = id
			}
		}
	}
	return tenants, grants, counts, maxID, nil
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (n *TenantNamespace) Restore(data []byte) error {
	n.mu.RLock()
	if n.closed {
		n.mu.RUnlock()
		return ErrClosed
	}
	n.mu.RUnlock()

	state, err := decodeSnapshot(data)
	if err != nil {
		return ErrSnapshotCorrupt
	}
	tenants, grants, counts, nextGrantID, err := rebuildState(state)
	if err != nil {
		return ErrSnapshotCorrupt
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return ErrClosed
	}
	n.tenants = tenants
	n.grants = grants
	n.grantCounts = counts
	n.nextGrantID = nextGrantID
	return nil
}

// Close seals the registry against further writes.
func (n *TenantNamespace) Close() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.closed = true
	return nil
}

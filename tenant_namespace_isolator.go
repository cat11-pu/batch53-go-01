// Package task keeps subject keys of several tenants apart: a subject key is
// the pair of tenant and folded canonical name, attributes are only visible
// inside their tenant, and a cross tenant lookup needs an explicit grant that
// dies with the tenant tombstone.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that still needs to be written.
var errNotImplemented = errors.New("not implemented")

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
	return ""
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

// TenantNamespace owns the per tenant subject tables and the grant table.
type TenantNamespace struct {
	cfg NamespaceConfig
}

// NewTenantNamespace builds an empty registry with the given bounds.
func NewTenantNamespace(cfg NamespaceConfig) *TenantNamespace {
	return &TenantNamespace{cfg: cfg}
}

// Register adds one subject to a tenant namespace.
func (n *TenantNamespace) Register(tenantID, canonical string, attrs Attrs) (SubjectKey, error) {
	return SubjectKey{}, errNotImplemented
}

// Resolve looks one subject up inside its own tenant.
func (n *TenantNamespace) Resolve(tenantID, canonical string) (SubjectKey, bool) {
	return SubjectKey{}, false
}

// ResolveAttrs returns the attributes of one subject inside its own tenant.
func (n *TenantNamespace) ResolveAttrs(tenantID, canonical string) (Attrs, bool) {
	return nil, false
}

// GrantCrossTenant issues an explicit grant for one subject of the source
// tenant towards another tenant.
func (n *TenantNamespace) GrantCrossTenant(from, to TenantID, subject SubjectKey) (GrantRef, error) {
	return GrantRef{}, errNotImplemented
}

// ResolveWithGrant resolves a subject of another tenant through a grant.
func (n *TenantNamespace) ResolveWithGrant(grant GrantRef, subject SubjectKey) (SubjectKey, error) {
	return SubjectKey{}, errNotImplemented
}

// RevokeGrant retires one grant.
func (n *TenantNamespace) RevokeGrant(grant GrantRef) error {
	return errNotImplemented
}

// SealTenant tombstones a tenant: no new subjects, grants stop working.
func (n *TenantNamespace) SealTenant(tenantID string) error {
	return errNotImplemented
}

// UnsealTenant lifts the tombstone within the given grace window.
func (n *TenantNamespace) UnsealTenant(tenantID string, grace time.Duration) error {
	return errNotImplemented
}

// TenantState reports "active" or "sealed" for one tenant.
func (n *TenantNamespace) TenantState(tenantID string) (string, error) {
	return "", errNotImplemented
}

// Count reports how many subjects a tenant holds.
func (n *TenantNamespace) Count(tenantID string) int {
	return 0
}

// Snapshot serialises the subjects, the tenant tombstones and the grants.
func (n *TenantNamespace) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (n *TenantNamespace) Restore(data []byte) error {
	return errNotImplemented
}

// Close seals the registry against further writes.
func (n *TenantNamespace) Close() error {
	return errNotImplemented
}

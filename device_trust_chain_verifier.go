// Package task keeps a device trust delegation chain: it issues delegation hops
// from a trusted root device, verifies one hop against its whole ancestor path,
// revokes a hop together with every descendant, rebinds a device under a new
// parent and snapshots the chain state for a restart.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that still has to be written.
var errNotImplemented = errors.New("not implemented")

// Capability is one delegated permission carried by a trust link.
type Capability string

// Capabilities understood by the verifier.
const (
	CapSign   Capability = "sign"
	CapEnroll Capability = "enroll"
	CapAttest Capability = "attest"
	CapRevoke Capability = "revoke"
	CapAudit  Capability = "audit"
)

// Errors returned by the verifier.
var (
	ErrNotRoot       = errors.New("parent link does not start at a trusted root")
	ErrUnknownLink   = errors.New("trust link is unknown")
	ErrUnknownDevice = errors.New("device has no active trust link")
	ErrDepthExceeded = errors.New("trust chain depth limit exceeded")
	ErrCapWidening   = errors.New("capability set widens the parent link")
	ErrChildLimit    = errors.New("child link limit reached for the issuing device")
	ErrExpired       = errors.New("trust link has expired")
	ErrRevoked       = errors.New("trust link has been revoked")
	ErrSuperseded    = errors.New("trust link has been superseded by a rebind")
	ErrBadLink       = errors.New("trust link request is invalid")
	ErrBadSnapshot   = errors.New("snapshot payload is invalid")
)

// DeviceID identifies a device inside the delegation chain.
type DeviceID string

// TrustLink is one hop of the delegation chain.
type TrustLink struct {
	ID         string       `json:"id"`
	ParentID   string       `json:"parent_id"`
	Issuer     DeviceID     `json:"issuer"`
	Subject    DeviceID     `json:"subject"`
	Caps       []Capability `json:"caps"`
	IssuedAt   time.Time    `json:"issued_at"`
	ExpiresAt  time.Time    `json:"expires_at"`
	Depth      int          `json:"depth"`
	Revoked    bool         `json:"revoked"`
	Superseded bool         `json:"superseded"`
}

// TrustDecision is the outcome of verifying one link.
type TrustDecision struct {
	LinkID    string       `json:"link_id"`
	Subject   DeviceID     `json:"subject"`
	Chain     []string     `json:"chain"`
	Caps      []Capability `json:"caps"`
	ExpiresAt time.Time    `json:"expires_at"`
	Depth     int          `json:"depth"`
}

// VerifierConfig bounds the shape of the chain.
type VerifierConfig struct {
	MaxDepth             int `json:"max_depth"`
	MaxChildrenPerDevice int `json:"max_children_per_device"`
}

// DeviceTrustChainVerifier owns roots, links and revocation marks.
type DeviceTrustChainVerifier struct {
	cfg VerifierConfig
}

// NewDeviceTrustChainVerifier builds a verifier with the given bounds.
func NewDeviceTrustChainVerifier(cfg VerifierConfig) *DeviceTrustChainVerifier {
	return &DeviceTrustChainVerifier{cfg: cfg}
}

// RegisterRoot trusts one device as the start of a delegation chain.
func (v *DeviceTrustChainVerifier) RegisterRoot(deviceID DeviceID, caps []Capability, ttl time.Duration) (TrustLink, error) {
	return TrustLink{}, errNotImplemented
}

// Issue delegates a subset of the parent capabilities to a child device.
func (v *DeviceTrustChainVerifier) Issue(parent TrustLink, child DeviceID, caps []Capability, ttl time.Duration) (TrustLink, error) {
	return TrustLink{}, errNotImplemented
}

// Rebind moves a device under a new parent, keeping or narrowing its capabilities.
func (v *DeviceTrustChainVerifier) Rebind(deviceID string, newParent TrustLink) (TrustLink, error) {
	return TrustLink{}, errNotImplemented
}

// RebindWith moves a device under a new parent and asks for an explicit capability set.
func (v *DeviceTrustChainVerifier) RebindWith(deviceID string, newParent TrustLink, caps []Capability) (TrustLink, error) {
	return TrustLink{}, errNotImplemented
}

// Verify checks one link and its whole ancestor path at the given moment.
func (v *DeviceTrustChainVerifier) Verify(link TrustLink, now time.Time) (TrustDecision, error) {
	return TrustDecision{}, errNotImplemented
}

// Revoke invalidates one link together with every descendant.
func (v *DeviceTrustChainVerifier) Revoke(linkID string) error {
	return errNotImplemented
}

// Descendants lists the still active links below one link.
func (v *DeviceTrustChainVerifier) Descendants(linkID string) []TrustLink {
	return nil
}

// Link reads one registered link.
func (v *DeviceTrustChainVerifier) Link(linkID string) (TrustLink, bool) {
	return TrustLink{}, false
}

// LinksOf lists the active links a device holds as subject.
func (v *DeviceTrustChainVerifier) LinksOf(deviceID DeviceID) []TrustLink {
	return nil
}

// Depth reports how many hops a link sits below its root.
func (v *DeviceTrustChainVerifier) Depth(linkID string) (int, error) {
	return 0, errNotImplemented
}

// Roots lists the trusted root devices.
func (v *DeviceTrustChainVerifier) Roots() []DeviceID {
	return nil
}

// Snapshot serialises roots, links and revocation marks.
func (v *DeviceTrustChainVerifier) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (v *DeviceTrustChainVerifier) Restore(data []byte) error {
	return errNotImplemented
}

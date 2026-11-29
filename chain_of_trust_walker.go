// Package task walks a DNSSEC chain of trust from a configured anchor down to
// a target zone and verifies denial of existence proofs.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that still has to be written.
var errNotImplemented = errors.New("not implemented")

// Errors returned by the walker.
var (
	ErrBadLimits           = errors.New("walker limits are invalid")
	ErrBadAnchor           = errors.New("trust anchor is invalid")
	ErrBadZone             = errors.New("zone is outside the trust anchor")
	ErrDepthExceeded       = errors.New("chain depth exceeds the limit")
	ErrIterationsExceeded  = errors.New("signature iteration budget is exhausted")
	ErrSignatureInvalid    = errors.New("rrset signature is invalid")
	ErrAlgorithmDeprecated = errors.New("signature algorithm is deprecated")
	ErrDenialInvalid       = errors.New("denial proof is invalid")
	ErrOverlapActive       = errors.New("anchor rotation overlap is already active")
	ErrBadChainState       = errors.New("chain state is invalid")
)

// TrustAnchor is the configured starting point of the chain.
type TrustAnchor struct {
	Zone      string    `json:"zone"`
	KeyTag    uint16    `json:"key_tag"`
	Algorithm uint8     `json:"algorithm"`
	Digest    string    `json:"digest"`
	NotAfter  time.Time `json:"not_after"`
}

// WalkerLimits bounds the work one walk may spend.
type WalkerLimits struct {
	MaxDepth        int
	MaxIterations   int
	MaxSigsPerRRSet int
	Overlap         time.Duration
}

// DS is one delegation signer record.
type DS struct {
	Zone      string `json:"zone"`
	KeyTag    uint16 `json:"key_tag"`
	Algorithm uint8  `json:"algorithm"`
	Digest    string `json:"digest"`
}

// DNSKEY is one zone signing key.
type DNSKEY struct {
	Zone      string `json:"zone"`
	KeyTag    uint16 `json:"key_tag"`
	Algorithm uint8  `json:"algorithm"`
	PublicKey string `json:"public_key"`
	Revoked   bool   `json:"revoked"`
}

// RRSIG is one signature over an rrset.
type RRSIG struct {
	Name        string    `json:"name"`
	TypeCovered uint16    `json:"type_covered"`
	Algorithm   uint8     `json:"algorithm"`
	KeyTag      uint16    `json:"key_tag"`
	Inception   time.Time `json:"inception"`
	Expiration  time.Time `json:"expiration"`
	SignerName  string    `json:"signer_name"`
	Signature   string    `json:"signature"`
}

// RR is one resource record used in proofs.
type RR struct {
	Name string `json:"name"`
	Type uint16 `json:"type"`
	Data string `json:"data"`
}

// Question is the name whose non existence is being proven.
type Question struct {
	Name string `json:"name"`
	Type uint16 `json:"type"`
}

// ZoneState is the cached verification result of one zone.
type ZoneState struct {
	Zone       string    `json:"zone"`
	Secure     bool      `json:"secure"`
	Depth      int       `json:"depth"`
	Keys       []DNSKEY  `json:"keys"`
	Iterations int       `json:"iterations"`
	VerifiedAt time.Time `json:"verified_at"`
}

// ChainState is the full exported state of the walker.
type ChainState struct {
	Zones        []ZoneState  `json:"zones"`
	Anchor       TrustAnchor  `json:"anchor"`
	Pending      *TrustAnchor `json:"pending,omitempty"`
	OverlapUntil time.Time    `json:"overlap_until"`
}

// Walker verifies delegation chains and caches the secure zones.
type Walker struct {
	anchor TrustAnchor
	limits WalkerLimits
}

// NewWalker builds a walker anchored at the given trust anchor.
func NewWalker(anchor TrustAnchor, limits WalkerLimits) *Walker {
	return &Walker{anchor: anchor, limits: limits}
}

// Walk verifies the delegation path from the anchor to the named zone.
func (w *Walker) Walk(zone string, now time.Time) (ChainState, error) {
	return ChainState{}, errNotImplemented
}

// VerifyRRSet checks the signatures attached to one rrset.
func (w *Walker) VerifyRRSet(rrs []RR, sigs []RRSIG, keys []DNSKEY) error {
	return errNotImplemented
}

// VerifyDenial checks an NSEC or NSEC3 proof for a negative answer.
func (w *Walker) VerifyDenial(q Question, nsec []RR) error {
	return errNotImplemented
}

// RotateAnchor starts an overlapping rollover to the next trust anchor.
func (w *Walker) RotateAnchor(next TrustAnchor) error {
	return errNotImplemented
}

// Anchor reads the currently effective trust anchor.
func (w *Walker) Anchor() TrustAnchor {
	return TrustAnchor{}
}

// Secure reports whether a zone is already verified and cached.
func (w *Walker) Secure(zone string) bool {
	return false
}

// Depth reports the cached chain depth of a zone.
func (w *Walker) Depth(zone string) int {
	return 0
}

// Snapshot serialises the chain state ordered by zone.
func (w *Walker) Snapshot() (ChainState, error) {
	return ChainState{}, errNotImplemented
}

// Restore replaces the whole chain state with a snapshot, all or nothing.
func (w *Walker) Restore(state ChainState) error {
	return errNotImplemented
}

// Reset drops one cached zone.
func (w *Walker) Reset(zone string) bool {
	return false
}

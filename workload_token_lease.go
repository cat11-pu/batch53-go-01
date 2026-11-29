// Package task issues and renews short lived workload tokens. Every lease is
// one renewal chain: a fixed single use TTL, an absolute chain deadline that
// renewal never extends, and a chain wide revocation that kills every token.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that still needs to be written.
var errNotImplemented = errors.New("not implemented")

// Errors returned by the controller.
var (
	ErrInvalidRequest   = errors.New("lease request is invalid")
	ErrBadProof         = errors.New("proof material does not match the workload")
	ErrLifetimeExceeded = errors.New("chain lifetime would be exceeded")
	ErrChainLimit       = errors.New("workload reached its active chain cap")
	ErrChainTooLong     = errors.New("chain reached its token cap")
	ErrUnknownToken     = errors.New("token was never issued")
	ErrUnknownLease     = errors.New("lease was never issued")
	ErrTokenSuperseded  = errors.New("token was already renewed")
	ErrTokenExpired     = errors.New("token has expired")
	ErrChainRevoked     = errors.New("lease chain is revoked")
	ErrSnapshotCorrupt  = errors.New("snapshot payload is invalid")
	ErrClosed           = errors.New("controller is closed")
)

// StatusActive is the only status a usable token reports.
const StatusActive = "active"

// LeaseRequest is one issuance request of a workload.
type LeaseRequest struct {
	Workload string        `json:"workload"`
	Audience string        `json:"audience"`
	TTL      time.Duration `json:"ttl"`
	Proof    string        `json:"proof"`
}

// LeaseToken is one token of a renewal chain.
type LeaseToken struct {
	ID        string    `json:"id"`
	LeaseID   string    `json:"lease_id"`
	Workload  string    `json:"workload"`
	Audience  string    `json:"audience"`
	Depth     int       `json:"depth"`
	ExpiresAt time.Time `json:"expires_at"`
	NotAfter  time.Time `json:"not_after"`
}

// LeaseState is the introspection view of one token.
type LeaseState struct {
	TokenID   string    `json:"token_id"`
	LeaseID   string    `json:"lease_id"`
	Workload  string    `json:"workload"`
	Audience  string    `json:"audience"`
	Status    string    `json:"status"`
	Depth     int       `json:"depth"`
	ExpiresAt time.Time `json:"expires_at"`
	NotAfter  time.Time `json:"not_after"`
}

// LeaseStats aggregates the counters of the controller.
type LeaseStats struct {
	Chains  int `json:"chains"`
	Tokens  int `json:"tokens"`
	Issued  int `json:"issued"`
	Renewed int `json:"renewed"`
	Revoked int `json:"revoked"`
}

// LeaseConfig bounds the chains per workload, the chain length and the
// absolute chain lifetime.
type LeaseConfig struct {
	MaxChainsPerWorkload int           `json:"max_chains_per_workload"`
	MaxChainLength       int           `json:"max_chain_length"`
	MaxLeaseLifetime     time.Duration `json:"max_lease_lifetime"`
}

// LeaseController owns the chains, the tokens and the counters.
type LeaseController struct {
	cfg LeaseConfig
}

// NewLeaseController builds an empty controller with the given bounds.
func NewLeaseController(cfg LeaseConfig) *LeaseController {
	return &LeaseController{cfg: cfg}
}

// Issue opens a new chain with its first token.
func (c *LeaseController) Issue(req LeaseRequest) (LeaseToken, error) {
	return LeaseToken{}, errNotImplemented
}

// Renew trades one token for its successor inside the same chain.
func (c *LeaseController) Renew(tokenID, proof string) (LeaseToken, error) {
	return LeaseToken{}, errNotImplemented
}

// Revoke retires a whole chain.
func (c *LeaseController) Revoke(leaseID, reason string) error {
	return errNotImplemented
}

// Introspect reports the state of one usable token.
func (c *LeaseController) Introspect(token string) (LeaseState, error) {
	return LeaseState{}, errNotImplemented
}

// ExpireAt reports the single use expiry of one token.
func (c *LeaseController) ExpireAt(tokenID string) (time.Time, bool) {
	return time.Time{}, false
}

// Chain lists the token ids of one chain in issue order.
func (c *LeaseController) Chain(leaseID string) ([]string, error) {
	return nil, errNotImplemented
}

// Stats returns a snapshot of the counters.
func (c *LeaseController) Stats() LeaseStats {
	return LeaseStats{}
}

// Snapshot serialises the chains, the tokens and the counters.
func (c *LeaseController) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (c *LeaseController) Restore(data []byte) error {
	return errNotImplemented
}

// Close seals the controller against further writes.
func (c *LeaseController) Close() error {
	return errNotImplemented
}

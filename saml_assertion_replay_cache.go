// Package task deduplicates SAML assertions on the service provider side: it
// ties a response to the request that opened it, enforces the time window, and
// keeps every accepted assertion id in a one-shot set so a replayed assertion
// cannot open a second session.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that still needs to be written.
var errNotImplemented = errors.New("not implemented")

// Errors returned by the ledger.
var (
	ErrEmptyAssertion      = errors.New("assertion id is required")
	ErrEmptyRelayState     = errors.New("relay state is required")
	ErrDuplicateRelay      = errors.New("relay state is already in flight")
	ErrBadTTL              = errors.New("ttl must be positive")
	ErrBadExpiry           = errors.New("assertion expiry must be set")
	ErrNoPendingRequest    = errors.New("no pending request matches the response")
	ErrDestinationMismatch = errors.New("destination does not match this service")
	ErrAudienceMismatch    = errors.New("audience does not match this service")
	ErrNotYetValid         = errors.New("assertion is not valid yet")
	ErrExpired             = errors.New("assertion has expired")
	ErrReplay              = errors.New("assertion already opened a session")
	ErrCacheFull           = errors.New("one-shot assertion set is full")
	ErrPendingFull         = errors.New("pending request table is full")
	ErrUnknownTicket       = errors.New("unknown ticket")
	ErrSnapshotCorrupt     = errors.New("snapshot payload is invalid")
	ErrClosed              = errors.New("assertion ledger is closed")
)

// Response is one assertion response posted to the assertion consumer service.
type Response struct {
	AssertionID  string    `json:"assertion_id"`
	InResponseTo string    `json:"in_response_to"`
	Issuer       string    `json:"issuer"`
	Destination  string    `json:"destination"`
	Audience     string    `json:"audience"`
	Subject      string    `json:"subject"`
	NotBefore    time.Time `json:"not_before"`
	NotOnOrAfter time.Time `json:"not_on_or_after"`
}

// PendingRequest is the state of one authentication request sent to the IdP.
type PendingRequest struct {
	ID         string    `json:"id"`
	RelayState string    `json:"relay_state"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// Receipt is the record of one accepted assertion.
type Receipt struct {
	ID          string    `json:"id"`
	AssertionID string    `json:"assertion_id"`
	RequestID   string    `json:"request_id"`
	Issuer      string    `json:"issuer"`
	Subject     string    `json:"subject"`
	Completed   bool      `json:"completed"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// TicketConfig bounds the one-shot set, the pending table and the clock skew.
type TicketConfig struct {
	MaxAssertions int           `json:"max_assertions"`
	MaxPending    int           `json:"max_pending"`
	ClockSkew     time.Duration `json:"clock_skew"`
	Destination   string        `json:"destination"`
	Audience      string        `json:"audience"`
}

// AssertionTicket owns the pending requests, the accepted receipts and the
// one-shot assertion id set.
type AssertionTicket struct {
	cfg TicketConfig
}

// NewAssertionTicket builds an empty ledger with the given bounds.
func NewAssertionTicket(cfg TicketConfig) *AssertionTicket {
	return &AssertionTicket{cfg: cfg}
}

// Begin opens one authentication request and remembers its relay state.
func (a *AssertionTicket) Begin(relayState string, ttl time.Duration) (PendingRequest, error) {
	return PendingRequest{}, errNotImplemented
}

// Accept validates one assertion response and reserves its assertion id.
func (a *AssertionTicket) Accept(resp Response) (Receipt, error) {
	return Receipt{}, errNotImplemented
}

// CheckReplay reports whether the assertion id is already reserved.
func (a *AssertionTicket) CheckReplay(assertionID string, notOnOrAfter time.Time) (bool, error) {
	return false, errNotImplemented
}

// Complete marks the session of one ticket as established.
func (a *AssertionTicket) Complete(ticketID string) error {
	return errNotImplemented
}

// PurgeExpired drops expired assertion records and expired pending requests.
func (a *AssertionTicket) PurgeExpired(now time.Time) int {
	return 0
}

// Pending reads one pending request.
func (a *AssertionTicket) Pending(id string) (PendingRequest, bool) {
	return PendingRequest{}, false
}

// PendingCount reports how many authentication requests are still in flight.
func (a *AssertionTicket) PendingCount() int {
	return 0
}

// Receipt reads one accepted assertion record.
func (a *AssertionTicket) Receipt(id string) (Receipt, bool) {
	return Receipt{}, false
}

// Snapshot serialises the one-shot set, the pending table and the receipts.
func (a *AssertionTicket) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (a *AssertionTicket) Restore(data []byte) error {
	return errNotImplemented
}

// Close seals the ledger against further writes.
func (a *AssertionTicket) Close() error {
	return errNotImplemented
}

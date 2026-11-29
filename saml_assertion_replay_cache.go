// Package task deduplicates SAML assertions on the service provider side: it
// ties a response to the request that opened it, enforces the time window, and
// keeps every accepted assertion id in a one-shot set so a replayed assertion
// cannot open a second session.
package task

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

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
	mu         sync.Mutex
	cfg        TicketConfig
	pending    map[string]PendingRequest
	relay      map[string]string
	assertions map[string]time.Time
	receipts   map[string]Receipt
	fulfilled  map[string]struct{}
	closed     bool
}

// NewAssertionTicket builds an empty ledger with the given bounds.
func NewAssertionTicket(cfg TicketConfig) *AssertionTicket {
	return &AssertionTicket{
		cfg:        cfg,
		pending:    make(map[string]PendingRequest),
		relay:      make(map[string]string),
		assertions: make(map[string]time.Time),
		receipts:   make(map[string]Receipt),
		fulfilled:  make(map[string]struct{}),
	}
}

// Begin opens one authentication request and remembers its relay state.
func (a *AssertionTicket) Begin(relayState string, ttl time.Duration) (PendingRequest, error) {
	relayState = strings.TrimSpace(relayState)
	if relayState == "" {
		return PendingRequest{}, ErrEmptyRelayState
	}
	if ttl <= 0 {
		return PendingRequest{}, ErrBadTTL
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return PendingRequest{}, ErrClosed
	}
	if _, ok := a.relay[relayState]; ok {
		return PendingRequest{}, ErrDuplicateRelay
	}
	if len(a.pending) >= a.cfg.MaxPending {
		return PendingRequest{}, ErrPendingFull
	}
	pr := PendingRequest{
		ID:         newID("req"),
		RelayState: relayState,
		ExpiresAt:  time.Now().Add(ttl),
	}
	a.pending[pr.ID] = pr
	a.relay[relayState] = pr.ID
	return pr, nil
}

// Accept validates one assertion response and reserves its assertion id.
func (a *AssertionTicket) Accept(resp Response) (Receipt, error) {
	if resp.AssertionID == "" {
		return Receipt{}, ErrEmptyAssertion
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return Receipt{}, ErrClosed
	}
	if _, ok := a.fulfilled[resp.InResponseTo]; ok {
		return Receipt{}, ErrReplay
	}
	pr, ok := a.pending[resp.InResponseTo]
	if !ok {
		return Receipt{}, ErrNoPendingRequest
	}
	if resp.Destination != a.cfg.Destination {
		return Receipt{}, ErrDestinationMismatch
	}
	if resp.Audience != a.cfg.Audience {
		return Receipt{}, ErrAudienceMismatch
	}
	now := time.Now()
	if resp.NotBefore.After(now.Add(a.cfg.ClockSkew)) {
		return Receipt{}, ErrNotYetValid
	}
	if !resp.NotOnOrAfter.After(now.Add(-a.cfg.ClockSkew)) {
		return Receipt{}, ErrExpired
	}
	if _, ok := a.assertions[resp.AssertionID]; ok {
		return Receipt{}, ErrReplay
	}
	if len(a.assertions) >= a.cfg.MaxAssertions {
		return Receipt{}, ErrCacheFull
	}
	receipt := Receipt{
		ID:          newID("tk"),
		AssertionID: resp.AssertionID,
		RequestID:   pr.ID,
		Issuer:      resp.Issuer,
		Subject:     resp.Subject,
		Completed:   false,
		ExpiresAt:   resp.NotOnOrAfter,
	}
	a.assertions[resp.AssertionID] = resp.NotOnOrAfter
	a.receipts[receipt.ID] = receipt
	a.fulfilled[pr.ID] = struct{}{}
	delete(a.pending, pr.ID)
	delete(a.relay, pr.RelayState)
	return receipt, nil
}

// CheckReplay reports whether the assertion id is already reserved.
func (a *AssertionTicket) CheckReplay(assertionID string, notOnOrAfter time.Time) (bool, error) {
	if notOnOrAfter.IsZero() {
		return false, ErrBadExpiry
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	_, ok := a.assertions[assertionID]
	return ok, nil
}

// Complete marks the session of one ticket as established.
func (a *AssertionTicket) Complete(ticketID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return ErrClosed
	}
	receipt, ok := a.receipts[ticketID]
	if !ok {
		return ErrUnknownTicket
	}
	if receipt.Completed {
		return nil
	}
	receipt.Completed = true
	a.receipts[ticketID] = receipt
	return nil
}

// PurgeExpired drops expired assertion records and expired pending requests.
func (a *AssertionTicket) PurgeExpired(now time.Time) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	removed := 0
	for id, expiry := range a.assertions {
		if expiry.After(now) {
			continue
		}
		delete(a.assertions, id)
		removed++
	}
	for id, receipt := range a.receipts {
		if _, ok := a.assertions[receipt.AssertionID]; ok {
			continue
		}
		delete(a.receipts, id)
		delete(a.fulfilled, receipt.RequestID)
	}
	for id, pr := range a.pending {
		if pr.ExpiresAt.After(now) {
			continue
		}
		delete(a.pending, id)
		delete(a.relay, pr.RelayState)
	}
	return removed
}

// Pending reads one pending request.
func (a *AssertionTicket) Pending(id string) (PendingRequest, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	pr, ok := a.pending[id]
	return pr, ok
}

// PendingCount reports how many authentication requests are still in flight.
func (a *AssertionTicket) PendingCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.pending)
}

// Receipt reads one accepted assertion record.
func (a *AssertionTicket) Receipt(id string) (Receipt, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	receipt, ok := a.receipts[id]
	return receipt, ok
}

// snapshotState is the serialisable view of the whole ledger.
type snapshotState struct {
	Pending    []PendingRequest     `json:"pending"`
	Assertions map[string]time.Time `json:"assertions"`
	Receipts   []Receipt            `json:"receipts"`
	Fulfilled  []string             `json:"fulfilled"`
}

// snapshotEnvelope wraps the payload with a tamper-evident checksum.
type snapshotEnvelope struct {
	Payload  []byte `json:"payload"`
	Checksum string `json:"checksum"`
}

// Snapshot serialises the one-shot set, the pending table and the receipts.
func (a *AssertionTicket) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	state := snapshotState{
		Pending:    make([]PendingRequest, 0, len(a.pending)),
		Assertions: make(map[string]time.Time, len(a.assertions)),
		Receipts:   make([]Receipt, 0, len(a.receipts)),
		Fulfilled:  make([]string, 0, len(a.fulfilled)),
	}
	for _, pr := range a.pending {
		state.Pending = append(state.Pending, pr)
	}
	for id, expiry := range a.assertions {
		state.Assertions[id] = expiry
	}
	for _, receipt := range a.receipts {
		state.Receipts = append(state.Receipts, receipt)
	}
	for id := range a.fulfilled {
		state.Fulfilled = append(state.Fulfilled, id)
	}
	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	return json.Marshal(snapshotEnvelope{
		Payload:  payload,
		Checksum: hex.EncodeToString(sum[:]),
	})
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (a *AssertionTicket) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrSnapshotCorrupt
	}
	sum := sha256.Sum256(envelope.Payload)
	if !strings.EqualFold(envelope.Checksum, hex.EncodeToString(sum[:])) {
		return ErrSnapshotCorrupt
	}
	var state snapshotState
	if err := json.Unmarshal(envelope.Payload, &state); err != nil {
		return ErrSnapshotCorrupt
	}
	pending := make(map[string]PendingRequest, len(state.Pending))
	relay := make(map[string]string, len(state.Pending))
	for _, pr := range state.Pending {
		if pr.ID == "" || pr.RelayState == "" {
			return ErrSnapshotCorrupt
		}
		if _, ok := pending[pr.ID]; ok {
			return ErrSnapshotCorrupt
		}
		if _, ok := relay[pr.RelayState]; ok {
			return ErrSnapshotCorrupt
		}
		pending[pr.ID] = pr
		relay[pr.RelayState] = pr.ID
	}
	assertions := make(map[string]time.Time, len(state.Assertions))
	for id, expiry := range state.Assertions {
		if id == "" {
			return ErrSnapshotCorrupt
		}
		assertions[id] = expiry
	}
	receipts := make(map[string]Receipt, len(state.Receipts))
	for _, receipt := range state.Receipts {
		if receipt.ID == "" || receipt.AssertionID == "" {
			return ErrSnapshotCorrupt
		}
		if _, ok := receipts[receipt.ID]; ok {
			return ErrSnapshotCorrupt
		}
		if _, ok := assertions[receipt.AssertionID]; !ok {
			return ErrSnapshotCorrupt
		}
		receipts[receipt.ID] = receipt
	}
	fulfilled := make(map[string]struct{}, len(state.Fulfilled))
	for _, id := range state.Fulfilled {
		fulfilled[id] = struct{}{}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return ErrClosed
	}
	a.pending = pending
	a.relay = relay
	a.assertions = assertions
	a.receipts = receipts
	a.fulfilled = fulfilled
	return nil
}

// Close seals the ledger against further writes.
func (a *AssertionTicket) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	return nil
}

// newID returns a random identifier with the given prefix.
func newID(prefix string) string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		panic(err)
	}
	return prefix + "-" + hex.EncodeToString(buf[:])
}

package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrBadRequest    = errors.New("empty request id")
	ErrBadSelector   = errors.New("empty selector")
	ErrUnknownNonce  = errors.New("unknown nonce")
	ErrNonceReused   = errors.New("nonce reused")
	ErrExpired       = errors.New("nonce expired")
	ErrInvalidState  = errors.New("invalid nonce state")
	ErrCapacity      = errors.New("ledger capacity exceeded")
	ErrStaleState    = errors.New("stale ledger state")
	ErrNonceMismatch = errors.New("nonce missing from body")
)

// NonceState describes where a nonce sits in the issue/mark/consume lifecycle.
type NonceState string

const (
	StateIssued   NonceState = "issued"
	StateMarked   NonceState = "marked"
	StateConsumed NonceState = "consumed"
	StateExpired  NonceState = "expired"
)

// Nonce is one one-shot value handed to a response.
type Nonce struct {
	Value    string
	ReqID    string
	State    NonceState
	Marker   string
	IssuedAt time.Time
}

// Verdict is the outcome of a consume or audit decision.
type Verdict struct {
	Allowed bool
	Count   int
	Reason  string
}

// LedgerState is a point-in-time copy of the ledger contents.
type LedgerState struct {
	Generation uint64
	Entries    []Nonce
	TTL        time.Duration
	Capacity   int
}

// LedgerStats reports live, consumed and evicted counters.
type LedgerStats struct {
	Live     int
	Consumed int
	Evicted  int
}

// Option configures a Ledger.
type Option func(*ledgerConfig)

type ledgerConfig struct {
	ttl      time.Duration
	capacity int
	base     string
	now      func() time.Time
}

// Ledger issues CSP nonces per response and records how each one is used.
type Ledger struct {
	cfg ledgerConfig
}

// NewNonceLedger builds a ledger with the supplied options applied.
func NewNonceLedger(opts ...Option) *Ledger {
	return &Ledger{}
}

// WithTTL bounds how long an issued nonce stays usable.
func WithTTL(d time.Duration) Option {
	return func(c *ledgerConfig) {}
}

// WithCapacity bounds the number of live nonce entries.
func WithCapacity(n int) Option {
	return func(c *ledgerConfig) {}
}

// WithPolicy seeds the base policy the nonce directive is merged into.
func WithPolicy(base string) Option {
	return func(c *ledgerConfig) {}
}

// WithClock replaces the time source used for issue and expiry checks.
func WithClock(now func() time.Time) Option {
	return func(c *ledgerConfig) {}
}

// Issue records a new nonce for the given request identifier.
func (l *Ledger) Issue(reqID string) (Nonce, error) {
	return Nonce{}, errNotImplemented
}

// Mark records a script selector that references the nonce.
func (l *Ledger) Mark(n Nonce, sel string) (Nonce, error) {
	return Nonce{}, errNotImplemented
}

// Consume closes the nonce once and reports the recorded verdict on replay.
func (l *Ledger) Consume(n Nonce) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// Header renders the policy header carrying the nonce directive.
func (l *Ledger) Header(n Nonce) (string, error) {
	return "", errNotImplemented
}

// Audit checks whether the response body references the nonce.
func (l *Ledger) Audit(body string, n Nonce) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// Snapshot copies the current ledger contents.
func (l *Ledger) Snapshot() (LedgerState, error) {
	return LedgerState{}, errNotImplemented
}

// Restore replaces the ledger contents with a previous snapshot.
func (l *Ledger) Restore(st LedgerState) error {
	return errNotImplemented
}

// Stats reports the current counters.
func (l *Ledger) Stats() LedgerStats {
	return LedgerStats{}
}

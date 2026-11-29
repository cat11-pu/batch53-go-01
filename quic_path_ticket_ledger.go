package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrEmptyConnID  = errors.New("empty connection id")
	ErrBadPath      = errors.New("bad path address")
	ErrTicketExists = errors.New("ticket already exists")
	ErrTicketLimit  = errors.New("ticket limit exceeded")
	ErrStateInvalid = errors.New("invalid ledger state")
)

// PathAddr is one network path of a connection.
type PathAddr struct {
	IP   string
	Port int
}

// String renders the path as host:port.
func (p PathAddr) String() string { return "" }

// PathTicket binds a connection to one verified path.
type PathTicket struct {
	ID       string
	ConnID   []byte
	Path     PathAddr
	Issued   time.Time
	Expires  time.Time
	Redeemed bool
	Retired  bool
}

// Redeem rejection reasons.
const (
	ReasonExpired      = "expired"
	ReasonConsumed     = "consumed"
	ReasonPathMismatch = "path-mismatch"
	ReasonUnknown      = "unknown"
	ReasonRetired      = "retired"
)

// RedeemResult is the outcome of one redemption attempt.
type RedeemResult struct {
	OK     bool
	Reason string
}

// LedgerConfig carries the TTL and the two capacity limits.
type LedgerConfig struct {
	TTL        time.Duration
	MaxPerConn int
	MaxTotal   int
}

// Option adjusts a LedgerConfig at construction time.
type Option func(*LedgerConfig)

// WithTicketTTL sets the absolute ticket lifetime.
func WithTicketTTL(d time.Duration) Option { return func(*LedgerConfig) {} }

// WithMaxTicketsPerConn sets the per-connection ticket limit.
func WithMaxTicketsPerConn(n int) Option { return func(*LedgerConfig) {} }

// WithMaxTotalTickets sets the ledger-wide ticket limit.
func WithMaxTotalTickets(n int) Option { return func(*LedgerConfig) {} }

// Ledger issues and redeems path validation tickets.
type Ledger struct {
	cfg LedgerConfig
}

// NewLedger builds a Ledger with the given limits.
func NewLedger(cfg LedgerConfig, opts ...Option) *Ledger { return &Ledger{cfg: cfg} }

// Issue creates one ticket bound to the connection and path.
func (l *Ledger) Issue(connID []byte, path PathAddr, now time.Time) (PathTicket, error) {
	return PathTicket{}, errNotImplemented
}

// Redeem consumes a ticket for the given path.
func (l *Ledger) Redeem(ticket PathTicket, path PathAddr, now time.Time) (RedeemResult, error) {
	return RedeemResult{}, errNotImplemented
}

// Retire marks every ticket of a connection as retired.
func (l *Ledger) Retire(connID []byte) int { return 0 }

// Snapshot returns a stable copy of every stored ticket.
func (l *Ledger) Snapshot() ([]PathTicket, error) { return nil, errNotImplemented }

// Restore replaces the ledger contents with the given tickets.
func (l *Ledger) Restore(tickets []PathTicket) error { return errNotImplemented }

// Sweep removes expired tickets and reports how many were removed.
func (l *Ledger) Sweep(now time.Time) int { return 0 }

// Active reports the redeemable ticket count of a connection.
func (l *Ledger) Active(connID []byte) int { return 0 }

// Tickets reports the total number of stored tickets.
func (l *Ledger) Tickets() int { return 0 }

// ConnKey normalises a connection ID for use as a map key.
func ConnKey(connID []byte) string { return "" }

// Package task brokers single use cross domain SSO tickets: it issues a ticket
// from a central session to one participant domain, redeems it at most once,
// invalidates pending tickets when the central session is logged out or
// refreshed and snapshots the broker state for a restart.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that still has to be written.
var errNotImplemented = errors.New("not implemented")

// Errors returned by the broker.
var (
	ErrBadDomain          = errors.New("target domain is not registered")
	ErrUnknownSession     = errors.New("central session is unknown")
	ErrSessionInactive    = errors.New("central session is no longer active")
	ErrUnknownTicket      = errors.New("domain ticket is unknown")
	ErrTicketRedeemed     = errors.New("domain ticket was already redeemed")
	ErrTicketRevoked      = errors.New("domain ticket has been revoked")
	ErrTicketExpired      = errors.New("domain ticket has expired")
	ErrTicketStale        = errors.New("domain ticket belongs to an old session version")
	ErrPendingLimit       = errors.New("pending ticket limit reached for the domain")
	ErrSessionTicketLimit = errors.New("ticket limit reached for the central session")
	ErrBadSnapshot        = errors.New("snapshot payload is invalid")
)

// DomainTicket is one single use login ticket for a participant domain.
type DomainTicket struct {
	ID        string    `json:"id"`
	SessionID string    `json:"session_id"`
	Domain    string    `json:"domain"`
	Version   int       `json:"version"`
	IssuedAt  time.Time `json:"issued_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Redeemed  bool      `json:"redeemed"`
	Revoked   bool      `json:"revoked"`
}

// LocalSession is the session handed to a participant domain.
type LocalSession struct {
	ID        string    `json:"id"`
	Account   string    `json:"account"`
	Domain    string    `json:"domain"`
	TicketID  string    `json:"ticket_id"`
	IssuedAt  time.Time `json:"issued_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// SessionInfo is the state of one central identity session.
type SessionInfo struct {
	SessionID string    `json:"session_id"`
	Account   string    `json:"account"`
	Version   int       `json:"version"`
	Active    bool      `json:"active"`
	IssuedAt  time.Time `json:"issued_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// BrokerConfig bounds ticket lifetime and per domain ticket counts.
type BrokerConfig struct {
	TicketTTL            time.Duration `json:"ticket_ttl"`
	SessionTTL           time.Duration `json:"session_ttl"`
	MaxPendingPerDomain  int           `json:"max_pending_per_domain"`
	MaxTicketsPerSession int           `json:"max_tickets_per_session"`
}

// SSOTicketBroker owns sessions, tickets and local sessions.
type SSOTicketBroker struct {
	cfg BrokerConfig
}

// NewSSOTicketBroker builds a broker with the given policy.
func NewSSOTicketBroker(cfg BrokerConfig) *SSOTicketBroker {
	return &SSOTicketBroker{cfg: cfg}
}

// RegisterDomain adds one participant domain to the trust list.
func (b *SSOTicketBroker) RegisterDomain(domain string) error {
	return errNotImplemented
}

// Domains lists the registered participant domains in ascending order.
func (b *SSOTicketBroker) Domains() []string {
	return nil
}

// OpenSession starts a central identity session for one account.
func (b *SSOTicketBroker) OpenSession(accountID string) (SessionInfo, error) {
	return SessionInfo{}, errNotImplemented
}

// Logout ends a central session and revokes its pending tickets.
func (b *SSOTicketBroker) Logout(centralSessionID string) error {
	return errNotImplemented
}

// Issue mints a single use ticket for one participant domain.
func (b *SSOTicketBroker) Issue(centralSessionID, targetDomain string) (DomainTicket, error) {
	return DomainTicket{}, errNotImplemented
}

// Redeem exchanges a ticket for a local session at the given moment.
func (b *SSOTicketBroker) Redeem(ticketID, domain string, now time.Time) (LocalSession, error) {
	return LocalSession{}, errNotImplemented
}

// InvalidateBySession revokes every pending ticket of one central session.
func (b *SSOTicketBroker) InvalidateBySession(centralSessionID string) int {
	return 0
}

// Refresh advances the version of a central session and extends its lifetime.
func (b *SSOTicketBroker) Refresh(centralSessionID string) (SessionInfo, error) {
	return SessionInfo{}, errNotImplemented
}

// Pending counts the unredeemed tickets issued for one domain.
func (b *SSOTicketBroker) Pending(domain string) int {
	return 0
}

// Ticket reads one domain ticket.
func (b *SSOTicketBroker) Ticket(ticketID string) (DomainTicket, bool) {
	return DomainTicket{}, false
}

// Session reads one central session.
func (b *SSOTicketBroker) Session(centralSessionID string) (SessionInfo, bool) {
	return SessionInfo{}, false
}

// LocalSession reads one local session handed out by a redemption.
func (b *SSOTicketBroker) LocalSession(localID string) (LocalSession, bool) {
	return LocalSession{}, false
}

// Snapshot serialises sessions, tickets and local sessions.
func (b *SSOTicketBroker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (b *SSOTicketBroker) Restore(data []byte) error {
	return errNotImplemented
}

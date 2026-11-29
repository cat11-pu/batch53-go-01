// Package task brokers single use cross domain SSO tickets: it issues a ticket
// from a central session to one participant domain, redeems it at most once,
// invalidates pending tickets when the central session is logged out or
// refreshed and snapshots the broker state for a restart.
package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"
)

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

// brokerSnapshot is the on wire representation of the whole broker state.
type brokerSnapshot struct {
	Domains       []string       `json:"domains"`
	Sessions      []SessionInfo  `json:"sessions"`
	Tickets       []DomainTicket `json:"tickets"`
	LocalSessions []LocalSession `json:"local_sessions"`
}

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
	mu sync.RWMutex

	cfg BrokerConfig

	domains       map[string]struct{}
	sessions      map[string]SessionInfo
	tickets       map[string]DomainTicket
	localSessions map[string]LocalSession
}

// NewSSOTicketBroker builds a broker with the given policy.
func NewSSOTicketBroker(cfg BrokerConfig) *SSOTicketBroker {
	return &SSOTicketBroker{
		cfg:           cfg,
		domains:       make(map[string]struct{}),
		sessions:      make(map[string]SessionInfo),
		tickets:       make(map[string]DomainTicket),
		localSessions: make(map[string]LocalSession),
	}
}

// newID mints a random identifier with a human readable prefix.
func newID(prefix string) string {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(raw)
}

// pendingLocked counts the live (neither redeemed nor revoked) tickets of a
// domain. The caller must hold b.mu.
func (b *SSOTicketBroker) pendingLocked(domain string) int {
	count := 0
	for _, ticket := range b.tickets {
		if ticket.Domain == domain && !ticket.Redeemed && !ticket.Revoked {
			count++
		}
	}
	return count
}

// revokePendingLocked marks every live ticket of a central session as revoked
// and returns how many tickets were invalidated. The caller must hold b.mu.
func (b *SSOTicketBroker) revokePendingLocked(centralSessionID string) int {
	count := 0
	for id, ticket := range b.tickets {
		if ticket.SessionID != centralSessionID || ticket.Redeemed || ticket.Revoked {
			continue
		}
		ticket.Revoked = true
		b.tickets[id] = ticket
		count++
	}
	return count
}

// RegisterDomain adds one participant domain to the trust list.
func (b *SSOTicketBroker) RegisterDomain(domain string) error {
	if domain == "" {
		return ErrBadDomain
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.domains[domain] = struct{}{}
	return nil
}

// Domains lists the registered participant domains in ascending order.
func (b *SSOTicketBroker) Domains() []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	domains := make([]string, 0, len(b.domains))
	for domain := range b.domains {
		domains = append(domains, domain)
	}
	sort.Strings(domains)
	return domains
}

// OpenSession starts a central identity session for one account.
func (b *SSOTicketBroker) OpenSession(accountID string) (SessionInfo, error) {
	now := time.Now()
	session := SessionInfo{
		SessionID: newID("sess-"),
		Account:   accountID,
		Version:   1,
		Active:    true,
		IssuedAt:  now,
		ExpiresAt: now.Add(b.cfg.SessionTTL),
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sessions[session.SessionID] = session
	return session, nil
}

// Logout ends a central session and revokes its pending tickets.
func (b *SSOTicketBroker) Logout(centralSessionID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	session, ok := b.sessions[centralSessionID]
	if !ok {
		return ErrUnknownSession
	}
	session.Active = false
	b.sessions[centralSessionID] = session
	b.revokePendingLocked(centralSessionID)
	return nil
}

// Issue mints a single use ticket for one participant domain.
func (b *SSOTicketBroker) Issue(centralSessionID, targetDomain string) (DomainTicket, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	session, ok := b.sessions[centralSessionID]
	if !ok {
		return DomainTicket{}, ErrUnknownSession
	}
	if !session.Active {
		return DomainTicket{}, ErrSessionInactive
	}
	if _, ok := b.domains[targetDomain]; !ok {
		return DomainTicket{}, ErrBadDomain
	}
	if b.pendingLocked(targetDomain) >= b.cfg.MaxPendingPerDomain {
		return DomainTicket{}, ErrPendingLimit
	}
	sessionTickets := 0
	for _, ticket := range b.tickets {
		if ticket.SessionID == centralSessionID {
			sessionTickets++
		}
	}
	if sessionTickets >= b.cfg.MaxTicketsPerSession {
		return DomainTicket{}, ErrSessionTicketLimit
	}
	now := time.Now()
	ticket := DomainTicket{
		ID:        newID("ticket-"),
		SessionID: centralSessionID,
		Domain:    targetDomain,
		Version:   session.Version,
		IssuedAt:  now,
		ExpiresAt: now.Add(b.cfg.TicketTTL),
	}
	b.tickets[ticket.ID] = ticket
	return ticket, nil
}

// Redeem exchanges a ticket for a local session at the given moment.
func (b *SSOTicketBroker) Redeem(ticketID, domain string, now time.Time) (LocalSession, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ticket, ok := b.tickets[ticketID]
	if !ok {
		return LocalSession{}, ErrUnknownTicket
	}
	if ticket.Revoked {
		return LocalSession{}, ErrTicketRevoked
	}
	if ticket.Redeemed {
		return LocalSession{}, ErrTicketRedeemed
	}
	if !now.Before(ticket.ExpiresAt) {
		return LocalSession{}, ErrTicketExpired
	}
	if ticket.Domain != domain {
		return LocalSession{}, ErrBadDomain
	}
	session, ok := b.sessions[ticket.SessionID]
	if !ok || session.Version != ticket.Version {
		return LocalSession{}, ErrTicketStale
	}

	ticket.Redeemed = true
	b.tickets[ticket.ID] = ticket
	local := LocalSession{
		ID:        newID("local-"),
		Account:   session.Account,
		Domain:    ticket.Domain,
		TicketID:  ticket.ID,
		IssuedAt:  now,
		ExpiresAt: now.Add(b.cfg.SessionTTL),
	}
	b.localSessions[local.ID] = local
	return local, nil
}

// InvalidateBySession revokes every pending ticket of one central session.
func (b *SSOTicketBroker) InvalidateBySession(centralSessionID string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.sessions[centralSessionID]; !ok {
		return 0
	}
	return b.revokePendingLocked(centralSessionID)
}

// Refresh advances the version of a central session and extends its lifetime.
func (b *SSOTicketBroker) Refresh(centralSessionID string) (SessionInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	session, ok := b.sessions[centralSessionID]
	if !ok {
		return SessionInfo{}, ErrUnknownSession
	}
	if !session.Active {
		return SessionInfo{}, ErrSessionInactive
	}
	session.Version++
	session.ExpiresAt = time.Now().Add(b.cfg.SessionTTL)
	b.sessions[centralSessionID] = session
	for id, ticket := range b.tickets {
		if ticket.SessionID != centralSessionID || ticket.Redeemed || ticket.Revoked {
			continue
		}
		if ticket.Version != session.Version {
			ticket.Revoked = true
			b.tickets[id] = ticket
		}
	}
	return session, nil
}

// Pending counts the unredeemed tickets issued for one domain.
func (b *SSOTicketBroker) Pending(domain string) int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.pendingLocked(domain)
}

// Ticket reads one domain ticket.
func (b *SSOTicketBroker) Ticket(ticketID string) (DomainTicket, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	ticket, ok := b.tickets[ticketID]
	return ticket, ok
}

// Session reads one central session.
func (b *SSOTicketBroker) Session(centralSessionID string) (SessionInfo, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	session, ok := b.sessions[centralSessionID]
	return session, ok
}

// LocalSession reads one local session handed out by a redemption.
func (b *SSOTicketBroker) LocalSession(localID string) (LocalSession, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	local, ok := b.localSessions[localID]
	return local, ok
}

// Snapshot serialises sessions, tickets and local sessions.
func (b *SSOTicketBroker) Snapshot() ([]byte, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	snap := brokerSnapshot{
		Domains:       make([]string, 0, len(b.domains)),
		Sessions:      make([]SessionInfo, 0, len(b.sessions)),
		Tickets:       make([]DomainTicket, 0, len(b.tickets)),
		LocalSessions: make([]LocalSession, 0, len(b.localSessions)),
	}
	for domain := range b.domains {
		snap.Domains = append(snap.Domains, domain)
	}
	sort.Strings(snap.Domains)
	for _, session := range b.sessions {
		snap.Sessions = append(snap.Sessions, session)
	}
	for _, ticket := range b.tickets {
		snap.Tickets = append(snap.Tickets, ticket)
	}
	for _, local := range b.localSessions {
		snap.LocalSessions = append(snap.LocalSessions, local)
	}
	data, err := json.Marshal(&snap)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (b *SSOTicketBroker) Restore(data []byte) error {
	var snap brokerSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	domains := make(map[string]struct{}, len(snap.Domains))
	for _, domain := range snap.Domains {
		if domain == "" {
			return ErrBadSnapshot
		}
		domains[domain] = struct{}{}
	}
	sessions := make(map[string]SessionInfo, len(snap.Sessions))
	for _, session := range snap.Sessions {
		if session.SessionID == "" {
			return ErrBadSnapshot
		}
		sessions[session.SessionID] = session
	}
	tickets := make(map[string]DomainTicket, len(snap.Tickets))
	for _, ticket := range snap.Tickets {
		if ticket.ID == "" {
			return ErrBadSnapshot
		}
		tickets[ticket.ID] = ticket
	}
	localSessions := make(map[string]LocalSession, len(snap.LocalSessions))
	for _, local := range snap.LocalSessions {
		if local.ID == "" {
			return ErrBadSnapshot
		}
		localSessions[local.ID] = local
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.domains = domains
	b.sessions = sessions
	b.tickets = tickets
	b.localSessions = localSessions
	return nil
}

// Package task runs a password reset ceremony: it issues tickets carrying a
// verification code, verifies them, completes them exactly once, supersedes
// older tickets, revokes the sessions of the account and snapshots the whole
// ceremony state for a restart.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that still has to be written.
var errNotImplemented = errors.New("not implemented")

// Delivery channels accepted by the ceremony.
const (
	ChannelEmail = "email"
	ChannelSMS   = "sms"
	ChannelVoice = "voice"
)

// CeremonyState is the lifecycle position of one reset ticket.
type CeremonyState string

// Ticket states.
const (
	StateIssued     CeremonyState = "issued"
	StateVerified   CeremonyState = "verified"
	StateCompleted  CeremonyState = "completed"
	StateCancelled  CeremonyState = "cancelled"
	StateExpired    CeremonyState = "expired"
	StateSuperseded CeremonyState = "superseded"
	StateBurned     CeremonyState = "burned"
)

// Errors returned by the ceremony.
var (
	ErrBadAccount       = errors.New("account id is empty")
	ErrBadChannel       = errors.New("delivery channel is not supported")
	ErrUnknownTicket    = errors.New("reset ticket is unknown")
	ErrBadCode          = errors.New("verification code does not match")
	ErrWrongState       = errors.New("reset ticket is not in a usable state")
	ErrTicketExpired    = errors.New("reset ticket has expired")
	ErrAlreadyCompleted = errors.New("reset ticket was already completed")
	ErrBadSecret        = errors.New("new secret is empty")
	ErrPendingLimit     = errors.New("pending ticket limit reached for the account")
	ErrAccountLocked    = errors.New("account is locked")
	ErrBadSnapshot      = errors.New("snapshot payload is invalid")
)

// ResetTicket is one password reset ceremony.
type ResetTicket struct {
	ID        string        `json:"id"`
	Account   string        `json:"account"`
	Channel   string        `json:"channel"`
	Code      string        `json:"code"`
	State     CeremonyState `json:"state"`
	Attempts  int           `json:"attempts"`
	IssuedAt  time.Time     `json:"issued_at"`
	ExpiresAt time.Time     `json:"expires_at"`
}

// Result reports what one completed ceremony changed.
type Result struct {
	TicketID        string    `json:"ticket_id"`
	Account         string    `json:"account"`
	SecretVersion   int       `json:"secret_version"`
	RevokedSessions int       `json:"revoked_sessions"`
	RevokedTickets  int       `json:"revoked_tickets"`
	CompletedAt     time.Time `json:"completed_at"`
}

// CeremonyConfig bounds ticket lifetime, attempts and pending tickets.
type CeremonyConfig struct {
	TicketTTL            time.Duration `json:"ticket_ttl"`
	MaxAttempts          int           `json:"max_attempts"`
	MaxPendingPerAccount int           `json:"max_pending_per_account"`
	Cooldown             time.Duration `json:"cooldown"`
}

// PasswordResetCeremony owns tickets, sessions, account locks and secrets.
type PasswordResetCeremony struct {
	cfg CeremonyConfig
}

// NewPasswordResetCeremony builds a ceremony with the given policy.
func NewPasswordResetCeremony(cfg CeremonyConfig) *PasswordResetCeremony {
	return &PasswordResetCeremony{cfg: cfg}
}

// Request issues a new ticket for one account and delivery channel.
func (c *PasswordResetCeremony) Request(accountID, channel string) (ResetTicket, error) {
	return ResetTicket{}, errNotImplemented
}

// Verify checks the code of a ticket against the current clock.
func (c *PasswordResetCeremony) Verify(ticketID, code string) (CeremonyState, error) {
	return "", errNotImplemented
}

// VerifyAt checks the code of a ticket at an explicit moment.
func (c *PasswordResetCeremony) VerifyAt(ticketID, code string, now time.Time) (CeremonyState, error) {
	return "", errNotImplemented
}

// Complete writes the new secret exactly once and clears the account sessions.
func (c *PasswordResetCeremony) Complete(ticketID, newSecret string) (Result, error) {
	return Result{}, errNotImplemented
}

// Cancel abandons one ticket that is not completed yet.
func (c *PasswordResetCeremony) Cancel(ticketID string) error {
	return errNotImplemented
}

// Sweep expires every unfinished ticket that is past its deadline.
func (c *PasswordResetCeremony) Sweep(now time.Time) int {
	return 0
}

// Ticket reads one ticket.
func (c *PasswordResetCeremony) Ticket(ticketID string) (ResetTicket, bool) {
	return ResetTicket{}, false
}

// Pending lists the unfinished tickets of one account.
func (c *PasswordResetCeremony) Pending(accountID string) []ResetTicket {
	return nil
}

// Sessions reports how many active sessions one account still has.
func (c *PasswordResetCeremony) Sessions(accountID string) int {
	return 0
}

// OpenSession registers one active session for an account.
func (c *PasswordResetCeremony) OpenSession(accountID string) (string, error) {
	return "", errNotImplemented
}

// LockAccount freezes an account so no new ticket can be requested.
func (c *PasswordResetCeremony) LockAccount(accountID string) error {
	return errNotImplemented
}

// UnlockAccount lifts an account freeze.
func (c *PasswordResetCeremony) UnlockAccount(accountID string) error {
	return errNotImplemented
}

// SecretVersion reads the current secret revision of an account.
func (c *PasswordResetCeremony) SecretVersion(accountID string) (int, bool) {
	return 0, false
}

// NextRequestAt reports when the account may request again without waiting.
func (c *PasswordResetCeremony) NextRequestAt(accountID string) (time.Time, bool) {
	return time.Time{}, false
}

// Snapshot serialises tickets, sessions, locks and secret versions.
func (c *PasswordResetCeremony) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (c *PasswordResetCeremony) Restore(data []byte) error {
	return errNotImplemented
}

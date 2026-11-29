// Package task implements the matchmaking ticket pool behind the ranked queue:
// team submission, latency bucket matching, room binding and event-log replay.
package task

import "errors"

// errNotImplemented marks behaviour that is still missing.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the ticket pool.
var (
	ErrPoolFull        = errors.New("ticket pool is full")
	ErrModeFull        = errors.New("mode bucket is full")
	ErrEmptyTeam       = errors.New("team is empty")
	ErrTeamTooLarge    = errors.New("team exceeds the size limit")
	ErrDuplicatePlayer = errors.New("player is already queued")
	ErrUnknownTicket   = errors.New("unknown ticket")
	ErrTicketNotQueued = errors.New("ticket is not queued")
	ErrBadRoom         = errors.New("room id is invalid")
	ErrRoomTaken       = errors.New("room is already bound")
	ErrBadLatency      = errors.New("latency is invalid")
	ErrBadEvent        = errors.New("ticket event log is invalid")
)

// PlayerID identifies one player account.
type PlayerID string

// TicketID identifies one queued match ticket.
type TicketID string

// RoomID identifies one match room created for a matched group.
type RoomID string

// Mode is the game mode a ticket is queued for.
type Mode string

// Modes accepted by Submit.
const (
	ModeRanked Mode = "ranked"
	ModeCasual Mode = "casual"
)

// TicketState is the lifecycle state of one ticket.
type TicketState string

// Ticket lifecycle states.
const (
	StateQueued    TicketState = "queued"
	StateMatched   TicketState = "matched"
	StateCancelled TicketState = "cancelled"
	StateExpired   TicketState = "expired"
)

// EventKind names one entry of the append-only ticket event log.
type EventKind string

// Event kinds written to the log.
const (
	EventSubmit EventKind = "submit"
	EventMatch  EventKind = "match"
	EventBind   EventKind = "bind"
	EventCancel EventKind = "cancel"
	EventExpire EventKind = "expire"
)

// PoolConfig configures one ticket pool.
type PoolConfig struct {
	MaxTickets   int
	MaxPerMode   int
	MaxTeamSize  int
	TicketTTLMS  int64
	BucketStepMS int64
}

// Ticket is the read-only view of one ticket.
type Ticket struct {
	ID         TicketID
	Team       []PlayerID
	Mode       Mode
	State      TicketState
	Room       RoomID
	Bucket     int
	EnqueuedAt int64
}

// MatchGroup is one set of tickets matched into the same room slot.
type MatchGroup struct {
	Mode    Mode
	Bucket  int
	Tickets []TicketID
}

// PoolStat is the aggregate ticket counters of one pool.
type PoolStat struct {
	Queued    int
	Matched   int
	Cancelled int
	Expired   int
	PerMode   map[Mode]int
}

// TicketEvent is one append-only log record used to rebuild a pool.
type TicketEvent struct {
	Kind   EventKind
	Ticket TicketID
	Mode   Mode
	Team   []PlayerID
	Room   RoomID
	Reason string
	At     int64
}

// MatchTicket holds the queued tickets of one matchmaking shard.
type MatchTicket struct {
	cfg PoolConfig
}

// TicketPool is the exported name MatchTicket is published under.
type TicketPool = MatchTicket

// NewTicketPool builds an empty pool with the given limits.
func NewTicketPool(cfg PoolConfig) *TicketPool {
	return &TicketPool{cfg: cfg}
}

// Submit queues one team for a mode and returns its ticket id.
func (p *TicketPool) Submit(team []PlayerID, mode Mode, now int64) (TicketID, error) {
	return "", errNotImplemented
}

// Cancel removes one queued ticket from the pool.
func (p *TicketPool) Cancel(tid TicketID, reason string) error {
	return errNotImplemented
}

// TryMatch matches at most limit groups of queued tickets.
func (p *TicketPool) TryMatch(now int64, limit int) []MatchGroup {
	return nil
}

// BindRoom attaches a room to every ticket of the matched group.
func (p *TicketPool) BindRoom(tid TicketID, room RoomID) error {
	return errNotImplemented
}

// SweepExpired expires queued tickets older than the TTL.
func (p *TicketPool) SweepExpired(now int64) int {
	return 0
}

// ReportLatency records the latest round-trip time of one player.
func (p *TicketPool) ReportLatency(pid PlayerID, ms int) error {
	return errNotImplemented
}

// Lookup returns a snapshot of one ticket.
func (p *TicketPool) Lookup(tid TicketID) (Ticket, bool) {
	return Ticket{}, false
}

// Queued lists the ticket ids waiting for a match in one mode, oldest first.
func (p *TicketPool) Queued(mode Mode) []TicketID {
	return nil
}

// Stat returns the aggregate counters of the pool.
func (p *TicketPool) Stat() PoolStat {
	return PoolStat{}
}

// Events returns a copy of the append-only event log.
func (p *TicketPool) Events() []TicketEvent {
	return nil
}

// Restore rebuilds the pool from an event log.
func (p *TicketPool) Restore(events []TicketEvent) error {
	return errNotImplemented
}

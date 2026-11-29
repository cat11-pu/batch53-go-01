// Package task implements the matchmaking ticket pool behind the ranked queue:
// team submission, latency bucket matching, room binding and event-log replay.
package task

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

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

	mu        sync.Mutex
	tickets   map[TicketID]*ticketRecord
	queues    map[Mode][]TicketID
	modes     []Mode
	teams     map[string]TicketID
	players   map[PlayerID]TicketID
	latencies map[PlayerID]int
	rooms     map[RoomID]string
	events    []TicketEvent

	nextTicket uint64
	nextSeq    uint64
	nextGroup  uint64
	lastNow    int64
}

// TicketPool is the exported name MatchTicket is published under.
type TicketPool = MatchTicket

type ticketRecord struct {
	id         TicketID
	team       []PlayerID
	mode       Mode
	state      TicketState
	room       RoomID
	bucket     int
	enqueuedAt int64
	seq        uint64
	group      *matchGroup
}

type matchGroup struct {
	key     string
	tickets []*ticketRecord
}

// NewTicketPool builds an empty pool with the given limits.
func NewTicketPool(cfg PoolConfig) *TicketPool {
	return &TicketPool{
		cfg:       cfg,
		tickets:   make(map[TicketID]*ticketRecord),
		queues:    make(map[Mode][]TicketID),
		teams:     make(map[string]TicketID),
		players:   make(map[PlayerID]TicketID),
		latencies: make(map[PlayerID]int),
		rooms:     make(map[RoomID]string),
	}
}

// Submit queues one team for a mode and returns its ticket id.
func (p *TicketPool) Submit(team []PlayerID, mode Mode, now int64) (TicketID, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(team) == 0 {
		return "", ErrEmptyTeam
	}
	if p.cfg.MaxTeamSize <= 0 || len(team) > p.cfg.MaxTeamSize {
		return "", ErrTeamTooLarge
	}

	inTeam := make(map[PlayerID]struct{}, len(team))
	for _, pid := range team {
		if _, ok := inTeam[pid]; ok {
			return "", ErrDuplicatePlayer
		}
		inTeam[pid] = struct{}{}
	}

	key := teamKey(team)
	if tid, ok := p.teams[key]; ok {
		if rec := p.tickets[tid]; rec != nil && rec.isActive() {
			return tid, nil
		}
		delete(p.teams, key)
	}

	for _, pid := range team {
		if tid, ok := p.players[pid]; ok {
			if rec := p.tickets[tid]; rec != nil && rec.isActive() {
				return "", ErrDuplicatePlayer
			}
			delete(p.players, pid)
		}
	}

	if len(p.tickets) >= p.cfg.MaxTickets {
		return "", ErrPoolFull
	}
	p.compactModeQueue(mode)
	if len(p.queues[mode]) >= p.cfg.MaxPerMode {
		return "", ErrModeFull
	}

	tid := p.newTicketID()
	rec := &ticketRecord{
		id:         tid,
		team:       append([]PlayerID(nil), team...),
		mode:       mode,
		state:      StateQueued,
		bucket:     p.teamBucket(team),
		enqueuedAt: now,
		seq:        p.nextSeq,
	}
	p.nextSeq++
	p.lastNow = now

	p.tickets[tid] = rec
	p.addMode(mode)
	p.queues[mode] = append(p.queues[mode], tid)
	p.teams[key] = tid
	for _, pid := range team {
		p.players[pid] = tid
	}
	p.appendEvent(TicketEvent{
		Kind:   EventSubmit,
		Ticket: tid,
		Mode:   mode,
		Team:   append([]PlayerID(nil), team...),
		At:     now,
	})
	return tid, nil
}

// Cancel removes one queued ticket from the pool.
func (p *TicketPool) Cancel(tid TicketID, reason string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	rec, ok := p.tickets[tid]
	if !ok {
		return ErrUnknownTicket
	}
	if rec.state != StateQueued {
		return ErrTicketNotQueued
	}

	p.removeFromQueue(rec.mode, tid)
	rec.state = StateCancelled
	rec.room = ""
	rec.group = nil
	p.clearActive(rec)
	p.appendEvent(TicketEvent{
		Kind:   EventCancel,
		Ticket: tid,
		Mode:   rec.mode,
		Reason: reason,
		At:     p.lastNow,
	})
	return nil
}

// TryMatch matches at most limit groups of queued tickets.
func (p *TicketPool) TryMatch(now int64, limit int) []MatchGroup {
	p.mu.Lock()
	defer p.mu.Unlock()

	if limit <= 0 {
		return nil
	}
	p.lastNow = now

	var groups []MatchGroup
	for _, mode := range p.modes {
		if len(groups) >= limit {
			break
		}
		p.compactModeQueue(mode)

		for len(groups) < limit {
			queue := p.queues[mode]
			first, second := findBucketPair(p.tickets, queue)
			if first < 0 {
				break
			}

			a := p.tickets[queue[first]]
			b := p.tickets[queue[second]]
			p.queues[mode] = removeQueueIDs(queue, a.id, b.id)

			group := &matchGroup{
				key:     fmt.Sprintf("g-%d", p.nextGroup),
				tickets: []*ticketRecord{a, b},
			}
			p.nextGroup++
			a.state = StateMatched
			a.room = ""
			a.group = group
			b.state = StateMatched
			b.room = ""
			b.group = group

			p.appendEvent(TicketEvent{
				Kind:   EventMatch,
				Ticket: a.id,
				Mode:   a.mode,
				At:     now,
			})
			p.appendEvent(TicketEvent{
				Kind:   EventMatch,
				Ticket: b.id,
				Mode:   b.mode,
				At:     now,
			})
			groups = append(groups, MatchGroup{
				Mode:    mode,
				Bucket:  a.bucket,
				Tickets: []TicketID{a.id, b.id},
			})
		}
	}
	return groups
}

// BindRoom attaches a room to every ticket of the matched group.
func (p *TicketPool) BindRoom(tid TicketID, room RoomID) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	rec, ok := p.tickets[tid]
	if !ok {
		return ErrUnknownTicket
	}
	if rec.state != StateMatched {
		return ErrTicketNotQueued
	}
	if rec.room != "" {
		if room == "" {
			return ErrBadRoom
		}
		if rec.room == room {
			return nil
		}
		return ErrRoomTaken
	}
	if room == "" {
		p.rollbackGroup(rec.group)
		return ErrBadRoom
	}

	group := rec.group
	if group == nil || len(group.tickets) == 0 {
		rec.state = StateQueued
		p.insertQueued(rec)
		p.addActive(rec)
		return ErrTicketNotQueued
	}
	if owner, taken := p.rooms[room]; taken && owner != group.key {
		p.rollbackGroup(group)
		return ErrRoomTaken
	}

	for _, ticket := range group.tickets {
		ticket.room = room
	}
	p.rooms[room] = group.key
	for _, ticket := range group.tickets {
		p.clearActive(ticket)
	}
	for _, ticket := range group.tickets {
		p.appendEvent(TicketEvent{
			Kind:   EventBind,
			Ticket: ticket.id,
			Mode:   ticket.mode,
			Room:   room,
			At:     p.lastNow,
		})
	}
	return nil
}

// SweepExpired expires queued tickets older than the TTL.
func (p *TicketPool) SweepExpired(now int64) int {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.lastNow = now
	if p.cfg.TicketTTLMS <= 0 {
		return 0
	}

	expired := 0
	for _, mode := range p.modes {
		queue := p.queues[mode]
		remaining := queue[:0]
		for _, tid := range queue {
			rec := p.tickets[tid]
			if rec == nil || rec.state != StateQueued {
				continue
			}
			if now-rec.enqueuedAt < p.cfg.TicketTTLMS {
				remaining = append(remaining, tid)
				continue
			}

			rec.state = StateExpired
			rec.room = ""
			rec.group = nil
			p.clearActive(rec)
			p.appendEvent(TicketEvent{
				Kind:   EventExpire,
				Ticket: tid,
				Mode:   rec.mode,
				At:     now,
			})
			expired++
		}
		p.queues[mode] = remaining
	}
	return expired
}

// ReportLatency records the latest round-trip time of one player.
func (p *TicketPool) ReportLatency(pid PlayerID, ms int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if ms < 0 {
		return ErrBadLatency
	}
	p.latencies[pid] = ms
	return nil
}

// Lookup returns a snapshot of one ticket.
func (p *TicketPool) Lookup(tid TicketID) (Ticket, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	rec, ok := p.tickets[tid]
	if !ok {
		return Ticket{}, false
	}
	return rec.snapshot(), true
}

// Queued lists the ticket ids waiting for a match in one mode, oldest first.
func (p *TicketPool) Queued(mode Mode) []TicketID {
	p.mu.Lock()
	defer p.mu.Unlock()

	queue := p.queues[mode]
	out := make([]TicketID, 0, len(queue))
	for _, tid := range queue {
		if rec := p.tickets[tid]; rec != nil && rec.state == StateQueued {
			out = append(out, tid)
		}
	}
	return out
}

// Stat returns the aggregate counters of the pool.
func (p *TicketPool) Stat() PoolStat {
	p.mu.Lock()
	defer p.mu.Unlock()

	stat := PoolStat{PerMode: make(map[Mode]int)}
	for _, rec := range p.tickets {
		switch rec.state {
		case StateQueued:
			stat.Queued++
			stat.PerMode[rec.mode]++
		case StateMatched:
			stat.Matched++
		case StateCancelled:
			stat.Cancelled++
		case StateExpired:
			stat.Expired++
		}
	}
	return stat
}

// Events returns a copy of the append-only event log.
func (p *TicketPool) Events() []TicketEvent {
	p.mu.Lock()
	defer p.mu.Unlock()

	return cloneEvents(p.events)
}

// Restore rebuilds the pool from an event log.
func (p *TicketPool) Restore(events []TicketEvent) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	tickets := make(map[TicketID]*ticketRecord)
	submitted := make(map[TicketID]bool)
	order := make([]*ticketRecord, 0)
	modes := make([]Mode, 0)
	seenModes := make(map[Mode]bool)
	var nextSeq uint64
	var maxAt int64

	for _, event := range events {
		if event.At > maxAt {
			maxAt = event.At
		}
		switch event.Kind {
		case EventSubmit:
			if event.Ticket == "" || len(event.Team) == 0 || submitted[event.Ticket] {
				return ErrBadEvent
			}
			submitted[event.Ticket] = true
			rec := &ticketRecord{
				id:         event.Ticket,
				team:       append([]PlayerID(nil), event.Team...),
				mode:       event.Mode,
				state:      StateQueued,
				enqueuedAt: event.At,
				seq:        nextSeq,
			}
			nextSeq++
			tickets[rec.id] = rec
			order = append(order, rec)
			if !seenModes[rec.mode] {
				seenModes[rec.mode] = true
				modes = append(modes, rec.mode)
			}

		case EventMatch:
			rec, ok := tickets[event.Ticket]
			if !ok || rec.state != StateQueued {
				return ErrBadEvent
			}
			rec.state = StateMatched
			rec.room = ""

		case EventBind:
			rec, ok := tickets[event.Ticket]
			if !ok || rec.state != StateMatched || event.Room == "" {
				return ErrBadEvent
			}
			if rec.room != "" && rec.room != event.Room {
				return ErrBadEvent
			}
			rec.room = event.Room

		case EventCancel:
			rec, ok := tickets[event.Ticket]
			if !ok || rec.state != StateQueued {
				return ErrBadEvent
			}
			rec.state = StateCancelled

		case EventExpire:
			rec, ok := tickets[event.Ticket]
			if !ok || rec.state != StateQueued {
				return ErrBadEvent
			}
			rec.state = StateExpired

		default:
			return ErrBadEvent
		}
	}

	restoredTickets := make(map[TicketID]*ticketRecord)
	restoredQueues := make(map[Mode][]TicketID)
	restoredTeams := make(map[string]TicketID)
	restoredPlayers := make(map[PlayerID]TicketID)
	restoredRooms := make(map[RoomID]string)

	for _, rec := range order {
		switch rec.state {
		case StateQueued:
			restoredTickets[rec.id] = rec
			restoredQueues[rec.mode] = append(restoredQueues[rec.mode], rec.id)
			restoredTeams[teamKey(rec.team)] = rec.id
			for _, pid := range rec.team {
				restoredPlayers[pid] = rec.id
			}
		case StateMatched:
			if rec.room == "" {
				continue
			}
			restoredTickets[rec.id] = rec
			if _, exists := restoredRooms[rec.room]; !exists {
				restoredRooms[rec.room] = string(rec.id)
			}
		case StateCancelled, StateExpired:
			restoredTickets[rec.id] = rec
		}
	}

	p.tickets = restoredTickets
	p.queues = restoredQueues
	p.modes = modes
	p.teams = restoredTeams
	p.players = restoredPlayers
	p.rooms = restoredRooms
	p.events = cloneEvents(events)
	p.nextTicket = uint64(len(events))
	p.nextSeq = nextSeq
	p.nextGroup = 0
	p.lastNow = maxAt
	return nil
}

func (rec *ticketRecord) isActive() bool {
	return rec.state == StateQueued || (rec.state == StateMatched && rec.room == "")
}

func (rec *ticketRecord) snapshot() Ticket {
	return Ticket{
		ID:         rec.id,
		Team:       append([]PlayerID(nil), rec.team...),
		Mode:       rec.mode,
		State:      rec.state,
		Room:       rec.room,
		Bucket:     rec.bucket,
		EnqueuedAt: rec.enqueuedAt,
	}
}

func teamKey(team []PlayerID) string {
	sorted := append([]PlayerID(nil), team...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i] < sorted[j]
	})

	var key strings.Builder
	for _, pid := range sorted {
		key.WriteString(strconv.Itoa(len(pid)))
		key.WriteByte(':')
		key.WriteString(string(pid))
	}
	return key.String()
}

func (p *TicketPool) teamBucket(team []PlayerID) int {
	if p.cfg.BucketStepMS <= 0 {
		return 0
	}
	maxLatency := 0
	for _, pid := range team {
		if latency := p.latencies[pid]; latency > maxLatency {
			maxLatency = latency
		}
	}
	return maxLatency / int(p.cfg.BucketStepMS)
}

func (p *TicketPool) newTicketID() TicketID {
	for {
		p.nextTicket++
		tid := TicketID(fmt.Sprintf("t-%d", p.nextTicket))
		if _, exists := p.tickets[tid]; !exists {
			return tid
		}
	}
}

func (p *TicketPool) addMode(mode Mode) {
	for _, existing := range p.modes {
		if existing == mode {
			return
		}
	}
	p.modes = append(p.modes, mode)
}

func (p *TicketPool) compactModeQueue(mode Mode) {
	queue := p.queues[mode]
	compacted := queue[:0]
	for _, tid := range queue {
		if rec := p.tickets[tid]; rec != nil && rec.state == StateQueued {
			compacted = append(compacted, tid)
		}
	}
	p.queues[mode] = compacted
}

func (p *TicketPool) removeFromQueue(mode Mode, tid TicketID) {
	queue := p.queues[mode]
	for i, queued := range queue {
		if queued != tid {
			continue
		}
		copy(queue[i:], queue[i+1:])
		p.queues[mode] = queue[:len(queue)-1]
		return
	}
}

func (p *TicketPool) insertQueued(rec *ticketRecord) {
	p.addMode(rec.mode)
	queue := p.queues[rec.mode]
	index := len(queue)
	for i, tid := range queue {
		other := p.tickets[tid]
		if other == nil || other.state != StateQueued || other.seq > rec.seq {
			index = i
			break
		}
	}
	queue = append(queue, "")
	copy(queue[index+1:], queue[index:])
	queue[index] = rec.id
	p.queues[rec.mode] = queue
}

func (p *TicketPool) addActive(rec *ticketRecord) {
	p.teams[teamKey(rec.team)] = rec.id
	for _, pid := range rec.team {
		p.players[pid] = rec.id
	}
}

func (p *TicketPool) clearActive(rec *ticketRecord) {
	key := teamKey(rec.team)
	if p.teams[key] == rec.id {
		delete(p.teams, key)
	}
	for _, pid := range rec.team {
		if p.players[pid] == rec.id {
			delete(p.players, pid)
		}
	}
}

func (p *TicketPool) rollbackGroup(group *matchGroup) {
	if group == nil {
		return
	}
	for _, rec := range group.tickets {
		if rec.state != StateMatched {
			continue
		}
		rec.state = StateQueued
		rec.room = ""
		rec.group = nil
		p.insertQueued(rec)
		p.addActive(rec)
	}
	group.tickets = nil
}

func (p *TicketPool) appendEvent(event TicketEvent) {
	event.Team = append([]PlayerID(nil), event.Team...)
	p.events = append(p.events, event)
}

func cloneEvents(events []TicketEvent) []TicketEvent {
	out := make([]TicketEvent, len(events))
	copy(out, events)
	for i := range out {
		out[i].Team = append([]PlayerID(nil), events[i].Team...)
	}
	return out
}

func findBucketPair(tickets map[TicketID]*ticketRecord, queue []TicketID) (int, int) {
	for i, tid := range queue {
		a := tickets[tid]
		if a == nil || a.state != StateQueued {
			continue
		}
		for j := i + 1; j < len(queue); j++ {
			b := tickets[queue[j]]
			if b == nil || b.state != StateQueued {
				continue
			}
			if a.bucket == b.bucket {
				return i, j
			}
		}
	}
	return -1, -1
}

func removeQueueIDs(queue []TicketID, first, second TicketID) []TicketID {
	out := queue[:0]
	for _, tid := range queue {
		if tid != first && tid != second {
			out = append(out, tid)
		}
	}
	return out
}

package task

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"sort"
	"strconv"
	"sync"
	"time"
)

var (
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
func (p PathAddr) String() string {
	return net.JoinHostPort(p.IP, strconv.Itoa(p.Port))
}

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
func WithTicketTTL(d time.Duration) Option {
	return func(cfg *LedgerConfig) {
		cfg.TTL = d
	}
}

// WithMaxTicketsPerConn sets the per-connection ticket limit.
func WithMaxTicketsPerConn(n int) Option {
	return func(cfg *LedgerConfig) {
		cfg.MaxPerConn = n
	}
}

// WithMaxTotalTickets sets the ledger-wide ticket limit.
func WithMaxTotalTickets(n int) Option {
	return func(cfg *LedgerConfig) {
		cfg.MaxTotal = n
	}
}

type connState struct {
	mu      sync.Mutex
	tickets map[string]*PathTicket
}

// Ledger issues and redeems path validation tickets.
type Ledger struct {
	cfg LedgerConfig

	mu    sync.Mutex
	byID  map[string]*PathTicket
	conns map[string]*connState
	total int
}

// NewLedger builds a Ledger with the given limits.
func NewLedger(cfg LedgerConfig, opts ...Option) *Ledger {
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return &Ledger{
		cfg:   cfg,
		byID:  make(map[string]*PathTicket),
		conns: make(map[string]*connState),
	}
}

// Issue creates one ticket bound to the connection and path.
func (l *Ledger) Issue(connID []byte, path PathAddr, now time.Time) (PathTicket, error) {
	if len(connID) == 0 {
		return PathTicket{}, ErrEmptyConnID
	}
	if !validPath(path) {
		return PathTicket{}, ErrBadPath
	}

	key := ConnKey(connID)

	l.mu.Lock()
	defer l.mu.Unlock()

	cs := l.conns[key]
	created := cs == nil
	if created {
		cs = &connState{tickets: make(map[string]*PathTicket)}
	}
	cs.mu.Lock()
	defer cs.mu.Unlock()

	for _, ticket := range cs.tickets {
		if ticket.Path == path && ticketLive(ticket, now) {
			return PathTicket{}, ErrTicketExists
		}
	}

	if l.cfg.MaxPerConn > 0 && len(cs.tickets) >= l.cfg.MaxPerConn {
		return PathTicket{}, ErrTicketLimit
	}
	if l.cfg.MaxTotal > 0 && l.total >= l.cfg.MaxTotal {
		return PathTicket{}, ErrTicketLimit
	}

	id, err := l.newTicketID()
	if err != nil {
		return PathTicket{}, err
	}
	ticket := &PathTicket{
		ID:      id,
		ConnID:  cloneBytes(connID),
		Path:    path,
		Issued:  now,
		Expires: now.Add(l.cfg.TTL),
	}

	if created {
		l.conns[key] = cs
	}
	cs.tickets[id] = ticket
	l.byID[id] = ticket
	l.total++

	return cloneTicket(ticket), nil
}

// Redeem consumes a ticket for the given path.
func (l *Ledger) Redeem(ticket PathTicket, path PathAddr, now time.Time) (RedeemResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stored := l.byID[ticket.ID]
	if stored == nil {
		return RedeemResult{Reason: ReasonUnknown}, nil
	}

	cs := l.conns[ConnKey(stored.ConnID)]
	if cs == nil {
		return RedeemResult{Reason: ReasonUnknown}, nil
	}
	cs.mu.Lock()
	defer cs.mu.Unlock()

	switch {
	case stored.Retired:
		return RedeemResult{Reason: ReasonRetired}, nil
	case !now.Before(stored.Expires):
		return RedeemResult{Reason: ReasonExpired}, nil
	case stored.Redeemed:
		return RedeemResult{Reason: ReasonConsumed}, nil
	case stored.Path != path:
		return RedeemResult{Reason: ReasonPathMismatch}, nil
	default:
		stored.Redeemed = true
		return RedeemResult{OK: true}, nil
	}
}

// Retire marks every ticket of a connection as retired.
func (l *Ledger) Retire(connID []byte) int {
	if len(connID) == 0 {
		return 0
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	cs := l.conns[ConnKey(connID)]
	if cs == nil {
		return 0
	}
	cs.mu.Lock()
	defer cs.mu.Unlock()

	retired := 0
	for _, ticket := range cs.tickets {
		if !ticket.Retired {
			ticket.Retired = true
			retired++
		}
	}
	return retired
}

// Snapshot returns a stable copy of every stored ticket.
func (l *Ledger) Snapshot() ([]PathTicket, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	tickets := make([]PathTicket, 0, l.total)
	for _, ticket := range l.byID {
		tickets = append(tickets, cloneTicket(ticket))
	}
	sort.Slice(tickets, func(i, j int) bool {
		return tickets[i].ID < tickets[j].ID
	})
	return tickets, nil
}

// Restore replaces the ledger contents with the given tickets.
func (l *Ledger) Restore(tickets []PathTicket) error {
	byID := make(map[string]*PathTicket, len(tickets))
	conns := make(map[string]*connState)
	perConn := make(map[string]int)
	activePaths := make(map[string]map[PathAddr]struct{})

	for i := range tickets {
		ticket := cloneTicket(&tickets[i])
		if ticket.ID == "" || len(ticket.ConnID) == 0 || !validPath(ticket.Path) {
			return ErrStateInvalid
		}
		if _, exists := byID[ticket.ID]; exists {
			return ErrStateInvalid
		}

		key := ConnKey(ticket.ConnID)
		cs := conns[key]
		if cs == nil {
			cs = &connState{tickets: make(map[string]*PathTicket)}
			conns[key] = cs
		}

		if ticketLive(&ticket, ticket.Issued) {
			paths := activePaths[key]
			if paths == nil {
				paths = make(map[PathAddr]struct{})
				activePaths[key] = paths
			}
			if _, exists := paths[ticket.Path]; exists {
				return ErrStateInvalid
			}
			paths[ticket.Path] = struct{}{}
		}

		stored := &ticket
		cs.tickets[ticket.ID] = stored
		byID[ticket.ID] = stored
		perConn[key]++
	}

	if l.cfg.MaxTotal > 0 && len(byID) > l.cfg.MaxTotal {
		return ErrTicketLimit
	}
	if l.cfg.MaxPerConn > 0 {
		for _, count := range perConn {
			if count > l.cfg.MaxPerConn {
				return ErrTicketLimit
			}
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.byID = byID
	l.conns = conns
	l.total = len(byID)
	return nil
}

// Sweep removes expired tickets and reports how many were removed.
func (l *Ledger) Sweep(now time.Time) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	removed := 0
	for key, cs := range l.conns {
		cs.mu.Lock()
		for id, ticket := range cs.tickets {
			if !now.Before(ticket.Expires) {
				delete(cs.tickets, id)
				delete(l.byID, id)
				l.total--
				removed++
			}
		}
		empty := len(cs.tickets) == 0
		cs.mu.Unlock()
		if empty {
			delete(l.conns, key)
		}
	}
	return removed
}

// Active reports the redeemable ticket count of a connection.
func (l *Ledger) Active(connID []byte) int {
	if len(connID) == 0 {
		return 0
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	cs := l.conns[ConnKey(connID)]
	if cs == nil {
		return 0
	}
	cs.mu.Lock()
	defer cs.mu.Unlock()

	active := 0
	for _, ticket := range cs.tickets {
		if !ticket.Redeemed && !ticket.Retired {
			active++
		}
	}
	return active
}

// Tickets reports the total number of stored tickets.
func (l *Ledger) Tickets() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.total
}

// ConnKey normalises a connection ID for use as a map key.
func ConnKey(connID []byte) string {
	return hex.EncodeToString(connID)
}

func (l *Ledger) newTicketID() (string, error) {
	var raw [16]byte
	for {
		if _, err := rand.Read(raw[:]); err != nil {
			return "", err
		}
		id := hex.EncodeToString(raw[:])
		if _, exists := l.byID[id]; !exists {
			return id, nil
		}
	}
}

func validPath(path PathAddr) bool {
	return path.IP != "" && path.Port >= 1 && path.Port <= 65535
}

func ticketLive(ticket *PathTicket, now time.Time) bool {
	return !ticket.Redeemed && !ticket.Retired && now.Before(ticket.Expires)
}

func cloneBytes(src []byte) []byte {
	if src == nil {
		return nil
	}
	dst := make([]byte, len(src))
	copy(dst, src)
	return dst
}

func cloneTicket(src *PathTicket) PathTicket {
	return PathTicket{
		ID:       src.ID,
		ConnID:   cloneBytes(src.ConnID),
		Path:     src.Path,
		Issued:   src.Issued,
		Expires:  src.Expires,
		Redeemed: src.Redeemed,
		Retired:  src.Retired,
	}
}

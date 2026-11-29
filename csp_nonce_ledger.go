package task

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"time"
)

var (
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
	mu         sync.Mutex
	cfg        ledgerConfig
	entries    map[string]*ledgerEntry
	order      []string
	generation uint64
	stats      LedgerStats
}

type ledgerEntry struct {
	nonce   Nonce
	refs    int
	audits  map[string]Verdict
	verdict Verdict
}

// NewNonceLedger builds a ledger with the supplied options applied.
func NewNonceLedger(opts ...Option) *Ledger {
	cfg := ledgerConfig{now: time.Now}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}
	return &Ledger{
		cfg:     cfg,
		entries: make(map[string]*ledgerEntry),
	}
}

// WithTTL bounds how long an issued nonce stays usable.
func WithTTL(d time.Duration) Option {
	return func(c *ledgerConfig) {
		c.ttl = d
	}
}

// WithCapacity bounds the number of live nonce entries.
func WithCapacity(n int) Option {
	return func(c *ledgerConfig) {
		c.capacity = n
	}
}

// WithPolicy seeds the base policy the nonce directive is merged into.
func WithPolicy(base string) Option {
	return func(c *ledgerConfig) {
		c.base = base
	}
}

// WithClock replaces the time source used for issue and expiry checks.
func WithClock(now func() time.Time) Option {
	return func(c *ledgerConfig) {
		if now != nil {
			c.now = now
		}
	}
}

// Issue records a new nonce for the given request identifier.
func (l *Ledger) Issue(reqID string) (Nonce, error) {
	if reqID == "" {
		return Nonce{}, ErrBadRequest
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.cfg.now()
	l.cleanupExpiredLocked(now)
	l.makeRoomLocked(now)

	var value string
	for {
		buf := make([]byte, 24)
		if _, err := rand.Read(buf); err != nil {
			return Nonce{}, err
		}
		value = base64.RawURLEncoding.EncodeToString(buf)
		if _, exists := l.entries[value]; !exists {
			break
		}
	}

	n := Nonce{
		Value:    value,
		ReqID:    reqID,
		State:    StateIssued,
		IssuedAt: now,
	}
	l.entries[value] = &ledgerEntry{
		nonce:  n,
		audits: make(map[string]Verdict),
	}
	l.order = append(l.order, value)
	l.generation++
	return n, nil
}

// Mark records a script selector that references the nonce.
func (l *Ledger) Mark(n Nonce, sel string) (Nonce, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	e, _, err := l.lookupLocked(n.Value)
	if err != nil {
		return Nonce{}, err
	}
	if sel == "" {
		return Nonce{}, ErrBadSelector
	}
	if l.expireLocked(e, l.cfg.now()) {
		return Nonce{}, ErrExpired
	}
	if e.nonce.State == StateConsumed {
		return Nonce{}, ErrInvalidState
	}

	e.nonce.Marker = sel
	e.nonce.State = StateMarked
	l.generation++
	return e.nonce, nil
}

// Consume closes the nonce once and reports the recorded verdict on replay.
func (l *Ledger) Consume(n Nonce) (Verdict, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	e, _, err := l.lookupLocked(n.Value)
	if err != nil {
		return Verdict{Allowed: false, Reason: "unknown nonce"}, err
	}
	if e.nonce.State == StateConsumed {
		return e.verdict, ErrNonceReused
	}
	if l.expireLocked(e, l.cfg.now()) {
		return Verdict{Allowed: false, Reason: "nonce expired"}, ErrExpired
	}

	count := e.refs
	if count < 1 {
		count = 1
	}
	v := Verdict{Allowed: true, Count: count, Reason: "nonce accepted"}
	e.verdict = v
	e.nonce.State = StateConsumed
	l.stats.Consumed++
	l.generation++
	return v, nil
}

// Header renders the policy header carrying the nonce directive.
func (l *Ledger) Header(n Nonce) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	e, _, err := l.lookupLocked(n.Value)
	if err != nil {
		return "", err
	}
	if l.expireLocked(e, l.cfg.now()) {
		return "", ErrExpired
	}

	directive := "script-src 'nonce-" + e.nonce.Value + "'"
	base := strings.TrimSpace(l.cfg.base)
	if base == "" {
		return directive, nil
	}

	parts := strings.Split(base, ";")
	merged := make([]string, 0, len(parts)+1)
	merged = append(merged, directive)
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name := part
		if i := strings.IndexAny(name, " \t\r\n"); i >= 0 {
			name = name[:i]
		}
		if strings.EqualFold(name, "script-src") {
			continue
		}
		merged = append(merged, part)
	}
	return strings.Join(merged, "; "), nil
}

// Audit checks whether the response body references the nonce.
func (l *Ledger) Audit(body string, n Nonce) (Verdict, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	e, _, err := l.lookupLocked(n.Value)
	if err != nil {
		return Verdict{Allowed: false, Reason: "unknown nonce"}, err
	}
	if l.expireLocked(e, l.cfg.now()) {
		return Verdict{Allowed: false, Reason: "nonce expired"}, ErrExpired
	}
	if recorded, ok := e.audits[body]; ok {
		return recorded, nil
	}

	count := strings.Count(body, `nonce="`+e.nonce.Value+`"`)
	if count == 0 {
		return Verdict{Allowed: false, Reason: "nonce missing from body"}, ErrNonceMismatch
	}

	v := Verdict{Allowed: true, Count: count, Reason: "nonce referenced"}
	e.audits[body] = v
	e.refs += count
	l.generation++
	return v, nil
}

// Snapshot copies the current ledger contents.
func (l *Ledger) Snapshot() (LedgerState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.cfg.now()
	entries := make([]Nonce, 0, len(l.entries))
	seen := make(map[string]struct{}, len(l.entries))
	for _, value := range l.order {
		e, ok := l.entries[value]
		if !ok {
			continue
		}
		seen[value] = struct{}{}
		n := e.nonce
		if n.State == StateIssued || n.State == StateMarked {
			if l.expiredAtLocked(n, now) {
				n.State = StateExpired
			}
		}
		entries = append(entries, n)
	}
	for value, e := range l.entries {
		if _, ok := seen[value]; ok {
			continue
		}
		n := e.nonce
		if n.State == StateIssued || n.State == StateMarked {
			if l.expiredAtLocked(n, now) {
				n.State = StateExpired
			}
		}
		entries = append(entries, n)
	}

	return LedgerState{
		Generation: l.generation,
		Entries:    entries,
		TTL:        l.cfg.ttl,
		Capacity:   l.cfg.capacity,
	}, nil
}

// Restore replaces the ledger contents with a previous snapshot.
func (l *Ledger) Restore(st LedgerState) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if st.Generation > l.generation {
		return ErrStaleState
	}

	now := l.cfg.now()
	capacity := l.cfg.capacity
	if capacity <= 0 {
		capacity = st.Capacity
	}
	ttl := l.cfg.ttl
	if ttl <= 0 {
		ttl = st.TTL
	}

	restored := make(map[string]*ledgerEntry, len(st.Entries))
	order := make([]string, 0, len(st.Entries))
	live := 0
	for _, n := range st.Entries {
		value, ok := canonicalValue(n.Value)
		if !ok {
			return ErrBadRequest
		}
		n.Value = value
		switch n.State {
		case StateIssued, StateMarked, StateConsumed, StateExpired:
		default:
			n.State = StateIssued
		}
		if (n.State == StateIssued || n.State == StateMarked) && expiredAt(n, now, ttl) {
			n.State = StateExpired
		}

		e := &ledgerEntry{
			nonce:  n,
			audits: make(map[string]Verdict),
		}
		if n.State == StateConsumed {
			e.verdict = Verdict{Allowed: true, Count: 1, Reason: "consumed"}
		}

		if old, exists := restored[value]; exists {
			if entryLiveLocked(old, now, ttl) {
				live--
			}
			restored[value] = e
			if entryLiveLocked(e, now, ttl) {
				live++
			}
			continue
		}
		restored[value] = e
		order = append(order, value)
		if entryLiveLocked(e, now, ttl) {
			live++
		}
	}
	if capacity > 0 && live > capacity {
		return ErrCapacity
	}

	l.entries = restored
	l.order = order
	if l.cfg.ttl <= 0 && st.TTL > 0 {
		l.cfg.ttl = st.TTL
	}
	if l.cfg.capacity <= 0 && st.Capacity > 0 {
		l.cfg.capacity = st.Capacity
	}
	l.generation = st.Generation
	return nil
}

// Stats reports the current counters.
func (l *Ledger) Stats() LedgerStats {
	l.mu.Lock()
	defer l.mu.Unlock()

	return LedgerStats{
		Live:     l.liveCountLocked(l.cfg.now()),
		Consumed: l.stats.Consumed,
		Evicted:  l.stats.Evicted,
	}
}

func (l *Ledger) lookupLocked(value string) (*ledgerEntry, string, error) {
	canonical, ok := canonicalValue(value)
	if !ok {
		return nil, "", ErrUnknownNonce
	}
	e, ok := l.entries[canonical]
	if !ok {
		return nil, canonical, ErrUnknownNonce
	}
	return e, canonical, nil
}

func (l *Ledger) expiredAtLocked(n Nonce, now time.Time) bool {
	return expiredAt(n, now, l.cfg.ttl)
}

func expiredAt(n Nonce, now time.Time, ttl time.Duration) bool {
	if ttl <= 0 {
		return false
	}
	return !now.Before(n.IssuedAt.Add(ttl))
}

func (l *Ledger) expireLocked(e *ledgerEntry, now time.Time) bool {
	switch e.nonce.State {
	case StateExpired:
		return true
	case StateConsumed:
		return false
	}
	if l.expiredAtLocked(e.nonce, now) {
		e.nonce.State = StateExpired
		l.generation++
		return true
	}
	return false
}

func entryLiveLocked(e *ledgerEntry, now time.Time, ttl time.Duration) bool {
	switch e.nonce.State {
	case StateConsumed, StateExpired:
		return false
	}
	if ttl <= 0 {
		return true
	}
	return now.Before(e.nonce.IssuedAt.Add(ttl))
}

func (l *Ledger) liveCountLocked(now time.Time) int {
	live := 0
	for _, e := range l.entries {
		if entryLiveLocked(e, now, l.cfg.ttl) {
			live++
		}
	}
	return live
}

func (l *Ledger) cleanupExpiredLocked(now time.Time) {
	if l.cfg.ttl <= 0 {
		return
	}
	kept := l.order[:0]
	for _, value := range l.order {
		e, ok := l.entries[value]
		if !ok {
			continue
		}
		if (e.nonce.State == StateIssued || e.nonce.State == StateMarked || e.nonce.State == StateExpired) &&
			l.expiredAtLocked(e.nonce, now) {
			delete(l.entries, value)
			continue
		}
		if e.nonce.State == StateExpired {
			delete(l.entries, value)
			continue
		}
		kept = append(kept, value)
	}
	l.order = kept
}

func (l *Ledger) makeRoomLocked(now time.Time) {
	if l.cfg.capacity <= 0 {
		return
	}
	for l.liveCountLocked(now) >= l.cfg.capacity {
		if !l.evictOldestLiveLocked(now) {
			return
		}
	}
	l.compactOrderLocked()
}

func (l *Ledger) evictOldestLiveLocked(now time.Time) bool {
	for _, value := range l.order {
		e, ok := l.entries[value]
		if !ok {
			continue
		}
		if !entryLiveLocked(e, now, l.cfg.ttl) {
			continue
		}
		delete(l.entries, value)
		l.stats.Evicted++
		return true
	}
	return false
}

func (l *Ledger) compactOrderLocked() {
	kept := l.order[:0]
	for _, value := range l.order {
		if _, ok := l.entries[value]; ok {
			kept = append(kept, value)
		}
	}
	l.order = kept
}

func canonicalValue(value string) (string, bool) {
	if value == "" {
		return "", false
	}
	decoders := [...]*base64.Encoding{
		base64.RawURLEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.StdEncoding,
	}
	for _, decoder := range decoders {
		raw, err := decoder.DecodeString(value)
		if err == nil {
			return base64.RawURLEncoding.EncodeToString(raw), true
		}
	}
	return value, true
}

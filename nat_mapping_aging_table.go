package task

import (
	"errors"
	"net/netip"
	"sort"
	"sync"
	"time"
)

var (
	ErrTableInvalid  = errors.New("invalid table state")
	ErrKeyNotFound   = errors.New("mapping not found")
	ErrDuplicateFlow = errors.New("flow already mapped")
	ErrInvalidFlow   = errors.New("invalid flow key")
	ErrPortExhausted = errors.New("public port pool exhausted")
	ErrStateInvalid  = errors.New("state invalid")
)

// Protocol is the transport protocol of a flow.
type Protocol uint8

const (
	ProtoTCP Protocol = 6
	ProtoUDP Protocol = 17
)

// TCPState tracks the coarse lifecycle of a TCP mapping.
type TCPState uint8

const (
	StateNew TCPState = iota
	StateEstablished
	StateClosed
)

// FlowKey identifies one internal flow.
type FlowKey struct {
	Proto   Protocol
	SrcIP   netip.Addr
	SrcPort uint16
	DstIP   netip.Addr
	DstPort uint16
}

// MappingEntry is one NAT translation record.
type MappingEntry struct {
	Key        FlowKey
	PublicIP   netip.Addr
	PublicPort uint16
	State      TCPState
	CreatedAt  time.Time
	LastSeen   time.Time
	ClosedAt   time.Time
	Closed     bool
}

// AgingConfig holds the timers and capacity of the table.
type AgingConfig struct {
	PublicIP           netip.Addr
	TCPEstablishedIdle time.Duration
	TCPHalfOpenIdle    time.Duration
	UDPIdle            time.Duration
	Quarantine         time.Duration
	MaxEntries         int
	PublicPortMin      uint16
	PublicPortMax      uint16
}

// Table holds the active mappings and the released port quarantine.
//
// Active mappings and closed (quarantined) mappings are kept in separate
// indexes, but both count against MaxEntries. A closed mapping remains in the
// table and keeps its public port reserved until its quarantine expires or it
// is reclaimed for capacity.
type Table struct {
	mu sync.RWMutex

	cfg AgingConfig

	active      map[FlowKey]*MappingEntry
	activePorts map[uint16]FlowKey

	closed     map[FlowKey]*MappingEntry
	quarantine map[uint16]time.Time
}

// NewTable creates an empty mapping table.
func NewTable(cfg AgingConfig) *Table {
	return &Table{
		cfg:         cfg,
		active:      make(map[FlowKey]*MappingEntry),
		activePorts: make(map[uint16]FlowKey),
		closed:      make(map[FlowKey]*MappingEntry),
		quarantine:  make(map[uint16]time.Time),
	}
}

func validFlowKey(key FlowKey) bool {
	if key.Proto != ProtoTCP && key.Proto != ProtoUDP {
		return false
	}
	if !key.SrcIP.IsValid() || !key.DstIP.IsValid() {
		return false
	}
	if key.SrcIP.Is4() != key.DstIP.Is4() {
		return false
	}
	return key.SrcPort != 0 && key.DstPort != 0
}

func (t *Table) configValid() bool {
	if !t.cfg.PublicIP.IsValid() {
		return false
	}
	if t.cfg.PublicPortMin == 0 || t.cfg.PublicPortMin > t.cfg.PublicPortMax {
		return false
	}
	if t.cfg.TCPEstablishedIdle < 0 || t.cfg.TCPHalfOpenIdle < 0 ||
		t.cfg.UDPIdle < 0 || t.cfg.Quarantine < 0 {
		return false
	}
	return true
}

func compareFlowKeys(a, b FlowKey) int {
	if a.Proto < b.Proto {
		return -1
	}
	if a.Proto > b.Proto {
		return 1
	}
	if c := a.SrcIP.Compare(b.SrcIP); c != 0 {
		return c
	}
	if a.SrcPort < b.SrcPort {
		return -1
	}
	if a.SrcPort > b.SrcPort {
		return 1
	}
	if c := a.DstIP.Compare(b.DstIP); c != 0 {
		return c
	}
	if a.DstPort < b.DstPort {
		return -1
	}
	if a.DstPort > b.DstPort {
		return 1
	}
	return 0
}

func (t *Table) idleTimeout(entry *MappingEntry) time.Duration {
	if entry.Key.Proto == ProtoUDP {
		return t.cfg.UDPIdle
	}
	if entry.State == StateEstablished {
		return t.cfg.TCPEstablishedIdle
	}
	return t.cfg.TCPHalfOpenIdle
}

func (t *Table) quarantineExpired(closedAt, now time.Time) bool {
	return !now.Before(closedAt.Add(t.cfg.Quarantine))
}

// pruneExpiredClosedLocked removes closed records whose quarantine is over.
// The caller must hold the write lock.
func (t *Table) pruneExpiredClosedLocked(now time.Time) int {
	removed := 0
	for key, entry := range t.closed {
		if !t.quarantineExpired(entry.ClosedAt, now) {
			continue
		}
		delete(t.closed, key)
		delete(t.quarantine, entry.PublicPort)
		removed++
	}
	return removed
}

func (t *Table) findFreePortLocked(now time.Time, removedPorts map[uint16]bool) (uint16, bool) {
	for port := int(t.cfg.PublicPortMin); port <= int(t.cfg.PublicPortMax); port++ {
		p := uint16(port)
		if removedPorts[p] {
			return p, true
		}
		if _, used := t.activePorts[p]; used {
			continue
		}
		if closedAt, quarantined := t.quarantine[p]; quarantined &&
			now.Before(closedAt.Add(t.cfg.Quarantine)) {
			continue
		}
		return p, true
	}
	return 0, false
}

// Lookup finds an active mapping for the flow.
func (t *Table) Lookup(key FlowKey) (MappingEntry, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	entry, ok := t.active[key]
	if !ok {
		return MappingEntry{}, false
	}
	return *entry, true
}

// Create installs a mapping for a new flow.
func (t *Table) Create(key FlowKey, now time.Time) (MappingEntry, error) {
	if !validFlowKey(key) {
		return MappingEntry{}, ErrInvalidFlow
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if !t.configValid() {
		return MappingEntry{}, ErrTableInvalid
	}

	t.pruneExpiredClosedLocked(now)

	if _, ok := t.active[key]; ok {
		return MappingEntry{}, ErrDuplicateFlow
	}
	if _, ok := t.closed[key]; ok {
		return MappingEntry{}, ErrDuplicateFlow
	}

	total := len(t.active) + len(t.closed)
	needEvict := 0
	if t.cfg.MaxEntries > 0 && total+1 > t.cfg.MaxEntries {
		needEvict = total + 1 - t.cfg.MaxEntries
	}

	evict := make(map[FlowKey]bool, needEvict)
	removedPorts := make(map[uint16]bool, needEvict)

	if needEvict > 0 {
		closedEntries := make([]*MappingEntry, 0, len(t.closed))
		for _, entry := range t.closed {
			closedEntries = append(closedEntries, entry)
		}
		sort.Slice(closedEntries, func(i, j int) bool {
			a, b := closedEntries[i], closedEntries[j]
			if !a.ClosedAt.Equal(b.ClosedAt) {
				return a.ClosedAt.Before(b.ClosedAt)
			}
			if a.PublicPort != b.PublicPort {
				return a.PublicPort < b.PublicPort
			}
			return compareFlowKeys(a.Key, b.Key) < 0
		})
		for _, entry := range closedEntries {
			if len(evict) >= needEvict {
				break
			}
			evict[entry.Key] = true
			removedPorts[entry.PublicPort] = true
		}

		if len(evict) < needEvict {
			activeEntries := make([]*MappingEntry, 0, len(t.active))
			for _, entry := range t.active {
				activeEntries = append(activeEntries, entry)
			}
			sort.Slice(activeEntries, func(i, j int) bool {
				a, b := activeEntries[i], activeEntries[j]
				if !a.LastSeen.Equal(b.LastSeen) {
					return a.LastSeen.Before(b.LastSeen)
				}
				if !a.CreatedAt.Equal(b.CreatedAt) {
					return a.CreatedAt.Before(b.CreatedAt)
				}
				if a.PublicPort != b.PublicPort {
					return a.PublicPort < b.PublicPort
				}
				return compareFlowKeys(a.Key, b.Key) < 0
			})
			for _, entry := range activeEntries {
				if len(evict) >= needEvict {
					break
				}
				evict[entry.Key] = true
				removedPorts[entry.PublicPort] = true
			}
		}

		// This should be impossible: needEvict cannot exceed all stored records.
		if len(evict) < needEvict {
			return MappingEntry{}, ErrTableInvalid
		}
	}

	port, ok := t.findFreePortLocked(now, removedPorts)
	if !ok {
		return MappingEntry{}, ErrPortExhausted
	}

	// Commit the whole eviction and insertion while still holding the lock.
	for key := range evict {
		if entry, ok := t.active[key]; ok {
			delete(t.active, key)
			delete(t.activePorts, entry.PublicPort)
			continue
		}
		if entry, ok := t.closed[key]; ok {
			delete(t.closed, key)
			delete(t.quarantine, entry.PublicPort)
		}
	}

	entry := MappingEntry{
		Key:        key,
		PublicIP:   t.cfg.PublicIP,
		PublicPort: port,
		State:      StateNew,
		CreatedAt:  now,
		LastSeen:   now,
	}
	activeCopy := entry
	t.active[key] = &activeCopy
	t.activePorts[port] = key

	return entry, nil
}

// Touch refreshes the activity time of an active mapping.
func (t *Table) Touch(key FlowKey, now time.Time) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	entry, ok := t.active[key]
	if !ok {
		return ErrKeyNotFound
	}
	entry.LastSeen = now
	return nil
}

// Close releases a mapping and starts the port quarantine.
func (t *Table) Close(key FlowKey, now time.Time) int {
	t.mu.Lock()
	defer t.mu.Unlock()

	entry, ok := t.active[key]
	if !ok {
		return 0
	}

	delete(t.active, key)
	delete(t.activePorts, entry.PublicPort)

	if t.cfg.Quarantine > 0 {
		closed := *entry
		closed.State = StateClosed
		closed.Closed = true
		closed.ClosedAt = now
		t.closed[key] = &closed
		t.quarantine[closed.PublicPort] = now
	}

	return 1
}

// Age performs one aging sweep and reports removed entries.
func (t *Table) Age(now time.Time) int {
	t.mu.Lock()
	defer t.mu.Unlock()

	removed := t.pruneExpiredClosedLocked(now)

	for key, entry := range t.active {
		timeout := t.idleTimeout(entry)
		if now.Before(entry.LastSeen.Add(timeout)) {
			continue
		}

		delete(t.active, key)
		delete(t.activePorts, entry.PublicPort)
		removed++

		if t.cfg.Quarantine > 0 {
			closed := *entry
			closed.State = StateClosed
			closed.Closed = true
			closed.ClosedAt = now
			t.closed[key] = &closed
			t.quarantine[closed.PublicPort] = now
		}
	}

	return removed
}

// Snapshot copies the table, ordered by public port.
func (t *Table) Snapshot() ([]MappingEntry, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	entries := make([]MappingEntry, 0, len(t.active)+len(t.closed))
	for _, entry := range t.active {
		entries = append(entries, *entry)
	}
	for _, entry := range t.closed {
		entries = append(entries, *entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].PublicPort != entries[j].PublicPort {
			return entries[i].PublicPort < entries[j].PublicPort
		}
		return compareFlowKeys(entries[i].Key, entries[j].Key) < 0
	})
	return entries, nil
}

// Restore replaces the table contents with a snapshot.
func (t *Table) Restore(entries []MappingEntry) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !t.configValid() {
		return ErrStateInvalid
	}
	if t.cfg.MaxEntries > 0 && len(entries) > t.cfg.MaxEntries {
		return ErrStateInvalid
	}

	active := make(map[FlowKey]*MappingEntry)
	activePorts := make(map[uint16]FlowKey)
	closed := make(map[FlowKey]*MappingEntry)
	quarantine := make(map[uint16]time.Time)
	seenKeys := make(map[FlowKey]bool, len(entries))
	seenPorts := make(map[uint16]bool, len(entries))

	for _, source := range entries {
		entry := source
		if !validFlowKey(entry.Key) {
			return ErrStateInvalid
		}
		if seenKeys[entry.Key] {
			return ErrStateInvalid
		}
		seenKeys[entry.Key] = true

		if entry.PublicPort == 0 ||
			entry.PublicPort < t.cfg.PublicPortMin ||
			entry.PublicPort > t.cfg.PublicPortMax {
			return ErrStateInvalid
		}
		if seenPorts[entry.PublicPort] {
			return ErrStateInvalid
		}
		seenPorts[entry.PublicPort] = true

		if !entry.PublicIP.IsValid() || entry.PublicIP != t.cfg.PublicIP {
			return ErrStateInvalid
		}

		if entry.Closed {
			if entry.ClosedAt.IsZero() {
				return ErrStateInvalid
			}
			entry.State = StateClosed
			closedCopy := entry
			closed[entry.Key] = &closedCopy
			quarantine[entry.PublicPort] = entry.ClosedAt
			continue
		}

		if entry.State == StateClosed {
			return ErrStateInvalid
		}
		activeCopy := entry
		active[entry.Key] = &activeCopy
		activePorts[entry.PublicPort] = entry.Key
	}

	t.active = active
	t.activePorts = activePorts
	t.closed = closed
	t.quarantine = quarantine
	return nil
}

// MarkEstablished promotes a TCP mapping to the established state.
func (t *Table) MarkEstablished(key FlowKey, now time.Time) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	entry, ok := t.active[key]
	if !ok {
		return ErrKeyNotFound
	}
	if entry.Key.Proto != ProtoTCP {
		return ErrInvalidFlow
	}
	entry.State = StateEstablished
	entry.LastSeen = now
	return nil
}

// Len reports how many active mappings the table holds.
func (t *Table) Len() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.active)
}

// PublicPort returns the public port of an active mapping.
func (t *Table) PublicPort(key FlowKey) (uint16, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	entry, ok := t.active[key]
	if !ok {
		return 0, ErrKeyNotFound
	}
	return entry.PublicPort, nil
}

// QuarantineRemaining reports how long a released port stays quarantined.
func (t *Table) QuarantineRemaining(port uint16, now time.Time) time.Duration {
	t.mu.RLock()
	defer t.mu.RUnlock()

	closedAt, ok := t.quarantine[port]
	if !ok {
		return 0
	}
	remaining := t.cfg.Quarantine - now.Sub(closedAt)
	if remaining < 0 {
		return 0
	}
	return remaining
}

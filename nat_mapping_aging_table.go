package task

import (
	"errors"
	"net/netip"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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
type Table struct {
	cfg AgingConfig
}

// NewTable creates an empty mapping table.
func NewTable(cfg AgingConfig) *Table {
	return &Table{cfg: cfg}
}

// Lookup finds an active mapping for the flow.
func (t *Table) Lookup(key FlowKey) (MappingEntry, bool) {
	return MappingEntry{}, false
}

// Create installs a mapping for a new flow.
func (t *Table) Create(key FlowKey, now time.Time) (MappingEntry, error) {
	return MappingEntry{}, errNotImplemented
}

// Touch refreshes the activity time of an active mapping.
func (t *Table) Touch(key FlowKey, now time.Time) error { return errNotImplemented }

// Close releases a mapping and starts the port quarantine.
func (t *Table) Close(key FlowKey, now time.Time) int { return 0 }

// Age performs one aging sweep and reports removed entries.
func (t *Table) Age(now time.Time) int { return 0 }

// Snapshot copies the table, ordered by public port.
func (t *Table) Snapshot() ([]MappingEntry, error) { return nil, errNotImplemented }

// Restore replaces the table contents with a snapshot.
func (t *Table) Restore(entries []MappingEntry) error { return errNotImplemented }

// MarkEstablished promotes a TCP mapping to the established state.
func (t *Table) MarkEstablished(key FlowKey, now time.Time) error { return errNotImplemented }

// Len reports how many active mappings the table holds.
func (t *Table) Len() int { return 0 }

// PublicPort returns the public port of an active mapping.
func (t *Table) PublicPort(key FlowKey) (uint16, error) { return 0, errNotImplemented }

// QuarantineRemaining reports how long a released port stays quarantined.
func (t *Table) QuarantineRemaining(port uint16, now time.Time) time.Duration {
	return 0
}

// Package task binds hotplug device events to policy slots: events are
// deduplicated per device and sequence, matched against the most specific rule,
// and either bound, rejected or queued in a bounded pending list.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that still needs to be written.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the binder.
var (
	ErrBadRule       = errors.New("rule is not usable")
	ErrDuplicateRule = errors.New("rule already exists")
	ErrBadEvent      = errors.New("device event is not usable")
	ErrStaleEvent    = errors.New("device event is behind the applied sequence")
	ErrNoEvent       = errors.New("no pending add event for this device")
	ErrNoMatch       = errors.New("no rule matches this device")
	ErrRejected      = errors.New("device is rejected by policy")
	ErrAlreadyBound  = errors.New("device is already bound")
	ErrNotBound      = errors.New("device is not bound")
	ErrQuotaFull     = errors.New("binding table is full")
	ErrClosed        = errors.New("binder is closed")
)

// Event actions and rule actions.
const (
	ActionAdd    = "add"
	ActionRemove = "remove"
	RuleBind     = "bind"
	RuleReject   = "reject"
)

// DeviceEvent is one hotplug event delivered by the kernel.
type DeviceEvent struct {
	Path   string
	Seq    uint64
	Class  string
	Vendor string
	Model  string
	Serial string
	Action string
	At     time.Time
}

// Rule binds or rejects the devices of one class.
type Rule struct {
	Class  string
	Seq    uint64
	Serial string
	Model  string
	Vendor string
	Action string
	Slot   string
}

// Binding is one device placed into one slot.
type Binding struct {
	DevPath string
	Slot    string
	Seq     uint64
	Serial  string
}

// Config bounds the pending queue and the binding table.
type Config struct {
	PendingLimit int
	MaxBindings  int
}

// Status reports the binder counters.
type Status struct {
	Rules      int
	Events     int
	Bound      int
	Rejected   int
	Detached   int
	Dropped    int
	Duplicates int
}

// Binder owns the rules, the pending events and the bindings.
type Binder struct {
	cfg Config
}

// NewBinder builds an empty binder with the given bounds.
func NewBinder(cfg Config) *Binder { return &Binder{cfg: cfg} }

// Bind adds one rule for one device class.
func (b *Binder) Bind(class string, rule Rule) error { return errNotImplemented }

// Observe accepts one hotplug event.
func (b *Binder) Observe(ev DeviceEvent) error { return errNotImplemented }

// Apply matches the oldest pending add event of one device and binds it.
func (b *Binder) Apply(devPath string) (Binding, error) { return Binding{}, errNotImplemented }

// Detach releases the binding of one device.
func (b *Binder) Detach(devPath string, at time.Time) error { return errNotImplemented }

// Pending lists the queued add events of one class, oldest first.
func (b *Binder) Pending(class string) []DeviceEvent { return nil }

// Drain removes and returns the first n queued events of one class.
func (b *Binder) Drain(class string, n int) []DeviceEvent { return nil }

// Explain describes the state of one device.
func (b *Binder) Explain(devPath string) string { return "" }

// Binding returns the binding of one device.
func (b *Binder) Binding(devPath string) (Binding, bool) { return Binding{}, false }

// Stats reports the counters.
func (b *Binder) Stats() Status { return Status{} }

// Reset clears rules, events, bindings and counters.
func (b *Binder) Reset() error { return errNotImplemented }

// Close seals the binder against further changes.
func (b *Binder) Close() error { return errNotImplemented }

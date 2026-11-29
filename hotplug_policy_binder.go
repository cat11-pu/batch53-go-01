// Package task binds hotplug device events to policy slots: events are
// deduplicated per device and sequence, matched against the most specific rule,
// and either bound, rejected or queued in a bounded pending list.
package task

import (
	"errors"
	"sync"
	"time"
)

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

type queuedEvent struct {
	ev    DeviceEvent
	order uint64
}

type deviceState struct {
	appliedSeq uint64
	seen       map[uint64]DeviceEvent
}

// Binder owns the rules, the pending events and the bindings.
type Binder struct {
	mu       sync.Mutex
	cfg      Config
	rules    map[string][]Rule
	pending  map[string][]queuedEvent
	bindings map[string]Binding
	devices  map[string]*deviceState

	nextOrder  uint64
	events     int
	rejected   int
	detached   int
	dropped    int
	duplicates int
	closed     bool
}

// NewBinder builds an empty binder with the given bounds.
func NewBinder(cfg Config) *Binder {
	if cfg.PendingLimit < 0 {
		cfg.PendingLimit = 0
	}
	if cfg.MaxBindings < 0 {
		cfg.MaxBindings = 0
	}
	b := &Binder{cfg: cfg}
	b.resetLocked()
	return b
}

// Bind adds one rule for one device class.
func (b *Binder) Bind(class string, rule Rule) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		return ErrClosed
	}
	if class == "" || (rule.Action != RuleBind && rule.Action != RuleReject) {
		return ErrBadRule
	}
	for _, existing := range b.rules[class] {
		if sameSelector(existing, rule) {
			return ErrDuplicateRule
		}
	}
	rule.Class = class
	b.rules[class] = append(b.rules[class], rule)
	return nil
}

// Observe accepts one hotplug event.
func (b *Binder) Observe(ev DeviceEvent) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		return ErrClosed
	}
	if ev.Path == "" || ev.Class == "" || ev.Seq == 0 ||
		(ev.Action != ActionAdd && ev.Action != ActionRemove) {
		return ErrBadEvent
	}

	ds := b.deviceLocked(ev.Path)
	if previous, ok := ds.seen[ev.Seq]; ok {
		if previous == ev {
			b.duplicates++
			return nil
		}
		// A remove may legitimately arrive after an add with the same
		// sequence, for example when the device disappeared before the
		// add was consumed. It still may not move behind applied state.
		if ev.Action != ActionRemove || ev.Seq < ds.appliedSeq || previous.Action == ActionRemove {
			return ErrStaleEvent
		}
	}
	if ev.Seq < ds.appliedSeq {
		return ErrStaleEvent
	}
	if ev.Seq == ds.appliedSeq && ev.Action != ActionRemove {
		return ErrStaleEvent
	}

	ds.seen[ev.Seq] = ev
	b.events++

	if ev.Action == ActionRemove {
		b.removeLocked(ds, ev)
		return nil
	}
	b.enqueueLocked(ev)
	return nil
}

// Apply matches the oldest pending add event of one device and binds it.
func (b *Binder) Apply(devPath string) (Binding, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		return Binding{}, ErrClosed
	}
	if _, ok := b.bindings[devPath]; ok {
		return Binding{}, ErrAlreadyBound
	}

	entry, class, ok := b.oldestPendingLocked(devPath)
	if !ok {
		return Binding{}, ErrNoEvent
	}
	rule, ok := b.matchRuleLocked(entry.ev)
	if !ok {
		return Binding{}, ErrNoMatch
	}
	if rule.Action == RuleReject {
		b.removePendingEntryLocked(class, entry.order)
		b.rejected++
		b.advanceAppliedLocked(devPath, entry.ev.Seq)
		return Binding{}, ErrRejected
	}
	if len(b.bindings) >= b.cfg.MaxBindings {
		return Binding{}, ErrQuotaFull
	}

	binding := Binding{
		DevPath: entry.ev.Path,
		Slot:    rule.Slot,
		Seq:     entry.ev.Seq,
		Serial:  entry.ev.Serial,
	}
	b.bindings[devPath] = binding
	b.removePendingPathLocked(devPath)
	b.advanceAppliedLocked(devPath, entry.ev.Seq)
	return binding, nil
}

// Detach releases the binding of one device.
func (b *Binder) Detach(devPath string, at time.Time) error {
	_ = at
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		return ErrClosed
	}
	if _, ok := b.bindings[devPath]; !ok {
		return ErrNotBound
	}
	delete(b.bindings, devPath)
	b.detached++
	return nil
}

// Pending lists the queued add events of one class, oldest first.
func (b *Binder) Pending(class string) []DeviceEvent {
	b.mu.Lock()
	defer b.mu.Unlock()

	queue := b.pending[class]
	if len(queue) == 0 {
		return nil
	}
	out := make([]DeviceEvent, len(queue))
	for i, entry := range queue {
		out[i] = entry.ev
	}
	return out
}

// Drain removes and returns the first n queued events of one class.
func (b *Binder) Drain(class string, n int) []DeviceEvent {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed || n <= 0 {
		return nil
	}
	queue := b.pending[class]
	if len(queue) == 0 {
		return nil
	}
	if n > len(queue) {
		n = len(queue)
	}
	out := make([]DeviceEvent, n)
	for i := 0; i < n; i++ {
		out[i] = queue[i].ev
	}
	queue = queue[n:]
	if len(queue) == 0 {
		delete(b.pending, class)
	} else {
		b.pending[class] = queue
	}
	return out
}

// Explain describes the state of one device.
func (b *Binder) Explain(devPath string) string {
	b.mu.Lock()
	defer b.mu.Unlock()

	if binding, ok := b.bindings[devPath]; ok {
		return "bound to " + binding.Slot
	}
	if b.hasPendingPathLocked(devPath) {
		return "pending"
	}
	return "unbound"
}

// Binding returns the binding of one device.
func (b *Binder) Binding(devPath string) (Binding, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	binding, ok := b.bindings[devPath]
	return binding, ok
}

// Stats reports the counters.
func (b *Binder) Stats() Status {
	b.mu.Lock()
	defer b.mu.Unlock()

	rules := 0
	for _, classRules := range b.rules {
		rules += len(classRules)
	}
	return Status{
		Rules:      rules,
		Events:     b.events,
		Bound:      len(b.bindings),
		Rejected:   b.rejected,
		Detached:   b.detached,
		Dropped:    b.dropped,
		Duplicates: b.duplicates,
	}
}

// Reset clears rules, events, bindings and counters.
func (b *Binder) Reset() error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		return ErrClosed
	}
	b.resetLocked()
	return nil
}

// Close seals the binder against further changes.
func (b *Binder) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.closed = true
	return nil
}

func (b *Binder) resetLocked() {
	b.rules = make(map[string][]Rule)
	b.pending = make(map[string][]queuedEvent)
	b.bindings = make(map[string]Binding)
	b.devices = make(map[string]*deviceState)
	b.nextOrder = 0
	b.events = 0
	b.rejected = 0
	b.detached = 0
	b.dropped = 0
	b.duplicates = 0
}

func (b *Binder) deviceLocked(devPath string) *deviceState {
	ds, ok := b.devices[devPath]
	if !ok {
		ds = &deviceState{seen: make(map[uint64]DeviceEvent)}
		b.devices[devPath] = ds
	}
	return ds
}

func (b *Binder) advanceAppliedLocked(devPath string, seq uint64) {
	ds := b.deviceLocked(devPath)
	if seq > ds.appliedSeq {
		ds.appliedSeq = seq
	}
}

func (b *Binder) removeLocked(ds *deviceState, ev DeviceEvent) {
	if _, ok := b.bindings[ev.Path]; ok {
		delete(b.bindings, ev.Path)
		b.detached++
	}
	b.removePendingPathLocked(ev.Path)
	if ev.Seq > ds.appliedSeq {
		ds.appliedSeq = ev.Seq
	}
}

func (b *Binder) enqueueLocked(ev DeviceEvent) {
	limit := b.cfg.PendingLimit
	if limit <= 0 {
		b.dropped++
		return
	}
	queue := b.pending[ev.Class]
	if len(queue) >= limit {
		queue = queue[1:]
		b.dropped++
	}
	queue = append(queue, queuedEvent{ev: ev, order: b.nextOrder})
	b.nextOrder++
	b.pending[ev.Class] = queue
}

func (b *Binder) oldestPendingLocked(devPath string) (queuedEvent, string, bool) {
	var oldest queuedEvent
	var oldestClass string
	found := false
	for class, queue := range b.pending {
		for _, entry := range queue {
			if entry.ev.Path != devPath {
				continue
			}
			if !found || entry.order < oldest.order {
				oldest = entry
				oldestClass = class
				found = true
			}
		}
	}
	return oldest, oldestClass, found
}

func (b *Binder) removePendingEntryLocked(class string, order uint64) {
	queue := b.pending[class]
	for i, entry := range queue {
		if entry.order != order {
			continue
		}
		queue = append(queue[:i], queue[i+1:]...)
		if len(queue) == 0 {
			delete(b.pending, class)
		} else {
			b.pending[class] = queue
		}
		return
	}
}

func (b *Binder) removePendingPathLocked(devPath string) {
	for class, queue := range b.pending {
		kept := queue[:0]
		for _, entry := range queue {
			if entry.ev.Path != devPath {
				kept = append(kept, entry)
			}
		}
		if len(kept) == 0 {
			delete(b.pending, class)
		} else {
			b.pending[class] = kept
		}
	}
}

func (b *Binder) hasPendingPathLocked(devPath string) bool {
	for _, queue := range b.pending {
		for _, entry := range queue {
			if entry.ev.Path == devPath {
				return true
			}
		}
	}
	return false
}

func (b *Binder) matchRuleLocked(ev DeviceEvent) (Rule, bool) {
	var best Rule
	bestRank := 0
	found := false
	for _, rule := range b.rules[ev.Class] {
		if !ruleMatches(rule, ev) {
			continue
		}
		rank := ruleRank(rule)
		if !found || rank > bestRank ||
			(rank == bestRank && rule.Action == RuleReject && best.Action != RuleReject) {
			best = rule
			bestRank = rank
			found = true
		}
	}
	return best, found
}

func sameSelector(a, b Rule) bool {
	return a.Seq == b.Seq &&
		a.Serial == b.Serial &&
		a.Model == b.Model &&
		a.Vendor == b.Vendor &&
		a.Action == b.Action
}

func ruleMatches(rule Rule, ev DeviceEvent) bool {
	if rule.Seq != 0 && rule.Seq != ev.Seq {
		return false
	}
	if rule.Serial != "" && rule.Serial != ev.Serial {
		return false
	}
	if rule.Model != "" && rule.Model != ev.Model {
		return false
	}
	if rule.Vendor != "" && rule.Vendor != ev.Vendor {
		return false
	}
	return true
}

func ruleRank(rule Rule) int {
	switch {
	case rule.Seq != 0:
		return 5
	case rule.Serial != "":
		return 4
	case rule.Model != "":
		return 3
	case rule.Vendor != "":
		return 2
	default:
		return 1
	}
}

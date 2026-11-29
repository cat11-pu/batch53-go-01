package task

import (
	"errors"
	"sort"
	"sync"
	"sync/atomic"
)

var (
	// ErrInvalidRule reports a rule that cannot be compiled.
	ErrInvalidRule = errors.New("invalid rule")

	// ErrEmptyProgram reports a merge without any usable rule.
	ErrEmptyProgram = errors.New("empty program")
)

// ArgCount is the number of syscall arguments carried by one evaluation.
const ArgCount = 6

// StatsRingCapacity caps the retained match events.
const StatsRingCapacity = 256

// Action is the verdict a rule hands back to the syscall entry point.
type Action int

const (
	// ActionAllow lets the call through.
	ActionAllow Action = iota
	// ActionLog records the call and lets it through.
	ActionLog
	// ActionErrno fails the call with the rule errno.
	ActionErrno
	// ActionKill terminates the calling task.
	ActionKill
)

// String renders the action name.
func (a Action) String() string {
	switch a {
	case ActionAllow:
		return "allow"
	case ActionLog:
		return "log"
	case ActionErrno:
		return "errno"
	case ActionKill:
		return "kill"
	default:
		return "unknown"
	}
}

// Severity orders actions from the most permissive to the strictest.
func (a Action) Severity() int {
	switch a {
	case ActionAllow:
		return 0
	case ActionLog:
		return 1
	case ActionErrno:
		return 2
	case ActionKill:
		return 3
	default:
		return -1
	}
}

// compatBit marks 32-bit compatible syscall numbers that alias the
// 64-bit number with the bit cleared.
const compatBit = 0x40000000

// normalizeSyscall folds a 32-bit compat number into its 64-bit bucket.
func normalizeSyscall(nr int) int {
	if nr >= 0 && nr&compatBit != 0 {
		return nr &^ compatBit
	}
	return nr
}

// validateRule reports whether a single rule is well formed.
func validateRule(r ArgRule) error {
	if r.Syscall < 0 {
		return ErrInvalidRule
	}
	if r.Index < 0 || r.Index >= ArgCount {
		return ErrInvalidRule
	}
	if r.Action < ActionAllow || r.Action > ActionKill {
		return ErrInvalidRule
	}
	if r.Mask == 0 && r.Value != 0 {
		return ErrInvalidRule
	}
	return nil
}

// ArgRule is one argument condition attached to a syscall number.
type ArgRule struct {
	Syscall int
	Index   int
	Mask    uint64
	Value   uint64
	Action  Action
	Errno   uint32
}

// Trace is one candidate rule in the static evaluation order of a bucket.
type Trace struct {
	Seq    int
	Index  int
	Mask   uint64
	Value  uint64
	Action Action
}

// Event is one retained evaluation record for the ring buffer.
type Event struct {
	Seq     uint64
	Syscall int
	Action  Action
	Matched bool
}

// HitStats aggregates evaluation counters.
type HitStats struct {
	Evaluations uint64
	Matched     uint64
	Allowed     uint64
	Logged      uint64
	Denied      uint64
	Killed      uint64
	Evicted     uint64
}

// Program is a compiled, syscall-number bucketed rule program.
type Program struct {
	rules   []ArgRule
	buckets map[int][]ArgRule
}

// Len reports how many rules the program holds.
func (p Program) Len() int { return len(p.rules) }

// Syscalls lists the configured syscall numbers in ascending order.
func (p Program) Syscalls() []int {
	out := make([]int, 0, len(p.buckets))
	for nr := range p.buckets {
		out = append(out, nr)
	}
	sort.Ints(out)
	return out
}

// Rules returns a copy of the bucket for the given syscall number.
func (p Program) Rules(nr int) []ArgRule {
	bucket, ok := p.buckets[normalizeSyscall(nr)]
	if !ok {
		return []ArgRule{}
	}
	out := make([]ArgRule, len(bucket))
	copy(out, bucket)
	return out
}

// Matcher evaluates a compiled program and keeps hit statistics.
type Matcher struct {
	prog  atomic.Pointer[Program]
	epoch atomic.Uint64

	reloadMu sync.Mutex

	mu     sync.Mutex
	stats  HitStats
	ring   [StatsRingCapacity]Event
	head   int
	count  int
	seq    uint64
}

// NewMatcher validates the rules and returns a matcher holding them.
func NewMatcher(rules []ArgRule) (*Matcher, error) {
	prog, err := Compile(rules)
	if err != nil {
		return nil, err
	}
	m := &Matcher{}
	m.prog.Store(&prog)
	return m, nil
}

// Compile validates the rules and buckets them by syscall number.
func Compile(rules []ArgRule) (Program, error) {
	p := Program{buckets: make(map[int][]ArgRule)}
	for _, r := range rules {
		if err := validateRule(r); err != nil {
			return Program{}, err
		}
		r.Syscall = normalizeSyscall(r.Syscall)
		p.rules = append(p.rules, r)
		p.buckets[r.Syscall] = append(p.buckets[r.Syscall], r)
	}
	return p, nil
}

// Merge folds several programs into one, keeping the strictest action per key.
func Merge(stack []Program) (Program, error) {
	type key struct {
		syscall int
		index   int
		mask    uint64
		value   uint64
	}
	var order []ArgRule
	pos := make(map[key]int)
	for _, prog := range stack {
		for _, r := range prog.rules {
			k := key{syscall: r.Syscall, index: r.Index, mask: r.Mask, value: r.Value}
			if i, ok := pos[k]; ok {
				if r.Action.Severity() > order[i].Action.Severity() {
					order[i].Action = r.Action
					order[i].Errno = r.Errno
				}
				continue
			}
			pos[k] = len(order)
			order = append(order, r)
		}
	}
	if len(order) == 0 {
		return Program{}, ErrEmptyProgram
	}
	return Compile(order)
}

// Match evaluates the arguments against the bucket for nr.
func (m *Matcher) Match(nr int, args [ArgCount]uint64) (Action, bool) {
	prog := m.prog.Load()
	bucket := prog.buckets[normalizeSyscall(nr)]

	action := ActionAllow
	matched := false
	allowHit := false
	for _, r := range bucket {
		if args[r.Index]&r.Mask != r.Value {
			continue
		}
		if r.Action == ActionAllow {
			allowHit = true
			continue
		}
		action = r.Action
		matched = true
		break
	}
	if !matched && allowHit {
		matched = true
	}

	m.record(nr, action, matched)
	return action, matched
}

// record folds one evaluation into the counters and the event ring.
func (m *Matcher) record(nr int, action Action, matched bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.stats.Evaluations++
	if matched {
		m.stats.Matched++
	}
	switch action {
	case ActionAllow:
		m.stats.Allowed++
	case ActionLog:
		m.stats.Logged++
	case ActionErrno:
		m.stats.Denied++
	case ActionKill:
		m.stats.Killed++
	}

	m.seq++
	m.ring[m.head] = Event{Seq: m.seq, Syscall: nr, Action: action, Matched: matched}
	m.head = (m.head + 1) % StatsRingCapacity
	if m.count == StatsRingCapacity {
		m.stats.Evicted++
	} else {
		m.count++
	}
}

// Explain lists the candidate rules of one bucket in evaluation order.
func (m *Matcher) Explain(nr int) []Trace {
	prog := m.prog.Load()
	bucket, ok := prog.buckets[normalizeSyscall(nr)]
	if !ok {
		return []Trace{}
	}
	out := make([]Trace, len(bucket))
	for i, r := range bucket {
		out[i] = Trace{Seq: i, Index: r.Index, Mask: r.Mask, Value: r.Value, Action: r.Action}
	}
	return out
}

// Stats returns the accumulated hit counters.
func (m *Matcher) Stats() HitStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stats
}

// Recent returns up to n retained events, oldest first.
func (m *Matcher) Recent(n int) []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n <= 0 || m.count == 0 {
		return []Event{}
	}
	if n > m.count {
		n = m.count
	}
	oldest := (m.head - m.count + StatsRingCapacity) % StatsRingCapacity
	start := (oldest + m.count - n) % StatsRingCapacity
	out := make([]Event, n)
	for i := 0; i < n; i++ {
		out[i] = m.ring[(start+i)%StatsRingCapacity]
	}
	return out
}

// Reload swaps the program and returns the new epoch.
func (m *Matcher) Reload(rules []ArgRule) (uint64, error) {
	prog, err := Compile(rules)
	if err != nil {
		return 0, err
	}
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()
	m.prog.Store(&prog)
	return m.epoch.Add(1), nil
}

// Epoch returns the current program epoch.
func (m *Matcher) Epoch() uint64 { return m.epoch.Load() }

// Program returns a copy of the active compiled program.
func (m *Matcher) Program() Program { return *m.prog.Load() }

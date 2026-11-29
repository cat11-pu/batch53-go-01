package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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
func (a Action) String() string { return "" }

// Severity orders actions from the most permissive to the strictest.
func (a Action) Severity() int { return 0 }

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
	rules []ArgRule
}

// Len reports how many rules the program holds.
func (p Program) Len() int { return 0 }

// Syscalls lists the configured syscall numbers in ascending order.
func (p Program) Syscalls() []int { return nil }

// Rules returns a copy of the bucket for the given syscall number.
func (p Program) Rules(nr int) []ArgRule { return nil }

// Matcher evaluates a compiled program and keeps hit statistics.
type Matcher struct {
	rules []ArgRule
	epoch uint64
}

// NewMatcher validates the rules and returns a matcher holding them.
func NewMatcher(rules []ArgRule) (*Matcher, error) { return nil, errNotImplemented }

// Compile validates the rules and buckets them by syscall number.
func Compile(rules []ArgRule) (Program, error) { return Program{}, errNotImplemented }

// Merge folds several programs into one, keeping the strictest action per key.
func Merge(stack []Program) (Program, error) { return Program{}, errNotImplemented }

// Match evaluates the arguments against the bucket for nr.
func (m *Matcher) Match(nr int, args [ArgCount]uint64) (Action, bool) {
	return ActionAllow, false
}

// Explain lists the candidate rules of one bucket in evaluation order.
func (m *Matcher) Explain(nr int) []Trace { return nil }

// Stats returns the accumulated hit counters.
func (m *Matcher) Stats() HitStats { return HitStats{} }

// Recent returns up to n retained events, oldest first.
func (m *Matcher) Recent(n int) []Event { return nil }

// Reload swaps the program and returns the new epoch.
func (m *Matcher) Reload(rules []ArgRule) (uint64, error) { return 0, errNotImplemented }

// Epoch returns the current program epoch.
func (m *Matcher) Epoch() uint64 { return 0 }

// Program returns a copy of the active compiled program.
func (m *Matcher) Program() Program { return Program{} }

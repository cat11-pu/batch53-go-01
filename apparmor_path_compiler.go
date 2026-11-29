package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	// ErrInvalidRule reports a malformed or inconsistent rule.
	ErrInvalidRule = errors.New("invalid rule")

	// ErrBadMask reports an unknown access mask letter.
	ErrBadMask = errors.New("bad mask")

	// ErrBadPattern reports a pattern that cannot be segmented.
	ErrBadPattern = errors.New("bad pattern")

	// ErrUndefinedVar reports a reference to a variable without values.
	ErrUndefinedVar = errors.New("undefined variable")

	// ErrEmptySet reports a compile request without rules.
	ErrEmptySet = errors.New("empty pattern set")

	// ErrProfileUnknown reports a profile that is not installed.
	ErrProfileUnknown = errors.New("unknown profile")
)

// Access mask bits used by rules and queries.
const (
	MaskRead  = 1 << 0
	MaskWrite = 1 << 1
	MaskExec  = 1 << 2
	MaskLock  = 1 << 3
	MaskLink  = 1 << 4
)

// Verdict is the outcome of one path query.
type Verdict int

const (
	// VerdictAbstain means no rule applied.
	VerdictAbstain Verdict = iota
	// VerdictAllow means an allow rule won.
	VerdictAllow
	// VerdictDeny means a deny rule won.
	VerdictDeny
)

// String renders the verdict name.
func (v Verdict) String() string { return "" }

// PathRule is one segment pattern with its access mask and polarity.
type PathRule struct {
	Profile string
	Pattern string
	Mask    int
	Deny    bool
	Source  string
}

// Config tunes the compiler.
type Config struct {
	MaxBacktracks int
	CacheCapacity int
	CaseFold      bool
}

// Step is one rule considered while tracing a path.
type Step struct {
	Rule    PathRule
	Matched bool
	Denied  bool
}

// PatternSet is the compiled form of one profile's rules.
type PatternSet struct {
	profile string
	rules   []PathRule
}

// Len reports how many rules the set holds.
func (p PatternSet) Len() int { return 0 }

// Profile returns the profile name the set was compiled for.
func (p PatternSet) Profile() string { return "" }

// Rules returns a copy of the rules in compiled order.
func (p PatternSet) Rules() []PathRule { return nil }

// Compiler matches paths against installed pattern sets.
type Compiler struct {
	cfg Config
}

// NewCompiler validates the configuration and returns a compiler.
func NewCompiler(cfg Config) (*Compiler, error) { return nil, errNotImplemented }

// Parse turns one textual rule line into a PathRule.
func Parse(line string) (PathRule, error) { return PathRule{}, errNotImplemented }

// Compile segments and validates the rules of one profile.
func Compile(rules []PathRule) (PatternSet, error) { return PatternSet{}, errNotImplemented }

// Expand substitutes @{var} references and returns one rule per combination.
func Expand(vars map[string][]string, r PathRule) ([]PathRule, error) {
	return nil, errNotImplemented
}

// Install registers a compiled set under its profile name.
func (c *Compiler) Install(set PatternSet) error { return errNotImplemented }

// Use selects the active profile.
func (c *Compiler) Use(profile string) error { return errNotImplemented }

// Match evaluates path under mask against the active profile.
func (c *Compiler) Match(path string, mask int) (Verdict, bool) {
	return VerdictAbstain, false
}

// Override inserts a rule at the highest priority.
func (c *Compiler) Override(rule PathRule, at time.Time) error { return errNotImplemented }

// Trace reports every candidate rule considered for path.
func (c *Compiler) Trace(path string) []Step { return nil }

// CacheStats reports profile cache hits, misses and evictions.
func (c *Compiler) CacheStats() (hits, misses, evictions int) { return 0, 0, 0 }

// Backtracks reports the recursive wildcard budget consumed so far.
func (c *Compiler) Backtracks() int { return 0 }

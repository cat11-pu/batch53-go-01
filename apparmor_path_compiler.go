package task

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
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

	allMasks = MaskRead | MaskWrite | MaskExec | MaskLock | MaskLink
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
func (v Verdict) String() string {
	switch v {
	case VerdictAbstain:
		return "abstain"
	case VerdictAllow:
		return "allow"
	case VerdictDeny:
		return "deny"
	default:
		return fmt.Sprintf("Verdict(%d)", v)
	}
}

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
func (p PatternSet) Len() int { return len(p.rules) }

// Profile returns the profile name the set was compiled for.
func (p PatternSet) Profile() string { return p.profile }

// Rules returns a copy of the rules in compiled order.
func (p PatternSet) Rules() []PathRule {
	return append([]PathRule(nil), p.rules...)
}

type patternSegment struct {
	text      string
	recursive bool
	exact     bool
}

type compiledRule struct {
	rule    PathRule
	segment []patternSegment
	exact   int
	order   int
}

type overrideRule struct {
	rule compiledRule
	at   time.Time
}

type profileState struct {
	profile   string
	set       PatternSet
	compiled  []compiledRule
	overrides []overrideRule
}

type cacheEntry struct {
	state *profileState
	used  uint64
}

// Compiler matches paths against installed pattern sets.
type Compiler struct {
	cfg Config

	mu        sync.Mutex
	cache     map[string]*cacheEntry
	active    *profileState
	clock     uint64
	hits      int
	misses    int
	evictions int

	backtracks atomic.Int64
}

// NewCompiler validates the configuration and returns a compiler.
func NewCompiler(cfg Config) (*Compiler, error) {
	if cfg.MaxBacktracks < 0 {
		return nil, fmt.Errorf("max backtracks must not be negative")
	}
	if cfg.CacheCapacity < 0 {
		return nil, fmt.Errorf("cache capacity must not be negative")
	}
	if cfg.CacheCapacity == 0 {
		cfg.CacheCapacity = 4
	}
	return &Compiler{
		cfg:   cfg,
		cache: make(map[string]*cacheEntry),
	}, nil
}

// Parse turns one textual rule line into a PathRule.
func Parse(line string) (PathRule, error) {
	fields := strings.Fields(line)
	if len(fields) < 3 || len(fields) > 4 {
		return PathRule{}, ErrInvalidRule
	}

	rule := PathRule{
		Profile: fields[0],
		Pattern: fields[1],
		Source:  line,
	}
	if rule.Profile == "" {
		return PathRule{}, ErrInvalidRule
	}
	if !strings.HasPrefix(rule.Pattern, "/") {
		return PathRule{}, ErrBadPattern
	}

	mask, err := parseMask(fields[2])
	if err != nil {
		return PathRule{}, err
	}
	rule.Mask = mask

	if len(fields) == 4 {
		if fields[3] != "deny" {
			return PathRule{}, ErrInvalidRule
		}
		rule.Deny = true
	}
	return rule, nil
}

func parseMask(text string) (int, error) {
	mask := 0
	for _, ch := range text {
		switch ch {
		case 'r':
			mask |= MaskRead
		case 'w':
			mask |= MaskWrite
		case 'x':
			mask |= MaskExec
		case 'l':
			mask |= MaskLink
		case 'k':
			mask |= MaskLock
		default:
			return 0, ErrBadMask
		}
	}
	return mask, nil
}

var variableRef = regexp.MustCompile(`@\{([^{}]*)\}`)

// Expand substitutes @{var} references and returns one rule per combination.
func Expand(vars map[string][]string, r PathRule) ([]PathRule, error) {
	refs := variableRef.FindAllStringSubmatch(r.Pattern, -1)
	if len(refs) == 0 {
		return []PathRule{r}, nil
	}

	names := make([]string, 0, len(refs))
	seen := make(map[string]bool, len(refs))
	for _, ref := range refs {
		name := ref[1]
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}

	values := make([][]string, len(names))
	product := 1
	for i, name := range names {
		vals, ok := vars[name]
		if !ok {
			return nil, ErrUndefinedVar
		}
		values[i] = vals
		if len(vals) == 0 {
			product = 0
		} else if product != 0 {
			product *= len(vals)
		}
	}
	if product == 0 {
		return []PathRule{}, nil
	}

	out := make([]PathRule, 0, product)
	chosen := make(map[string]string, len(names))
	var visit func(int)
	visit = func(index int) {
		if index == len(names) {
			pattern := r.Pattern
			for _, name := range names {
				pattern = strings.ReplaceAll(pattern, "@{"+name+"}", chosen[name])
			}
			pattern = collapseSlashes(pattern)
			expanded := r
			expanded.Pattern = pattern
			out = append(out, expanded)
			return
		}
		name := names[index]
		for _, value := range values[index] {
			chosen[name] = value
			visit(index + 1)
		}
	}
	visit(0)
	return out, nil
}

func collapseSlashes(path string) string {
	var b strings.Builder
	b.Grow(len(path))
	lastSlash := false
	for _, ch := range path {
		if ch == '/' {
			if lastSlash {
				continue
			}
			lastSlash = true
		} else {
			lastSlash = false
		}
		b.WriteRune(ch)
	}
	return b.String()
}

// Compile segments and validates the rules of one profile.
func Compile(rules []PathRule) (PatternSet, error) {
	if len(rules) == 0 {
		return PatternSet{}, ErrEmptySet
	}

	profile := rules[0].Profile
	if profile == "" {
		return PatternSet{}, ErrInvalidRule
	}
	for _, rule := range rules {
		if rule.Profile != profile {
			return PatternSet{}, ErrInvalidRule
		}
		if _, err := compilePattern(rule.Pattern); err != nil {
			return PatternSet{}, err
		}
	}

	return PatternSet{
		profile: profile,
		rules:   append([]PathRule(nil), rules...),
	}, nil
}

func compilePattern(pattern string) ([]patternSegment, error) {
	if pattern == "" || !strings.HasPrefix(pattern, "/") || strings.Contains(pattern, "//") {
		return nil, ErrBadPattern
	}

	parts := splitPath(pattern)
	segments := make([]patternSegment, 0, len(parts))
	for _, part := range parts {
		segment := patternSegment{text: part}
		if part == "**" {
			segment.recursive = true
		} else if !strings.ContainsAny(part, "*?") {
			segment.exact = true
		}
		segments = append(segments, segment)
	}
	return segments, nil
}

func compileRules(rules []PathRule, fold bool) ([]compiledRule, error) {
	if len(rules) == 0 {
		return nil, ErrEmptySet
	}
	profile := rules[0].Profile
	if profile == "" {
		return nil, ErrInvalidRule
	}

	compiled := make([]compiledRule, 0, len(rules))
	for index, rule := range rules {
		if rule.Profile != profile {
			return nil, ErrInvalidRule
		}
		segments, err := compilePattern(rule.Pattern)
		if err != nil {
			return nil, err
		}
		exact := 0
		if fold {
			for i := range segments {
				segments[i].text = strings.ToLower(segments[i].text)
			}
		}
		for _, segment := range segments {
			if segment.exact {
				exact++
			}
		}
		compiled = append(compiled, compiledRule{
			rule:    rule,
			segment: segments,
			exact:   exact,
			order:   index,
		})
	}

	sort.SliceStable(compiled, func(i, j int) bool {
		if compiled[i].exact != compiled[j].exact {
			return compiled[i].exact > compiled[j].exact
		}
		return compiled[i].order < compiled[j].order
	})
	return compiled, nil
}

// Install registers a compiled set under its profile name.
func (c *Compiler) Install(set PatternSet) error {
	state, err := c.newState(set, nil)
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	entry, exists := c.cache[state.profile]
	if exists {
		entry.state = state
		entry.used = c.nextUseLocked()
	} else {
		c.cache[state.profile] = &cacheEntry{
			state: state,
			used:  c.nextUseLocked(),
		}
	}
	if c.active != nil && c.active.profile == state.profile {
		c.active = state
	}
	c.evictLocked()
	return nil
}

func (c *Compiler) newState(set PatternSet, overrides []overrideRule) (*profileState, error) {
	if set.profile == "" || len(set.rules) == 0 {
		return nil, ErrInvalidRule
	}
	rules := append([]PathRule(nil), set.rules...)
	compiled, err := compileRules(rules, c.cfg.CaseFold)
	if err != nil {
		return nil, err
	}
	return &profileState{
		profile:   set.profile,
		set:       PatternSet{profile: set.profile, rules: rules},
		compiled:  compiled,
		overrides: overrides,
	}, nil
}

func (c *Compiler) nextUseLocked() uint64 {
	c.clock++
	return c.clock
}

func (c *Compiler) evictLocked() {
	for len(c.cache) > c.cfg.CacheCapacity {
		var victim string
		var oldest uint64
		first := true
		for profile, entry := range c.cache {
			if first || entry.used < oldest {
				victim = profile
				oldest = entry.used
				first = false
			}
		}
		delete(c.cache, victim)
		c.evictions++
	}
}

// Use selects the active profile.
func (c *Compiler) Use(profile string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.cache[profile]
	if !ok {
		c.misses++
		return ErrProfileUnknown
	}
	c.hits++
	entry.used = c.nextUseLocked()
	c.active = entry.state
	return nil
}

type matchBudget struct {
	remaining int
	consumed  *atomic.Int64
}

func (b *matchBudget) consume() bool {
	if b.remaining <= 0 {
		return false
	}
	b.remaining--
	b.consumed.Add(1)
	return true
}

// Match evaluates path under mask against the active profile.
func (c *Compiler) Match(path string, mask int) (Verdict, bool) {
	state := c.snapshot()
	if state == nil {
		return VerdictAbstain, false
	}

	budget := &matchBudget{
		remaining: c.cfg.MaxBacktracks,
		consumed:  &c.backtracks,
	}
	parts := splitPathWithFold(path, c.cfg.CaseFold)
	denied := false
	allowed := false

	for _, override := range state.overrides {
		rule := override.rule
		if rule.rule.Mask&mask == 0 {
			continue
		}
		if matchRule(rule.segment, parts, budget) {
			if rule.rule.Deny {
				denied = true
			} else {
				allowed = true
			}
		}
	}
	for _, rule := range state.compiled {
		if rule.rule.Mask&mask == 0 {
			continue
		}
		if matchRule(rule.segment, parts, budget) {
			if rule.rule.Deny {
				denied = true
			} else {
				allowed = true
			}
		}
	}

	switch {
	case denied:
		return VerdictDeny, true
	case allowed:
		return VerdictAllow, true
	default:
		return VerdictAbstain, false
	}
}

func (c *Compiler) snapshot() *profileState {
	c.mu.Lock()
	defer c.mu.Unlock()

	state := c.active
	if state != nil {
		if entry, ok := c.cache[state.profile]; ok && entry.state == state {
			entry.used = c.nextUseLocked()
		}
	}
	return state
}

func matchRule(pattern []patternSegment, path []string, budget *matchBudget) bool {
	return matchSegments(pattern, path, budget)
}

func matchSegments(pattern []patternSegment, path []string, budget *matchBudget) bool {
	if len(pattern) == 0 {
		return len(path) == 0
	}

	segment := pattern[0]
	if segment.recursive {
		if matchSegments(pattern[1:], path, budget) {
			return true
		}
		for i := 0; i < len(path); i++ {
			if !budget.consume() {
				return false
			}
			if matchSegments(pattern[1:], path[i+1:], budget) {
				return true
			}
		}
		return false
	}

	if len(path) == 0 || !matchGlob(segment.text, path[0]) {
		return false
	}
	return matchSegments(pattern[1:], path[1:], budget)
}

func matchGlob(pattern, value string) bool {
	p := []rune(pattern)
	v := []rune(value)
	pi, vi := 0, 0
	star := -1
	starValue := 0

	for vi < len(v) {
		switch {
		case pi < len(p) && (p[pi] == '?' || p[pi] == v[vi]):
			pi++
			vi++
		case pi < len(p) && p[pi] == '*':
			star = pi
			starValue = vi
			pi++
		case star >= 0:
			pi = star + 1
			starValue++
			vi = starValue
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

func splitPath(path string) []string {
	if path == "" || path == "/" {
		return nil
	}
	for len(path) > 1 && strings.HasSuffix(path, "/") {
		path = strings.TrimSuffix(path, "/")
	}
	if path == "/" {
		return nil
	}
	path = strings.TrimPrefix(path, "/")
	if path == "" {
		return nil
	}
	return strings.Split(path, "/")
}

func splitPathWithFold(path string, fold bool) []string {
	if fold {
		path = strings.ToLower(path)
	}
	return splitPath(path)
}

// Override inserts a rule at the highest priority.
func (c *Compiler) Override(rule PathRule, at time.Time) error {
	if !validOverrideRule(rule) {
		return ErrInvalidRule
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	var target *profileState
	if c.active != nil {
		target = c.active
	}
	if entry, ok := c.cache[rule.Profile]; ok {
		target = entry.state
	} else if target == nil || target.profile != rule.Profile {
		return ErrInvalidRule
	}

	segments, err := compilePattern(rule.Pattern)
	if err != nil {
		return ErrInvalidRule
	}
	exact := 0
	if c.cfg.CaseFold {
		for i := range segments {
			segments[i].text = strings.ToLower(segments[i].text)
		}
	}
	for _, segment := range segments {
		if segment.exact {
			exact++
		}
	}

	cloned := &profileState{
		profile:   target.profile,
		set:       PatternSet{profile: target.profile, rules: append([]PathRule(nil), target.set.rules...)},
		compiled:  append([]compiledRule(nil), target.compiled...),
		overrides: make([]overrideRule, 0, len(target.overrides)+1),
	}
	cloned.overrides = append(cloned.overrides, overrideRule{
		rule: compiledRule{
			rule:    rule,
			segment: segments,
			exact:   exact,
		},
		at: at,
	})
	cloned.overrides = append(cloned.overrides, target.overrides...)

	if entry, ok := c.cache[target.profile]; ok {
		entry.state = cloned
		entry.used = c.nextUseLocked()
	}
	if c.active != nil && c.active.profile == target.profile {
		c.active = cloned
	}
	return nil
}

func validOverrideRule(rule PathRule) bool {
	if rule.Profile == "" || rule.Pattern == "" || !strings.HasPrefix(rule.Pattern, "/") || strings.Contains(rule.Pattern, "//") {
		return false
	}
	return rule.Mask != 0 && rule.Mask&^allMasks == 0
}

// Trace reports every candidate rule considered for path.
func (c *Compiler) Trace(path string) []Step {
	state := c.snapshot()
	if state == nil {
		return nil
	}

	budget := &matchBudget{
		remaining: c.cfg.MaxBacktracks,
		consumed:  &c.backtracks,
	}
	parts := splitPathWithFold(path, c.cfg.CaseFold)
	steps := make([]Step, 0, len(state.overrides)+len(state.compiled))
	for _, override := range state.overrides {
		rule := override.rule
		matched := matchRule(rule.segment, parts, budget)
		steps = append(steps, Step{
			Rule:    rule.rule,
			Matched: matched,
			Denied:  matched && rule.rule.Deny,
		})
	}
	for _, rule := range state.compiled {
		matched := matchRule(rule.segment, parts, budget)
		steps = append(steps, Step{
			Rule:    rule.rule,
			Matched: matched,
			Denied:  matched && rule.rule.Deny,
		})
	}
	return steps
}

// CacheStats reports profile cache hits, misses and evictions.
func (c *Compiler) CacheStats() (hits, misses, evictions int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits, c.misses, c.evictions
}

// Backtracks reports the recursive wildcard budget consumed so far.
func (c *Compiler) Backtracks() int {
	return int(c.backtracks.Load())
}

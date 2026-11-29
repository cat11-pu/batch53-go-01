// Package task estimates the backtracking cost of untrusted regular
// expressions and enforces a runtime step budget while matching them.
package task

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
)

// Errors returned by the cost budget compiler and matcher.
var (
	ErrEmptyExpr    = errors.New("expression is empty")
	ErrExprTooLong  = errors.New("expression exceeds byte limit")
	ErrBadSyntax    = errors.New("expression syntax is invalid")
	ErrNestingLimit = errors.New("quantifier nesting exceeds limit")
	ErrUncompiled   = errors.New("spec has not been compiled")
	ErrInputTooLong = errors.New("input exceeds byte limit")
	ErrStepBudget   = errors.New("step budget exhausted")
	ErrBadBudget    = errors.New("budget arguments are invalid")
	ErrBadState     = errors.New("cache state is invalid")
)

// Limits shared by the compiler and the matcher.
const (
	// MaxExprBytes caps the size of one expression.
	MaxExprBytes = 512
	// MaxRepeatCap is the repeat cap assumed for * and +.
	MaxRepeatCap = 8
	// MaxNesting caps how deeply quantified groups may nest.
	MaxNesting = 3
	// DefaultMaxSteps is the default runtime step budget.
	DefaultMaxSteps int64 = 5000
	// DefaultMaxInput is the default input byte limit.
	DefaultMaxInput = 4096
	// DefaultMaxEntries is the default compile cache capacity.
	DefaultMaxEntries = 64
)

// Cost is the static estimate of one compiled expression.
type Cost struct {
	Bytes    int
	Nodes    int
	Nesting  int
	Branches int
	Steps    int64
}

// RegexSpec is a compiled expression with its estimate and runtime budget.
type RegexSpec struct {
	Expr     string
	Cost     Cost
	MaxSteps int64
	MaxBytes int
}

// BudgetArgs tightens the runtime budget of a compiled expression.
type BudgetArgs struct {
	MaxSteps int64
	MaxBytes int
}

// Verdict is the outcome of one match attempt.
type Verdict struct {
	Matched  bool
	TimedOut bool
	Steps    int64
}

// CacheEntry is one compiled expression kept in the process cache.
type CacheEntry struct {
	Expr string
	Cost Cost
}

// CacheState is the full replaceable state of the compile cache.
type CacheState struct {
	Entries    []CacheEntry
	MaxSteps   int64
	MaxEntries int
}

// Option configures process-wide defaults.
type Option func(*options)

// options carries the process-wide defaults.
type options struct {
	maxSteps   int64
	maxEntries int
}

var (
	stateMu sync.Mutex

	stateOptions = options{
		maxSteps:   DefaultMaxSteps,
		maxEntries: DefaultMaxEntries,
	}
	stateCache = make(map[string]CacheEntry)
	stateOrder []string
)

// Compile parses one expression, estimates its cost and caches the result.
func Compile(expr string) (RegexSpec, error) {
	if expr == "" {
		return RegexSpec{}, ErrEmptyExpr
	}
	if len(expr) > MaxExprBytes {
		return RegexSpec{}, ErrExprTooLong
	}

	stateMu.Lock()
	defer stateMu.Unlock()

	if entry, ok := stateCache[expr]; ok {
		touchLocked(expr)
		return specFromEntry(entry), nil
	}

	cost, err := estimateExpr(expr)
	if err != nil {
		return RegexSpec{}, err
	}

	entry := CacheEntry{Expr: expr, Cost: cost}
	storeLocked(entry)
	return specFromEntry(entry), nil
}

func specFromEntry(entry CacheEntry) RegexSpec {
	return RegexSpec{
		Expr:     entry.Expr,
		Cost:     entry.Cost,
		MaxSteps: stateOptions.maxSteps,
		MaxBytes: DefaultMaxInput,
	}
}

func touchLocked(expr string) {
	for i, item := range stateOrder {
		if item == expr {
			copy(stateOrder[i:], stateOrder[i+1:])
			stateOrder[len(stateOrder)-1] = expr
			return
		}
	}
	stateOrder = append(stateOrder, expr)
}

func storeLocked(entry CacheEntry) {
	if stateOptions.maxEntries <= 0 {
		return
	}
	for len(stateCache) >= stateOptions.maxEntries && len(stateOrder) > 0 {
		oldest := stateOrder[0]
		copy(stateOrder, stateOrder[1:])
		stateOrder = stateOrder[:len(stateOrder)-1]
		delete(stateCache, oldest)
	}
	stateCache[entry.Expr] = entry
	stateOrder = append(stateOrder, entry.Expr)
}

// Estimate returns the stored estimate of a compiled expression.
func Estimate(rs RegexSpec) (Cost, error) {
	if rs.Expr == "" {
		return Cost{}, ErrUncompiled
	}
	return rs.Cost, nil
}

// Match runs a compiled expression over the whole input under its budget.
func Match(rs RegexSpec, in string) (Verdict, error) {
	if rs.Expr == "" {
		return Verdict{}, ErrUncompiled
	}
	if len(in) > rs.MaxBytes {
		return Verdict{}, ErrInputTooLong
	}

	root, _, err := parseExpr(rs.Expr)
	if err != nil {
		return Verdict{}, err
	}

	m := matcher{
		input:    in,
		maxSteps: rs.MaxSteps,
	}
	ok, err := m.matchNode(root, 0, func(pos int) (bool, error) {
		return pos == len(in), nil
	})
	if err != nil {
		if errors.Is(err, ErrStepBudget) {
			return Verdict{
				Matched:  false,
				TimedOut: true,
				Steps:    m.steps,
			}, ErrStepBudget
		}
		return Verdict{}, err
	}
	return Verdict{
		Matched:  ok,
		TimedOut: false,
		Steps:    m.steps,
	}, nil
}

// Budget derives a spec whose runtime budget is tighter than the defaults.
func Budget(rs RegexSpec, args BudgetArgs) (RegexSpec, error) {
	if rs.Expr == "" {
		return RegexSpec{}, ErrUncompiled
	}
	if args.MaxSteps <= 0 || args.MaxBytes <= 0 {
		return RegexSpec{}, ErrBadBudget
	}

	stateMu.Lock()
	defaultSteps := stateOptions.maxSteps
	stateMu.Unlock()

	maxSteps := args.MaxSteps
	if defaultSteps > 0 && maxSteps > defaultSteps {
		maxSteps = defaultSteps
	}
	if rs.MaxSteps > 0 && maxSteps > rs.MaxSteps {
		maxSteps = rs.MaxSteps
	}

	maxBytes := args.MaxBytes
	if maxBytes > DefaultMaxInput {
		maxBytes = DefaultMaxInput
	}
	if rs.MaxBytes > 0 && maxBytes > rs.MaxBytes {
		maxBytes = rs.MaxBytes
	}

	rs.MaxSteps = maxSteps
	rs.MaxBytes = maxBytes
	return rs, nil
}

// Explain renders the estimate of a compiled expression.
func Explain(rs RegexSpec) (string, error) {
	if rs.Expr == "" {
		return "", ErrUncompiled
	}
	return fmt.Sprintf(
		"expr=%s nesting=%d branches=%d steps=%d",
		rs.Expr,
		rs.Cost.Nesting,
		rs.Cost.Branches,
		rs.Cost.Steps,
	), nil
}

// Snapshot serialises the compile cache and the default limits.
func Snapshot() (CacheState, error) {
	stateMu.Lock()
	defer stateMu.Unlock()

	entries := make([]CacheEntry, 0, len(stateCache))
	for _, entry := range stateCache {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Expr < entries[j].Expr
	})
	return CacheState{
		Entries:    entries,
		MaxSteps:   stateOptions.maxSteps,
		MaxEntries: stateOptions.maxEntries,
	}, nil
}

// Restore replaces the compile cache and the default limits, all or nothing.
func Restore(st CacheState) error {
	if st.MaxSteps < 0 || st.MaxEntries < 0 {
		return ErrBadState
	}
	if st.MaxEntries >= 0 && len(st.Entries) > st.MaxEntries {
		return ErrBadState
	}

	seen := make(map[string]CacheEntry, len(st.Entries))
	order := make([]string, 0, len(st.Entries))
	for _, entry := range st.Entries {
		if entry.Expr == "" || len(entry.Expr) > MaxExprBytes {
			return ErrBadState
		}
		if _, exists := seen[entry.Expr]; exists {
			return ErrBadState
		}
		seen[entry.Expr] = entry
		order = append(order, entry.Expr)
	}

	stateMu.Lock()
	defer stateMu.Unlock()
	stateOptions.maxSteps = st.MaxSteps
	stateOptions.maxEntries = st.MaxEntries
	stateCache = seen
	stateOrder = order
	return nil
}

// WithMaxSteps sets the process-wide default step budget.
func WithMaxSteps(n int64) Option {
	return func(o *options) {
		o.maxSteps = n
	}
}

// WithMaxEntries sets the compile cache capacity.
func WithMaxEntries(n int) Option {
	return func(o *options) {
		o.maxEntries = n
	}
}

// Configure applies defaults and clears the compile cache.
func Configure(opts ...Option) error {
	stateMu.Lock()
	defer stateMu.Unlock()

	next := stateOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&next)
		}
	}
	if next.maxSteps <= 0 || next.maxEntries <= 0 {
		return ErrBadBudget
	}
	stateOptions = next
	stateCache = make(map[string]CacheEntry)
	stateOrder = nil
	return nil
}

// Reset clears the compile cache and restores the default limits.
func Reset() {
	stateMu.Lock()
	defer stateMu.Unlock()

	stateOptions = options{
		maxSteps:   DefaultMaxSteps,
		maxEntries: DefaultMaxEntries,
	}
	stateCache = make(map[string]CacheEntry)
	stateOrder = nil
}

// CacheLen reports how many compiled expressions are cached.
func CacheLen() int {
	stateMu.Lock()
	defer stateMu.Unlock()
	return len(stateCache)
}

// ---------------------------------------------------------------------------
// Expression parser

type nodeKind uint8

const (
	nodeLiteral nodeKind = iota
	nodeDot
	nodeClass
	nodeSequence
	nodeAlternation
	nodeGroup
	nodeRepeat
)

type node struct {
	kind     nodeKind
	literal  byte
	class    [256]bool
	children []*node
	min      int
	max      int
	cap      int64
}

type parser struct {
	s        string
	i        int
	nodes    int
	branches int
}

func estimateExpr(expr string) (Cost, error) {
	root, metrics, err := parseExpr(expr)
	if err != nil {
		return Cost{}, err
	}
	nesting := quantifierDepth(root)
	if nesting > MaxNesting {
		return Cost{}, ErrNestingLimit
	}

	product, optionalGroups := repeatProfile(root)
	factor := int64(metrics.branches + optionalGroups)
	if factor < 1 {
		factor = 1
	}

	return Cost{
		Bytes:    len(expr),
		Nodes:    metrics.nodes,
		Nesting:  nesting,
		Branches: metrics.branches,
		Steps:    satMul(product, factor),
	}, nil
}

func parseExpr(expr string) (*node, parser, error) {
	if expr == "" {
		return nil, parser{}, ErrEmptyExpr
	}
	if len(expr) > MaxExprBytes {
		return nil, parser{}, ErrExprTooLong
	}

	p := parser{s: expr}
	root, err := p.parseAlternation()
	if err != nil {
		return nil, p, err
	}
	if p.i != len(expr) {
		return nil, p, ErrBadSyntax
	}
	return root, p, nil
}

func (p *parser) parseAlternation() (*node, error) {
	first, err := p.parseSequence()
	if err != nil {
		return nil, err
	}
	if isEmptySequence(first) {
		return nil, ErrBadSyntax
	}

	arms := []*node{first}
	for p.i < len(p.s) && p.s[p.i] == '|' {
		p.i++
		next, err := p.parseSequence()
		if err != nil {
			return nil, err
		}
		if isEmptySequence(next) {
			return nil, ErrBadSyntax
		}
		arms = append(arms, next)
	}
	if len(arms) == 1 {
		return arms[0], nil
	}
	p.branches += len(arms)
	return &node{kind: nodeAlternation, children: arms}, nil
}

func (p *parser) parseSequence() (*node, error) {
	children := make([]*node, 0, 4)
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == ')' || c == '|' {
			break
		}

		atom, err := p.parseAtom()
		if err != nil {
			return nil, err
		}
		if p.i < len(p.s) {
			switch p.s[p.i] {
			case '*':
				p.i++
				atom = &node{kind: nodeRepeat, children: []*node{atom}, min: 0, max: -1, cap: MaxRepeatCap}
			case '+':
				p.i++
				atom = &node{kind: nodeRepeat, children: []*node{atom}, min: 1, max: -1, cap: MaxRepeatCap}
			case '?':
				p.i++
				atom = &node{kind: nodeRepeat, children: []*node{atom}, min: 0, max: 1, cap: 1}
			}
		}
		children = append(children, atom)
	}

	if len(children) == 1 {
		return children[0], nil
	}
	return &node{kind: nodeSequence, children: children}, nil
}

func (p *parser) parseAtom() (*node, error) {
	if p.i >= len(p.s) {
		return nil, ErrBadSyntax
	}

	c := p.s[p.i]
	switch c {
	case '(':
		p.i++
		inner, err := p.parseAlternation()
		if err != nil {
			return nil, err
		}
		if p.i >= len(p.s) || p.s[p.i] != ')' {
			return nil, ErrBadSyntax
		}
		p.i++
		return &node{kind: nodeGroup, children: []*node{inner}}, nil
	case '[':
		return p.parseClass()
	case '\\':
		p.i++
		if p.i >= len(p.s) {
			return nil, ErrBadSyntax
		}
		lit := p.s[p.i]
		p.i++
		p.nodes++
		return &node{kind: nodeLiteral, literal: lit}, nil
	case ')', '|', '*', '+', '?':
		return nil, ErrBadSyntax
	case '.':
		p.i++
		p.nodes++
		return &node{kind: nodeDot}, nil
	default:
		p.i++
		p.nodes++
		return &node{kind: nodeLiteral, literal: c}, nil
	}
}

func (p *parser) parseClass() (*node, error) {
	p.i++ // '['

	negated := false
	if p.i < len(p.s) && p.s[p.i] == '^' {
		negated = true
		p.i++
	}

	var set [256]bool
	count := 0
	first := true

	for {
		if p.i >= len(p.s) {
			return nil, ErrBadSyntax
		}
		if p.s[p.i] == ']' && !first {
			p.i++
			break
		}

		left, escaped, err := p.parseClassElem()
		if err != nil {
			return nil, err
		}

		if !escaped && p.i < len(p.s) && p.s[p.i] == '-' &&
			p.i+1 < len(p.s) && p.s[p.i+1] != ']' {
			p.i++ // '-'
			right, _, err := p.parseClassElem()
			if err != nil {
				return nil, err
			}
			if left > right {
				return nil, ErrBadSyntax
			}
			for b := int(left); b <= int(right); b++ {
				set[b] = true
			}
			count++
		} else {
			set[left] = true
			count++
		}
		first = false
	}

	if count == 0 {
		return nil, ErrBadSyntax
	}
	if negated {
		for i := range set {
			set[i] = !set[i]
		}
	}
	p.nodes++
	return &node{kind: nodeClass, class: set}, nil
}

func (p *parser) parseClassElem() (byte, bool, error) {
	if p.i >= len(p.s) {
		return 0, false, ErrBadSyntax
	}
	if p.s[p.i] == '\\' {
		p.i++
		if p.i >= len(p.s) {
			return 0, false, ErrBadSyntax
		}
		c := p.s[p.i]
		p.i++
		return c, true, nil
	}
	c := p.s[p.i]
	p.i++
	return c, false, nil
}

func isEmptySequence(n *node) bool {
	return n == nil || (n.kind == nodeSequence && len(n.children) == 0)
}

func quantifierDepth(n *node) int {
	if n == nil {
		return 0
	}
	maxChild := 0
	for _, child := range n.children {
		if depth := quantifierDepth(child); depth > maxChild {
			maxChild = depth
		}
	}
	if n.kind == nodeRepeat {
		return maxChild + 1
	}
	return maxChild
}

func repeatProfile(n *node) (product int64, optionalGroups int) {
	product = 1
	var walk func(*node)
	walk = func(cur *node) {
		if cur == nil {
			return
		}
		if cur.kind == nodeRepeat {
			product = satMul(product, cur.cap)
			if cur.min == 0 && len(cur.children) == 1 && cur.children[0].kind == nodeGroup {
				optionalGroups++
			}
		}
		for _, child := range cur.children {
			walk(child)
		}
	}
	walk(n)
	return product, optionalGroups
}

func satMul(a, b int64) int64 {
	if a == 0 || b == 0 {
		return 0
	}
	if a > math.MaxInt64/b {
		return math.MaxInt64
	}
	return a * b
}

// ---------------------------------------------------------------------------
// Matcher

type continuation func(int) (bool, error)

type matcher struct {
	input    string
	steps    int64
	maxSteps int64
	timedOut bool
}

func (m *matcher) step() error {
	if m.steps >= m.maxSteps {
		m.timedOut = true
		return ErrStepBudget
	}
	m.steps++
	return nil
}

func (m *matcher) matchNode(n *node, pos int, cont continuation) (bool, error) {
	switch n.kind {
	case nodeLiteral:
		if pos >= len(m.input) || m.input[pos] != n.literal {
			return false, nil
		}
		if err := m.step(); err != nil {
			return false, err
		}
		return cont(pos + 1)

	case nodeDot:
		if pos >= len(m.input) {
			return false, nil
		}
		if err := m.step(); err != nil {
			return false, err
		}
		return cont(pos + 1)

	case nodeClass:
		if pos >= len(m.input) || !n.class[m.input[pos]] {
			return false, nil
		}
		if err := m.step(); err != nil {
			return false, err
		}
		return cont(pos + 1)

	case nodeSequence:
		return m.matchSequence(n.children, 0, pos, cont)

	case nodeAlternation:
		for _, arm := range n.children {
			ok, err := m.matchNode(arm, pos, cont)
			if err != nil {
				return false, err
			}
			if ok {
				return true, nil
			}
		}
		return false, nil

	case nodeGroup:
		if len(n.children) != 1 {
			return false, ErrBadSyntax
		}
		return m.matchNode(n.children[0], pos, cont)

	case nodeRepeat:
		return m.matchRepeat(n, pos, cont)
	}
	return false, ErrBadSyntax
}

func (m *matcher) matchSequence(children []*node, index, pos int, cont continuation) (bool, error) {
	if index >= len(children) {
		return cont(pos)
	}
	return m.matchNode(children[index], pos, func(next int) (bool, error) {
		return m.matchSequence(children, index+1, next, cont)
	})
}

func (m *matcher) matchRepeat(n *node, pos int, cont continuation) (bool, error) {
	if len(n.children) != 1 {
		return false, ErrBadSyntax
	}

	var repeat func(count, at int) (bool, error)
	repeat = func(count, at int) (bool, error) {
		if n.max < 0 || count < n.max {
			ok, err := m.matchNode(n.children[0], at, func(next int) (bool, error) {
				if next == at {
					// An empty round still consumes one unit of the
					// runtime budget, then the repetition converges.
					if err := m.step(); err != nil {
						return false, err
					}
					return cont(next)
				}
				return repeat(count+1, next)
			})
			if err != nil {
				return false, err
			}
			if ok {
				return true, nil
			}
		}
		if count >= n.min {
			return cont(at)
		}
		return false, nil
	}

	return repeat(0, pos)
}

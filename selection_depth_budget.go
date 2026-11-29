// Package task measures the selection set of a GraphQL document: fragment
// expansion, alias charging and admission against depth and field budgets.
package task

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Errors returned by the selection budget module.
var (
	ErrEmptyDoc          = errors.New("document is empty")
	ErrBadSyntax         = errors.New("document syntax is invalid")
	ErrUnsupportedOp     = errors.New("only query operations are supported")
	ErrDuplicateFragment = errors.New("fragment name is duplicated")
	ErrUnknownFragment   = errors.New("fragment is not defined")
	ErrFragmentCycle     = errors.New("fragment cycle detected")
	ErrNoOperation       = errors.New("operation has not been parsed")
	ErrBadBudget         = errors.New("budget arguments are invalid")
	ErrBadState          = errors.New("document state is invalid")
)

// Defaults and caps used by the budget module.
const (
	// DefaultMaxDepth is the default selection depth limit.
	DefaultMaxDepth = 8
	// DefaultMaxAliases is the default alias expansion limit.
	DefaultMaxAliases = 32
	// DefaultMaxFields is the default field count limit.
	DefaultMaxFields = 200
	// MaxCacheEntries is the capacity of the document cache.
	MaxCacheEntries = 64
)

const maxParseNesting = 10000

var maxIntValue = int(^uint(0) >> 1)

// Operation is one parsed query document.
type Operation struct {
	Doc  string
	Name string

	parsed   *parsedQuery
	expanded bool
	cost     Cost
}

// Budget carries the three admission limits of one operation.
type Budget struct {
	MaxDepth   int
	MaxAliases int
	MaxFields  int
}

// Cost is the expanded cost of one operation.
type Cost struct {
	Depth   int
	Aliases int
	Fields  int
}

// Verdict is the admission outcome, including the offending paths.
type Verdict struct {
	Admitted  bool
	Reason    string
	FirstOver []string
}

// DocEntry is one parsed document kept in the process cache.
type DocEntry struct {
	Digest string
	Depth  int
	Fields int
}

// DocState is the full replaceable state of the document cache.
type DocState struct {
	Entries  []DocEntry
	MaxDepth int
}

// Option configures process-wide defaults.
type Option func(*options)

// options carries the process-wide defaults.
type options struct {
	maxDepth int
}

type tokenKind uint8

const (
	tokenEOF tokenKind = iota
	tokenName
	tokenPunct
	tokenNumber
	tokenString
)

type token struct {
	kind tokenKind
	text string
	pos  int
}

type selectionSet struct {
	items []selectionItem
}

type selectionItem struct {
	field  *fieldNode
	spread string
	inline *selectionSet
}

type fieldNode struct {
	name     string
	alias    string
	children *selectionSet
}

func (f *fieldNode) responseName() string {
	if f.alias != "" {
		return f.alias
	}
	return f.name
}

type fragmentDef struct {
	name      string
	selection *selectionSet
}

type parsedQuery struct {
	doc           string
	name          string
	root          *selectionSet
	fragments     map[string]*fragmentDef
	fragmentOrder []string
}

type cacheEntry struct {
	op       Operation
	expanded bool
	cost     Cost
	touch    uint64

	snapSet    bool
	snapDepth  int
	snapFields int
}

var globalState = struct {
	sync.RWMutex
	cache    map[string]*cacheEntry
	maxDepth int
	nextTick uint64
}{
	cache:    make(map[string]*cacheEntry),
	maxDepth: DefaultMaxDepth,
}

// Parse validates one document, builds its selection tree and caches it.
func Parse(doc string) (Operation, error) {
	globalState.Lock()
	defer globalState.Unlock()

	if entry, ok := globalState.cache[doc]; ok {
		globalState.nextTick++
		entry.touch = globalState.nextTick
		return entry.op, nil
	}

	pq, err := parseDocument(doc)
	if err != nil {
		return Operation{}, err
	}
	op := Operation{Doc: doc, Name: pq.name, parsed: pq}

	if len(globalState.cache) >= MaxCacheEntries {
		evictOldestLocked()
	}
	globalState.nextTick++
	globalState.cache[doc] = &cacheEntry{
		op:    op,
		touch: globalState.nextTick,
	}
	return op, nil
}

// Expand resolves every fragment spread and returns the expanded operation.
func Expand(op Operation) (Operation, error) {
	globalState.Lock()
	defer globalState.Unlock()

	pq := op.parsed
	var entry *cacheEntry
	if e, ok := globalState.cache[op.Doc]; ok {
		entry = e
		if pq == nil {
			pq = e.op.parsed
		}
	}
	if pq == nil {
		return Operation{}, ErrNoOperation
	}
	if op.expanded {
		return op, nil
	}
	if entry != nil && entry.expanded && entry.op.parsed == pq {
		globalState.nextTick++
		entry.touch = globalState.nextTick
		return entry.op, nil
	}

	cost, err := analyzeExpansion(pq)
	if err != nil {
		return Operation{}, err
	}
	expanded := op
	expanded.Doc = pq.doc
	expanded.Name = pq.name
	expanded.parsed = pq
	expanded.expanded = true
	expanded.cost = cost

	if entry != nil && entry.op.parsed == pq {
		globalState.nextTick++
		entry.op = expanded
		entry.expanded = true
		entry.cost = cost
		entry.snapSet = false
		entry.touch = globalState.nextTick
	}
	return expanded, nil
}

// Depth reports the maximum selection depth after expansion.
func Depth(op Operation) (int, error) {
	expanded, err := Expand(op)
	if err != nil {
		return 0, err
	}
	return expanded.cost.Depth, nil
}

// Charge computes the expanded cost of one operation.
func Charge(op Operation, b Budget) (Cost, error) {
	if b.MaxDepth <= 0 || b.MaxAliases <= 0 || b.MaxFields <= 0 {
		return Cost{}, ErrBadBudget
	}
	expanded, err := Expand(op)
	if err != nil {
		return Cost{}, err
	}
	return expanded.cost, nil
}

// Admit decides whether one operation stays inside its budget.
func Admit(op Operation, b Budget) (Verdict, error) {
	if b.MaxDepth <= 0 || b.MaxAliases <= 0 || b.MaxFields <= 0 {
		return Verdict{}, ErrBadBudget
	}
	expanded, err := Expand(op)
	if err != nil {
		return Verdict{}, err
	}
	cost := expanded.cost
	switch {
	case cost.Depth > b.MaxDepth:
		return Verdict{
			Admitted:  false,
			Reason:    "depth",
			FirstOver: firstOverPaths(expanded.parsed, "depth", b, cost),
		}, nil
	case cost.Aliases > b.MaxAliases:
		return Verdict{
			Admitted:  false,
			Reason:    "aliases",
			FirstOver: firstOverPaths(expanded.parsed, "aliases", b, cost),
		}, nil
	case cost.Fields > b.MaxFields:
		return Verdict{
			Admitted:  false,
			Reason:    "fields",
			FirstOver: firstOverPaths(expanded.parsed, "fields", b, cost),
		}, nil
	default:
		return Verdict{Admitted: true}, nil
	}
}

// Explain renders the expanded cost of one operation.
func Explain(op Operation) (string, error) {
	expanded, err := Expand(op)
	if err != nil {
		return "", err
	}
	cost := expanded.cost
	return fmt.Sprintf("depth=%d aliases=%d fields=%d", cost.Depth, cost.Aliases, cost.Fields), nil
}

// Snapshot serialises the document cache and the default depth limit.
func Snapshot() (DocState, error) {
	globalState.RLock()
	defer globalState.RUnlock()

	entries := make([]DocEntry, 0, len(globalState.cache))
	for digest, entry := range globalState.cache {
		depth := entry.snapDepth
		fields := entry.snapFields
		switch {
		case entry.snapSet:
		case entry.expanded:
			depth = entry.cost.Depth
			fields = entry.cost.Fields
		default:
			cost, err := analyzeExpansion(entry.op.parsed)
			if err != nil {
				return DocState{}, err
			}
			depth = cost.Depth
			fields = cost.Fields
		}
		entries = append(entries, DocEntry{
			Digest: digest,
			Depth:  depth,
			Fields: fields,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Digest < entries[j].Digest
	})
	return DocState{
		Entries:  entries,
		MaxDepth: globalState.maxDepth,
	}, nil
}

// Restore replaces the document cache and the default limit, all or nothing.
func Restore(st DocState) error {
	if st.MaxDepth < 0 || len(st.Entries) > MaxCacheEntries {
		return ErrBadState
	}

	seen := make(map[string]struct{}, len(st.Entries))
	nextCache := make(map[string]*cacheEntry, len(st.Entries))
	for i, entry := range st.Entries {
		if strings.TrimSpace(entry.Digest) == "" ||
			entry.Depth < 0 ||
			entry.Fields < 0 {
			return ErrBadState
		}
		if _, exists := seen[entry.Digest]; exists {
			return ErrBadState
		}
		seen[entry.Digest] = struct{}{}

		pq, err := parseDocument(entry.Digest)
		if err != nil {
			return ErrBadState
		}
		op := Operation{
			Doc:    entry.Digest,
			Name:   pq.name,
			parsed: pq,
		}
		nextCache[entry.Digest] = &cacheEntry{
			op:         op,
			touch:      uint64(i + 1),
			snapSet:    true,
			snapDepth:  entry.Depth,
			snapFields: entry.Fields,
		}
	}

	globalState.Lock()
	globalState.cache = nextCache
	globalState.maxDepth = st.MaxDepth
	globalState.nextTick = uint64(len(st.Entries))
	globalState.Unlock()
	return nil
}

// WithMaxDepth sets the process-wide default depth limit.
func WithMaxDepth(n int) Option {
	return func(o *options) {
		o.maxDepth = n
	}
}

// Configure applies defaults and clears the document cache.
func Configure(opts ...Option) error {
	o := options{maxDepth: DefaultMaxDepth}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	if o.maxDepth < 0 {
		return ErrBadBudget
	}

	globalState.Lock()
	globalState.cache = make(map[string]*cacheEntry)
	globalState.maxDepth = o.maxDepth
	globalState.nextTick = 0
	globalState.Unlock()
	return nil
}

// Reset clears the document cache and restores the default limits.
func Reset() {
	globalState.Lock()
	globalState.cache = make(map[string]*cacheEntry)
	globalState.maxDepth = DefaultMaxDepth
	globalState.nextTick = 0
	globalState.Unlock()
}

// CacheLen reports how many documents are cached.
func CacheLen() int {
	globalState.RLock()
	defer globalState.RUnlock()
	return len(globalState.cache)
}

func evictOldestLocked() {
	var oldestKey string
	var oldest uint64
	found := false
	for key, entry := range globalState.cache {
		if !found || entry.touch < oldest {
			oldestKey = key
			oldest = entry.touch
			found = true
		}
	}
	if found {
		delete(globalState.cache, oldestKey)
	}
}

func parseDocument(doc string) (*parsedQuery, error) {
	if strings.TrimSpace(doc) == "" {
		return nil, ErrEmptyDoc
	}
	tokens, err := lexDocument(doc)
	if err != nil {
		return nil, err
	}
	if len(tokens) == 1 {
		return nil, ErrEmptyDoc
	}

	p := parser{tokens: tokens}
	pq := &parsedQuery{
		doc:       doc,
		fragments: make(map[string]*fragmentDef),
	}
	haveOperation := false
	for !p.atEOF() {
		if p.peekName("fragment") {
			if err := p.parseFragmentDefinition(pq); err != nil {
				return nil, err
			}
			continue
		}
		if haveOperation {
			return nil, ErrBadSyntax
		}
		name, root, err := p.parseOperationDefinition()
		if err != nil {
			return nil, err
		}
		pq.name = name
		pq.root = root
		haveOperation = true
	}
	if !haveOperation || pq.root == nil {
		return nil, ErrBadSyntax
	}
	return pq, nil
}

func lexDocument(doc string) ([]token, error) {
	tokens := make([]token, 0, len(doc)/3+1)
	for i := 0; i < len(doc); {
		c := doc[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ',':
			i++
		case c == '#':
			for i < len(doc) && doc[i] != '\n' && doc[i] != '\r' {
				i++
			}
		case c == 0xef && i+2 < len(doc) && doc[i+1] == 0xbb && doc[i+2] == 0xbf:
			i += 3
		case isNameStart(c):
			start := i
			i++
			for i < len(doc) && isNameContinue(doc[i]) {
				i++
			}
			tokens = append(tokens, token{kind: tokenName, text: doc[start:i], pos: start})
		case c == '-' || (c >= '0' && c <= '9'):
			start := i
			if c == '-' {
				i++
				if i >= len(doc) || doc[i] < '0' || doc[i] > '9' {
					return nil, ErrBadSyntax
				}
			}
			for i < len(doc) && doc[i] >= '0' && doc[i] <= '9' {
				i++
			}
			if i < len(doc) && doc[i] == '.' {
				i++
				if i >= len(doc) || doc[i] < '0' || doc[i] > '9' {
					return nil, ErrBadSyntax
				}
				for i < len(doc) && doc[i] >= '0' && doc[i] <= '9' {
					i++
				}
			}
			if i < len(doc) && (doc[i] == 'e' || doc[i] == 'E') {
				i++
				if i < len(doc) && (doc[i] == '+' || doc[i] == '-') {
					i++
				}
				if i >= len(doc) || doc[i] < '0' || doc[i] > '9' {
					return nil, ErrBadSyntax
				}
				for i < len(doc) && doc[i] >= '0' && doc[i] <= '9' {
					i++
				}
			}
			tokens = append(tokens, token{kind: tokenNumber, text: doc[start:i], pos: start})
		case c == '"':
			start := i
			end, err := scanString(doc, i)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, token{kind: tokenString, text: doc[start:end], pos: start})
			i = end
		case c == '.' && i+2 < len(doc) && doc[i+1] == '.' && doc[i+2] == '.':
			tokens = append(tokens, token{kind: tokenPunct, text: "...", pos: i})
			i += 3
		case strings.ContainsRune("{}()[]:!@$|&=", rune(c)):
			tokens = append(tokens, token{kind: tokenPunct, text: string(c), pos: i})
			i++
		default:
			return nil, ErrBadSyntax
		}
	}
	tokens = append(tokens, token{kind: tokenEOF, pos: len(doc)})
	return tokens, nil
}

func scanString(doc string, start int) (int, error) {
	if strings.HasPrefix(doc[start:], `"""`) {
		for i := start + 3; i < len(doc); {
			if strings.HasPrefix(doc[i:], `"""`) {
				backslashes := 0
				for j := i - 1; j >= start+3 && doc[j] == '\\'; j-- {
					backslashes++
				}
				if backslashes%2 == 0 {
					return i + 3, nil
				}
			}
			i++
		}
		return 0, ErrBadSyntax
	}

	for i := start + 1; i < len(doc); {
		switch doc[i] {
		case '\\':
			i += 2
		case '"':
			return i + 1, nil
		case '\n', '\r':
			return 0, ErrBadSyntax
		default:
			i++
		}
	}
	return 0, ErrBadSyntax
}

func isNameStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isNameContinue(c byte) bool {
	return isNameStart(c) || (c >= '0' && c <= '9')
}

type parser struct {
	tokens []token
	pos    int
	depth  int
}

func (p *parser) current() token {
	return p.tokens[p.pos]
}

func (p *parser) next() token {
	t := p.current()
	if t.kind != tokenEOF {
		p.pos++
	}
	return t
}

func (p *parser) atEOF() bool {
	return p.current().kind == tokenEOF
}

func (p *parser) peekPunct(text string) bool {
	t := p.current()
	return t.kind == tokenPunct && t.text == text
}

func (p *parser) peekName(text string) bool {
	t := p.current()
	return t.kind == tokenName && t.text == text
}

func (p *parser) takeName() (string, error) {
	if p.current().kind != tokenName {
		return "", ErrBadSyntax
	}
	return p.next().text, nil
}

func (p *parser) expectPunct(text string) error {
	if !p.peekPunct(text) {
		return ErrBadSyntax
	}
	p.pos++
	return nil
}

func (p *parser) parseOperationDefinition() (string, *selectionSet, error) {
	if p.peekPunct("{") {
		root, err := p.parseSelectionSet()
		return "", root, err
	}

	op, err := p.takeName()
	if err != nil {
		return "", nil, err
	}
	switch op {
	case "mutation", "subscription":
		return "", nil, ErrUnsupportedOp
	case "query":
	default:
		return "", nil, ErrBadSyntax
	}

	name := ""
	if p.current().kind == tokenName {
		name = p.next().text
	}
	if p.peekPunct("(") {
		if err := p.skipBalanced("("); err != nil {
			return "", nil, err
		}
	}
	if err := p.parseDirectives(); err != nil {
		return "", nil, err
	}
	if !p.peekPunct("{") {
		return "", nil, ErrBadSyntax
	}
	root, err := p.parseSelectionSet()
	if err != nil {
		return "", nil, err
	}
	return name, root, nil
}

func (p *parser) parseFragmentDefinition(pq *parsedQuery) error {
	p.next() // fragment
	name, err := p.takeName()
	if err != nil {
		return err
	}
	if !p.peekName("on") {
		return ErrBadSyntax
	}
	p.next()
	if _, err := p.takeName(); err != nil {
		return err
	}
	if err := p.parseDirectives(); err != nil {
		return err
	}
	if _, exists := pq.fragments[name]; exists {
		return ErrDuplicateFragment
	}
	selection, err := p.parseSelectionSet()
	if err != nil {
		return err
	}
	pq.fragments[name] = &fragmentDef{name: name, selection: selection}
	pq.fragmentOrder = append(pq.fragmentOrder, name)
	return nil
}

func (p *parser) parseSelectionSet() (*selectionSet, error) {
	if p.depth >= maxParseNesting {
		return nil, ErrBadSyntax
	}
	p.depth++
	defer func() { p.depth-- }()

	if err := p.expectPunct("{"); err != nil {
		return nil, err
	}
	if p.peekPunct("}") {
		return nil, ErrBadSyntax
	}

	set := &selectionSet{}
	for !p.peekPunct("}") {
		if p.atEOF() {
			return nil, ErrBadSyntax
		}
		item, err := p.parseSelection()
		if err != nil {
			return nil, err
		}
		set.items = append(set.items, item)
	}
	p.pos++ // }
	return set, nil
}

func (p *parser) parseSelection() (selectionItem, error) {
	if p.peekPunct("...") {
		p.next()
		return p.parseFragmentSelection()
	}
	if p.current().kind == tokenPunct {
		return selectionItem{}, ErrBadSyntax
	}

	first, err := p.takeName()
	if err != nil {
		return selectionItem{}, err
	}
	field := &fieldNode{name: first}
	if p.peekPunct(":") {
		p.next()
		field.alias = first
		name, err := p.takeName()
		if err != nil {
			return selectionItem{}, err
		}
		field.name = name
	}
	if p.peekPunct("(") {
		if err := p.skipBalanced("("); err != nil {
			return selectionItem{}, err
		}
	}
	if err := p.parseDirectives(); err != nil {
		return selectionItem{}, err
	}
	if p.peekPunct("{") {
		children, err := p.parseSelectionSet()
		if err != nil {
			return selectionItem{}, err
		}
		field.children = children
	}
	return selectionItem{field: field}, nil
}

func (p *parser) parseFragmentSelection() (selectionItem, error) {
	if p.peekName("on") {
		p.next()
		if _, err := p.takeName(); err != nil {
			return selectionItem{}, err
		}
		if err := p.parseDirectives(); err != nil {
			return selectionItem{}, err
		}
		if !p.peekPunct("{") {
			return selectionItem{}, ErrBadSyntax
		}
		selection, err := p.parseSelectionSet()
		if err != nil {
			return selectionItem{}, err
		}
		return selectionItem{inline: selection}, nil
	}

	if p.peekPunct("{") || p.peekPunct("@") {
		if err := p.parseDirectives(); err != nil {
			return selectionItem{}, err
		}
		if !p.peekPunct("{") {
			return selectionItem{}, ErrBadSyntax
		}
		selection, err := p.parseSelectionSet()
		if err != nil {
			return selectionItem{}, err
		}
		return selectionItem{inline: selection}, nil
	}

	name, err := p.takeName()
	if err != nil {
		return selectionItem{}, err
	}
	if err := p.parseDirectives(); err != nil {
		return selectionItem{}, err
	}
	return selectionItem{spread: name}, nil
}

func (p *parser) parseDirectives() error {
	for p.peekPunct("@") {
		p.next()
		if _, err := p.takeName(); err != nil {
			return err
		}
		if p.peekPunct("(") {
			if err := p.skipBalanced("("); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *parser) skipBalanced(open string) error {
	var closing []string
	switch open {
	case "(":
		closing = append(closing, ")")
	case "[":
		closing = append(closing, "]")
	case "{":
		closing = append(closing, "}")
	default:
		return ErrBadSyntax
	}
	p.pos++
	for len(closing) > 0 {
		t := p.next()
		if t.kind == tokenEOF {
			return ErrBadSyntax
		}
		if t.kind != tokenPunct {
			continue
		}
		switch t.text {
		case "(":
			closing = append(closing, ")")
		case "[":
			closing = append(closing, "]")
		case "{":
			closing = append(closing, "}")
		case ")", "]", "}":
			if closing[len(closing)-1] != t.text {
				return ErrBadSyntax
			}
			closing = closing[:len(closing)-1]
		}
	}
	return nil
}

type metric struct {
	fields  uint64
	aliases uint64
	depth   int
}

func (m *metric) add(other metric) {
	m.fields = satAdd(m.fields, other.fields)
	m.aliases = satAdd(m.aliases, other.aliases)
	if other.depth > m.depth {
		m.depth = other.depth
	}
}

func satAdd(a, b uint64) uint64 {
	if b > ^uint64(0)-a {
		return ^uint64(0)
	}
	return a + b
}

func boundedPlus(base, extra int) int {
	if extra > maxIntValue-base {
		return maxIntValue
	}
	return base + extra
}

func metricToCost(m metric) Cost {
	fields := maxIntValue
	if m.fields <= uint64(maxIntValue) {
		fields = int(m.fields)
	}
	aliases := maxIntValue
	if m.aliases <= uint64(maxIntValue) {
		aliases = int(m.aliases)
	}
	return Cost{Depth: m.depth, Aliases: aliases, Fields: fields}
}

func analyzeExpansion(pq *parsedQuery) (Cost, error) {
	dependencies := make(map[string][]string, len(pq.fragments))
	for _, name := range pq.fragmentOrder {
		fragment := pq.fragments[name]
		var refs []string
		collectFragmentRefs(fragment.selection, &refs)
		dependencies[name] = refs
	}

	const (
		unseen = iota
		visiting
		visited
	)
	colors := make(map[string]int, len(pq.fragments))
	order := make([]string, 0, len(pq.fragments))
	type frame struct {
		name string
		next int
	}
	for _, start := range pq.fragmentOrder {
		if colors[start] != unseen {
			continue
		}
		colors[start] = visiting
		stack := []frame{{name: start}}
		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			deps := dependencies[top.name]
			if top.next < len(deps) {
				dep := deps[top.next]
				top.next++
				if _, ok := pq.fragments[dep]; !ok {
					return Cost{}, ErrUnknownFragment
				}
				switch colors[dep] {
				case unseen:
					colors[dep] = visiting
					stack = append(stack, frame{name: dep})
				case visiting:
					return Cost{}, ErrFragmentCycle
				}
				continue
			}
			colors[top.name] = visited
			order = append(order, top.name)
			stack = stack[:len(stack)-1]
		}
	}

	fragmentMetrics := make(map[string]metric, len(pq.fragments))
	for _, name := range order {
		m, err := measureSelectionSet(pq.fragments[name].selection, fragmentMetrics)
		if err != nil {
			return Cost{}, err
		}
		fragmentMetrics[name] = m
	}
	root, err := measureSelectionSet(pq.root, fragmentMetrics)
	if err != nil {
		return Cost{}, err
	}
	return metricToCost(root), nil
}

func collectFragmentRefs(set *selectionSet, refs *[]string) {
	if set == nil {
		return
	}
	for _, item := range set.items {
		switch {
		case item.field != nil:
			collectFragmentRefs(item.field.children, refs)
		case item.inline != nil:
			collectFragmentRefs(item.inline, refs)
		case item.spread != "":
			*refs = append(*refs, item.spread)
		}
	}
}

func measureSelectionSet(set *selectionSet, fragments map[string]metric) (metric, error) {
	var total metric
	if set == nil {
		return total, nil
	}
	for _, item := range set.items {
		switch {
		case item.field != nil:
			fieldMetric := metric{fields: 1, depth: 1}
			if item.field.alias != "" {
				fieldMetric.aliases = 1
			}
			if item.field.children != nil {
				child, err := measureSelectionSet(item.field.children, fragments)
				if err != nil {
					return metric{}, err
				}
				fieldMetric.add(child)
				fieldMetric.depth = boundedPlus(child.depth, 1)
			}
			total.add(fieldMetric)
		case item.inline != nil:
			child, err := measureSelectionSet(item.inline, fragments)
			if err != nil {
				return metric{}, err
			}
			total.add(child)
		case item.spread != "":
			fragment, ok := fragments[item.spread]
			if !ok {
				return metric{}, ErrUnknownFragment
			}
			total.add(fragment)
		}
	}
	return total, nil
}

const (
	maxFirstOverCandidates = 256
	maxExactFirstOverScan  = 200000
	maxFirstOverVisits     = 1000000
)

type walkFrame struct {
	set   *selectionSet
	index int
	depth int
	path  []string
}

func firstOverPaths(pq *parsedQuery, reason string, b Budget, cost Cost) []string {
	if pq == nil {
		return nil
	}

	stack := []walkFrame{{set: pq.root}}
	seen := make(map[string]struct{})
	candidates := make([]string, 0, 3)
	visited := 0
	overCount := 0
	var fieldsCount, aliasesCount uint64
	exact := cost.Fields <= maxExactFirstOverScan &&
		cost.Aliases <= maxExactFirstOverScan
	candidateLimit := maxFirstOverCandidates
	if exact {
		candidateLimit = maxExactFirstOverScan
	}

	addCandidate := func(path string) bool {
		if _, exists := seen[path]; exists {
			return false
		}
		seen[path] = struct{}{}
		candidates = append(candidates, path)
		return len(candidates) >= candidateLimit
	}
	joinPath := func(parent []string, name string) string {
		if len(parent) == 0 {
			return name
		}
		return strings.Join(append(append([]string(nil), parent...), name), ".")
	}

	for len(stack) > 0 {
		frame := &stack[len(stack)-1]
		if frame.index >= len(frame.set.items) {
			stack = stack[:len(stack)-1]
			continue
		}
		item := frame.set.items[frame.index]
		frame.index++

		switch {
		case item.field != nil:
			visited++
			fieldsCount = satAdd(fieldsCount, 1)
			depth := frame.depth + 1
			path := joinPath(frame.path, item.field.responseName())
			switch reason {
			case "depth":
				if depth > b.MaxDepth {
					overCount++
					if addCandidate(path) || (!exact && overCount >= candidateLimit) {
						return sortedCandidates(candidates)
					}
				}
			case "aliases":
				if item.field.alias != "" {
					aliasesCount = satAdd(aliasesCount, 1)
					if aliasesCount > uint64(b.MaxAliases) {
						overCount++
						if addCandidate(path) || (!exact && overCount >= candidateLimit) {
							return sortedCandidates(candidates)
						}
					}
				}
			case "fields":
				if fieldsCount > uint64(b.MaxFields) {
					overCount++
					if addCandidate(path) || (!exact && overCount >= candidateLimit) {
						return sortedCandidates(candidates)
					}
				}
			}

			if item.field.children != nil {
				nextPath := append(append([]string(nil), frame.path...), item.field.responseName())
				stack = append(stack, walkFrame{
					set:   item.field.children,
					depth: depth,
					path:  nextPath,
				})
			}
		case item.inline != nil:
			stack = append(stack, walkFrame{
				set:   item.inline,
				depth: frame.depth,
				path:  frame.path,
			})
		case item.spread != "":
			if fragment, ok := pq.fragments[item.spread]; ok {
				stack = append(stack, walkFrame{
					set:   fragment.selection,
					depth: frame.depth,
					path:  frame.path,
				})
			}
		}

		if visited >= maxFirstOverVisits || len(candidates) >= candidateLimit {
			break
		}
	}
	return sortedCandidates(candidates)
}

func sortedCandidates(candidates []string) []string {
	sort.Strings(candidates)
	if len(candidates) > 3 {
		candidates = candidates[:3]
	}
	return candidates
}

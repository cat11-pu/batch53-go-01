package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var (
	ErrEmptyDoc        = errors.New("empty document")
	ErrBadIndent       = errors.New("bad indentation")
	ErrUndefinedAnchor = errors.New("undefined anchor")
	ErrDuplicateAnchor = errors.New("duplicate anchor")
	ErrBudgetExceeded  = errors.New("budget exceeded")
	ErrDepthExceeded   = errors.New("depth exceeded")
	ErrAnchorCycle     = errors.New("anchor cycle")
	ErrInvalidBudget   = errors.New("invalid budget")
	ErrStateInvalid    = errors.New("invalid guard state")
	ErrDecodeTarget    = errors.New("invalid decode target")

	errSyntax = errors.New("invalid yaml syntax")
)

// NodeKind distinguishes scalars, mappings and sequences.
type NodeKind int

const (
	KindScalar NodeKind = iota
	KindMap
	KindSeq
)

// Node is one element of a parsed document.
type Node struct {
	Kind     NodeKind
	Anchor   string
	Alias    string
	Text     string
	Keys     []string
	Values   []*Node
	Children []*Node

	quoted bool
	null   bool
}

// AnchorGraph is the scanned document plus its anchor table.
type AnchorGraph struct {
	Root    *Node
	Anchors map[string]*Node
	Aliases []string
	Docs    int

	docs []graphDoc
}

type graphDoc struct {
	root    *Node
	anchors map[string]*Node
	aliases []string
}

// Budget caps expansion work.
type Budget struct {
	MaxNodes      int
	MaxDepth      int
	MaxMultiplier int
}

// Cost is the measured size of a document.
type Cost struct {
	Nodes      int
	Aliases    int
	Depth      int
	Multiplier int
}

// Verdict is the admission decision for a document.
type Verdict struct {
	Allowed bool
	Reason  string
	Cost    Cost
}

// DocCacheState is the recoverable cache state of a Guard.
type DocCacheState struct {
	Digests  []string
	Decoded  int
	Rejected int
}

// Option adjusts a Guard budget at construction time.
type Option func(*Budget)

type cacheVerdict uint8

const (
	cacheUnknown cacheVerdict = iota
	cacheAllowed
	cacheRejected
)

type cacheEntry struct {
	verdict  cacheVerdict
	err      error
	expanded *AnchorGraph
}

// Guard admits documents before they reach the decoder.
type Guard struct {
	budget Budget

	mu       sync.Mutex
	cache    map[string]*cacheEntry
	decoded  int
	rejected int
}

type scanLine struct {
	text   string
	indent int
	no     int
}

type docParser struct {
	anchors map[string]*Node
	aliases []string
}

// Scan parses a YAML subset and records anchors and aliases.
func Scan(src []byte) (AnchorGraph, error) {
	sections, err := splitDocuments(src)
	if err != nil {
		return AnchorGraph{}, err
	}

	g := AnchorGraph{Anchors: map[string]*Node{}, Docs: len(sections)}
	for _, sec := range sections {
		p := &docParser{anchors: make(map[string]*Node)}
		root, next, err := p.parseBlock(sec, 0, 0)
		if err != nil {
			return AnchorGraph{}, err
		}
		if next != len(sec) {
			return AnchorGraph{}, fmt.Errorf("%w at line %d", ErrBadIndent, sec[next].no)
		}
		if root == nil {
			continue
		}
		d := graphDoc{root: root, anchors: p.anchors, aliases: p.aliases}
		g.docs = append(g.docs, d)
		g.Aliases = append(g.Aliases, p.aliases...)
	}
	if len(g.docs) == 0 {
		return AnchorGraph{}, ErrEmptyDoc
	}

	g.Docs = len(g.docs)
	g.Root = g.docs[0].root
	for k, v := range g.docs[0].anchors {
		g.Anchors[k] = v
	}
	return g, nil
}

func splitDocuments(src []byte) ([][]scanLine, error) {
	raw := strings.Split(string(src), "\n")
	var sections [][]scanLine
	var cur []scanLine

	flush := func() {
		if len(cur) != 0 {
			sections = append(sections, cur)
			cur = nil
		}
	}

	for i, s := range raw {
		line := strings.TrimSuffix(s, "\r")
		indent := 0
		for indent < len(line) {
			switch line[indent] {
			case ' ':
				indent++
			case '\t':
				return nil, fmt.Errorf("%w at line %d", ErrBadIndent, i+1)
			default:
				goto indentationDone
			}
		}
	indentationDone:
		if indent%2 != 0 {
			return nil, fmt.Errorf("%w at line %d", ErrBadIndent, i+1)
		}

		text := strings.TrimSpace(stripComment(line))
		if text == "" {
			continue
		}
		if indent == 0 && isDocStart(text) {
			flush()
			rest := strings.TrimSpace(strings.TrimPrefix(text, "---"))
			if rest != "" && !strings.HasPrefix(rest, "#") {
				cur = append(cur, scanLine{text: rest, indent: 0, no: i + 1})
			}
			continue
		}
		if indent == 0 && isDocEnd(text) {
			flush()
			continue
		}
		cur = append(cur, scanLine{text: strings.TrimSpace(stripComment(line[indent:])), indent: indent, no: i + 1})
	}
	flush()
	return sections, nil
}

func isDocStart(s string) bool {
	return s == "---" || strings.HasPrefix(s, "--- ") || strings.HasPrefix(s, "---\t")
}

func isDocEnd(s string) bool {
	return s == "..." || strings.HasPrefix(s, "... ") || strings.HasPrefix(s, "...\t")
}

func stripComment(s string) string {
	inSingle := false
	inDouble := false
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inDouble {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
			} else if c == '"' {
				inDouble = false
			}
			continue
		}
		if inSingle {
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		switch c {
		case '"':
			inDouble = true
		case '\'':
			inSingle = true
		case '#':
			if i == 0 || s[i-1] == ' ' || s[i-1] == '\t' {
				return s[:i]
			}
		}
	}
	return s
}

func (p *docParser) parseBlock(lines []scanLine, start, indent int) (*Node, int, error) {
	if start >= len(lines) {
		return &Node{Kind: KindScalar, null: true}, start, nil
	}
	if lines[start].indent != indent {
		return nil, start, fmt.Errorf("%w at line %d", ErrBadIndent, lines[start].no)
	}
	if isSeqLine(lines[start].text) {
		return p.parseSeq(lines, start, indent)
	}
	return p.parseMap(lines, start, indent)
}

func isSeqLine(s string) bool {
	return s == "-" || strings.HasPrefix(s, "- ")
}

func (p *docParser) parseMap(lines []scanLine, start, indent int) (*Node, int, error) {
	n := &Node{Kind: KindMap}
	i := start
	for i < len(lines) {
		ln := lines[i]
		if ln.indent < indent {
			break
		}
		if ln.indent > indent {
			return nil, i, fmt.Errorf("%w at line %d", ErrBadIndent, ln.no)
		}
		if isSeqLine(ln.text) {
			return nil, i, fmt.Errorf("%w at line %d", errSyntax, ln.no)
		}
		key, rest, ok := splitMapEntry(ln.text)
		if !ok {
			return nil, i, fmt.Errorf("%w at line %d", errSyntax, ln.no)
		}
		i++
		child, next, err := p.parseEntryValue(rest, lines, i, indent)
		if err != nil {
			return nil, i, err
		}
		i = next
		n.Keys = append(n.Keys, unquoteKey(key))
		n.Values = append(n.Values, child)
	}
	return n, i, nil
}

func (p *docParser) parseSeq(lines []scanLine, start, indent int) (*Node, int, error) {
	n := &Node{Kind: KindSeq}
	i := start
	for i < len(lines) {
		ln := lines[i]
		if ln.indent < indent {
			break
		}
		if ln.indent > indent {
			return nil, i, fmt.Errorf("%w at line %d", ErrBadIndent, ln.no)
		}
		if !isSeqLine(ln.text) {
			break
		}
		text := strings.TrimSpace(ln.text[1:])
		i++
		child, next, err := p.parseSeqEntry(text, lines, i, indent)
		if err != nil {
			return nil, i, err
		}
		i = next
		n.Children = append(n.Children, child)
	}
	return n, i, nil
}

func (p *docParser) parseSeqEntry(text string, lines []scanLine, next, indent int) (*Node, int, error) {
	anchors, rest, err := p.consumeAnchors(text)
	if err != nil {
		return nil, next, err
	}

	var child *Node
	i := next
	switch {
	case rest == "":
		if i < len(lines) && lines[i].indent > indent {
			if lines[i].indent != indent+2 {
				return nil, i, fmt.Errorf("%w at line %d", ErrBadIndent, lines[i].no)
			}
			child, i, err = p.parseBlock(lines, i, indent+2)
		} else {
			child = &Node{Kind: KindScalar, null: true}
		}
	case isSeqLine(rest):
		child, i, err = p.parseSeqFromFirst(rest, lines, i, indent+2)
	case func() bool { _, _, ok := splitMapEntry(rest); return ok }():
		child, i, err = p.parseMapFromFirst(rest, lines, i, indent+2)
	default:
		child, err = p.parseInline(rest)
	}
	if err != nil {
		return nil, i, err
	}
	if err := p.attachAnchors(child, anchors); err != nil {
		return nil, i, err
	}
	return child, i, nil
}

func (p *docParser) parseSeqFromFirst(first string, lines []scanLine, next, indent int) (*Node, int, error) {
	n := &Node{Kind: KindSeq}
	i := next
	text := strings.TrimSpace(first[1:])
	child, nextIndex, err := p.parseSeqEntry(text, lines, i, indent)
	if err != nil {
		return nil, i, err
	}
	n.Children = append(n.Children, child)
	i = nextIndex
	for i < len(lines) {
		ln := lines[i]
		if ln.indent < indent {
			break
		}
		if ln.indent > indent {
			return nil, i, fmt.Errorf("%w at line %d", ErrBadIndent, ln.no)
		}
		if !isSeqLine(ln.text) {
			return nil, i, fmt.Errorf("%w at line %d", errSyntax, ln.no)
		}
		text = strings.TrimSpace(ln.text[1:])
		i++
		child, i, err = p.parseSeqEntry(text, lines, i, indent)
		if err != nil {
			return nil, i, err
		}
		n.Children = append(n.Children, child)
	}
	return n, i, nil
}

func (p *docParser) parseMapFromFirst(first string, lines []scanLine, next, indent int) (*Node, int, error) {
	n := &Node{Kind: KindMap}
	i := next
	key, rest, ok := splitMapEntry(first)
	if !ok {
		return nil, i, errSyntax
	}
	child, nextIndex, err := p.parseEntryValue(rest, lines, i, indent)
	if err != nil {
		return nil, i, err
	}
	n.Keys = append(n.Keys, unquoteKey(key))
	n.Values = append(n.Values, child)
	i = nextIndex
	for i < len(lines) {
		ln := lines[i]
		if ln.indent < indent {
			break
		}
		if ln.indent > indent {
			return nil, i, fmt.Errorf("%w at line %d", ErrBadIndent, ln.no)
		}
		if isSeqLine(ln.text) {
			return nil, i, fmt.Errorf("%w at line %d", errSyntax, ln.no)
		}
		key, rest, ok = splitMapEntry(ln.text)
		if !ok {
			return nil, i, fmt.Errorf("%w at line %d", errSyntax, ln.no)
		}
		i++
		child, nextIndex, err = p.parseEntryValue(rest, lines, i, indent)
		if err != nil {
			return nil, i, err
		}
		n.Keys = append(n.Keys, unquoteKey(key))
		n.Values = append(n.Values, child)
		i = nextIndex
	}
	return n, i, nil
}

func (p *docParser) parseEntryValue(rest string, lines []scanLine, next, indent int) (*Node, int, error) {
	anchors, rem, err := p.consumeAnchors(rest)
	if err != nil {
		return nil, next, err
	}
	var child *Node
	i := next
	if rem == "" {
		if i < len(lines) && lines[i].indent > indent {
			if lines[i].indent != indent+2 {
				return nil, i, fmt.Errorf("%w at line %d", ErrBadIndent, lines[i].no)
			}
			child, i, err = p.parseBlock(lines, i, indent+2)
		} else {
			child = &Node{Kind: KindScalar, null: true}
		}
	} else {
		child, err = p.parseInline(rem)
	}
	if err != nil {
		return nil, i, err
	}
	if err := p.attachAnchors(child, anchors); err != nil {
		return nil, i, err
	}
	return child, i, nil
}

func (p *docParser) consumeAnchors(s string) ([]string, string, error) {
	s = strings.TrimSpace(s)
	var anchors []string
	for strings.HasPrefix(s, "&") {
		name, rest, err := readAnchorToken(s[1:])
		if err != nil {
			return nil, s, err
		}
		anchors = append(anchors, name)
		s = strings.TrimSpace(rest)
	}
	return anchors, s, nil
}

func (p *docParser) attachAnchors(n *Node, anchors []string) error {
	if n == nil {
		return nil
	}
	for _, name := range anchors {
		if _, exists := p.anchors[name]; exists {
			return fmt.Errorf("%w: %s", ErrDuplicateAnchor, name)
		}
		p.anchors[name] = n
		n.Anchor = name
	}
	return nil
}

func readAnchorToken(s string) (string, string, error) {
	i := 0
	for i < len(s) {
		switch s[i] {
		case ' ', '\t', ',', '[', ']', '{', '}':
			goto done
		default:
			i++
		}
	}
done:
	if i == 0 {
		return "", s, errSyntax
	}
	return s[:i], s[i:], nil
}

func splitMapEntry(s string) (string, string, bool) {
	inSingle := false
	inDouble := false
	escaped := false
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inDouble {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inDouble = false
			}
			continue
		}
		if inSingle {
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
				} else {
					inSingle = false
				}
			}
			continue
		}
		switch c {
		case '"':
			inDouble = true
		case '\'':
			inSingle = true
		case '[', '{':
			depth++
		case ']', '}':
			if depth > 0 {
				depth--
			}
		case ':':
			if depth == 0 && (i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\t') {
				key := strings.TrimSpace(s[:i])
				if key == "" {
					return "", "", false
				}
				return key, strings.TrimSpace(s[i+1:]), true
			}
		}
	}
	return "", "", false
}

func unquoteKey(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if v, err := strconv.Unquote(s); err == nil {
			return v
		}
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}

func (p *docParser) parseInline(s string) (*Node, error) {
	fp := flowParser{s: strings.TrimSpace(s), owner: p}
	n, err := fp.parseValue("")
	if err != nil {
		return nil, err
	}
	fp.skipSpace()
	if fp.i != len(fp.s) {
		return nil, fmt.Errorf("%w near %q", errSyntax, fp.s[fp.i:])
	}
	return n, nil
}

type flowParser struct {
	s     string
	i     int
	owner *docParser
}

func (f *flowParser) skipSpace() {
	for f.i < len(f.s) && (f.s[f.i] == ' ' || f.s[f.i] == '\t') {
		f.i++
	}
}

func (f *flowParser) parseValue(stops string) (*Node, error) {
	f.skipSpace()
	var anchors []string
	for f.i < len(f.s) && f.s[f.i] == '&' {
		f.i++
		start := f.i
		for f.i < len(f.s) && !strings.ContainsRune(" \t,[]{}", rune(f.s[f.i])) {
			f.i++
		}
		if start == f.i {
			return nil, errSyntax
		}
		anchors = append(anchors, f.s[start:f.i])
		f.skipSpace()
	}

	var n *Node
	var err error
	if f.i >= len(f.s) {
		n = &Node{Kind: KindScalar, null: true}
	} else {
		switch f.s[f.i] {
		case '*':
			f.i++
			start := f.i
			for f.i < len(f.s) && !strings.ContainsRune(" \t,[]{}", rune(f.s[f.i])) {
				f.i++
			}
			if start == f.i {
				return nil, errSyntax
			}
			name := f.s[start:f.i]
			n = &Node{Alias: name}
			f.owner.aliases = append(f.owner.aliases, name)
		case '[':
			n, err = f.parseSeq()
		case '{':
			n, err = f.parseMap()
		case '"', '\'':
			n, err = f.parseQuoted()
		default:
			start := f.i
			for f.i < len(f.s) && !strings.ContainsRune(stops, rune(f.s[f.i])) {
				f.i++
			}
			text := strings.TrimSpace(f.s[start:f.i])
			if text == "" {
				n = &Node{Kind: KindScalar, null: true}
			} else {
				n = &Node{Kind: KindScalar, Text: text}
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if err := f.owner.attachAnchors(n, anchors); err != nil {
		return nil, err
	}
	return n, nil
}

func (f *flowParser) parseQuoted() (*Node, error) {
	start := f.i
	quote := f.s[f.i]
	f.i++
	for f.i < len(f.s) {
		c := f.s[f.i]
		if quote == '"' && c == '\\' {
			f.i += 2
			continue
		}
		if c == quote {
			if quote == '\'' && f.i+1 < len(f.s) && f.s[f.i+1] == '\'' {
				f.i += 2
				continue
			}
			f.i++
			raw := f.s[start:f.i]
			var text string
			if quote == '"' {
				v, err := strconv.Unquote(raw)
				if err != nil {
					return nil, err
				}
				text = v
			} else {
				text = strings.ReplaceAll(raw[1:len(raw)-1], "''", "'")
			}
			return &Node{Kind: KindScalar, Text: text, quoted: true}, nil
		}
		f.i++
	}
	return nil, errSyntax
}

func (f *flowParser) parseSeq() (*Node, error) {
	f.i++
	n := &Node{Kind: KindSeq}
	f.skipSpace()
	if f.i < len(f.s) && f.s[f.i] == ']' {
		f.i++
		return n, nil
	}
	for {
		child, err := f.parseValue(",]")
		if err != nil {
			return nil, err
		}
		n.Children = append(n.Children, child)
		f.skipSpace()
		if f.i >= len(f.s) {
			return nil, errSyntax
		}
		if f.s[f.i] == ']' {
			f.i++
			return n, nil
		}
		if f.s[f.i] != ',' {
			return nil, errSyntax
		}
		f.i++
		f.skipSpace()
	}
}

func (f *flowParser) parseMap() (*Node, error) {
	f.i++
	n := &Node{Kind: KindMap}
	f.skipSpace()
	if f.i < len(f.s) && f.s[f.i] == '}' {
		f.i++
		return n, nil
	}
	for {
		f.skipSpace()
		keyStart := f.i
		var key string
		if f.i < len(f.s) && (f.s[f.i] == '"' || f.s[f.i] == '\'') {
			kn, err := f.parseQuoted()
			if err != nil {
				return nil, err
			}
			key = kn.Text
		} else {
			for f.i < len(f.s) && f.s[f.i] != ':' {
				if f.s[f.i] == ',' || f.s[f.i] == '}' {
					return nil, errSyntax
				}
				f.i++
			}
			key = strings.TrimSpace(f.s[keyStart:f.i])
		}
		f.skipSpace()
		if f.i >= len(f.s) || f.s[f.i] != ':' {
			return nil, errSyntax
		}
		f.i++
		child, err := f.parseValue(",}")
		if err != nil {
			return nil, err
		}
		n.Keys = append(n.Keys, key)
		n.Values = append(n.Values, child)
		f.skipSpace()
		if f.i >= len(f.s) {
			return nil, errSyntax
		}
		if f.s[f.i] == '}' {
			f.i++
			return n, nil
		}
		if f.s[f.i] != ',' {
			return nil, errSyntax
		}
		f.i++
	}
}

type measure struct {
	nodes  int
	height int
}

type mapEntry struct {
	key   string
	value *Node
}

// Analyze measures nodes, aliases, depth and multiplier.
func Analyze(a AnchorGraph) (Cost, error) {
	docs, err := documentsOf(a)
	if err != nil {
		return Cost{}, err
	}
	var total Cost
	for _, d := range docs {
		c, err := analyzeDoc(d)
		if err != nil {
			return Cost{}, err
		}
		total.Nodes = satAdd(total.Nodes, c.Nodes)
		total.Aliases = satAdd(total.Aliases, c.Aliases)
		if c.Depth > total.Depth {
			total.Depth = c.Depth
		}
		if c.Multiplier > total.Multiplier {
			total.Multiplier = c.Multiplier
		}
	}
	return total, nil
}

func analyzeDoc(d graphDoc) (Cost, error) {
	if d.root == nil {
		return Cost{}, ErrEmptyDoc
	}
	if d.anchors == nil {
		d.anchors = map[string]*Node{}
	}

	aliasCounts := make(map[string]int)
	allAliases := 0
	seen := make(map[*Node]bool)
	roots := []*Node{d.root}
	for _, name := range sortedAnchorNames(d.anchors) {
		roots = append(roots, d.anchors[name])
	}
	for _, root := range roots {
		if err := walkPhysical(root, seen, func(n *Node) error {
			if n.Alias == "" {
				return nil
			}
			if _, ok := d.anchors[n.Alias]; !ok {
				return fmt.Errorf("%w: %s", ErrUndefinedAnchor, n.Alias)
			}
			aliasCounts[n.Alias]++
			allAliases++
			return nil
		}); err != nil {
			return Cost{}, err
		}
	}

	deps := make(map[string]map[string]bool)
	for _, name := range sortedAnchorNames(d.anchors) {
		deps[name] = make(map[string]bool)
		local := make(map[*Node]bool)
		if err := walkPhysical(d.anchors[name], local, func(n *Node) error {
			if n.Alias == "" {
				return nil
			}
			if _, ok := d.anchors[n.Alias]; !ok {
				return fmt.Errorf("%w: %s", ErrUndefinedAnchor, n.Alias)
			}
			deps[name][n.Alias] = true
			return nil
		}); err != nil {
			return Cost{}, err
		}
	}

	order, err := topoAnchors(d.anchors, deps)
	if err != nil {
		return Cost{}, err
	}
	measurements := make(map[string]measure, len(d.anchors))
	for _, name := range order {
		m, err := measureNode(d.anchors[name], measurements, d.anchors, make(map[*Node]bool))
		if err != nil {
			return Cost{}, err
		}
		measurements[name] = m
	}
	m, err := measureNode(d.root, measurements, d.anchors, make(map[*Node]bool))
	if err != nil {
		return Cost{}, err
	}

	mult := 0
	for _, n := range aliasCounts {
		if n > mult {
			mult = n
		}
	}
	return Cost{Nodes: m.nodes, Aliases: allAliases, Depth: m.height, Multiplier: mult}, nil
}

func sortedAnchorNames(m map[string]*Node) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func walkPhysical(root *Node, seen map[*Node]bool, fn func(*Node) error) error {
	if root == nil {
		return nil
	}
	type frame struct {
		n       *Node
		visited bool
	}
	active := make(map[*Node]bool)
	stack := []frame{{n: root}}
	for len(stack) != 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if f.visited {
			delete(active, f.n)
			continue
		}
		if f.n == nil {
			continue
		}
		if active[f.n] {
			return ErrAnchorCycle
		}
		if seen[f.n] {
			continue
		}
		seen[f.n] = true
		if err := fn(f.n); err != nil {
			return err
		}
		if f.n.Alias != "" {
			continue
		}
		active[f.n] = true
		stack = append(stack, frame{n: f.n, visited: true})
		children := childNodes(f.n)
		for i := len(children) - 1; i >= 0; i-- {
			stack = append(stack, frame{n: children[i]})
		}
	}
	return nil
}

func childNodes(n *Node) []*Node {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case KindMap:
		return n.Values
	case KindSeq:
		return n.Children
	default:
		return nil
	}
}

func topoAnchors(anchors map[string]*Node, deps map[string]map[string]bool) ([]string, error) {
	reverse := make(map[string][]string)
	out := make(map[string]int)
	queue := make([]string, 0, len(anchors))
	for name := range anchors {
		out[name] = len(deps[name])
		for dep := range deps[name] {
			reverse[dep] = append(reverse[dep], name)
		}
	}
	for name := range anchors {
		if out[name] == 0 {
			queue = append(queue, name)
		}
	}
	sort.Strings(queue)

	order := make([]string, 0, len(anchors))
	for len(queue) != 0 {
		name := queue[0]
		queue = queue[1:]
		order = append(order, name)
		next := append([]string(nil), reverse[name]...)
		sort.Strings(next)
		for _, parent := range next {
			out[parent]--
			if out[parent] == 0 {
				queue = append(queue, parent)
			}
		}
	}
	if len(order) != len(anchors) {
		return nil, ErrAnchorCycle
	}
	return order, nil
}

func measureNode(n *Node, anchorsCost map[string]measure, anchors map[string]*Node, path map[*Node]bool) (measure, error) {
	if n == nil {
		return measure{}, nil
	}
	if n.Alias != "" {
		m, ok := anchorsCost[n.Alias]
		if !ok {
			if _, defined := anchors[n.Alias]; !defined {
				return measure{}, fmt.Errorf("%w: %s", ErrUndefinedAnchor, n.Alias)
			}
			return measure{}, ErrAnchorCycle
		}
		return m, nil
	}
	if path[n] {
		return measure{}, ErrAnchorCycle
	}
	path[n] = true
	defer delete(path, n)

	switch n.Kind {
	case KindMap:
		entries, err := effectiveMapEntries(n, anchors, make(map[*Node][]mapEntry), make(map[*Node]bool))
		if err != nil {
			return measure{}, err
		}
		m := measure{nodes: 1, height: 1}
		for _, e := range entries {
			cm, err := measureNode(e.value, anchorsCost, anchors, path)
			if err != nil {
				return measure{}, err
			}
			m.nodes = satAdd(m.nodes, cm.nodes)
			if 1+cm.height > m.height {
				m.height = 1 + cm.height
			}
		}
		return m, nil
	case KindSeq:
		m := measure{nodes: 1, height: 1}
		for _, child := range n.Children {
			cm, err := measureNode(child, anchorsCost, anchors, path)
			if err != nil {
				return measure{}, err
			}
			m.nodes = satAdd(m.nodes, cm.nodes)
			if 1+cm.height > m.height {
				m.height = 1 + cm.height
			}
		}
		return m, nil
	default:
		return measure{nodes: 1, height: 1}, nil
	}
}

func effectiveMapEntries(n *Node, anchors map[string]*Node, memo map[*Node][]mapEntry, resolving map[*Node]bool) ([]mapEntry, error) {
	if n == nil {
		return nil, nil
	}
	if n.Alias != "" {
		target, ok := anchors[n.Alias]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrUndefinedAnchor, n.Alias)
		}
		return effectiveMapEntries(target, anchors, memo, resolving)
	}
	if n.Kind != KindMap {
		return nil, fmt.Errorf("%w: merge source is not a map", errSyntax)
	}
	if entries, ok := memo[n]; ok {
		return entries, nil
	}
	if resolving[n] {
		return nil, ErrAnchorCycle
	}
	resolving[n] = true
	defer delete(resolving, n)

	explicit := make([]mapEntry, 0, len(n.Keys))
	var sources []*Node
	for i, key := range n.Keys {
		if i >= len(n.Values) {
			break
		}
		if key == "<<" {
			collectMergeSources(n.Values[i], &sources)
			continue
		}
		explicit = append(explicit, mapEntry{key: key, value: n.Values[i]})
	}

	ordered := make([]mapEntry, 0)
	positions := make(map[string]int)
	fromMerge := make(map[string]bool)
	for _, source := range sources {
		entries, err := effectiveMapEntries(source, anchors, memo, resolving)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if _, exists := positions[e.key]; exists {
				continue
			}
			positions[e.key] = len(ordered)
			fromMerge[e.key] = true
			ordered = append(ordered, e)
		}
	}
	for _, e := range explicit {
		if pos, exists := positions[e.key]; exists && fromMerge[e.key] {
			ordered[pos] = e
			fromMerge[e.key] = false
		} else {
			positions[e.key] = len(ordered)
			ordered = append(ordered, e)
		}
	}
	memo[n] = ordered
	return ordered, nil
}

func collectMergeSources(n *Node, out *[]*Node) {
	if n == nil {
		return
	}
	if n.Kind == KindSeq && n.Alias == "" {
		for _, child := range n.Children {
			collectMergeSources(child, out)
		}
		return
	}
	*out = append(*out, n)
}

// Expand materialises every alias within the given budget.
func Expand(a AnchorGraph, b Budget) (AnchorGraph, error) {
	if err := validateBudget(b); err != nil {
		return AnchorGraph{}, err
	}
	cost, err := Analyze(a)
	if err != nil {
		return AnchorGraph{}, err
	}
	return expandAnalyzed(a, b, cost)
}

func expandAnalyzed(a AnchorGraph, b Budget, cost Cost) (AnchorGraph, error) {
	if cost.Nodes > b.MaxNodes || cost.Depth > b.MaxDepth || cost.Multiplier > b.MaxMultiplier {
		return AnchorGraph{}, ErrBudgetExceeded
	}
	docs, err := documentsOf(a)
	if err != nil {
		return AnchorGraph{}, err
	}
	out := AnchorGraph{Anchors: map[string]*Node{}, Docs: len(docs)}
	for _, d := range docs {
		ex := &expander{
			anchors:   d.anchors,
			templates: make(map[string]*Node),
			building:  make(map[string]bool),
		}
		root, err := ex.expandNode(d.root)
		if err != nil {
			return AnchorGraph{}, err
		}
		nd := graphDoc{root: root, anchors: map[string]*Node{}}
		out.docs = append(out.docs, nd)
		if out.Root == nil {
			out.Root = root
		}
	}
	if out.Root == nil {
		return AnchorGraph{}, ErrEmptyDoc
	}
	return out, nil
}

type expander struct {
	anchors   map[string]*Node
	templates map[string]*Node
	building  map[string]bool
}

func (e *expander) expandNode(n *Node) (*Node, error) {
	if n == nil {
		return nil, nil
	}
	if n.Alias != "" {
		tmpl, err := e.anchorTemplate(n.Alias)
		if err != nil {
			return nil, err
		}
		return cloneTree(tmpl), nil
	}

	out := &Node{Kind: n.Kind, Text: n.Text, quoted: n.quoted, null: n.null}
	switch n.Kind {
	case KindMap:
		entries, err := effectiveMapEntries(n, e.anchors, make(map[*Node][]mapEntry), make(map[*Node]bool))
		if err != nil {
			return nil, err
		}
		out.Keys = make([]string, 0, len(entries))
		out.Values = make([]*Node, 0, len(entries))
		for _, entry := range entries {
			v, err := e.expandNode(entry.value)
			if err != nil {
				return nil, err
			}
			out.Keys = append(out.Keys, entry.key)
			out.Values = append(out.Values, v)
		}
	case KindSeq:
		out.Children = make([]*Node, 0, len(n.Children))
		for _, child := range n.Children {
			v, err := e.expandNode(child)
			if err != nil {
				return nil, err
			}
			out.Children = append(out.Children, v)
		}
	}
	return out, nil
}

func (e *expander) anchorTemplate(name string) (*Node, error) {
	if tmpl, ok := e.templates[name]; ok {
		return tmpl, nil
	}
	target, ok := e.anchors[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUndefinedAnchor, name)
	}
	if e.building[name] {
		return nil, ErrAnchorCycle
	}
	e.building[name] = true
	tmpl, err := e.expandNode(target)
	delete(e.building, name)
	if err != nil {
		return nil, err
	}
	e.templates[name] = tmpl
	return tmpl, nil
}

func cloneTree(n *Node) *Node {
	if n == nil {
		return nil
	}
	out := &Node{Kind: n.Kind, Text: n.Text, quoted: n.quoted, null: n.null}
	if len(n.Keys) != 0 {
		out.Keys = append([]string(nil), n.Keys...)
	}
	if len(n.Values) != 0 {
		out.Values = make([]*Node, len(n.Values))
		for i, v := range n.Values {
			out.Values[i] = cloneTree(v)
		}
	}
	if len(n.Children) != 0 {
		out.Children = make([]*Node, len(n.Children))
		for i, v := range n.Children {
			out.Children[i] = cloneTree(v)
		}
	}
	return out
}

// Admit reports whether the document fits the budget.
func Admit(a AnchorGraph, b Budget) (Verdict, error) {
	if err := validateBudget(b); err != nil {
		return Verdict{}, err
	}
	cost, err := Analyze(a)
	if err != nil {
		return Verdict{}, err
	}
	switch {
	case cost.Nodes > b.MaxNodes:
		return Verdict{Reason: "nodes", Cost: cost}, nil
	case cost.Depth > b.MaxDepth:
		return Verdict{Reason: "depth", Cost: cost}, nil
	case cost.Multiplier > b.MaxMultiplier:
		return Verdict{Reason: "multiplier", Cost: cost}, nil
	default:
		return Verdict{Allowed: true, Cost: cost}, nil
	}
}

func validateBudget(b Budget) error {
	if b.MaxNodes <= 0 || b.MaxDepth <= 0 || b.MaxMultiplier <= 0 {
		return ErrInvalidBudget
	}
	return nil
}

// DefaultBudget returns the limits used when none are given.
func DefaultBudget() Budget {
	return Budget{MaxNodes: 100000, MaxDepth: 100, MaxMultiplier: 1000}
}

// WithMaxNodes sets the node budget.
func WithMaxNodes(n int) Option { return func(b *Budget) { b.MaxNodes = n } }

// WithMaxDepth sets the depth budget.
func WithMaxDepth(n int) Option { return func(b *Budget) { b.MaxDepth = n } }

// WithMaxMultiplier sets the alias multiplier budget.
func WithMaxMultiplier(n int) Option { return func(b *Budget) { b.MaxMultiplier = n } }

// NewGuard builds a Guard with the given budget.
func NewGuard(b Budget, opts ...Option) *Guard {
	for _, opt := range opts {
		if opt != nil {
			opt(&b)
		}
	}
	return &Guard{budget: b, cache: make(map[string]*cacheEntry)}
}

func documentsOf(a AnchorGraph) ([]graphDoc, error) {
	if len(a.docs) != 0 {
		return a.docs, nil
	}
	if a.Root == nil {
		return nil, ErrEmptyDoc
	}
	if a.Anchors == nil {
		a.Anchors = map[string]*Node{}
	}
	return []graphDoc{{root: a.Root, anchors: a.Anchors, aliases: a.Aliases}}, nil
}

// Decode admits a document and unmarshals it into dst.
func (g *Guard) Decode(src []byte, dst any) error {
	if g == nil {
		return ErrDecodeTarget
	}
	if err := validateBudget(g.budget); err != nil {
		return err
	}
	rv := reflect.ValueOf(dst)
	if !rv.IsValid() || rv.Kind() != reflect.Pointer || rv.IsNil() {
		return ErrDecodeTarget
	}

	digest := digestSource(src)
	g.mu.Lock()
	if g.cache == nil {
		g.cache = make(map[string]*cacheEntry)
	}
	entry, exists := g.cache[digest]
	if exists && entry.verdict != cacheUnknown {
		if entry.verdict == cacheRejected {
			err := entry.err
			g.mu.Unlock()
			if err == nil {
				err = ErrBudgetExceeded
			}
			return err
		}
		expanded := entry.expanded
		g.mu.Unlock()
		return decodeExpanded(expanded, rv)
	}

	count := !exists
	graph, err := Scan(src)
	if err != nil {
		g.cache[digest] = &cacheEntry{verdict: cacheRejected, err: err}
		if count {
			g.rejected++
		}
		g.mu.Unlock()
		return err
	}
	verdict, err := Admit(graph, g.budget)
	if err != nil {
		g.cache[digest] = &cacheEntry{verdict: cacheRejected, err: err}
		if count {
			g.rejected++
		}
		g.mu.Unlock()
		return err
	}
	if !verdict.Allowed {
		g.cache[digest] = &cacheEntry{verdict: cacheRejected, err: ErrBudgetExceeded}
		if count {
			g.rejected++
		}
		g.mu.Unlock()
		return ErrBudgetExceeded
	}

	expanded, err := expandAnalyzed(graph, g.budget, verdict.Cost)
	if err != nil {
		g.cache[digest] = &cacheEntry{verdict: cacheRejected, err: err}
		if count {
			g.rejected++
		}
		g.mu.Unlock()
		return err
	}
	g.cache[digest] = &cacheEntry{verdict: cacheAllowed, expanded: &expanded}
	if count {
		g.decoded++
	}
	g.mu.Unlock()
	return decodeExpanded(&expanded, rv)
}

func digestSource(src []byte) string {
	sum := sha256.Sum256(src)
	return hex.EncodeToString(sum[:])
}

func decodeExpanded(graph *AnchorGraph, dst reflect.Value) error {
	if graph == nil || graph.Root == nil {
		return ErrDecodeTarget
	}
	value, err := decodeNode(graph.Root, dst.Elem().Type())
	if err != nil {
		return err
	}
	if !value.IsValid() || !value.Type().AssignableTo(dst.Elem().Type()) {
		return fmt.Errorf("%w: incompatible destination", ErrDecodeTarget)
	}
	dst.Elem().Set(value)
	return nil
}

func decodeNode(n *Node, typ reflect.Type) (reflect.Value, error) {
	if typ.Kind() == reflect.Pointer {
		v, err := decodeNode(n, typ.Elem())
		if err != nil {
			return reflect.Value{}, err
		}
		p := reflect.New(typ.Elem())
		p.Elem().Set(v)
		return p, nil
	}
	if typ.Kind() == reflect.Interface {
		generic, err := nodeToAny(n)
		if err != nil {
			return reflect.Value{}, err
		}
		if generic == nil {
			return reflect.Zero(typ), nil
		}
		v := reflect.ValueOf(generic)
		if v.Type().AssignableTo(typ) {
			return v, nil
		}
		if typ.NumMethod() == 0 {
			out := reflect.New(typ).Elem()
			out.Set(v)
			return out, nil
		}
		return reflect.Value{}, fmt.Errorf("%w: interface type %s", ErrDecodeTarget, typ)
	}
	if n == nil || n.null {
		return reflect.Zero(typ), nil
	}

	switch typ.Kind() {
	case reflect.String:
		return reflect.ValueOf(n.Text).Convert(typ), nil
	case reflect.Bool:
		v, err := parseBool(n.Text)
		if err != nil {
			return reflect.Value{}, err
		}
		return reflect.ValueOf(v).Convert(typ), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v, err := strconv.ParseInt(strings.TrimSpace(n.Text), 0, typ.Bits())
		if err != nil {
			return reflect.Value{}, fmt.Errorf("%w: %v", ErrDecodeTarget, err)
		}
		return reflect.ValueOf(v).Convert(typ), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		v, err := strconv.ParseUint(strings.TrimSpace(n.Text), 0, typ.Bits())
		if err != nil {
			return reflect.Value{}, fmt.Errorf("%w: %v", ErrDecodeTarget, err)
		}
		return reflect.ValueOf(v).Convert(typ), nil
	case reflect.Float32, reflect.Float64:
		v, err := strconv.ParseFloat(strings.TrimSpace(n.Text), typ.Bits())
		if err != nil {
			return reflect.Value{}, fmt.Errorf("%w: %v", ErrDecodeTarget, err)
		}
		return reflect.ValueOf(v).Convert(typ), nil
	case reflect.Map:
		if n.Kind != KindMap {
			return reflect.Value{}, fmt.Errorf("%w: expected mapping", ErrDecodeTarget)
		}
		out := reflect.MakeMapWithSize(typ, len(n.Keys))
		for i, key := range n.Keys {
			if i >= len(n.Values) {
				break
			}
			kv, err := decodeScalarKey(key, typ.Key())
			if err != nil {
				return reflect.Value{}, err
			}
			vv, err := decodeNode(n.Values[i], typ.Elem())
			if err != nil {
				return reflect.Value{}, err
			}
			out.SetMapIndex(kv, vv)
		}
		return out, nil
	case reflect.Slice:
		if n.Kind != KindSeq {
			return reflect.Value{}, fmt.Errorf("%w: expected sequence", ErrDecodeTarget)
		}
		out := reflect.MakeSlice(typ, len(n.Children), len(n.Children))
		for i, child := range n.Children {
			v, err := decodeNode(child, typ.Elem())
			if err != nil {
				return reflect.Value{}, err
			}
			out.Index(i).Set(v)
		}
		return out, nil
	case reflect.Array:
		if n.Kind != KindSeq {
			return reflect.Value{}, fmt.Errorf("%w: expected sequence", ErrDecodeTarget)
		}
		out := reflect.New(typ).Elem()
		limit := len(n.Children)
		if limit > typ.Len() {
			limit = typ.Len()
		}
		for i := 0; i < limit; i++ {
			v, err := decodeNode(n.Children[i], typ.Elem())
			if err != nil {
				return reflect.Value{}, err
			}
			out.Index(i).Set(v)
		}
		return out, nil
	case reflect.Struct:
		if n.Kind != KindMap {
			return reflect.Value{}, fmt.Errorf("%w: expected mapping", ErrDecodeTarget)
		}
		out := reflect.New(typ).Elem()
		fields := structFields(typ)
		for i, key := range n.Keys {
			if i >= len(n.Values) {
				break
			}
			sf, ok := fields[key]
			if !ok {
				sf, ok = fields[strings.ToLower(key)]
			}
			if !ok {
				continue
			}
			v, err := decodeNode(n.Values[i], sf.Type)
			if err != nil {
				return reflect.Value{}, err
			}
			out.FieldByIndex(sf.Index).Set(v)
		}
		return out, nil
	default:
		return reflect.Value{}, fmt.Errorf("%w: unsupported type %s", ErrDecodeTarget, typ)
	}
}

func decodeScalarKey(key string, typ reflect.Type) (reflect.Value, error) {
	n := &Node{Kind: KindScalar, Text: key}
	return decodeNode(n, typ)
}

func structFields(typ reflect.Type) map[string]reflect.StructField {
	out := make(map[string]reflect.StructField)
	var add func(reflect.Type)
	add = func(t reflect.Type) {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.PkgPath != "" {
				continue
			}
			tag := f.Tag.Get("yaml")
			if tag == "" {
				tag = f.Tag.Get("json")
			}
			name := strings.Split(tag, ",")[0]
			if name == "-" {
				continue
			}
			if f.Anonymous && name == "" {
				ft := f.Type
				if ft.Kind() == reflect.Pointer {
					ft = ft.Elem()
				}
				if ft.Kind() == reflect.Struct {
					add(ft)
					continue
				}
			}
			if name == "" {
				name = f.Name
			}
			out[name] = f
			out[strings.ToLower(name)] = f
		}
	}
	add(typ)
	return out
}

func parseBool(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "yes", "on":
		return true, nil
	case "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("%w: invalid bool %q", ErrDecodeTarget, s)
	}
}

func nodeToAny(n *Node) (any, error) {
	if n == nil {
		return nil, nil
	}
	if n.null {
		return nil, nil
	}
	switch n.Kind {
	case KindMap:
		out := make(map[string]any, len(n.Keys))
		for i, key := range n.Keys {
			if i >= len(n.Values) {
				break
			}
			v, err := nodeToAny(n.Values[i])
			if err != nil {
				return nil, err
			}
			out[key] = v
		}
		return out, nil
	case KindSeq:
		out := make([]any, len(n.Children))
		for i, child := range n.Children {
			v, err := nodeToAny(child)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	default:
		if n.quoted {
			return n.Text, nil
		}
		return parseScalarAny(n.Text), nil
	}
}

func parseScalarAny(s string) any {
	trimmed := strings.TrimSpace(s)
	switch strings.ToLower(trimmed) {
	case "null", "~":
		return nil
	case "true", "yes", "on":
		return true
	case "false", "no", "off":
		return false
	}
	if v, err := strconv.ParseInt(trimmed, 0, 64); err == nil {
		return int(v)
	}
	if v, err := strconv.ParseFloat(trimmed, 64); err == nil {
		return v
	}
	return s
}

// Snapshot captures the digest cache and counters.
func (g *Guard) Snapshot() (DocCacheState, error) {
	if g == nil {
		return DocCacheState{}, ErrStateInvalid
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	digests := make([]string, 0, len(g.cache))
	for d := range g.cache {
		digests = append(digests, d)
	}
	sort.Strings(digests)
	return DocCacheState{Digests: digests, Decoded: g.decoded, Rejected: g.rejected}, nil
}

// Restore loads a previously captured cache state.
func (g *Guard) Restore(st DocCacheState) error {
	if g == nil || st.Decoded < 0 || st.Rejected < 0 {
		return ErrStateInvalid
	}
	seen := make(map[string]bool, len(st.Digests))
	for _, d := range st.Digests {
		if d == "" {
			return ErrStateInvalid
		}
		seen[d] = true
	}
	if st.Decoded+st.Rejected != len(seen) {
		return ErrStateInvalid
	}
	cache := make(map[string]*cacheEntry, len(seen))
	for d := range seen {
		cache[d] = &cacheEntry{verdict: cacheUnknown}
	}
	g.mu.Lock()
	g.cache = cache
	g.decoded = st.Decoded
	g.rejected = st.Rejected
	g.mu.Unlock()
	return nil
}

// Cached reports how many distinct digests are known.
func (g *Guard) Cached() int {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.cache)
}

// Decoded reports how many documents were decoded.
func (g *Guard) Decoded() int {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.decoded
}

// Rejected reports how many documents were refused.
func (g *Guard) Rejected() int {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.rejected
}

func satAdd(a, b int) int {
	if b > 0 && a > math.MaxInt-b {
		return math.MaxInt
	}
	return a + b
}

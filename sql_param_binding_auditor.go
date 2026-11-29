package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const defaultMaxTokens = 256

var (
	// ErrEmptySource is returned when the statement text is blank.
	ErrEmptySource = errors.New("empty source")
	// ErrTokenBudget is returned when a statement exceeds the token budget.
	ErrTokenBudget = errors.New("token budget exceeded")
	// ErrArgCount is returned when the argument count does not match the placeholder count.
	ErrArgCount = errors.New("argument count mismatch")
	// ErrArgType is returned when an argument type cannot be bound.
	ErrArgType = errors.New("unsupported argument type")
	// ErrMixedPlaceholders is returned when ? and $n styles are mixed in one statement.
	ErrMixedPlaceholders = errors.New("mixed placeholder styles")
	// ErrUnboundVariable is returned when an unbound variable is present.
	ErrUnboundVariable = errors.New("unbound variable present")
	// ErrPlaceholderGap is returned when $n numbering is not contiguous.
	ErrPlaceholderGap = errors.New("placeholder index gap")
	// ErrBadState is returned when a snapshot cannot be restored.
	ErrBadState = errors.New("bad audit state")
)

// TokenKind enumerates the lexical classes produced by Lex.
type TokenKind int

const (
	// TokenWord is a bare identifier or keyword.
	TokenWord TokenKind = iota + 1
	// TokenNumber is a numeric literal.
	TokenNumber
	// TokenString is a string literal.
	TokenString
	// TokenParam is a positional parameter point (? or $n).
	TokenParam
	// TokenVariable is an unbound @name variable reference.
	TokenVariable
	// TokenPunct is a single punctuation character.
	TokenPunct
	// TokenComment is a line or block comment.
	TokenComment
)

// String returns the textual name of the token kind.
func (k TokenKind) String() string {
	switch k {
	case TokenWord:
		return "Word"
	case TokenNumber:
		return "Number"
	case TokenString:
		return "String"
	case TokenParam:
		return "Param"
	case TokenVariable:
		return "Variable"
	case TokenPunct:
		return "Punct"
	case TokenComment:
		return "Comment"
	default:
		return "Unknown"
	}
}

// Token is one lexical unit of a statement.
type Token struct {
	Kind   TokenKind
	Text   string
	Offset int
}

// Grade is the parameterisation verdict of one statement.
type Grade int

const (
	// GradeLiteral means the statement carries no parameter point.
	GradeLiteral Grade = iota + 1
	// GradeConstantConcat means only constant literals are joined.
	GradeConstantConcat
	// GradeUnboundDynamic means at least one unbound variable is present.
	GradeUnboundDynamic
	// GradeParameterized means every value travels through a parameter point.
	GradeParameterized
)

// String returns the textual name of the grade.
func (g Grade) String() string {
	switch g {
	case GradeLiteral:
		return "Literal"
	case GradeConstantConcat:
		return "ConstantConcat"
	case GradeUnboundDynamic:
		return "UnboundDynamic"
	case GradeParameterized:
		return "Parameterized"
	default:
		return "Unknown"
	}
}

// Severity returns the monotonic severity rank of the grade.
func (g Grade) Severity() int {
	return int(g)
}

// SQLStatement is the audit result of one statement.
type SQLStatement struct {
	Key          string
	Src          string
	Tokens       []Token
	Grade        Grade
	Placeholders int
	Variables    int
	Truncated    bool
}

// Bound is the rewritten statement plus its ordered arguments.
type Bound struct {
	Key   string
	Query string
	Args  []any
	Used  int
}

// Verdict is the per-statement conclusion returned by AuditAll.
type Verdict struct {
	Key       string
	Grade     Grade
	Reasons   []string
	Truncated bool
}

// AuditState is the restorable snapshot of an Auditor.
type AuditState struct {
	MaxTokens   int
	GradeCounts map[Grade]int
	Cursor      int
	Statements  int
	Keys        []string
}

// Option configures an Auditor.
type Option func(*auditOptions)

type auditOptions struct {
	maxTokens int
}

// WithMaxTokens caps the number of tokens kept per statement.
func WithMaxTokens(n int) Option {
	return func(o *auditOptions) {
		if n > 0 {
			o.maxTokens = n
		}
	}
}

// Auditor keeps the audit registry and its counters.
type Auditor struct {
	mu         sync.Mutex
	cfg        auditOptions
	gradeCount map[Grade]int
	cursor     int
	statements map[string]Grade
}

// NewAuditor builds an Auditor with the supplied options.
func NewAuditor(opts ...Option) *Auditor {
	a := &Auditor{
		cfg:        auditOptions{maxTokens: defaultMaxTokens},
		gradeCount: make(map[Grade]int),
		statements: make(map[string]Grade),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&a.cfg)
		}
	}
	if a.cfg.maxTokens <= 0 {
		a.cfg.maxTokens = defaultMaxTokens
	}
	return a
}

// Lex splits a statement into tokens.
func Lex(src string) ([]Token, error) {
	if strings.TrimSpace(src) == "" {
		return nil, ErrEmptySource
	}

	tokens := make([]Token, 0, 16)
	for pos := 0; pos < len(src); {
		c := src[pos]
		if isSpace(c) {
			pos++
			continue
		}

		start := pos
		switch {
		case c == '\'':
			pos = scanSingleQuoted(src, pos)
			tokens = append(tokens, Token{Kind: TokenString, Text: src[start:pos], Offset: start})
		case c == '"':
			pos = scanDelimited(src, pos, '"')
			tokens = append(tokens, Token{Kind: TokenWord, Text: src[start:pos], Offset: start})
		case c == '`':
			pos = scanDelimited(src, pos, '`')
			tokens = append(tokens, Token{Kind: TokenWord, Text: src[start:pos], Offset: start})
		case c == '-' && pos+1 < len(src) && src[pos+1] == '-':
			pos = scanLineComment(src, pos)
			tokens = append(tokens, Token{Kind: TokenComment, Text: src[start:pos], Offset: start})
		case c == '/' && pos+1 < len(src) && src[pos+1] == '*':
			pos = scanBlockComment(src, pos)
			tokens = append(tokens, Token{Kind: TokenComment, Text: src[start:pos], Offset: start})
		case c == '$':
			if delim, ok := dollarDelimiterAt(src, pos); ok {
				pos = scanDollarQuoted(src, pos, delim)
				tokens = append(tokens, Token{Kind: TokenString, Text: src[start:pos], Offset: start})
			} else if pos+1 < len(src) && isDigit(src[pos+1]) {
				pos++
				for pos < len(src) && isDigit(src[pos]) {
					pos++
				}
				tokens = append(tokens, Token{Kind: TokenParam, Text: src[start:pos], Offset: start})
			} else {
				pos++
				tokens = append(tokens, Token{Kind: TokenPunct, Text: src[start:pos], Offset: start})
			}
		case c == '?':
			pos++
			tokens = append(tokens, Token{Kind: TokenParam, Text: src[start:pos], Offset: start})
		case c == '@' && pos+1 < len(src) && isIdentStart(src[pos+1]):
			pos += 2
			for pos < len(src) && isIdentPart(src[pos]) {
				pos++
			}
			tokens = append(tokens, Token{Kind: TokenVariable, Text: src[start:pos], Offset: start})
		case isDigit(c) || (c == '.' && pos+1 < len(src) && isDigit(src[pos+1])):
			pos = scanNumber(src, pos)
			tokens = append(tokens, Token{Kind: TokenNumber, Text: src[start:pos], Offset: start})
		case isIdentStart(c):
			pos++
			for pos < len(src) && isIdentPart(src[pos]) {
				pos++
			}
			tokens = append(tokens, Token{Kind: TokenWord, Text: src[start:pos], Offset: start})
		default:
			pos++
			tokens = append(tokens, Token{Kind: TokenPunct, Text: src[start:pos], Offset: start})
		}
	}
	return tokens, nil
}

// Split cuts a script into separate statement texts on top-level semicolons.
func Split(src string) ([]string, error) {
	if strings.TrimSpace(src) == "" {
		return nil, ErrEmptySource
	}

	parts := make([]string, 0, 4)
	start := 0
	for pos := 0; pos < len(src); {
		switch {
		case src[pos] == '\'':
			pos = scanSingleQuoted(src, pos)
		case src[pos] == '"':
			pos = scanDelimited(src, pos, '"')
		case src[pos] == '`':
			pos = scanDelimited(src, pos, '`')
		case src[pos] == '-' && pos+1 < len(src) && src[pos+1] == '-':
			pos = scanLineComment(src, pos)
		case src[pos] == '/' && pos+1 < len(src) && src[pos+1] == '*':
			pos = scanBlockComment(src, pos)
		case src[pos] == '$':
			if delim, ok := dollarDelimiterAt(src, pos); ok {
				pos = scanDollarQuoted(src, pos, delim)
			} else {
				pos++
			}
		case src[pos] == ';':
			if part := strings.TrimSpace(src[start:pos]); part != "" {
				parts = append(parts, part)
			}
			pos++
			start = pos
		default:
			pos++
		}
	}
	if part := strings.TrimSpace(src[start:]); part != "" {
		parts = append(parts, part)
	}
	if len(parts) == 0 {
		return nil, ErrEmptySource
	}
	return parts, nil
}

// Audit lexes and grades one statement.
func (a *Auditor) Audit(src string) (SQLStatement, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.auditLocked(src)
}

func (a *Auditor) auditLocked(src string) (SQLStatement, error) {
	a.initLocked()
	key := statementKey(src)
	tokens, err := Lex(src)
	if err != nil {
		return SQLStatement{Key: key, Src: src}, err
	}

	if len(tokens) > a.cfg.maxTokens {
		kept := append([]Token(nil), tokens[:a.cfg.maxTokens]...)
		return SQLStatement{
			Key:       key,
			Src:       src,
			Tokens:    kept,
			Truncated: true,
		}, ErrTokenBudget
	}

	placeholders, variables, hasVariable := tokenCounts(tokens)
	grade := GradeLiteral
	switch {
	case hasVariable:
		grade = GradeUnboundDynamic
	case placeholders > 0:
		grade = GradeParameterized
	case hasConstantConcat(tokens):
		grade = GradeConstantConcat
	}

	st := SQLStatement{
		Key:          key,
		Src:          src,
		Tokens:       tokens,
		Grade:        grade,
		Placeholders: placeholders,
		Variables:    variables,
	}

	a.registerLocked(key, grade)
	return st, nil
}

// Bind rewrites a statement to numbered placeholders and pairs the arguments.
func (a *Auditor) Bind(st SQLStatement, args []any) (Bound, error) {
	if st.Truncated {
		return Bound{}, ErrTokenBudget
	}

	tokens := st.Tokens
	if len(tokens) == 0 && strings.TrimSpace(st.Src) != "" {
		var err error
		tokens, err = Lex(st.Src)
		if err != nil {
			return Bound{}, err
		}
	}

	params := make([]Token, 0)
	hasVariable := st.Variables > 0
	hasQuestion := false
	hasDollar := false
	for _, tok := range tokens {
		switch tok.Kind {
		case TokenVariable:
			hasVariable = true
		case TokenParam:
			params = append(params, tok)
			if tok.Text == "?" {
				hasQuestion = true
			} else {
				hasDollar = true
			}
		}
	}
	if hasVariable {
		return Bound{}, ErrUnboundVariable
	}
	if hasQuestion && hasDollar {
		return Bound{}, ErrMixedPlaceholders
	}
	if hasDollar {
		for i, param := range params {
			index, err := strconv.Atoi(strings.TrimPrefix(param.Text, "$"))
			if err != nil || index < 1 || index != i+1 {
				return Bound{}, ErrPlaceholderGap
			}
		}
	}
	if len(args) != len(params) {
		return Bound{}, ErrArgCount
	}
	for _, arg := range args {
		if !isBindable(arg) {
			return Bound{}, ErrArgType
		}
	}

	var query strings.Builder
	query.Grow(len(st.Src) + len(params)*3)
	last := 0
	next := 1
	for _, param := range params {
		if param.Offset < last || param.Offset+len(param.Text) > len(st.Src) {
			return Bound{}, ErrArgCount
		}
		query.WriteString(st.Src[last:param.Offset])
		if param.Text == "?" {
			query.WriteByte('$')
			query.WriteString(strconv.Itoa(next))
		} else {
			query.WriteString(param.Text)
		}
		last = param.Offset + len(param.Text)
		next++
	}
	query.WriteString(st.Src[last:])

	boundArgs := append([]any(nil), args...)
	return Bound{
		Key:   st.Key,
		Query: query.String(),
		Args:  boundArgs,
		Used:  len(boundArgs),
	}, nil
}

// Rewrite produces the parameterised form of a statement.
func (a *Auditor) Rewrite(st SQLStatement) (string, error) {
	if st.Truncated {
		return "", ErrTokenBudget
	}
	if st.Grade != GradeUnboundDynamic {
		return st.Src, nil
	}

	tokens := st.Tokens
	if len(tokens) == 0 && strings.TrimSpace(st.Src) != "" {
		var err error
		tokens, err = Lex(st.Src)
		if err != nil {
			return "", err
		}
	}

	var out strings.Builder
	out.Grow(len(st.Src))
	last := 0
	replaced := false
	for _, tok := range tokens {
		if tok.Kind != TokenVariable {
			continue
		}
		if tok.Offset < last || tok.Offset+len(tok.Text) > len(st.Src) {
			return "", ErrBadState
		}
		out.WriteString(st.Src[last:tok.Offset])
		out.WriteByte('?')
		last = tok.Offset + len(tok.Text)
		replaced = true
	}
	if !replaced {
		return st.Src, nil
	}
	out.WriteString(st.Src[last:])
	return out.String(), nil
}

// AuditAll grades a batch of statements and preserves their order.
func (a *Auditor) AuditAll(sts []SQLStatement) ([]Verdict, error) {
	if len(sts) == 0 {
		return nil, ErrEmptySource
	}

	verdicts := make([]Verdict, len(sts))
	for i, st := range sts {
		verdict := Verdict{
			Key:       st.Key,
			Grade:     st.Grade,
			Truncated: st.Truncated,
		}
		if st.Grade == GradeUnboundDynamic {
			verdict.Reasons = []string{"statement contains an unbound @variable"}
		}
		verdicts[i] = verdict
	}
	return verdicts, nil
}

// Register records the grade of a statement key, keeping the first seen grade.
func (a *Auditor) Register(st SQLStatement) (Grade, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.initLocked()
	return a.registerLocked(st.Key, st.Grade), nil
}

func (a *Auditor) registerLocked(key string, grade Grade) Grade {
	if existing, ok := a.statements[key]; ok {
		return existing
	}
	a.statements[key] = grade
	a.gradeCount[grade]++
	a.cursor++
	return grade
}

// Snapshot copies the auditor state for later restoration.
func (a *Auditor) Snapshot() (AuditState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.initLocked()
	counts := make(map[Grade]int, len(a.gradeCount))
	for grade, count := range a.gradeCount {
		counts[grade] = count
	}

	keys := make([]string, 0, len(a.statements))
	for key := range a.statements {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return AuditState{
		MaxTokens:   a.cfg.maxTokens,
		GradeCounts: counts,
		Cursor:      a.cursor,
		Statements:  len(a.statements),
		Keys:        keys,
	}, nil
}

// Restore replaces the auditor state with a snapshot.
func (a *Auditor) Restore(s AuditState) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if s.MaxTokens <= 0 || s.Cursor < 0 || s.Statements < 0 {
		return ErrBadState
	}
	counts := make(map[Grade]int, len(s.GradeCounts))
	for grade, count := range s.GradeCounts {
		if count < 0 {
			return ErrBadState
		}
		counts[grade] = count
	}

	keys := append([]string(nil), s.Keys...)
	sort.Strings(keys)
	statements := make(map[string]Grade, len(keys))
	for _, key := range keys {
		if _, exists := statements[key]; !exists {
			statements[key] = 0
		}
	}

	a.cfg.maxTokens = s.MaxTokens
	a.gradeCount = counts
	a.cursor = s.Cursor
	a.statements = statements
	return nil
}

func (a *Auditor) initLocked() {
	if a.cfg.maxTokens <= 0 {
		a.cfg.maxTokens = defaultMaxTokens
	}
	if a.gradeCount == nil {
		a.gradeCount = make(map[Grade]int)
	}
	if a.statements == nil {
		a.statements = make(map[string]Grade)
	}
}

func statementKey(src string) string {
	sum := sha256.Sum256([]byte(src))
	return hex.EncodeToString(sum[:])
}

func tokenCounts(tokens []Token) (placeholders, variables int, hasVariable bool) {
	seen := make(map[string]struct{})
	for _, tok := range tokens {
		switch tok.Kind {
		case TokenParam:
			placeholders++
		case TokenVariable:
			hasVariable = true
			if _, ok := seen[tok.Text]; !ok {
				seen[tok.Text] = struct{}{}
				variables++
			}
		}
	}
	return placeholders, variables, hasVariable
}

func hasConstantConcat(tokens []Token) bool {
	for i, tok := range tokens {
		if tok.Kind != TokenString {
			continue
		}
		pipe1, ok := nextCodeToken(tokens, i+1)
		if !ok || tokens[pipe1].Kind != TokenPunct || tokens[pipe1].Text != "|" {
			continue
		}
		pipe2, ok := nextCodeToken(tokens, pipe1+1)
		if !ok || tokens[pipe2].Kind != TokenPunct || tokens[pipe2].Text != "|" {
			continue
		}
		if tokens[pipe2].Offset != tokens[pipe1].Offset+1 {
			continue
		}
		right, ok := nextCodeToken(tokens, pipe2+1)
		if ok && tokens[right].Kind == TokenString {
			return true
		}
	}
	return false
}

func nextCodeToken(tokens []Token, from int) (int, bool) {
	for i := from; i < len(tokens); i++ {
		if tokens[i].Kind != TokenComment {
			return i, true
		}
	}
	return 0, false
}

func isBindable(arg any) bool {
	if arg == nil {
		return true
	}
	t := reflect.TypeOf(arg)
	switch t.Kind() {
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64,
		reflect.String:
		return true
	case reflect.Slice:
		return t.Elem().Kind() == reflect.Uint8
	case reflect.Struct:
		return t == reflect.TypeOf(time.Time{})
	default:
		return false
	}
}

func isSpace(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '\v', '\f':
		return true
	default:
		return false
	}
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || isDigit(c) || c == '$'
}

func scanSingleQuoted(src string, start int) int {
	pos := start + 1
	for pos < len(src) {
		if src[pos] != '\'' {
			pos++
			continue
		}
		if pos+1 < len(src) && src[pos+1] == '\'' {
			pos += 2
			continue
		}
		return pos + 1
	}
	return len(src)
}

func scanDelimited(src string, start int, quote byte) int {
	pos := start + 1
	for pos < len(src) {
		if src[pos] != quote {
			pos++
			continue
		}
		if pos+1 < len(src) && src[pos+1] == quote {
			pos += 2
			continue
		}
		return pos + 1
	}
	return len(src)
}

func scanLineComment(src string, start int) int {
	pos := start + 2
	for pos < len(src) && src[pos] != '\n' {
		pos++
	}
	return pos
}

func scanBlockComment(src string, start int) int {
	pos := start + 2
	depth := 1
	for pos < len(src) && depth > 0 {
		switch {
		case pos+1 < len(src) && src[pos] == '/' && src[pos+1] == '*':
			depth++
			pos += 2
		case pos+1 < len(src) && src[pos] == '*' && src[pos+1] == '/':
			depth--
			pos += 2
		default:
			pos++
		}
	}
	return pos
}

func dollarDelimiterAt(src string, start int) (string, bool) {
	if start >= len(src) || src[start] != '$' {
		return "", false
	}
	pos := start + 1
	if pos < len(src) && src[pos] == '$' {
		return "$$", true
	}
	if pos >= len(src) || !isDollarTagStart(src[pos]) {
		return "", false
	}
	pos++
	for pos < len(src) && isDollarTagPart(src[pos]) {
		pos++
	}
	if pos < len(src) && src[pos] == '$' {
		return src[start : pos+1], true
	}
	return "", false
}

func scanDollarQuoted(src string, start int, delim string) int {
	bodyStart := start + len(delim)
	rel := strings.Index(src[bodyStart:], delim)
	if rel < 0 {
		return len(src)
	}
	return bodyStart + rel + len(delim)
}

func isDollarTagStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func isDollarTagPart(c byte) bool {
	return isDollarTagStart(c) || isDigit(c)
}

func scanNumber(src string, start int) int {
	pos := start
	if src[pos] == '.' {
		pos++
		for pos < len(src) && isDigit(src[pos]) {
			pos++
		}
		return scanExponent(src, pos)
	}

	if src[pos] == '0' && pos+1 < len(src) && (src[pos+1] == 'x' || src[pos+1] == 'X') {
		hexStart := pos + 2
		hexEnd := hexStart
		for hexEnd < len(src) && isHexDigit(src[hexEnd]) {
			hexEnd++
		}
		if hexEnd > hexStart {
			return hexEnd
		}
	}

	for pos < len(src) && isDigit(src[pos]) {
		pos++
	}
	if pos < len(src) && src[pos] == '.' {
		pos++
		for pos < len(src) && isDigit(src[pos]) {
			pos++
		}
	}
	return scanExponent(src, pos)
}

func scanExponent(src string, start int) int {
	if start >= len(src) || (src[start] != 'e' && src[start] != 'E') {
		return start
	}
	pos := start + 1
	if pos < len(src) && (src[pos] == '+' || src[pos] == '-') {
		pos++
	}
	digits := pos
	for pos < len(src) && isDigit(src[pos]) {
		pos++
	}
	if pos == digits {
		return start
	}
	return pos
}

func isHexDigit(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

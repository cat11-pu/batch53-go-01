package task

import (
	"errors"
	"path"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

var (
	// ErrEmptyTarget is returned when the request target is blank.
	ErrEmptyTarget = errors.New("empty target")
	// ErrBadEscape is returned when a percent escape is malformed.
	ErrBadEscape = errors.New("bad percent escape")
	// ErrBadRounds is returned when the decode round count is not positive.
	ErrBadRounds = errors.New("bad decode rounds")
	// ErrTooLong is returned when the target exceeds the byte ceiling.
	ErrTooLong = errors.New("target too long")
	// ErrBadRoot is returned when the document root is unusable.
	ErrBadRoot = errors.New("bad root")
	// ErrEscaped is returned when the target resolves outside the root.
	ErrEscaped = errors.New("path escapes root")
	// ErrBadState is returned when a snapshot cannot be restored.
	ErrBadState = errors.New("bad audit state")
)

// MaxTargetBytes is the hard byte ceiling for a single request target.
const MaxTargetBytes = 4096

const defaultDecodeRounds = 3

const (
	reasonDotdot     = "dotdot"
	reasonUnstable   = "unstable"
	reasonADSColon   = "ads-colon"
	reasonIncomplete = "incomplete"
)

// Level is the traversal conclusion of one target.
type Level int

const (
	// LevelRaw means the target arrived verbatim with no decoding.
	LevelRaw Level = iota + 1
	// LevelConverged means decoding finished after one or more passes.
	LevelConverged
	// LevelChanging means decoding still changed at the round ceiling.
	LevelChanging
	// LevelEscaped means the normalised path walks above the root.
	LevelEscaped
)

// String returns the textual name of the level.
func (l Level) String() string {
	switch l {
	case LevelRaw:
		return "raw"
	case LevelConverged:
		return "converged"
	case LevelChanging:
		return "changing"
	case LevelEscaped:
		return "escaped"
	default:
		return "unknown"
	}
}

// RawTarget is one request target and its decode history.
type RawTarget struct {
	Raw        string
	Decoded    string
	Rounds     int
	Converged  bool
	Truncated  bool
	Incomplete bool
	Segments   []string
}

// Reason is one rejection or suspicion cause.
type Reason struct {
	Code  string
	Field string
	Index int
}

// Verdict is the merged conclusion for one target key.
type Verdict struct {
	TargetKey string
	Worst     Level
	Reasons   []Reason
	Rejected  bool
}

// AuditState is the restorable snapshot of a TraversalAuditor.
type AuditState struct {
	MaxRounds int
	Rounds    int
	Keys      int
	Escaped   int
	Rejected  int
	Worst     map[string]Level
}

// Option configures a TraversalAuditor.
type Option func(*auditorOptions)

type auditorOptions struct {
	maxRounds int
}

// WithDecodeRounds sets the default decode rounds of a TraversalAuditor.
func WithDecodeRounds(n int) Option {
	return func(o *auditorOptions) {
		if o != nil {
			o.maxRounds = n
		}
	}
}

type auditEntry struct {
	worst   Level
	reasons []Reason
}

// TraversalAuditor keeps per-key conclusions and their counters.
type TraversalAuditor struct {
	mu          sync.Mutex
	cfg         auditorOptions
	entries     map[string]*auditEntry
	totalRounds int
}

// NewTraversalAuditor builds a TraversalAuditor with the supplied options.
func NewTraversalAuditor(opts ...Option) *TraversalAuditor {
	a := &TraversalAuditor{
		cfg:     auditorOptions{maxRounds: defaultDecodeRounds},
		entries: make(map[string]*auditEntry),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&a.cfg)
		}
	}
	return a
}

// Decode applies percent decoding for at most rounds passes.
func Decode(raw string, rounds int) (RawTarget, error) {
	if rounds <= 0 {
		return RawTarget{Raw: raw}, ErrBadRounds
	}
	if len(raw) > MaxTargetBytes {
		prefix := raw[:MaxTargetBytes]
		return RawTarget{
			Raw:        prefix,
			Decoded:    prefix,
			Truncated:  true,
			Incomplete: true,
		}, ErrTooLong
	}
	if strings.TrimSpace(raw) == "" {
		return RawTarget{Raw: raw}, ErrEmptyTarget
	}
	if !utf8.ValidString(raw) {
		return RawTarget{Raw: raw, Decoded: raw}, ErrBadEscape
	}

	t := RawTarget{Raw: raw, Decoded: raw}
	current := raw
	converged := false
	for i := 0; i < rounds; i++ {
		next, err := decodePercentOnce(current)
		if err != nil {
			t.Decoded = current
			return t, ErrBadEscape
		}
		if next == current {
			converged = true
			break
		}
		current = next
		t.Rounds++
		if !utf8.ValidString(current) {
			t.Decoded = current
			return t, ErrBadEscape
		}
	}

	// At the round ceiling, a target without any escape left is already
	// stable: another decoding pass would be a no-op.
	if !converged && !strings.Contains(current, "%") {
		converged = true
	}
	t.Decoded = current
	t.Converged = converged
	return t, nil
}

func decodePercentOnce(s string) (string, error) {
	if !strings.Contains(s, "%") {
		return s, nil
	}

	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			b.WriteByte(s[i])
			continue
		}
		if i+2 >= len(s) {
			return "", ErrBadEscape
		}
		hi, ok := fromHex(s[i+1])
		if !ok {
			return "", ErrBadEscape
		}
		lo, ok := fromHex(s[i+2])
		if !ok {
			return "", ErrBadEscape
		}
		b.WriteByte(hi<<4 | lo)
		i += 2
	}
	return b.String(), nil
}

func fromHex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

// Normalize collapses separators, dot segments and tail padding.
func Normalize(t RawTarget) (RawTarget, error) {
	normalized, _, err := normalizeTarget(t)
	return normalized, err
}

func normalizeTarget(t RawTarget) (RawTarget, bool, error) {
	text := targetText(t)
	if strings.TrimSpace(text) == "" {
		return t, false, ErrEmptyTarget
	}
	if !utf8.ValidString(text) {
		return t, false, ErrBadEscape
	}

	text = strings.ReplaceAll(text, "\\", "/")
	text = collapseSlashes(text)
	text = stripExtendedPrefix(text)

	segments := make([]string, 0, strings.Count(text, "/")+1)
	escaped := false
	for _, rawSegment := range strings.Split(text, "/") {
		segment := cleanSegment(rawSegment)
		if segment == "" {
			continue
		}
		switch segment {
		case ".":
			continue
		case "..":
			if len(segments) == 0 || segments[len(segments)-1] == ".." {
				escaped = true
				segments = append(segments, segment)
			} else {
				segments = segments[:len(segments)-1]
			}
			continue
		}
		segments = append(segments, foldWindowsSegment(segment))
	}

	t.Decoded = strings.Join(segments, "/")
	t.Segments = segments
	return t, escaped, nil
}

func targetText(t RawTarget) string {
	if t.Decoded != "" {
		return t.Decoded
	}
	return t.Raw
}

func collapseSlashes(s string) string {
	if !strings.Contains(s, "//") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	previousSlash := false
	for i := 0; i < len(s); i++ {
		if s[i] == '/' {
			if previousSlash {
				continue
			}
			previousSlash = true
		} else {
			previousSlash = false
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func stripExtendedPrefix(s string) string {
	extended := false
	for {
		lower := strings.ToLower(s)
		switch {
		case strings.HasPrefix(lower, "/?/"):
			s = s[3:]
			extended = true
		case strings.HasPrefix(lower, "/??/"):
			s = s[4:]
			extended = true
		case strings.HasPrefix(lower, "/./"):
			s = s[3:]
			extended = true
		default:
			if extended && strings.HasPrefix(strings.ToLower(s), "unc/") {
				s = "unc" + s[3:]
			}
			return s
		}
	}
}

func foldWindowsSegment(segment string) string {
	if len(segment) >= 2 && isASCIILetter(segment[0]) && segment[1] == ':' {
		return strings.ToLower(segment[:1]) + segment[1:]
	}
	return segment
}

func isASCIILetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func cleanSegment(raw string) string {
	segment := strings.TrimRight(raw, " ")
	if segment == "." || segment == ".." {
		return segment
	}
	return strings.TrimRight(segment, ". ")
}

// Explain lists the reasons attached to one target.
func Explain(t RawTarget) ([]Reason, error) {
	text := targetText(t)
	if strings.TrimSpace(text) == "" {
		return nil, ErrEmptyTarget
	}
	if !utf8.ValidString(text) {
		return nil, ErrBadEscape
	}

	field := "Raw"
	if t.Decoded != "" {
		field = "Decoded"
	}
	reasons := make([]Reason, 0, 4)
	texts := []string{text}
	if t.Raw != "" && t.Raw != text {
		texts = append(texts, t.Raw)
	}
	for _, candidate := range texts {
		for _, segment := range inspectedSegments(candidate) {
			if segment.value == ".." {
				reasons = append(reasons, Reason{
					Code:  reasonDotdot,
					Field: field,
					Index: segment.index,
				})
			}
			if strings.Contains(segment.value, ":") {
				reasons = append(reasons, Reason{
					Code:  reasonADSColon,
					Field: field,
					Index: segment.index,
				})
			}
		}
	}

	if !t.Converged && (t.Rounds > 0 || strings.Contains(t.Raw, "%") || strings.Contains(t.Decoded, "%")) {
		reasons = append(reasons, Reason{
			Code:  reasonUnstable,
			Field: field,
			Index: -1,
		})
	}
	if t.Incomplete || t.Truncated || len(t.Raw) > MaxTargetBytes {
		reasons = append(reasons, Reason{
			Code:  reasonIncomplete,
			Field: field,
			Index: -1,
		})
	}
	return stableReasons(reasons), nil
}

type inspectedSegment struct {
	index int
	value string
}

func inspectedSegments(text string) []inspectedSegment {
	text = strings.ReplaceAll(text, "\\", "/")
	text = collapseSlashes(text)
	text = stripExtendedPrefix(text)

	segments := make([]inspectedSegment, 0, strings.Count(text, "/")+1)
	for i, rawSegment := range strings.Split(text, "/") {
		segment := cleanSegment(rawSegment)
		if segment == "" {
			continue
		}
		segments = append(segments, inspectedSegment{
			index: i,
			value: foldWindowsSegment(segment),
		})
	}
	return segments
}

func stableReasons(reasons []Reason) []Reason {
	sort.SliceStable(reasons, func(i, j int) bool {
		if reasons[i].Code != reasons[j].Code {
			return reasons[i].Code < reasons[j].Code
		}
		if reasons[i].Field != reasons[j].Field {
			return reasons[i].Field < reasons[j].Field
		}
		return reasons[i].Index < reasons[j].Index
	})

	out := reasons[:0]
	for _, reason := range reasons {
		if len(out) > 0 && out[len(out)-1] == reason {
			continue
		}
		out = append(out, reason)
	}
	return out
}

// Check merges the conclusion of one target into its key.
func (a *TraversalAuditor) Check(t RawTarget, root string) (Verdict, error) {
	if _, err := normalizeRoot(root); err != nil {
		return Verdict{}, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	maxRounds := a.cfg.maxRounds
	if maxRounds <= 0 {
		return Verdict{}, ErrBadRounds
	}
	prepared, err := prepareTarget(t, maxRounds)
	if err != nil {
		return Verdict{}, err
	}
	normalized, escaped, err := normalizeTarget(prepared)
	if err != nil {
		return Verdict{}, err
	}
	reasons, err := Explain(prepared)
	if err != nil {
		return Verdict{}, err
	}
	if escaped && !containsReason(reasons, reasonDotdot) {
		reasons = append(reasons, Reason{Code: reasonDotdot, Field: "Decoded", Index: -1})
	}

	key := targetKey(t)
	if key == "" {
		key = targetKey(prepared)
	}
	if key == "" {
		key = normalized.Decoded
	}
	level := resultingLevel(normalized, escaped)
	return a.mergeVerdictLocked(key, level, reasons, prepared.Rounds), nil
}

func containsReason(reasons []Reason, code string) bool {
	for _, reason := range reasons {
		if reason.Code == code {
			return true
		}
	}
	return false
}

func prepareTarget(t RawTarget, rounds int) (RawTarget, error) {
	needDecode := t.Decoded == "" ||
		(t.Raw != "" && t.Decoded == t.Raw && strings.Contains(t.Raw, "%"))
	if !needDecode {
		return t, nil
	}
	decoded, err := Decode(t.Raw, rounds)
	if err != nil {
		return decoded, err
	}
	return decoded, nil
}

func resultingLevel(t RawTarget, escaped bool) Level {
	level := LevelRaw
	switch {
	case t.Rounds > 0 && !t.Converged:
		level = LevelChanging
	case t.Rounds > 0:
		level = LevelConverged
	}
	if t.Incomplete || t.Truncated {
		if level < LevelChanging {
			level = LevelChanging
		}
	}
	if escaped {
		level = LevelEscaped
	}
	return level
}

func targetKey(t RawTarget) string {
	if t.Raw != "" {
		return t.Raw
	}
	return t.Decoded
}

func (a *TraversalAuditor) decodeRounds() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.maxRounds
}

func (a *TraversalAuditor) mergeVerdictLocked(key string, level Level, reasons []Reason, rounds int) Verdict {
	if a.entries == nil {
		a.entries = make(map[string]*auditEntry)
	}
	if rounds > 0 {
		a.totalRounds += rounds
	}

	entry := a.entries[key]
	if entry == nil {
		entry = &auditEntry{
			worst:   level,
			reasons: stableReasons(append([]Reason(nil), reasons...)),
		}
		a.entries[key] = entry
	} else {
		switch {
		case level > entry.worst:
			entry.worst = level
			entry.reasons = stableReasons(append([]Reason(nil), reasons...))
		case level == entry.worst:
			merged := append(append([]Reason(nil), entry.reasons...), reasons...)
			entry.reasons = stableReasons(merged)
		}
		if len(entry.reasons) == 0 {
			entry.reasons = reasonsForLevel(entry.worst)
		}
	}

	return Verdict{
		TargetKey: key,
		Worst:     entry.worst,
		Reasons:   append([]Reason(nil), entry.reasons...),
		Rejected:  entry.worst >= LevelChanging,
	}
}

func reasonsForLevel(level Level) []Reason {
	switch level {
	case LevelChanging:
		return []Reason{{Code: reasonUnstable, Field: "Decoded", Index: -1}}
	case LevelEscaped:
		return []Reason{{Code: reasonDotdot, Field: "Decoded", Index: -1}}
	default:
		return nil
	}
}

// Resolve returns the absolute path of a target under root.
func (a *TraversalAuditor) Resolve(t RawTarget, root string) (string, error) {
	cleanRoot, err := normalizeRoot(root)
	if err != nil {
		return "", err
	}

	maxRounds := a.decodeRounds()
	if maxRounds <= 0 {
		return "", ErrBadRounds
	}
	prepared, err := prepareTarget(t, maxRounds)
	if err != nil {
		return "", err
	}
	normalized, escaped, err := normalizeTarget(prepared)
	if err != nil {
		return "", err
	}
	if escaped {
		return "", ErrEscaped
	}
	if normalized.Incomplete || normalized.Truncated {
		return "", ErrTooLong
	}
	if len(normalized.Segments) == 0 {
		return cleanRoot, nil
	}
	return path.Join(cleanRoot, strings.Join(normalized.Segments, "/")), nil
}

func normalizeRoot(root string) (string, error) {
	if root == "" || !strings.HasPrefix(root, "/") {
		return "", ErrBadRoot
	}
	root = strings.ReplaceAll(root, "\\", "/")
	for _, rawSegment := range strings.Split(root, "/") {
		if cleanSegment(rawSegment) == ".." {
			return "", ErrBadRoot
		}
	}
	clean := path.Clean(collapseSlashes(root))
	if !strings.HasPrefix(clean, "/") {
		return "", ErrBadRoot
	}
	return clean, nil
}

// Snapshot copies the auditor state for later restoration.
func (a *TraversalAuditor) Snapshot() (AuditState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state := AuditState{
		MaxRounds: a.cfg.maxRounds,
		Rounds:    a.totalRounds,
		Keys:      len(a.entries),
		Worst:     make(map[string]Level, len(a.entries)),
	}
	for key, entry := range a.entries {
		state.Worst[key] = entry.worst
		if entry.worst == LevelEscaped {
			state.Escaped++
		}
		if entry.worst >= LevelChanging {
			state.Rejected++
		}
	}
	return state, nil
}

// Restore replaces the auditor state with a snapshot.
func (a *TraversalAuditor) Restore(s AuditState) error {
	if s.MaxRounds <= 0 {
		return ErrBadState
	}

	entries := make(map[string]*auditEntry, len(s.Worst))
	for key, level := range s.Worst {
		if level < LevelRaw || level > LevelEscaped {
			return ErrBadState
		}
		entries[key] = &auditEntry{worst: level}
	}
	totalRounds := s.Rounds
	if totalRounds < 0 {
		totalRounds = 0
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg.maxRounds = s.MaxRounds
	a.entries = entries
	a.totalRounds = totalRounds
	return nil
}

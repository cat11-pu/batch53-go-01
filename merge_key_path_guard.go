package task

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

var (
	ErrInvalidPath    = errors.New("invalid key path")
	ErrProtoKey       = errors.New("prototype key rejected")
	ErrDepthExceeded  = errors.New("merge depth exceeded")
	ErrLeavesExceeded = errors.New("merge leaves exceeded")
	ErrValueTooLarge  = errors.New("merge value too large")
	ErrStateCorrupt   = errors.New("merge state corrupt")
)

const (
	defaultMaxDepth      = 6
	defaultMaxLeaves     = 512
	defaultMaxValueBytes = 4096
)

// DeleteMarker is the sentinel type used to request deletion while merging.
// A nil value is deliberately not a deletion; it writes a null value.
type DeleteMarker struct{}

// These aliases make the marker convenient to spell in callers. They all
// denote the same zero-sized marker type.
type DeleteKey = DeleteMarker
type Deleted = DeleteMarker
type Tombstone = DeleteMarker
type DeleteSignal = DeleteMarker
type deleteMarker = DeleteMarker
type deleteSentinel = DeleteMarker
type deleteKey = DeleteMarker
type tombstone = DeleteMarker

var (
	Delete            = DeleteMarker{}
	DeleteValue       = DeleteMarker{}
	DeleteEntry       = DeleteMarker{}
	DeleteMarkerValue = DeleteMarker{}
)

type KeyPath struct {
	Raw      string
	Segments []string
	Depth    int
}

type Verdict struct {
	OK   bool
	Code string
	Path string
}

type Patch struct {
	Ops     []string
	Values  map[string]any
	Added   int
	Removed int
	Changed int
}

type MergeState struct {
	Depth  int
	Leaves int
	Tree   map[string]any
}

type Option func(*Guard)

type Guard struct {
	maxDepth      int
	maxLeaves     int
	maxValueBytes int
	mu            sync.Mutex
	st            MergeState
	hasState      bool
}

func NewGuard(opts ...Option) *Guard {
	g := &Guard{
		maxDepth:      defaultMaxDepth,
		maxLeaves:     defaultMaxLeaves,
		maxValueBytes: defaultMaxValueBytes,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(g)
		}
	}
	return g
}

func WithMaxDepth(n int) Option {
	return func(g *Guard) {
		g.maxDepth = n
	}
}

func WithMaxLeaves(n int) Option {
	return func(g *Guard) {
		g.maxLeaves = n
	}
}

func WithMaxValueBytes(n int) Option {
	return func(g *Guard) {
		g.maxValueBytes = n
	}
}

// IsDeleteMarker reports whether v is the merge deletion sentinel.
func IsDeleteMarker(v any) bool {
	switch v.(type) {
	case DeleteMarker, *DeleteMarker:
		return true
	default:
		return false
	}
}

// IsDelete is an alias for IsDeleteMarker.
func IsDelete(v any) bool {
	return IsDeleteMarker(v)
}

func (g *Guard) ParseKey(path string) (KeyPath, error) {
	if path == "" {
		return KeyPath{}, ErrInvalidPath
	}
	segments, err := splitKeyPath(path)
	if err != nil {
		return KeyPath{}, err
	}
	for _, segment := range segments {
		if isDangerousSegment(segment) {
			return KeyPath{}, ErrProtoKey
		}
	}
	return KeyPath{Raw: path, Segments: segments, Depth: len(segments)}, nil
}

func (g *Guard) DeepMerge(dst, src map[string]any) (map[string]any, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := validateAny(dst); err != nil {
		return nil, err
	}
	if err := validateAny(src); err != nil {
		return nil, err
	}

	merged, err := mergeMaps(dst, src)
	if err != nil {
		return nil, err
	}
	if _, _, err := g.checkBudgets(merged); err != nil {
		return nil, err
	}

	cloned, err := cloneAny(merged)
	if err != nil {
		return nil, err
	}
	tree, ok := cloned.(map[string]any)
	if !ok {
		return nil, ErrStateCorrupt
	}

	depth, leaves := sourceStats(src)
	g.st = MergeState{Depth: depth, Leaves: leaves, Tree: tree}
	g.hasState = true
	return merged, nil
}

func (g *Guard) Check(path KeyPath) (Verdict, error) {
	segments := path.Segments
	if len(segments) == 0 {
		if path.Raw == "" {
			return Verdict{OK: false, Code: "invalid-path", Path: path.Raw}, ErrInvalidPath
		}
		parsed, err := g.ParseKey(path.Raw)
		if err != nil {
			code := "invalid-path"
			if errors.Is(err, ErrProtoKey) {
				code = "proto-key"
			}
			return Verdict{OK: false, Code: code, Path: path.Raw}, err
		}
		segments = parsed.Segments
	}
	for _, segment := range segments {
		if segment == "" {
			return Verdict{OK: false, Code: "invalid-path", Path: path.Raw}, ErrInvalidPath
		}
		if isDangerousSegment(segment) {
			return Verdict{OK: false, Code: "proto-key", Path: path.Raw}, ErrProtoKey
		}
	}
	return Verdict{OK: true, Code: "", Path: path.Raw}, nil
}

func (g *Guard) Clone(v any) (any, error) {
	return cloneAny(v)
}

func (g *Guard) Diff(a, b map[string]any) (Patch, error) {
	if err := validateAny(a); err != nil {
		return Patch{}, err
	}
	if err := validateAny(b); err != nil {
		return Patch{}, err
	}

	entries := make([]diffEntry, 0)
	diffMaps("", a, b, &entries)
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].op < entries[j].op
	})

	patch := Patch{
		Ops:    make([]string, 0, len(entries)),
		Values: make(map[string]any),
	}
	for _, entry := range entries {
		patch.Ops = append(patch.Ops, entry.op)
		switch entry.kind {
		case "add":
			patch.Added++
		case "remove":
			patch.Removed++
		case "change":
			patch.Changed++
		}
		if entry.kind != "remove" {
			value, err := cloneAny(entry.value)
			if err != nil {
				return Patch{}, err
			}
			patch.Values[entry.path] = value
		}
	}
	return patch, nil
}

func (g *Guard) Snapshot() (MergeState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.hasState || g.st.Tree == nil {
		return MergeState{}, ErrStateCorrupt
	}
	cloned, err := cloneAny(g.st.Tree)
	if err != nil {
		return MergeState{}, ErrStateCorrupt
	}
	tree, ok := cloned.(map[string]any)
	if !ok {
		return MergeState{}, ErrStateCorrupt
	}
	return MergeState{Depth: g.st.Depth, Leaves: g.st.Leaves, Tree: tree}, nil
}

func (g *Guard) Restore(s MergeState) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if s.Tree == nil || s.Depth < 0 || s.Leaves < 0 {
		return ErrStateCorrupt
	}
	if err := validateAny(s.Tree); err != nil {
		return err
	}
	cloned, err := cloneAny(s.Tree)
	if err != nil {
		return ErrStateCorrupt
	}
	tree, ok := cloned.(map[string]any)
	if !ok {
		return ErrStateCorrupt
	}
	g.st = MergeState{Depth: s.Depth, Leaves: s.Leaves, Tree: tree}
	g.hasState = true
	return nil
}

func (g *Guard) Apply(p Patch, dst map[string]any) (map[string]any, error) {
	type parsedOp struct {
		kind string
		path string
		segs []string
	}

	parsed := make([]parsedOp, 0, len(p.Ops))
	for _, raw := range p.Ops {
		kind, path, ok := strings.Cut(raw, ":")
		if !ok || path == "" {
			return nil, ErrInvalidPath
		}
		switch kind {
		case "add", "remove", "change":
		default:
			return nil, ErrInvalidPath
		}
		kp, err := g.ParseKey(path)
		if err != nil {
			return nil, err
		}
		parsed = append(parsed, parsedOp{kind: kind, path: path, segs: kp.Segments})
	}

	cloned, err := cloneAny(dst)
	if err != nil {
		return nil, err
	}
	out, ok := cloned.(map[string]any)
	if !ok {
		return nil, ErrStateCorrupt
	}
	if out == nil {
		out = make(map[string]any)
	}

	for _, op := range parsed {
		switch op.kind {
		case "add", "change":
			value := any(nil)
			if stored, exists := p.Values[op.path]; exists {
				value = stored
			}
			copied, err := cloneAny(value)
			if err != nil {
				return nil, err
			}
			if err := validateAny(copied); err != nil {
				return nil, err
			}
			if err := setPath(out, op.segs, copied); err != nil {
				return nil, err
			}
		case "remove":
			deletePath(out, op.segs)
		}
	}
	return out, nil
}

type diffEntry struct {
	kind  string
	path  string
	op    string
	value any
}

func diffMaps(prefix string, a, b map[string]any, entries *[]diffEntry) {
	keys := make(map[string]struct{}, len(a)+len(b))
	for key := range a {
		keys[key] = struct{}{}
	}
	for key := range b {
		keys[key] = struct{}{}
	}
	ordered := make([]string, 0, len(keys))
	for key := range keys {
		ordered = append(ordered, key)
	}
	sort.Strings(ordered)

	for _, key := range ordered {
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		av, aok := a[key]
		bv, bok := b[key]
		switch {
		case !aok:
			*entries = append(*entries, diffEntry{kind: "add", path: path, op: "add:" + path, value: bv})
		case !bok:
			*entries = append(*entries, diffEntry{kind: "remove", path: path, op: "remove:" + path})
		default:
			am, aIsMap := av.(map[string]any)
			bm, bIsMap := bv.(map[string]any)
			if aIsMap && bIsMap {
				diffMaps(path, am, bm, entries)
				continue
			}
			if !reflect.DeepEqual(av, bv) {
				*entries = append(*entries, diffEntry{kind: "change", path: path, op: "change:" + path, value: bv})
			}
		}
	}
}

func mergeMaps(dst, src map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(dst)+len(src))
	for key, value := range dst {
		if isDangerousKey(key) {
			return nil, ErrProtoKey
		}
		copied, err := cloneAny(value)
		if err != nil {
			return nil, err
		}
		out[key] = copied
	}
	for key, value := range src {
		if isDangerousKey(key) {
			return nil, ErrProtoKey
		}
		if IsDeleteMarker(value) {
			delete(out, key)
			continue
		}
		srcMap, srcIsMap := value.(map[string]any)
		if srcIsMap {
			if dstMap, ok := out[key].(map[string]any); ok {
				merged, err := mergeMaps(dstMap, srcMap)
				if err != nil {
					return nil, err
				}
				out[key] = merged
				continue
			}
		}
		copied, err := cloneAny(value)
		if err != nil {
			return nil, err
		}
		out[key] = copied
	}
	return out, nil
}

func (g *Guard) checkBudgets(root map[string]any) (int, int, error) {
	maxDepth := 0
	leaves := 0

	var walk func(any, int) error
	walk = func(value any, depth int) error {
		switch typed := value.(type) {
		case map[string]any:
			if depth > maxDepth {
				maxDepth = depth
			}
			for _, child := range typed {
				if err := walk(child, depth+1); err != nil {
					return err
				}
			}
			return nil
		case []any:
			if depth > maxDepth {
				maxDepth = depth
			}
			for _, child := range typed {
				if err := walk(child, depth+1); err != nil {
					return err
				}
			}
			return nil
		}

		rv := reflect.ValueOf(value)
		if rv.IsValid() {
			switch rv.Kind() {
			case reflect.Map:
				if depth > maxDepth {
					maxDepth = depth
				}
				iter := rv.MapRange()
				for iter.Next() {
					if err := walk(iter.Value().Interface(), depth+1); err != nil {
						return err
					}
				}
				return nil
			case reflect.Slice, reflect.Array:
				if depth > maxDepth {
					maxDepth = depth
				}
				for i := 0; i < rv.Len(); i++ {
					if err := walk(rv.Index(i).Interface(), depth+1); err != nil {
						return err
					}
				}
				return nil
			}
		}

		if depth > maxDepth {
			maxDepth = depth
		}
		leaves++
		if valueByteLen(value) > g.maxValueBytes {
			return ErrValueTooLarge
		}
		return nil
	}

	if err := walk(root, 0); err != nil {
		return 0, 0, err
	}
	if maxDepth > g.maxDepth {
		return 0, 0, ErrDepthExceeded
	}
	if leaves > g.maxLeaves {
		return 0, 0, ErrLeavesExceeded
	}
	return maxDepth, leaves, nil
}

// sourceStats counts the merge delta's entries. This is intentionally kept
// separate from the result-tree capacity counters: a snapshot describes the
// most recent merge operation's incoming delta.
func sourceStats(root map[string]any) (int, int) {
	depth := 0
	leaves := 0

	var walk func(any, int)
	walk = func(value any, level int) {
		leaves++
		if level > depth {
			depth = level
		}
		switch typed := value.(type) {
		case map[string]any:
			for _, child := range typed {
				walk(child, level+1)
			}
		case []any:
			for _, child := range typed {
				walk(child, level+1)
			}
		default:
			rv := reflect.ValueOf(value)
			if rv.IsValid() {
				switch rv.Kind() {
				case reflect.Map:
					iter := rv.MapRange()
					for iter.Next() {
						walk(iter.Value().Interface(), level+1)
					}
				case reflect.Slice, reflect.Array:
					for i := 0; i < rv.Len(); i++ {
						walk(rv.Index(i).Interface(), level+1)
					}
				}
			}
		}
	}

	for _, value := range root {
		walk(value, 1)
	}
	return depth, leaves
}

func valueByteLen(value any) int {
	switch typed := value.(type) {
	case nil:
		return 0
	case string:
		return len(typed)
	case []byte:
		return len(typed)
	default:
		return len(fmt.Sprint(value))
	}
}

func validateAny(value any) error {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			if isDangerousKey(key) {
				return ErrProtoKey
			}
			if err := validateAny(child); err != nil {
				return err
			}
		}
		return nil
	case []any:
		for _, child := range typed {
			if err := validateAny(child); err != nil {
				return err
			}
		}
		return nil
	}

	rv := reflect.ValueOf(value)
	if !rv.IsValid() {
		return nil
	}
	switch rv.Kind() {
	case reflect.Map:
		iter := rv.MapRange()
		for iter.Next() {
			if iter.Key().Kind() == reflect.String && isDangerousKey(iter.Key().String()) {
				return ErrProtoKey
			}
			if err := validateAny(iter.Value().Interface()); err != nil {
				return err
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < rv.Len(); i++ {
			if err := validateAny(rv.Index(i).Interface()); err != nil {
				return err
			}
		}
	case reflect.Pointer, reflect.Interface:
		if !rv.IsNil() {
			return validateAny(rv.Elem().Interface())
		}
	}
	return nil
}

func cloneAny(value any) (any, error) {
	cloned := cloneReflect(reflect.ValueOf(value))
	if !cloned.IsValid() {
		return nil, nil
	}
	return cloned.Interface(), nil
}

func cloneReflect(rv reflect.Value) reflect.Value {
	if !rv.IsValid() {
		return reflect.Value{}
	}
	switch rv.Kind() {
	case reflect.Interface:
		if rv.IsNil() {
			return reflect.Zero(rv.Type())
		}
		return cloneReflect(rv.Elem())
	case reflect.Pointer:
		if rv.IsNil() {
			return reflect.Zero(rv.Type())
		}
		out := reflect.New(rv.Type().Elem())
		out.Elem().Set(cloneReflect(rv.Elem()))
		return out
	case reflect.Map:
		if rv.IsNil() {
			return reflect.Zero(rv.Type())
		}
		out := reflect.MakeMapWithSize(rv.Type(), rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			out.SetMapIndex(iter.Key(), cloneReflect(iter.Value()))
		}
		return out
	case reflect.Slice:
		if rv.IsNil() {
			return reflect.Zero(rv.Type())
		}
		out := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
		for i := 0; i < rv.Len(); i++ {
			out.Index(i).Set(cloneReflect(rv.Index(i)))
		}
		return out
	case reflect.Array:
		out := reflect.New(rv.Type()).Elem()
		for i := 0; i < rv.Len(); i++ {
			out.Index(i).Set(cloneReflect(rv.Index(i)))
		}
		return out
	case reflect.Struct:
		out := reflect.New(rv.Type()).Elem()
		out.Set(rv)
		for i := 0; i < rv.NumField(); i++ {
			if out.Field(i).CanSet() && rv.Type().Field(i).PkgPath == "" {
				out.Field(i).Set(cloneReflect(rv.Field(i)))
			}
		}
		return out
	default:
		return rv
	}
}

func setPath(root map[string]any, segments []string, value any) error {
	if len(segments) == 0 {
		return ErrInvalidPath
	}
	updated, err := setValue(root, segments, value)
	if err != nil {
		return err
	}
	if _, ok := updated.(map[string]any); !ok {
		return ErrInvalidPath
	}
	return nil
}

func setValue(node any, segments []string, value any) (any, error) {
	if len(segments) == 0 {
		return value, nil
	}
	segment := segments[0]
	switch typed := node.(type) {
	case map[string]any:
		if typed == nil {
			typed = make(map[string]any)
		}
		child, exists := typed[segment]
		if !exists && len(segments) > 1 {
			child = map[string]any{}
		}
		updated, err := setValue(child, segments[1:], value)
		if err != nil {
			return nil, err
		}
		typed[segment] = updated
		return typed, nil
	case []any:
		index, err := strconv.Atoi(segment)
		if err != nil || index < 0 {
			return nil, ErrInvalidPath
		}
		for len(typed) <= index {
			typed = append(typed, nil)
		}
		updated, err := setValue(typed[index], segments[1:], value)
		if err != nil {
			return nil, err
		}
		typed[index] = updated
		return typed, nil
	default:
		return setValue(map[string]any{}, segments, value)
	}
}

func deletePath(root map[string]any, segments []string) {
	if len(segments) == 0 {
		return
	}
	deleteValue(root, segments)
}

func deleteValue(node any, segments []string) {
	if len(segments) == 0 {
		return
	}
	segment := segments[0]
	switch typed := node.(type) {
	case map[string]any:
		if len(segments) == 1 {
			delete(typed, segment)
			return
		}
		if child, ok := typed[segment]; ok {
			deleteValue(child, segments[1:])
		}
	case []any:
		index, err := strconv.Atoi(segment)
		if err != nil || index < 0 || index >= len(typed) {
			return
		}
		if len(segments) == 1 {
			typed[index] = nil
			return
		}
		deleteValue(typed[index], segments[1:])
	}
}

func splitKeyPath(path string) ([]string, error) {
	segments := make([]string, 0, strings.Count(path, ".")+1)
	var current strings.Builder
	closedBracket := false

	for i := 0; i < len(path); {
		switch path[i] {
		case '.':
			if current.Len() == 0 {
				if !closedBracket {
					return nil, ErrInvalidPath
				}
			} else {
				segments = append(segments, current.String())
				current.Reset()
			}
			closedBracket = false
			i++
			if i >= len(path) || path[i] == '.' {
				return nil, ErrInvalidPath
			}
		case '[':
			if current.Len() > 0 {
				segments = append(segments, current.String())
				current.Reset()
			}
			closeAt := strings.IndexByte(path[i+1:], ']')
			if closeAt < 0 {
				return nil, ErrInvalidPath
			}
			content := path[i+1 : i+1+closeAt]
			if content == "" || strings.ContainsAny(content, "[].") {
				return nil, ErrInvalidPath
			}
			segments = append(segments, content)
			closedBracket = true
			i += closeAt + 2
			if i < len(path) && path[i] != '.' && path[i] != '[' {
				return nil, ErrInvalidPath
			}
		case ']':
			return nil, ErrInvalidPath
		default:
			if closedBracket {
				return nil, ErrInvalidPath
			}
			current.WriteByte(path[i])
			i++
		}
	}
	if current.Len() > 0 {
		segments = append(segments, current.String())
	}
	if len(segments) == 0 {
		return nil, ErrInvalidPath
	}
	return segments, nil
}

var dangerousSegments = map[string]struct{}{
	"__proto__":   {},
	"constructor": {},
	"prototype":   {},
}

func isDangerousSegment(segment string) bool {
	_, ok := dangerousSegments[normalizeSegment(segment)]
	return ok
}

func isDangerousKey(key string) bool {
	if isDangerousSegment(key) {
		return true
	}
	if !strings.Contains(key, ".") && !strings.Contains(key, "[") {
		return false
	}
	segments, err := splitKeyPath(key)
	if err != nil {
		return false
	}
	for _, segment := range segments {
		if isDangerousSegment(segment) {
			return true
		}
	}
	return false
}

func normalizeSegment(segment string) string {
	var normalized strings.Builder
	normalized.Grow(len(segment))
	for _, r := range segment {
		if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) || unicode.Is(unicode.Me, r) {
			continue
		}
		if unicode.Is(unicode.Cf, r) || r == '\uFEFF' {
			continue
		}
		r = foldConfusable(r)
		r = unicode.ToLower(r)
		if mapped, ok := confusableLetters[r]; ok {
			r = mapped
		}
		normalized.WriteRune(r)
	}
	return normalized.String()
}

func foldConfusable(r rune) rune {
	switch {
	case r == '\uFF3F':
		return '_'
	case r >= '\uFF21' && r <= '\uFF3A':
		return r - '\uFF21' + 'a'
	case r >= '\uFF41' && r <= '\uFF5A':
		return r - '\uFF41' + 'a'
	case r >= '\u24B6' && r <= '\u24CF':
		return r - '\u24B6' + 'a'
	case r >= '\u24D0' && r <= '\u24E9':
		return r - '\u24D0' + 'a'
	case r >= 0x1D400 && r <= 0x1D6A3:
		switch {
		case r <= 0x1D433:
			return 'a' + (r-0x1D400)%26
		case r <= 0x1D467:
			return 'a' + (r-0x1D434)%26
		case r <= 0x1D49B:
			return 'a' + (r-0x1D468)%26
		case r <= 0x1D4CF:
			return 'a' + (r-0x1D49C)%26
		case r <= 0x1D503:
			return 'a' + (r-0x1D4D0)%26
		case r <= 0x1D537:
			return 'a' + (r-0x1D504)%26
		case r <= 0x1D56B:
			return 'a' + (r-0x1D538)%26
		case r <= 0x1D59F:
			return 'a' + (r-0x1D56C)%26
		case r <= 0x1D5D3:
			return 'a' + (r-0x1D5A0)%26
		case r <= 0x1D607:
			return 'a' + (r-0x1D5D4)%26
		case r <= 0x1D63B:
			return 'a' + (r-0x1D608)%26
		case r <= 0x1D66F:
			return 'a' + (r-0x1D63C)%26
		default:
			return 'a' + (r-0x1D670)%26
		}
	}
	return r
}

var confusableLetters = map[rune]rune{
	// Low-line lookalikes.
	'\u2017': '_',
	'\uFE33': '_',
	'\uFE4D': '_',
	'\uFE4F': '_',
	'\u204F': '_',
	'\u02CD': '_',

	// Cyrillic.
	'а': 'a', 'в': 'b', 'г': 'g', 'д': 'd', 'е': 'e', 'ё': 'e',
	'ж': 'x', 'з': 'z', 'и': 'u', 'й': 'u', 'к': 'k', 'л': 'l',
	'м': 'm', 'н': 'h', 'о': 'o', 'п': 'n', 'р': 'p', 'с': 'c',
	'т': 't', 'у': 'y', 'ф': 'f', 'х': 'x', 'ц': 'c', 'ч': 'c',
	'ш': 'w', 'щ': 'w', 'ъ': 'b', 'ы': 'b', 'ь': 'b', 'э': 'e',
	'ю': 'u', 'я': 'r', 'і': 'i', 'ї': 'i', 'ј': 'j', 'ѕ': 's',
	'ԁ': 'd', 'ԛ': 'q', 'ԝ': 'w', 'һ': 'h', 'ӏ': 'l',

	// Greek.
	'α': 'a', 'β': 'b', 'γ': 'g', 'δ': 'd', 'ε': 'e', 'ζ': 'z',
	'η': 'n', 'θ': 'o', 'ι': 'i', 'κ': 'k', 'λ': 'l', 'μ': 'm',
	'ν': 'v', 'ξ': 'x', 'ο': 'o', 'π': 'p', 'ρ': 'p', 'σ': 'o',
	'ς': 's', 'τ': 't', 'υ': 'u', 'φ': 'f', 'χ': 'x', 'ψ': 'y',
	'ω': 'w', 'ά': 'a', 'έ': 'e', 'ή': 'n', 'ί': 'i', 'ό': 'o',
	'ύ': 'u', 'ώ': 'w', 'ϊ': 'i', 'ϋ': 'u', 'ΐ': 'i', 'ΰ': 'u',

	// Latin letters with diacritics commonly used as confusables.
	'à': 'a', 'á': 'a', 'â': 'a', 'ã': 'a', 'ä': 'a', 'å': 'a',
	'ā': 'a', 'ă': 'a', 'ą': 'a', 'ǎ': 'a', 'ȧ': 'a', 'ạ': 'a',
	'ả': 'a', 'ấ': 'a', 'ầ': 'a', 'ẩ': 'a', 'ẫ': 'a', 'ậ': 'a',
	'ắ': 'a', 'ằ': 'a', 'ẳ': 'a', 'ẵ': 'a', 'ặ': 'a',
	'ç': 'c', 'ć': 'c', 'ĉ': 'c', 'ċ': 'c', 'č': 'c',
	'è': 'e', 'é': 'e', 'ê': 'e', 'ë': 'e', 'ē': 'e', 'ĕ': 'e',
	'ė': 'e', 'ę': 'e', 'ě': 'e', 'ẹ': 'e', 'ẻ': 'e', 'ẽ': 'e',
	'ế': 'e', 'ề': 'e', 'ể': 'e', 'ễ': 'e', 'ệ': 'e',
	'ì': 'i', 'í': 'i', 'î': 'i', 'ï': 'i', 'ĩ': 'i', 'ī': 'i',
	'ĭ': 'i', 'į': 'i', 'ı': 'i', 'ǐ': 'i', 'ị': 'i', 'ỉ': 'i',
	'ñ': 'n', 'ń': 'n', 'ņ': 'n', 'ň': 'n', 'ŉ': 'n', 'ŋ': 'n',
	'ṅ': 'n', 'ṇ': 'n', 'ṉ': 'n',
	'ò': 'o', 'ó': 'o', 'ô': 'o', 'õ': 'o', 'ö': 'o', 'ø': 'o',
	'ō': 'o', 'ŏ': 'o', 'ő': 'o', 'ơ': 'o', 'ǒ': 'o', 'ǫ': 'o',
	'ọ': 'o', 'ỏ': 'o', 'ố': 'o', 'ồ': 'o', 'ổ': 'o', 'ỗ': 'o',
	'ộ': 'o', 'ớ': 'o', 'ờ': 'o', 'ở': 'o', 'ỡ': 'o', 'ợ': 'o',
	'ŕ': 'r', 'ŗ': 'r', 'ř': 'r', 'ṙ': 'r', 'ṛ': 'r', 'ṟ': 'r',
	'ś': 's', 'ŝ': 's', 'ş': 's', 'š': 's', 'ș': 's', 'ṣ': 's',
	'ṡ': 's', 'ſ': 's',
	'ţ': 't', 'ť': 't', 'ŧ': 't', 'ț': 't', 'ṭ': 't', 'ṫ': 't',
	'ù': 'u', 'ú': 'u', 'û': 'u', 'ü': 'u', 'ũ': 'u', 'ū': 'u',
	'ŭ': 'u', 'ů': 'u', 'ű': 'u', 'ų': 'u', 'ư': 'u', 'ǔ': 'u',
	'ụ': 'u', 'ủ': 'u', 'ứ': 'u', 'ừ': 'u', 'ử': 'u', 'ữ': 'u',
	'ự': 'u',
	'ý': 'y', 'ÿ': 'y', 'ŷ': 'y', 'ȳ': 'y', 'ỳ': 'y', 'ỵ': 'y',
	'ỷ': 'y', 'ỹ': 'y',
}

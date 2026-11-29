package task

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// MaxClosureDepth is the hard depth ceiling for one closure walk.
const MaxClosureDepth = 8

var (
	// ErrEmptyName is returned when a descriptor carries no name.
	ErrEmptyName = errors.New("empty type name")
	// ErrBadKind is returned for an unsupported descriptor kind.
	ErrBadKind = errors.New("unsupported kind")
	// ErrDuplicate is returned when a name is already registered.
	ErrDuplicate = errors.New("duplicate type")
	// ErrFrozen is returned when a write arrives after freezing.
	ErrFrozen = errors.New("registry frozen")
	// ErrMaxTypes is returned when the registry limit is reached.
	ErrMaxTypes = errors.New("type limit exceeded")
	// ErrUnregistered is returned when the root of a request is unknown.
	ErrUnregistered = errors.New("type not registered")
	// ErrMissingType is returned when a closure references an unknown type.
	ErrMissingType = errors.New("missing type in closure")
	// ErrDepthExceeded is returned when a closure walk goes too deep.
	ErrDepthExceeded = errors.New("closure depth exceeded")
	// ErrBudgetExceeded is returned when a stream budget is exceeded.
	ErrBudgetExceeded = errors.New("budget exceeded")
	// ErrBadState is returned when a snapshot cannot be restored.
	ErrBadState = errors.New("bad registry state")
)

// Kind is the shape of a registered descriptor.
type Kind int

const (
	// KindStruct is a struct type.
	KindStruct Kind = iota + 1
	// KindPointer wraps one element type.
	KindPointer
	// KindSlice wraps one element type.
	KindSlice
	// KindMap wraps key and value types.
	KindMap
	// KindInterface is an interface type.
	KindInterface
)

// String returns the textual name of the kind.
func (k Kind) String() string {
	switch k {
	case KindStruct:
		return "struct"
	case KindPointer:
		return "pointer"
	case KindSlice:
		return "slice"
	case KindMap:
		return "map"
	case KindInterface:
		return "interface"
	default:
		return "unknown"
	}
}

// TypeDescriptor is one admitted decodable type.
type TypeDescriptor struct {
	Name    string
	Package string
	Alias   string
	Kind    Kind
	Fields  []string
	Wraps   []string
}

// Key returns the canonical registry key of a descriptor.
func (td TypeDescriptor) Key() string {
	return canonicalKey(td.Package, td.Name)
}

// canonicalKey folds package aliases and case-only differences so that the
// same logical type always maps to one registry record.
func canonicalKey(pkg, name string) string {
	return strings.ToLower(strings.TrimSpace(pkg)) + "/" + strings.ToLower(strings.TrimSpace(name))
}

// canonicalHandle normalizes a lookup or graph reference: graph edges and
// lookups are matched case-insensitively, without a package qualifier.
func canonicalHandle(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func validKind(k Kind) bool {
	switch k {
	case KindStruct, KindPointer, KindSlice, KindMap, KindInterface:
		return true
	default:
		return false
	}
}

func cloneStrings(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneDescriptor(td TypeDescriptor) TypeDescriptor {
	td.Fields = cloneStrings(td.Fields)
	td.Wraps = cloneStrings(td.Wraps)
	return td
}

// lookupHandles returns every handle that must resolve to a descriptor:
// its bare name, its package-qualified canonical key and any alias, with
// duplicates removed.
func lookupHandles(td TypeDescriptor) []string {
	seen := map[string]bool{}
	handles := make([]string, 0, 4)
	add := func(handle string) {
		if handle == "" || seen[handle] {
			return
		}
		seen[handle] = true
		handles = append(handles, handle)
	}
	add(canonicalHandle(td.Name))
	add(canonicalKey("", td.Name))
	add(td.Key())
	add(canonicalHandle(td.Alias))
	return handles
}

// Registry is the frozen view of the registry.
type Registry struct {
	Names   []string
	Count   int
	Frozen  bool
	Version int
}

// Budget is the per-stream admission budget.
type Budget struct {
	MaxDepth     int
	MaxInstances int
	MaxTypes     int
}

// Verdict is the admission decision for one root.
type Verdict struct {
	Allowed bool
	Missing string
	Depth   int
	Reasons []string
}

// RegistryState is the restorable snapshot of a DecoderRegistry.
type RegistryState struct {
	MaxTypes int
	Frozen   bool
	Version  int
	Names    []string
	// descriptors keeps the full whitelist so Restore can reconstruct the
	// exact view, including fields, wrappers, aliases and kinds.
	descriptors []TypeDescriptor
}

// Option configures a DecoderRegistry.
type Option func(*registryOptions)

type registryOptions struct {
	maxTypes int
}

// WithMaxTypes caps the number of registered descriptors.
func WithMaxTypes(n int) Option {
	return func(o *registryOptions) {
		o.maxTypes = n
	}
}

// registryState is the swappable internal view. Every mutation replaces the
// whole pointer while holding the mutex, so readers either see the complete
// old view or the complete new view, never a half-built table.
type registryState struct {
	descriptors map[string]TypeDescriptor
	index       map[string]string
	frozen      bool
	version     int
	maxTypes    int
}

// DecoderRegistry keeps the whitelist and its frozen view.
type DecoderRegistry struct {
	mu sync.RWMutex
	st *registryState
}

// NewDecoderRegistry builds a DecoderRegistry with the supplied options.
func NewDecoderRegistry(opts ...Option) *DecoderRegistry {
	cfg := registryOptions{}
	for _, opt := range opts {
		opt(&cfg)
	}
	return &DecoderRegistry{
		st: &registryState{
			descriptors: map[string]TypeDescriptor{},
			index:       map[string]string{},
			maxTypes:    cfg.maxTypes,
		},
	}
}

// Register adds one descriptor to the whitelist.
func (r *DecoderRegistry) Register(td TypeDescriptor) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.st.frozen {
		return ErrFrozen
	}
	if strings.TrimSpace(td.Name) == "" {
		return ErrEmptyName
	}
	if !validKind(td.Kind) {
		return ErrBadKind
	}

	key := td.Key()
	if _, exists := r.st.descriptors[key]; exists {
		return ErrDuplicate
	}

	handles := lookupHandles(td)
	for _, handle := range handles {
		if _, taken := r.st.index[handle]; taken {
			return ErrDuplicate
		}
	}

	if r.st.maxTypes > 0 && len(r.st.descriptors) >= r.st.maxTypes {
		return ErrMaxTypes
	}

	next := r.cloneStateLocked()
	stored := cloneDescriptor(td)
	next.descriptors[key] = stored
	for _, handle := range handles {
		next.index[handle] = key
	}
	next.version++
	r.st = next
	return nil
}

// cloneStateLocked produces an independent copy of the current state so that
// the swap only becomes visible once the new view is fully assembled.
func (r *DecoderRegistry) cloneStateLocked() *registryState {
	next := &registryState{
		descriptors: make(map[string]TypeDescriptor, len(r.st.descriptors)),
		index:       make(map[string]string, len(r.st.index)),
		frozen:      r.st.frozen,
		version:     r.st.version,
		maxTypes:    r.st.maxTypes,
	}
	for key, td := range r.st.descriptors {
		next.descriptors[key] = cloneDescriptor(td)
	}
	for handle, key := range r.st.index {
		next.index[handle] = key
	}
	return next
}

// Freeze switches the registry to its read-only view.
func (r *DecoderRegistry) Freeze() (Registry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.st.frozen {
		next := r.cloneStateLocked()
		next.frozen = true
		next.version++
		r.st = next
	}

	names := r.sortedNamesLocked()
	return Registry{
		Names:   names,
		Count:   len(names),
		Frozen:  r.st.frozen,
		Version: r.st.version,
	}, nil
}

func (r *DecoderRegistry) sortedNamesLocked() []string {
	names := make([]string, 0, len(r.st.descriptors))
	for _, td := range r.st.descriptors {
		names = append(names, td.Name)
	}
	sort.Strings(names)
	return names
}

// Lookup finds a descriptor by name or canonical key.
func (r *DecoderRegistry) Lookup(name string) (TypeDescriptor, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	key, ok := r.st.index[canonicalHandle(name)]
	if !ok {
		return TypeDescriptor{}, false
	}
	td, ok := r.st.descriptors[key]
	if !ok {
		return TypeDescriptor{}, false
	}
	return cloneDescriptor(td), true
}

// Closure walks the reachable descriptors of a root.
func (r *DecoderRegistry) Closure(root string, depth int) ([]TypeDescriptor, error) {
	out, _, err := r.closure(root, depth)
	return out, err
}

func (r *DecoderRegistry) closure(root string, depth int) ([]TypeDescriptor, int, error) {
	if depth < 0 || depth > MaxClosureDepth {
		return nil, 0, ErrDepthExceeded
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	rootKey, ok := r.st.index[canonicalHandle(root)]
	if !ok {
		return nil, 0, fmt.Errorf("%w: %s", ErrMissingType, root)
	}

	type frame struct {
		key   string
		level int
	}

	queue := []frame{{key: rootKey, level: 0}}
	visited := map[string]bool{rootKey: true}
	out := make([]TypeDescriptor, 0)
	maxLevel := 0

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]

		td, ok := r.st.descriptors[cur.key]
		if !ok {
			return nil, 0, fmt.Errorf("%w: %s", ErrMissingType, cur.key)
		}
		out = append(out, cloneDescriptor(td))
		if cur.level > maxLevel {
			maxLevel = cur.level
		}
		if cur.level == depth {
			continue
		}

		edges := make([]string, 0, len(td.Wraps)+len(td.Fields))
		edges = append(edges, td.Wraps...)
		edges = append(edges, td.Fields...)
		for _, edge := range edges {
			nextKey, ok := r.st.index[canonicalHandle(edge)]
			if !ok {
				return nil, 0, fmt.Errorf("%w: %s", ErrMissingType, edge)
			}
			if visited[nextKey] {
				continue
			}
			visited[nextKey] = true
			queue = append(queue, frame{key: nextKey, level: cur.level + 1})
		}
	}

	return out, maxLevel, nil
}

// Admit decides whether a root may be decoded under a budget.
func (r *DecoderRegistry) Admit(name string, budget Budget) (Verdict, error) {
	r.mu.RLock()
	if _, ok := r.st.index[canonicalHandle(name)]; !ok {
		r.mu.RUnlock()
		return Verdict{Allowed: false, Missing: name, Reasons: []string{"root type is not registered: " + name}}, ErrUnregistered
	}
	totalTypes := len(r.st.descriptors)
	r.mu.RUnlock()

	closure, actualDepth, err := r.closure(name, MaxClosureDepth)
	if err != nil {
		return Verdict{Allowed: false, Missing: name, Reasons: []string{err.Error()}}, err
	}

	reasons := make([]string, 0, 3)
	if budget.MaxTypes > 0 && totalTypes > budget.MaxTypes {
		reasons = append(reasons, fmt.Sprintf("registered types %d exceed budget %d", totalTypes, budget.MaxTypes))
	}
	if budget.MaxInstances > 0 && len(closure) > budget.MaxInstances {
		reasons = append(reasons, fmt.Sprintf("closure size %d exceeds instance budget %d", len(closure), budget.MaxInstances))
	}
	if budget.MaxDepth > 0 && actualDepth > budget.MaxDepth {
		reasons = append(reasons, fmt.Sprintf("closure depth %d exceeds depth budget %d", actualDepth, budget.MaxDepth))
	}
	if len(reasons) > 0 {
		return Verdict{Allowed: false, Depth: actualDepth, Reasons: reasons}, ErrBudgetExceeded
	}
	return Verdict{Allowed: true, Depth: actualDepth, Reasons: nil}, nil
}

// Snapshot copies the registry state for later restoration.
func (r *DecoderRegistry) Snapshot() (RegistryState, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	descriptors := make([]TypeDescriptor, 0, len(r.st.descriptors))
	for _, td := range r.st.descriptors {
		descriptors = append(descriptors, cloneDescriptor(td))
	}
	sort.Slice(descriptors, func(i, j int) bool {
		return descriptors[i].Name < descriptors[j].Name
	})
	names := make([]string, len(descriptors))
	for i, td := range descriptors {
		names[i] = td.Name
	}

	return RegistryState{
		MaxTypes:    r.st.maxTypes,
		Frozen:      r.st.frozen,
		Version:     r.st.version,
		Names:       names,
		descriptors: descriptors,
	}, nil
}

// Restore replaces the registry state with a snapshot.
func (r *DecoderRegistry) Restore(s RegistryState) error {
	if s.MaxTypes <= 0 || s.Version < 0 {
		return ErrBadState
	}

	descriptors := s.descriptors
	if len(descriptors) == 0 && len(s.Names) > 0 {
		descriptors = make([]TypeDescriptor, len(s.Names))
		for i, name := range s.Names {
			descriptors[i] = TypeDescriptor{Name: name, Kind: KindStruct}
		}
	}

	next := &registryState{
		descriptors: map[string]TypeDescriptor{},
		index:       map[string]string{},
		frozen:      s.Frozen,
		version:     s.Version,
		maxTypes:    s.MaxTypes,
	}

	for _, td := range descriptors {
		if strings.TrimSpace(td.Name) == "" || !validKind(td.Kind) {
			return ErrBadState
		}
		key := td.Key()
		if _, exists := next.descriptors[key]; exists {
			return ErrBadState
		}
		handles := lookupHandles(td)
		for _, handle := range handles {
			if existing, taken := next.index[handle]; taken && existing != key {
				return ErrBadState
			}
			next.index[handle] = key
		}
		next.descriptors[key] = cloneDescriptor(td)
	}

	if next.maxTypes > 0 && len(next.descriptors) > next.maxTypes {
		return ErrBadState
	}

	r.mu.Lock()
	r.st = next
	r.mu.Unlock()
	return nil
}

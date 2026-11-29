package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every entry point that still lacks behaviour.
var errNotImplemented = errors.New("not implemented")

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
func (k Kind) String() string { return "" }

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
func (td TypeDescriptor) Key() string { return "" }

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
}

// Option configures a DecoderRegistry.
type Option func(*registryOptions)

type registryOptions struct {
	maxTypes int
}

// WithMaxTypes caps the number of registered descriptors.
func WithMaxTypes(n int) Option { return func(o *registryOptions) {} }

// DecoderRegistry keeps the whitelist and its frozen view.
type DecoderRegistry struct {
	mu  sync.RWMutex
	cfg registryOptions
}

// NewDecoderRegistry builds a DecoderRegistry with the supplied options.
func NewDecoderRegistry(opts ...Option) *DecoderRegistry { return &DecoderRegistry{} }

// Register adds one descriptor to the whitelist.
func (r *DecoderRegistry) Register(td TypeDescriptor) error { return errNotImplemented }

// Freeze switches the registry to its read-only view.
func (r *DecoderRegistry) Freeze() (Registry, error) { return Registry{}, errNotImplemented }

// Lookup finds a descriptor by name or canonical key.
func (r *DecoderRegistry) Lookup(name string) (TypeDescriptor, bool) {
	return TypeDescriptor{}, false
}

// Closure walks the reachable descriptors of a root.
func (r *DecoderRegistry) Closure(root string, depth int) ([]TypeDescriptor, error) {
	return nil, errNotImplemented
}

// Admit decides whether a root may be decoded under a budget.
func (r *DecoderRegistry) Admit(name string, budget Budget) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// Snapshot copies the registry state for later restoration.
func (r *DecoderRegistry) Snapshot() (RegistryState, error) {
	return RegistryState{}, errNotImplemented
}

// Restore replaces the registry state with a snapshot.
func (r *DecoderRegistry) Restore(s RegistryState) error { return errNotImplemented }

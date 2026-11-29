package task

import (
	"errors"
	"io"
	"sync"
)

// errNotImplemented marks every entry point that still lacks behaviour.
var errNotImplemented = errors.New("not implemented")

// MaxScanBytes is the hard ceiling for the scanned document prefix.
const MaxScanBytes = 64 << 10

// Doctype flag bits.
const (
	// FlagExternal marks a document with an external subset.
	FlagExternal uint8 = 1 << 0
	// FlagParam marks a document that declares parameter entities.
	FlagParam uint8 = 1 << 1
	// FlagOverflow marks a document that crossed an entity budget.
	FlagOverflow uint8 = 1 << 2
)

var (
	// ErrNoDoctype is returned when a document has no doctype.
	ErrNoDoctype = errors.New("no doctype")
	// ErrBadDoctype is returned when the doctype is malformed.
	ErrBadDoctype = errors.New("malformed doctype")
	// ErrTooLong is returned when the scanned prefix exceeds the ceiling.
	ErrTooLong = errors.New("document prefix too long")
	// ErrBadMax is returned when an entity budget is not positive.
	ErrBadMax = errors.New("bad entity budget")
	// ErrEntityBudget is returned when declarations exceed the budget.
	ErrEntityBudget = errors.New("entity budget exceeded")
	// ErrBadState is returned when a snapshot cannot be restored.
	ErrBadState = errors.New("bad gate state")
)

// Level is the doctype conclusion of one document.
type Level int

const (
	// LevelNone means the document carries no doctype.
	LevelNone Level = iota + 1
	// LevelInternal means only an internal subset is present.
	LevelInternal
	// LevelExternal means an external subset is referenced.
	LevelExternal
	// LevelParam means parameter entities are declared.
	LevelParam
	// LevelReject means the policy rejects the document.
	LevelReject
)

// String returns the textual name of the level.
func (l Level) String() string { return "" }

// Doctype is the scanned document type declaration.
type Doctype struct {
	Present        bool
	Name           string
	PublicID       string
	SystemID       string
	Entities       int
	ParamEntities  int
	Depth          int
	Flags          uint8
	Offset         int
	OverflowOffset int
	Excerpt        string
}

// Digest returns the stable fingerprint of a declaration.
func (d Doctype) Digest() string { return "" }

// Policy is the entity policy applied to one declaration.
type Policy struct {
	AllowInternalSubset bool
	AllowExternalSubset bool
	AllowParamEntities  bool
	MaxEntities         int
	MaxDepth            int
}

// Reason is one rejection cause with its byte offset.
type Reason struct {
	Code   string
	Offset int
}

// Verdict is the decision for one declaration.
type Verdict struct {
	Allowed bool
	Level   Level
	Reasons []Reason
	Digest  string
}

// AuditState is the restorable snapshot of an EntityGate.
type AuditState struct {
	ExternalAllowed bool
	Docs            int
	Rejects         int
	Entities        int
	Digests         []string
}

// Option configures an EntityGate.
type Option func(*gateOptions)

type gateOptions struct {
	allowExternal bool
}

// WithExternalEntities toggles whether external subsets may be fetched.
func WithExternalEntities(allow bool) Option { return func(o *gateOptions) {} }

// EntityGate keeps the per-digest decisions and their counters.
type EntityGate struct {
	mu  sync.Mutex
	cfg gateOptions
}

// NewEntityGate builds an EntityGate with the supplied options.
func NewEntityGate(opts ...Option) *EntityGate { return &EntityGate{} }

// Scan reads the document prefix and extracts its doctype.
func Scan(r io.Reader) (Doctype, error) { return Doctype{}, errNotImplemented }

// Decide applies a policy to a declaration.
func (g *EntityGate) Decide(d Doctype, pol Policy) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// EntityBudget clamps a declaration to the supplied entity ceiling.
func (g *EntityGate) EntityBudget(d Doctype, max int) (Doctype, error) {
	return Doctype{}, errNotImplemented
}

// Rewrite produces the sanitised doctype bytes.
func (g *EntityGate) Rewrite(d Doctype) ([]byte, error) { return nil, errNotImplemented }

// Explain lists the reasons attached to one declaration.
func (g *EntityGate) Explain(d Doctype) ([]Reason, error) { return nil, errNotImplemented }

// Snapshot copies the gate state for later restoration.
func (g *EntityGate) Snapshot() (AuditState, error) { return AuditState{}, errNotImplemented }

// Restore replaces the gate state with a snapshot.
func (g *EntityGate) Restore(s AuditState) error { return errNotImplemented }

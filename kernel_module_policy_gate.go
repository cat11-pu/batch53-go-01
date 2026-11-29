package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrEmptyName      = errors.New("empty module name")
	ErrBadPath        = errors.New("module path must be absolute")
	ErrEmptyPolicy    = errors.New("policy has no entries")
	ErrPolicyTooLarge = errors.New("policy entry limit reached")
	ErrDuplicateEntry = errors.New("duplicate policy entry")
	ErrTooManyPending = errors.New("pending request limit reached")
	ErrDuplicateName  = errors.New("module already requested or loaded")
	ErrNotDeclared    = errors.New("load request not declared")
	ErrDenied         = errors.New("module denied by policy")
	ErrDependencyGap  = errors.New("dependency unavailable")
	ErrDependencyLoop = errors.New("dependency cycle")
	ErrUnknownModule  = errors.New("unknown module")
	ErrAlreadyLoaded  = errors.New("module already loaded")
	ErrInUse          = errors.New("module still referenced")
	ErrInvalidRefs    = errors.New("invalid reference count")
	ErrStateInvalid   = errors.New("gate state invalid")
)

// Reason codes reported by Explain and by Decision.
const (
	ReasonAllow    = "allow"
	ReasonDeny     = "deny"
	ReasonUnlisted = "unlisted"
)

// Config bounds the policy table and the pending queue.
type Config struct {
	MaxEntries int
	MaxPending int
}

// PolicyEntry is one row of the kernel module load policy.
type PolicyEntry struct {
	Name  string
	Path  string
	Allow bool
	Note  string
}

// LoadRequest is a load request accepted by the gate.
type LoadRequest struct {
	Name string
	Path string
	Deps []string
	Seq  uint64
}

// Reason explains one admission conclusion.
type Reason struct {
	Code    string
	Matched int
	Detail  string
}

// Decision is the outcome of an admission.
type Decision struct {
	Allowed bool
	Version uint64
	Order   []string
	Reason  Reason
}

// LoadedModule records one loaded module and its reference count.
type LoadedModule struct {
	Name string
	Refs int
}

// GateState is the portable form of the gate.
type GateState struct {
	Version uint64
	Entries []PolicyEntry
	Pending []LoadRequest
	Loaded  []LoadedModule
}

// Gate enforces the kernel module load policy.
type Gate struct {
	cfg Config
}

// NewGate creates a gate with the given bounds.
func NewGate(cfg Config) *Gate { return &Gate{cfg: cfg} }

// Version reports the active policy revision.
func (g *Gate) Version() uint64 { return 0 }

// Policy replaces the policy table and reports the resulting revision.
func (g *Gate) Policy(entries []PolicyEntry) (uint64, error) { return 0, errNotImplemented }

// Request validates and records a pending load request.
func (g *Gate) Request(name, path string, deps []string) (LoadRequest, error) {
	return LoadRequest{}, errNotImplemented
}

// Admit evaluates one recorded request against the active policy.
func (g *Gate) Admit(r LoadRequest) (Decision, error) { return Decision{}, errNotImplemented }

// MarkLoaded records a module as loaded with an initial reference count.
func (g *Gate) MarkLoaded(name string, refs int) error { return errNotImplemented }

// Unload removes a loaded module whose reference count reached zero.
func (g *Gate) Unload(name string, at time.Time) error { return errNotImplemented }

// Pending lists recorded requests that are not loaded yet.
func (g *Gate) Pending() []LoadRequest { return nil }

// Explain reports how a module name would be judged right now.
func (g *Gate) Explain(name string) Reason { return Reason{} }

// Loaded reports the reference count of a loaded module.
func (g *Gate) Loaded(name string) (int, bool) { return 0, false }

// Snapshot returns a portable copy of the gate state.
func (g *Gate) Snapshot() (GateState, error) { return GateState{}, errNotImplemented }

// Restore replaces the gate state with a snapshot.
func (g *Gate) Restore(s GateState) error { return errNotImplemented }

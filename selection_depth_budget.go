// Package task measures the selection set of a GraphQL document: fragment
// expansion, alias charging and admission against depth and field budgets.
package task

import "errors"

// errNotImplemented marks behaviour that still has to be written.
var errNotImplemented = errors.New("not implemented")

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

// Operation is one parsed query document.
type Operation struct {
	Doc  string
	Name string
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

// Parse validates one document, builds its selection tree and caches it.
func Parse(doc string) (Operation, error) { return Operation{}, errNotImplemented }

// Expand resolves every fragment spread and returns the expanded operation.
func Expand(op Operation) (Operation, error) { return Operation{}, errNotImplemented }

// Depth reports the maximum selection depth after expansion.
func Depth(op Operation) (int, error) { return 0, errNotImplemented }

// Charge computes the expanded cost of one operation.
func Charge(op Operation, b Budget) (Cost, error) { return Cost{}, errNotImplemented }

// Admit decides whether one operation stays inside its budget.
func Admit(op Operation, b Budget) (Verdict, error) { return Verdict{}, errNotImplemented }

// Explain renders the expanded cost of one operation.
func Explain(op Operation) (string, error) { return "", errNotImplemented }

// Snapshot serialises the document cache and the default depth limit.
func Snapshot() (DocState, error) { return DocState{}, errNotImplemented }

// Restore replaces the document cache and the default limit, all or nothing.
func Restore(st DocState) error { return errNotImplemented }

// WithMaxDepth sets the process-wide default depth limit.
func WithMaxDepth(n int) Option { return func(o *options) {} }

// Configure applies defaults and clears the document cache.
func Configure(opts ...Option) error { return errNotImplemented }

// Reset clears the document cache and restores the default limits.
func Reset() {}

// CacheLen reports how many documents are cached.
func CacheLen() int { return 0 }

package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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
}

// AnchorGraph is the scanned document plus its anchor table.
type AnchorGraph struct {
	Root    *Node
	Anchors map[string]*Node
	Aliases []string
	Docs    int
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

// Guard admits documents before they reach the decoder.
type Guard struct {
	budget Budget
}

// Scan parses a YAML subset and records anchors and aliases.
func Scan(src []byte) (AnchorGraph, error) { return AnchorGraph{}, errNotImplemented }

// Analyze measures nodes, aliases, depth and multiplier.
func Analyze(a AnchorGraph) (Cost, error) { return Cost{}, errNotImplemented }

// Expand materialises every alias within the given budget.
func Expand(a AnchorGraph, b Budget) (AnchorGraph, error) { return AnchorGraph{}, errNotImplemented }

// Admit reports whether the document fits the budget.
func Admit(a AnchorGraph, b Budget) (Verdict, error) { return Verdict{}, errNotImplemented }

// DefaultBudget returns the limits used when none are given.
func DefaultBudget() Budget { return Budget{} }

// WithMaxNodes sets the node budget.
func WithMaxNodes(n int) Option { return func(*Budget) {} }

// WithMaxDepth sets the nesting depth budget.
func WithMaxDepth(n int) Option { return func(*Budget) {} }

// WithMaxMultiplier sets the alias multiplier budget.
func WithMaxMultiplier(n int) Option { return func(*Budget) {} }

// NewGuard builds a Guard with the given budget.
func NewGuard(b Budget, opts ...Option) *Guard { return &Guard{budget: b} }

// Decode admits a document and unmarshals it into dst.
func (g *Guard) Decode(src []byte, dst any) error { return errNotImplemented }

// Snapshot captures the digest cache and counters.
func (g *Guard) Snapshot() (DocCacheState, error) { return DocCacheState{}, errNotImplemented }

// Restore loads a previously captured cache state.
func (g *Guard) Restore(st DocCacheState) error { return errNotImplemented }

// Cached reports how many distinct digests are known.
func (g *Guard) Cached() int { return 0 }

// Decoded reports how many documents were decoded.
func (g *Guard) Decoded() int { return 0 }

// Rejected reports how many documents were refused.
func (g *Guard) Rejected() int { return 0 }

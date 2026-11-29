package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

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

func (g *Guard) ParseKey(path string) (KeyPath, error) {
	return KeyPath{}, errNotImplemented
}

func (g *Guard) DeepMerge(dst, src map[string]any) (map[string]any, error) {
	return nil, errNotImplemented
}

func (g *Guard) Check(path KeyPath) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

func (g *Guard) Clone(v any) (any, error) {
	return nil, errNotImplemented
}

func (g *Guard) Diff(a, b map[string]any) (Patch, error) {
	return Patch{}, errNotImplemented
}

func (g *Guard) Snapshot() (MergeState, error) {
	return MergeState{}, errNotImplemented
}

func (g *Guard) Restore(s MergeState) error {
	return errNotImplemented
}

func (g *Guard) Apply(p Patch, dst map[string]any) (map[string]any, error) {
	return nil, errNotImplemented
}

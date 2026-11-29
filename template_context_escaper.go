package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrDepthExceeded   = errors.New("template depth exceeded")
	ErrBytesExceeded   = errors.New("template bytes exceeded")
	ErrUnclosedAction  = errors.New("unclosed action")
	ErrUnknownKey      = errors.New("unknown template key")
	ErrUnsafeScheme    = errors.New("unsafe url scheme")
	ErrContextMismatch = errors.New("context mismatch")
)

type Kind int

const (
	KindText Kind = iota
	KindTag
	KindAttr
	KindAttrURL
	KindScript
	KindEscaped
)

const defaultMaxDepth = 8

type TemplateAction struct {
	Index int
	Kind  Kind
	Raw   string
	Body  string
	Key   string
}

type CompileState struct {
	Depth int
	Bytes int
	Nodes []TemplateAction
}

type Verdict struct {
	OK    bool
	Code  string
	Count int
}

type Option func(*Escaper)

type Escaper struct {
	maxDepth int
	mu       sync.Mutex
	state    CompileState
	cache    map[string]CompileState
}

func NewEscaper(opts ...Option) *Escaper {
	e := &Escaper{maxDepth: defaultMaxDepth, cache: make(map[string]CompileState)}
	for _, opt := range opts {
		if opt != nil {
			opt(e)
		}
	}
	return e
}

func WithMaxDepth(n int) Option {
	return func(e *Escaper) {
		e.maxDepth = n
	}
}

func (e *Escaper) Parse(src string) ([]TemplateAction, error) {
	return nil, errNotImplemented
}

func (e *Escaper) Context(acts []TemplateAction) ([]TemplateAction, error) {
	return nil, errNotImplemented
}

func (e *Escaper) Escape(a TemplateAction, ctx Kind) (TemplateAction, error) {
	return TemplateAction{}, errNotImplemented
}

func (e *Escaper) Audit(acts []TemplateAction) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

func (e *Escaper) Render(acts []TemplateAction, data map[string]any) (string, error) {
	return "", errNotImplemented
}

func (e *Escaper) Snapshot() (CompileState, error) {
	return CompileState{}, errNotImplemented
}

func (e *Escaper) Restore(s CompileState) error {
	return errNotImplemented
}

func (e *Escaper) Compile(key, src string) ([]TemplateAction, error) {
	return nil, errNotImplemented
}

func (e *Escaper) Cached(key string) (CompileState, bool) {
	return CompileState{}, false
}

func (e *Escaper) KindString(k Kind) string {
	return ""
}

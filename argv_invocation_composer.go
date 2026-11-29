package task

import (
	"context"
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidInput = errors.New("invalid input")
	ErrTooManyArgs  = errors.New("too many arguments")
	ErrArgTooLong   = errors.New("argument too long")
	ErrDenied       = errors.New("invocation denied")
	ErrGateClosed   = errors.New("concurrency gate closed")
	ErrStateCorrupt = errors.New("run state corrupt")
)

const defaultMaxArgs = 32

type Invocation struct {
	Bin  string
	Args []string
	Env  []string
	Key  string
}

type Policy struct {
	AllowBins   []string
	AllowArgs   map[string][]string
	MaxArgs     int
	MaxArgBytes int
	MaxRunning  int
}

type Verdict struct {
	OK     bool
	Code   string
	Detail string
}

type Result struct {
	Key      string
	ExitCode int
	Stdout   string
	Started  bool
}

type RunState struct {
	Ready   int
	Running int
	Denied  int
	Done    map[string]Result
}

type Option func(*Composer)

type Composer struct {
	pol Policy
	mu  sync.Mutex
	st  RunState
}

func NewComposer(pol Policy, opts ...Option) *Composer {
	c := &Composer{pol: pol, st: RunState{Done: make(map[string]Result)}}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

func WithMaxArgs(n int) Option {
	return func(c *Composer) {
		c.pol.MaxArgs = n
	}
}

func (c *Composer) Compose(bin string, args []string) (Invocation, error) {
	return Invocation{}, errNotImplemented
}

func (c *Composer) Validate(inv Invocation, pol Policy) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

func (c *Composer) Argv(inv Invocation) ([]string, error) {
	return nil, errNotImplemented
}

func (c *Composer) Env(inv Invocation, allow []string) ([]string, error) {
	return nil, errNotImplemented
}

func (c *Composer) Run(ctx context.Context, inv Invocation) (Result, error) {
	return Result{}, errNotImplemented
}

func (c *Composer) Snapshot() (RunState, error) {
	return RunState{}, errNotImplemented
}

func (c *Composer) Restore(s RunState) error {
	return errNotImplemented
}

func (c *Composer) Ledger(key string) (Result, bool) {
	return Result{}, false
}

func (c *Composer) Reset() error {
	return errNotImplemented
}

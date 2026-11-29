package task

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

var (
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

type runFlight struct {
	done   chan struct{}
	result Result
	err    error
}

type Composer struct {
	pol Policy
	mu  sync.Mutex
	st  RunState

	maxArgs      int
	runningByBin map[string]int
	inflight     map[string]*runFlight
	generation   uint64
}

func NewComposer(pol Policy, opts ...Option) *Composer {
	maxArgs := pol.MaxArgs
	if maxArgs <= 0 {
		maxArgs = defaultMaxArgs
	}
	c := &Composer{
		pol:          pol,
		st:           RunState{Ready: 1, Done: make(map[string]Result)},
		maxArgs:      maxArgs,
		runningByBin: make(map[string]int),
		inflight:     make(map[string]*runFlight),
	}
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
		if n >= 0 {
			c.maxArgs = n
		}
	}
}

func (c *Composer) Compose(bin string, args []string) (Invocation, error) {
	bin = strings.TrimSpace(bin)
	if bin == "" {
		return Invocation{}, ErrInvalidInput
	}

	if len(args) > c.maxArgs {
		return Invocation{}, ErrTooManyArgs
	}

	if c.pol.MaxArgBytes > 0 {
		for _, arg := range args {
			if len(arg) > c.pol.MaxArgBytes {
				return Invocation{}, ErrArgTooLong
			}
		}
	}

	inv := Invocation{
		Bin:  bin,
		Args: cloneStrings(args),
	}
	inv.Key = invocationKey(bin, inv.Args)
	return inv, nil
}

func (c *Composer) Validate(inv Invocation, pol Policy) (Verdict, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	maxArgs := pol.MaxArgs
	if maxArgs <= 0 {
		maxArgs = defaultMaxArgs
	}
	if c.maxArgs < maxArgs {
		maxArgs = c.maxArgs
	}
	v, err := validateLocked(inv, pol, maxArgs)
	if err != nil {
		c.st.Denied++
	}
	return v, err
}

func (c *Composer) Argv(inv Invocation) ([]string, error) {
	if strings.TrimSpace(inv.Bin) == "" {
		return nil, ErrInvalidInput
	}

	argv := make([]string, 1, len(inv.Args)+1)
	argv[0] = inv.Bin
	argv = append(argv, inv.Args...)
	return argv, nil
}

func (c *Composer) Env(inv Invocation, allow []string) ([]string, error) {
	allowed := make(map[string]struct{}, len(allow))
	for _, key := range allow {
		allowed[key] = struct{}{}
	}

	env := make([]string, 0, len(inv.Env))
	for _, entry := range inv.Env {
		eq := strings.IndexByte(entry, '=')
		if eq < 0 {
			return nil, ErrInvalidInput
		}
		if _, ok := allowed[entry[:eq]]; ok {
			env = append(env, entry)
		}
	}
	return env, nil
}

func (c *Composer) Run(ctx context.Context, inv Invocation) (Result, error) {
	c.mu.Lock()

	v, err := validateLocked(inv, c.pol, c.maxArgs)
	if err != nil || !v.OK {
		c.st.Denied++
		c.mu.Unlock()
		return Result{}, ErrDenied
	}

	if inv.Key == "" {
		inv.Key = invocationKey(inv.Bin, inv.Args)
	}
	if res, ok := c.st.Done[inv.Key]; ok {
		c.mu.Unlock()
		return res, nil
	}
	if f, ok := c.inflight[inv.Key]; ok {
		c.mu.Unlock()
		select {
		case <-f.done:
			return f.result, f.err
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	}

	program := programKey(inv.Bin)
	if max := c.pol.MaxRunning; max > 0 && c.runningByBin[program] >= max {
		c.st.Denied++
		c.mu.Unlock()
		return Result{}, ErrGateClosed
	}

	f := &runFlight{done: make(chan struct{})}
	c.inflight[inv.Key] = f
	c.runningByBin[program]++
	c.st.Running++
	generation := c.generation
	c.mu.Unlock()

	result, runErr := execute(ctx, inv)

	c.mu.Lock()
	if generation == c.generation {
		delete(c.inflight, inv.Key)
		if c.runningByBin[program] > 0 {
			c.runningByBin[program]--
		}
		if c.runningByBin[program] == 0 {
			delete(c.runningByBin, program)
		}
		if c.st.Running > 0 {
			c.st.Running--
		}
		if result.Started {
			c.st.Done[inv.Key] = result
		}
	}
	f.result = result
	f.err = runErr
	close(f.done)
	c.mu.Unlock()

	return result, runErr
}

func (c *Composer) Snapshot() (RunState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	done := make(map[string]Result, len(c.st.Done))
	for key, result := range c.st.Done {
		done[key] = result
	}
	return RunState{
		Ready:   c.st.Ready,
		Running: c.st.Running,
		Denied:  c.st.Denied,
		Done:    done,
	}, nil
}

func (c *Composer) Restore(s RunState) error {
	if s.Ready < 0 || s.Running < 0 || s.Denied < 0 {
		return ErrStateCorrupt
	}

	done := make(map[string]Result, len(s.Done))
	for key, result := range s.Done {
		if result.Key != "" && result.Key != key {
			return ErrStateCorrupt
		}
		done[key] = result
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	c.st = RunState{
		Ready:   s.Ready,
		Running: s.Running,
		Denied:  s.Denied,
		Done:    done,
	}
	c.runningByBin = make(map[string]int)
	c.inflight = make(map[string]*runFlight)
	return nil
}

func (c *Composer) Ledger(key string) (Result, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	result, ok := c.st.Done[key]
	return result, ok
}

func (c *Composer) Reset() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.generation++
	c.st = RunState{Done: make(map[string]Result)}
	c.runningByBin = make(map[string]int)
	c.inflight = make(map[string]*runFlight)
	return nil
}

func validateLocked(inv Invocation, pol Policy, maxArgs int) (Verdict, error) {
	if strings.TrimSpace(inv.Bin) == "" {
		return Verdict{OK: false, Code: "bin-not-allowed", Detail: "empty executable name"}, ErrDenied
	}
	if !binAllowed(inv.Bin, pol.AllowBins) {
		return Verdict{OK: false, Code: "bin-not-allowed", Detail: inv.Bin}, ErrDenied
	}

	if len(inv.Args) > maxArgs {
		return Verdict{OK: false, Code: "too-many-args", Detail: inv.Bin}, ErrTooManyArgs
	}
	if pol.MaxArgBytes > 0 {
		for _, arg := range inv.Args {
			if len(arg) > pol.MaxArgBytes {
				return Verdict{OK: false, Code: "arg-too-long", Detail: inv.Bin}, ErrArgTooLong
			}
		}
	}

	allowedList, configured := programAllowArgs(inv.Bin, pol.AllowArgs)
	if configured {
		allowedSet := make(map[string]struct{}, len(allowedList))
		for _, arg := range allowedList {
			allowedSet[arg] = struct{}{}
		}
		for _, arg := range inv.Args {
			if _, ok := allowedSet[arg]; !ok {
				return Verdict{OK: false, Code: "arg-not-allowed", Detail: arg}, ErrDenied
			}
		}
	}

	return Verdict{OK: true}, nil
}

func binAllowed(bin string, allow []string) bool {
	for _, candidate := range allow {
		if sameProgram(bin, candidate) {
			return true
		}
	}
	return false
}

func programAllowArgs(bin string, allow map[string][]string) ([]string, bool) {
	if args, ok := allow[bin]; ok {
		return args, true
	}
	for candidate, args := range allow {
		if sameProgram(bin, candidate) {
			return args, true
		}
	}
	return nil, false
}

func sameProgram(a, b string) bool {
	if a == b {
		return true
	}
	if !hasPathSeparator(a) || !hasPathSeparator(b) {
		return false
	}
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	return errA == nil && errB == nil && absA == absB
}

func programKey(name string) string {
	if hasPathSeparator(name) {
		if abs, err := filepath.Abs(name); err == nil {
			return abs
		}
	}
	return name
}

func hasPathSeparator(name string) bool {
	return strings.ContainsRune(name, filepath.Separator) || strings.Contains(name, "/")
}

func execute(ctx context.Context, inv Invocation) (Result, error) {
	var stdout bytes.Buffer
	cmd := exec.CommandContext(ctx, inv.Bin, inv.Args...)
	cmd.Stdout = &stdout
	if inv.Env != nil {
		cmd.Env = cloneStrings(inv.Env)
	}

	err := cmd.Run()
	result := Result{
		Key:     inv.Key,
		Started: cmd.Process != nil,
		Stdout:  stdout.String(),
	}
	if cmd.ProcessState != nil {
		result.ExitCode = cmd.ProcessState.ExitCode()
	}
	if !result.Started {
		return result, err
	}
	return result, nil
}

func invocationKey(bin string, args []string) string {
	h := sha256.New()
	writeKeyField(h, []byte(bin))
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(args)))
	h.Write(size[:])
	for _, arg := range args {
		writeKeyField(h, []byte(arg))
	}
	return hex.EncodeToString(h.Sum(nil))
}

type byteWriter interface {
	Write([]byte) (int, error)
}

func writeKeyField(w byteWriter, field []byte) {
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(field)))
	w.Write(size[:])
	w.Write(field)
}

func cloneStrings(src []string) []string {
	if src == nil {
		return nil
	}
	dst := make([]string, len(src))
	copy(dst, src)
	return dst
}

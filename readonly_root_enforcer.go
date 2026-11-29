package task

import (
	"bufio"
	"errors"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrConfigInvalid    = errors.New("invalid config")
	ErrMountsUnreadable = errors.New("mount table unreadable")
	ErrBaselineInvalid  = errors.New("baseline invalid")
	ErrAllowInvalid     = errors.New("allow entry invalid")
	ErrAllowExpired     = errors.New("allow window already expired")
	ErrMountUnknown     = errors.New("mountpoint unknown")
	ErrViolationInvalid = errors.New("violation invalid")
)

// MountState is one mount as reported by the mount table.
type MountState struct {
	Mountpoint string
	Source     string
	FSType     string
	Options    []string
}

// Violation is one writable mount that breaks the read-only baseline.
type Violation struct {
	Mountpoint string
	Options    []string
	Reason     string
}

// Config tunes the enforcer.
type Config struct {
	MountsPath string
	Now        func() time.Time
}

// Enforcer keeps a read-only baseline and rolls writable mounts back.
type Enforcer struct {
	cfg Config
	mu  sync.Mutex

	baseline   []MountState
	lastSample []MountState
	samples    int

	allows  map[string]allowEntry
	fenced  map[string]struct{}
	remount map[string]int
}

type allowEntry struct {
	from   time.Time
	until  time.Time
	reason string
}

// NewEnforcer builds an enforcer reading the configured mount table.
func NewEnforcer(cfg Config) *Enforcer {
	return &Enforcer{
		cfg:     cfg,
		allows:  make(map[string]allowEntry),
		fenced:  make(map[string]struct{}),
		remount: make(map[string]int),
	}
}

// Baseline records the mounts that must stay read-only.
func (e *Enforcer) Baseline(entries []MountState) error {
	if len(entries) == 0 {
		return ErrBaselineInvalid
	}

	copied := cloneStates(entries)
	seen := make(map[string]struct{}, len(copied))
	for _, entry := range copied {
		if entry.Mountpoint == "" {
			return ErrBaselineInvalid
		}
		if _, ok := seen[entry.Mountpoint]; ok {
			return ErrBaselineInvalid
		}
		if hasOption(entry.Options, "rw") || !hasOption(entry.Options, "ro") {
			return ErrBaselineInvalid
		}
		seen[entry.Mountpoint] = struct{}{}
	}
	sortStates(copied)

	e.mu.Lock()
	e.baseline = copied
	e.mu.Unlock()
	return nil
}

// BaselineState returns a sorted copy of the recorded baseline.
func (e *Enforcer) BaselineState() []MountState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return cloneStates(e.baseline)
}

// Inspect parses the mount table into mount states.
func (e *Enforcer) Inspect() ([]MountState, error) {
	path := e.cfg.MountsPath
	if path == "" {
		return nil, ErrConfigInvalid
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, ErrMountsUnreadable
	}
	defer file.Close()

	var parsed []MountState
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 {
			continue
		}
		parsed = append(parsed, MountState{
			Source:     fields[0],
			Mountpoint: fields[1],
			FSType:     fields[2],
			Options:    splitOptions(fields[3]),
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, ErrMountsUnreadable
	}

	states := normalizeStates(parsed)

	e.mu.Lock()
	defer e.mu.Unlock()
	e.pruneAllowsLocked(e.now())
	states = e.visibleLocked(states)
	e.lastSample = cloneStates(states)
	e.samples++
	return cloneStates(states), nil
}

// Evaluate reports the writable mounts that are not whitelisted.
func (e *Enforcer) Evaluate(cur []MountState) []Violation {
	e.mu.Lock()
	defer e.mu.Unlock()

	now := e.now()
	e.pruneAllowsLocked(now)

	states := e.visibleLocked(normalizeStates(cur))
	e.lastSample = cloneStates(states)
	e.samples++

	var violations []Violation
	for _, state := range states {
		if state.Mountpoint == "" || hasOption(state.Options, "ro") {
			continue
		}
		if e.allowedLocked(state.Mountpoint, now) {
			continue
		}
		violations = append(violations, Violation{
			Mountpoint: state.Mountpoint,
			Options:    cloneOptions(state.Options),
			Reason:     "writable-mount",
		})
	}
	return violations
}

// Enforce remounts one violated mountpoint read-only.
func (e *Enforcer) Enforce(v Violation) error {
	if v.Mountpoint == "" {
		return ErrViolationInvalid
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	index := -1
	for i := range e.lastSample {
		if e.lastSample[i].Mountpoint == v.Mountpoint {
			index = i
			break
		}
	}
	if index < 0 {
		return ErrMountUnknown
	}
	if hasOption(e.lastSample[index].Options, "ro") {
		return nil
	}

	e.ensureMapsLocked()
	options := make([]string, 0, len(e.lastSample[index].Options)+1)
	options = append(options, "ro")
	for _, option := range e.lastSample[index].Options {
		if option == "rw" || option == "ro" || option == "" {
			continue
		}
		options = append(options, option)
	}
	e.lastSample[index].Options = options
	e.remount[v.Mountpoint]++
	return nil
}

// Allow whitelists one writable mountpoint until a deadline.
func (e *Enforcer) Allow(path string, until time.Time, why string) error {
	if path == "" || why == "" {
		return ErrAllowInvalid
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	now := e.now()
	if !until.After(now) {
		return ErrAllowExpired
	}
	e.pruneAllowsLocked(now)
	e.ensureMapsLocked()
	e.allows[path] = allowEntry{from: now, until: until, reason: why}
	return nil
}

// AllowedAt reports whether a path is whitelisted at the given instant.
func (e *Enforcer) AllowedAt(path string, at time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.allowedLocked(path, at)
}

// Fence stops sampling one shaky mountpoint.
func (e *Enforcer) Fence(mountpoint string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pruneAllowsLocked(e.now())
	e.ensureMapsLocked()
	e.fenced[mountpoint] = struct{}{}
	return nil
}

// Unfence resumes sampling and reports whether the mountpoint was fenced.
func (e *Enforcer) Unfence(mountpoint string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.fenced[mountpoint]; !ok {
		return false
	}
	delete(e.fenced, mountpoint)
	return true
}

// Drift reports baseline mounts that are writable in the last sample.
func (e *Enforcer) Drift() []MountState {
	e.mu.Lock()
	defer e.mu.Unlock()

	if len(e.baseline) == 0 || len(e.lastSample) == 0 {
		return nil
	}

	base := make(map[string]struct{}, len(e.baseline))
	for _, state := range e.baseline {
		base[state.Mountpoint] = struct{}{}
	}

	var drift []MountState
	for _, state := range e.lastSample {
		if _, ok := base[state.Mountpoint]; !ok {
			continue
		}
		if _, fenced := e.fenced[state.Mountpoint]; fenced {
			continue
		}
		if !hasOption(state.Options, "ro") {
			drift = append(drift, cloneState(state))
		}
	}
	sortStates(drift)
	return drift
}

// Remounts reports how often one mountpoint was remounted read-only.
func (e *Enforcer) Remounts(path string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.remount[path]
}

func (e *Enforcer) now() time.Time {
	if e.cfg.Now != nil {
		return e.cfg.Now()
	}
	return time.Now()
}

func (e *Enforcer) visibleLocked(states []MountState) []MountState {
	if len(e.fenced) == 0 {
		return states
	}
	visible := states[:0]
	for _, state := range states {
		if _, fenced := e.fenced[state.Mountpoint]; fenced {
			continue
		}
		visible = append(visible, state)
	}
	return visible
}

func (e *Enforcer) allowedLocked(path string, at time.Time) bool {
	allow, ok := e.allows[path]
	if !ok {
		return false
	}
	return !at.Before(allow.from) && at.Before(allow.until)
}

func (e *Enforcer) pruneAllowsLocked(now time.Time) {
	for path, allow := range e.allows {
		if !now.Before(allow.until) {
			delete(e.allows, path)
		}
	}
}

func (e *Enforcer) ensureMapsLocked() {
	if e.allows == nil {
		e.allows = make(map[string]allowEntry)
	}
	if e.fenced == nil {
		e.fenced = make(map[string]struct{})
	}
	if e.remount == nil {
		e.remount = make(map[string]int)
	}
}

func normalizeStates(states []MountState) []MountState {
	normalized := make([]MountState, 0, len(states))
	index := make(map[string]int, len(states))
	for _, state := range states {
		copied := cloneState(state)
		if i, ok := index[copied.Mountpoint]; ok {
			normalized[i] = copied
			continue
		}
		index[copied.Mountpoint] = len(normalized)
		normalized = append(normalized, copied)
	}
	sortStates(normalized)
	return normalized
}

func cloneStates(states []MountState) []MountState {
	if states == nil {
		return nil
	}
	copied := make([]MountState, len(states))
	for i, state := range states {
		copied[i] = cloneState(state)
	}
	return copied
}

func cloneState(state MountState) MountState {
	state.Options = cloneOptions(state.Options)
	return state
}

func cloneOptions(options []string) []string {
	if options == nil {
		return nil
	}
	copied := make([]string, len(options))
	copy(copied, options)
	return copied
}

func splitOptions(options string) []string {
	if options == "" {
		return nil
	}
	return strings.Split(options, ",")
}

func hasOption(options []string, want string) bool {
	for _, option := range options {
		if option == want {
			return true
		}
	}
	return false
}

func sortStates(states []MountState) {
	sort.Slice(states, func(i, j int) bool {
		return states[i].Mountpoint < states[j].Mountpoint
	})
}

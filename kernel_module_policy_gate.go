package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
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

// LoadedModule records one loaded module and its reference count. Deps is
// carried in snapshots so a restored gate can still enforce dependency
// unload rules.
type LoadedModule struct {
	Name string
	Refs int
	Deps []string
}

// GateState is the portable form of the gate.
type GateState struct {
	Version uint64
	Entries []PolicyEntry
	Pending []LoadRequest
	Loaded  []LoadedModule
}

type loadedModule struct {
	refs int
	deps []string
}

// Gate enforces the kernel module load policy. All public methods take the
// mutex for their full operation, so a policy replacement is never observable
// half-applied by an admission in progress.
type Gate struct {
	cfg Config

	mu         sync.RWMutex
	version    uint64
	entries    []PolicyEntry
	pending    []LoadRequest
	declared   map[string]LoadRequest
	loaded     map[string]*loadedModule
	seq        uint64
	unloadedAt map[string]time.Time
}

// NewGate creates a gate with the given bounds.
func NewGate(cfg Config) *Gate {
	return &Gate{
		cfg:        cfg,
		declared:   make(map[string]LoadRequest),
		loaded:     make(map[string]*loadedModule),
		unloadedAt: make(map[string]time.Time),
	}
}

// Version reports the active policy revision.
func (g *Gate) Version() uint64 {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.version
}

// Policy replaces the policy table and reports the resulting revision.
func (g *Gate) Policy(entries []PolicyEntry) (uint64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(entries) == 0 {
		return g.version, ErrEmptyPolicy
	}
	if len(entries) > g.cfg.MaxEntries {
		return g.version, ErrPolicyTooLarge
	}

	seen := make(map[[2]string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.Name == "" || (entry.Path != "" && !strings.HasPrefix(entry.Path, "/")) {
			return g.version, ErrBadPath
		}
		key := [2]string{entry.Name, entry.Path}
		if _, ok := seen[key]; ok {
			return g.version, ErrDuplicateEntry
		}
		seen[key] = struct{}{}
	}

	next := append([]PolicyEntry(nil), entries...)
	g.version++
	g.entries = next
	return g.version, nil
}

// Request validates and records a pending load request.
func (g *Gate) Request(name, path string, deps []string) (LoadRequest, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if name == "" {
		return LoadRequest{}, ErrEmptyName
	}
	if path == "" || !strings.HasPrefix(path, "/") {
		return LoadRequest{}, ErrBadPath
	}
	if g.isPending(name) {
		return LoadRequest{}, ErrDuplicateName
	}
	if _, ok := g.loaded[name]; ok {
		return LoadRequest{}, ErrDuplicateName
	}
	if len(g.pending) >= g.cfg.MaxPending {
		return LoadRequest{}, ErrTooManyPending
	}

	g.seq++
	req := LoadRequest{
		Name: name,
		Path: path,
		Deps: normalizeDeps(deps),
		Seq:  g.seq,
	}
	g.pending = append(g.pending, cloneRequest(req))
	g.declared[name] = cloneRequest(req)
	return cloneRequest(req), nil
}

// Admit evaluates one recorded request against the active policy.
func (g *Gate) Admit(r LoadRequest) (Decision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	declared, ok := g.declared[r.Name]
	if !ok || !sameRequest(declared, r) {
		return Decision{Version: g.version}, ErrNotDeclared
	}

	req := cloneRequest(declared)
	reason, allowed := g.evaluate(req.Name, req.Path)
	decision := Decision{
		Allowed: allowed,
		Version: g.version,
		Reason:  reason,
	}
	if !allowed {
		g.removePending(req.Name)
		return decision, ErrDenied
	}

	order, err := g.compileOrder(req)
	if err != nil {
		decision.Allowed = false
		return decision, err
	}
	decision.Order = order

	// A request denied by an older policy may have left the pending queue.
	// If a later policy allows it, make it pending again.
	if _, loaded := g.loaded[req.Name]; !loaded && !g.isPending(req.Name) {
		g.pending = append(g.pending, cloneRequest(req))
	}
	return decision, nil
}

// MarkLoaded records a module as loaded with an initial reference count.
func (g *Gate) MarkLoaded(name string, refs int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.loaded[name]; ok {
		return ErrAlreadyLoaded
	}
	req, ok := g.pendingRequest(name)
	if !ok {
		return ErrUnknownModule
	}
	if refs < 1 {
		return ErrInvalidRefs
	}

	g.removePending(name)
	g.loaded[name] = &loadedModule{
		refs: refs,
		deps: cloneStrings(req.Deps),
	}
	delete(g.unloadedAt, name)
	return nil
}

// Unload removes a loaded module whose reference count reached zero.
func (g *Gate) Unload(name string, at time.Time) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.loaded[name]
	if !ok {
		return ErrUnknownModule
	}
	if rec.refs != 0 {
		return ErrInUse
	}
	for other, loaded := range g.loaded {
		if other == name {
			continue
		}
		if containsString(loaded.deps, name) {
			return ErrInUse
		}
	}

	delete(g.loaded, name)
	g.unloadedAt[name] = at
	return nil
}

// Pending lists recorded requests that are not loaded yet.
func (g *Gate) Pending() []LoadRequest {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if len(g.pending) == 0 {
		return nil
	}
	out := make([]LoadRequest, 0, len(g.pending))
	for _, req := range g.pending {
		out = append(out, cloneRequest(req))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

// Explain reports how a module name would be judged right now.
func (g *Gate) Explain(name string) Reason {
	g.mu.RLock()
	defer g.mu.RUnlock()

	deny := -1
	allow := -1
	for i, entry := range g.entries {
		if entry.Name != name {
			continue
		}
		if !entry.Allow {
			if deny < 0 {
				deny = i
			}
		} else if allow < 0 {
			allow = i
		}
	}
	if deny >= 0 {
		return reasonForEntry(g.entries[deny], deny)
	}
	if allow >= 0 {
		return reasonForEntry(g.entries[allow], allow)
	}
	return Reason{Code: ReasonUnlisted, Matched: -1}
}

// Loaded reports the reference count of a loaded module.
func (g *Gate) Loaded(name string) (int, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	rec, ok := g.loaded[name]
	if !ok {
		return 0, false
	}
	return rec.refs, true
}

// Snapshot returns a portable copy of the gate state.
func (g *Gate) Snapshot() (GateState, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	entries := append([]PolicyEntry(nil), g.entries...)

	var pending []LoadRequest
	if len(g.pending) > 0 {
		pending = make([]LoadRequest, 0, len(g.pending))
		for _, req := range g.pending {
			pending = append(pending, cloneRequest(req))
		}
		sort.Slice(pending, func(i, j int) bool { return pending[i].Seq < pending[j].Seq })
	}

	var loaded []LoadedModule
	if len(g.loaded) > 0 {
		loaded = make([]LoadedModule, 0, len(g.loaded))
		for name, rec := range g.loaded {
			loaded = append(loaded, LoadedModule{
				Name: name,
				Refs: rec.refs,
				Deps: cloneStrings(rec.deps),
			})
		}
		sort.Slice(loaded, func(i, j int) bool { return loaded[i].Name < loaded[j].Name })
	}

	return GateState{
		Version: g.version,
		Entries: entries,
		Pending: pending,
		Loaded:  loaded,
	}, nil
}

// Restore replaces the gate state with a snapshot.
func (g *Gate) Restore(s GateState) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if s.Version < g.version {
		return ErrStateInvalid
	}

	entries := append([]PolicyEntry(nil), s.Entries...)
	policyNames := make(map[string]struct{}, len(entries))
	seenEntries := make(map[[2]string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.Name == "" || (entry.Path != "" && !strings.HasPrefix(entry.Path, "/")) {
			return ErrStateInvalid
		}
		key := [2]string{entry.Name, entry.Path}
		if _, ok := seenEntries[key]; ok {
			return ErrStateInvalid
		}
		seenEntries[key] = struct{}{}
		policyNames[entry.Name] = struct{}{}
	}

	pending := make([]LoadRequest, 0, len(s.Pending))
	pendingNames := make(map[string]struct{}, len(s.Pending))
	for _, req := range s.Pending {
		if req.Name == "" || req.Path == "" || !strings.HasPrefix(req.Path, "/") {
			return ErrStateInvalid
		}
		if _, ok := pendingNames[req.Name]; ok {
			return ErrStateInvalid
		}
		pendingNames[req.Name] = struct{}{}
		req.Deps = normalizeDeps(req.Deps)
		pending = append(pending, cloneRequest(req))
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].Seq < pending[j].Seq })

	loaded := make(map[string]*loadedModule, len(s.Loaded))
	loadedNames := make(map[string]struct{}, len(s.Loaded))
	for _, mod := range s.Loaded {
		if mod.Name == "" || mod.Refs < 0 {
			return ErrStateInvalid
		}
		if _, ok := loadedNames[mod.Name]; ok {
			return ErrStateInvalid
		}
		if _, ok := pendingNames[mod.Name]; ok {
			return ErrStateInvalid
		}
		loadedNames[mod.Name] = struct{}{}
		loaded[mod.Name] = &loadedModule{
			refs: mod.Refs,
			deps: normalizeDeps(mod.Deps),
		}
	}

	for name, mod := range loaded {
		for _, dep := range mod.deps {
			if dep == "" || dep == name {
				return ErrStateInvalid
			}
			if _, ok := loadedNames[dep]; ok {
				continue
			}
			if _, ok := pendingNames[dep]; ok {
				continue
			}
			if _, ok := policyNames[dep]; !ok {
				return ErrStateInvalid
			}
		}
	}

	var nextSeq uint64
	declared := make(map[string]LoadRequest, len(pending))
	for _, req := range pending {
		declared[req.Name] = cloneRequest(req)
		if req.Seq > nextSeq {
			nextSeq = req.Seq
		}
	}

	g.version = s.Version
	g.entries = entries
	g.pending = pending
	g.declared = declared
	g.loaded = loaded
	g.seq = nextSeq
	g.unloadedAt = make(map[string]time.Time)
	return nil
}

func (g *Gate) evaluate(name, path string) (Reason, bool) {
	exactDeny, exactAllow := -1, -1
	wildDeny, wildAllow := -1, -1
	fallbackDeny, fallbackAllow := -1, -1

	for i, entry := range g.entries {
		if entry.Name != name {
			continue
		}
		if entry.Path != "" {
			if entry.Allow {
				if fallbackAllow < 0 {
					fallbackAllow = i
				}
				if entry.Path == path && exactAllow < 0 {
					exactAllow = i
				}
			} else {
				if fallbackDeny < 0 {
					fallbackDeny = i
				}
				if entry.Path == path && exactDeny < 0 {
					exactDeny = i
				}
			}
			continue
		}
		if entry.Allow {
			if wildAllow < 0 {
				wildAllow = i
			}
		} else if wildDeny < 0 {
			wildDeny = i
		}
	}

	switch {
	case exactDeny >= 0:
		return reasonForEntry(g.entries[exactDeny], exactDeny), false
	case exactAllow >= 0:
		return reasonForEntry(g.entries[exactAllow], exactAllow), true
	case wildDeny >= 0:
		return reasonForEntry(g.entries[wildDeny], wildDeny), false
	case wildAllow >= 0:
		return reasonForEntry(g.entries[wildAllow], wildAllow), true
	case fallbackDeny >= 0:
		return reasonForEntry(g.entries[fallbackDeny], fallbackDeny), false
	case fallbackAllow >= 0:
		return reasonForEntry(g.entries[fallbackAllow], fallbackAllow), true
	default:
		return Reason{Code: ReasonUnlisted, Matched: -1}, false
	}
}

func reasonForEntry(entry PolicyEntry, matched int) Reason {
	code := ReasonDeny
	if entry.Allow {
		code = ReasonAllow
	}
	return Reason{Code: code, Matched: matched, Detail: entry.Note}
}

// compileOrder builds the dependency closure for root and returns a
// deterministic topological order. Dependencies always precede their
// dependents; among nodes that are ready at the same time, names are chosen in
// lexicographic order.
func (g *Gate) compileOrder(root LoadRequest) ([]string, error) {
	depsFor := func(name string) []string {
		if name == root.Name {
			return root.Deps
		}
		if req, ok := g.pendingRequest(name); ok {
			return req.Deps
		}
		if mod, ok := g.loaded[name]; ok {
			return mod.deps
		}
		return nil
	}
	available := func(name string) bool {
		if name == root.Name {
			return true
		}
		if g.isPending(name) || g.hasPolicyName(name) {
			return true
		}
		_, ok := g.loaded[name]
		return ok
	}

	state := make(map[string]uint8)
	nodes := make(map[string]struct{})
	var visit func(string) error
	visit = func(name string) error {
		switch state[name] {
		case 1:
			return ErrDependencyLoop
		case 2:
			return nil
		}
		state[name] = 1
		nodes[name] = struct{}{}
		for _, dep := range depsFor(name) {
			if !available(dep) {
				return ErrDependencyGap
			}
			if err := visit(dep); err != nil {
				return err
			}
		}
		state[name] = 2
		return nil
	}
	if err := visit(root.Name); err != nil {
		return nil, err
	}

	indegree := make(map[string]int, len(nodes))
	dependents := make(map[string][]string, len(nodes))
	for name := range nodes {
		seen := make(map[string]struct{})
		for _, dep := range depsFor(name) {
			if _, ok := nodes[dep]; !ok {
				continue
			}
			if _, dup := seen[dep]; dup {
				continue
			}
			seen[dep] = struct{}{}
			indegree[name]++
			dependents[dep] = append(dependents[dep], name)
		}
	}

	ready := make([]string, 0, len(nodes))
	for name := range nodes {
		if indegree[name] == 0 {
			ready = append(ready, name)
		}
	}
	sort.Strings(ready)

	order := make([]string, 0, len(nodes))
	for len(ready) > 0 {
		name := ready[0]
		ready = ready[1:]
		order = append(order, name)
		for _, dependent := range dependents[name] {
			indegree[dependent]--
			if indegree[dependent] == 0 {
				ready = append(ready, dependent)
			}
		}
		sort.Strings(ready)
	}
	if len(order) != len(nodes) {
		return nil, ErrDependencyLoop
	}
	return order, nil
}

func (g *Gate) pendingRequest(name string) (LoadRequest, bool) {
	for _, req := range g.pending {
		if req.Name == name {
			return req, true
		}
	}
	return LoadRequest{}, false
}

func (g *Gate) isPending(name string) bool {
	_, ok := g.pendingRequest(name)
	return ok
}

func (g *Gate) removePending(name string) {
	out := g.pending[:0]
	for _, req := range g.pending {
		if req.Name != name {
			out = append(out, req)
		}
	}
	g.pending = out
}

func (g *Gate) hasPolicyName(name string) bool {
	for _, entry := range g.entries {
		if entry.Name == name {
			return true
		}
	}
	return false
}

func normalizeDeps(deps []string) []string {
	if len(deps) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(deps))
	out := make([]string, 0, len(deps))
	for _, dep := range deps {
		if _, ok := seen[dep]; ok {
			continue
		}
		seen[dep] = struct{}{}
		out = append(out, dep)
	}
	sort.Strings(out)
	return out
}

func cloneRequest(req LoadRequest) LoadRequest {
	req.Deps = cloneStrings(req.Deps)
	return req
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	return append([]string(nil), in...)
}

func sameRequest(a, b LoadRequest) bool {
	if a.Name != b.Name || a.Path != b.Path || a.Seq != b.Seq || len(a.Deps) != len(b.Deps) {
		return false
	}
	for i := range a.Deps {
		if a.Deps[i] != b.Deps[i] {
			return false
		}
	}
	return true
}

func containsString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

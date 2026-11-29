package task

import (
	"errors"
	"sort"
	"sync"
	"time"
)

var (
	// ErrUnknownProcess reports an identity that is not tracked or not usable.
	ErrUnknownProcess = errors.New("unknown process")

	// ErrDuplicateNode reports an identity that is already tracked.
	ErrDuplicateNode = errors.New("duplicate node")

	// ErrParentUnknown reports a parent identity that is not tracked.
	ErrParentUnknown = errors.New("unknown parent")

	// ErrFanoutLimit reports that a parent already has the maximum children.
	ErrFanoutLimit = errors.New("fanout limit")

	// ErrDepthLimit reports that the tree depth would exceed the limit.
	ErrDepthLimit = errors.New("depth limit")

	// ErrNodeLimit reports that the tracker holds the maximum nodes.
	ErrNodeLimit = errors.New("node limit")

	// ErrCycle reports a reparent that would create a cycle.
	ErrCycle = errors.New("cycle")

	// ErrNotReachable reports a target outside the root subtree.
	ErrNotReachable = errors.New("not reachable")
)

// ID is the process identity: pid plus start time.
type ID struct {
	Pid   int
	Start uint64
}

// ProcNode is one tracked process.
type ProcNode struct {
	ID      ID
	PPID    ID
	Cmd     string
	StartAt time.Time
	ExitAt  time.Time
	Exited  bool
	Orphan  bool
	Depth   int
}

// Edge is one parent to child link with the operation that created it.
type Edge struct {
	From ID
	To   ID
	Kind string
}

// Config tunes fanout, depth, node count and tombstone retention.
type Config struct {
	MaxChildren  int
	MaxDepth     int
	MaxNodes     int
	TombstoneTTL time.Duration
}

// Tracker maintains the lineage graph keyed by process identity.
type Tracker struct {
	mu       sync.RWMutex
	cfg      Config
	nodes    map[ID]*trackedNode
	rejected int
}

// trackedNode is the internal mutable representation of a process.
type trackedNode struct {
	node     ProcNode
	children []ID
	inEdge   string
}

// NewTracker returns a tracker using the supplied limits.
func NewTracker(cfg Config) *Tracker {
	if cfg.MaxChildren <= 0 {
		cfg.MaxChildren = 8
	}
	if cfg.MaxDepth <= 0 {
		cfg.MaxDepth = 16
	}
	if cfg.MaxNodes <= 0 {
		cfg.MaxNodes = 1024
	}
	if cfg.TombstoneTTL <= 0 {
		cfg.TombstoneTTL = time.Hour
	}
	return &Tracker{cfg: cfg, nodes: make(map[ID]*trackedNode)}
}

func isZeroID(id ID) bool {
	return id.Pid == 0 && id.Start == 0
}

func lessID(a, b ID) bool {
	if a.Pid != b.Pid {
		return a.Pid < b.Pid
	}
	return a.Start < b.Start
}

func sortedIDs(ids []ID) {
	sort.Slice(ids, func(i, j int) bool { return lessID(ids[i], ids[j]) })
}

func removeID(ids []ID, id ID) []ID {
	for i, cur := range ids {
		if cur == id {
			return append(ids[:i], ids[i+1:]...)
		}
	}
	return ids
}

// Fork attaches child under parent, or registers a root when parent is zero.
func (t *Tracker) Fork(parent ProcNode, child ID, at time.Time) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if child.Pid <= 0 {
		t.rejected++
		return ErrUnknownProcess
	}
	if _, exists := t.nodes[child]; exists {
		t.rejected++
		return ErrDuplicateNode
	}

	depth := 0
	ppid := ID{}
	orphan := false
	if !isZeroID(parent.ID) {
		parentNode, ok := t.nodes[parent.ID]
		if !ok {
			t.rejected++
			return ErrParentUnknown
		}
		if len(parentNode.children) >= t.cfg.MaxChildren {
			t.rejected++
			return ErrFanoutLimit
		}
		if parentNode.node.Depth >= t.cfg.MaxDepth {
			t.rejected++
			return ErrDepthLimit
		}
		depth = parentNode.node.Depth + 1
		ppid = parent.ID
		orphan = parentNode.node.Exited
	}
	if len(t.nodes) >= t.cfg.MaxNodes {
		t.rejected++
		return ErrNodeLimit
	}

	entry := &trackedNode{
		node: ProcNode{
			ID:      child,
			PPID:    ppid,
			StartAt: at,
			Orphan:  orphan,
			Depth:   depth,
		},
		inEdge: "fork",
	}
	t.nodes[child] = entry
	if !isZeroID(ppid) {
		t.nodes[ppid].children = append(t.nodes[ppid].children, child)
	}
	return nil
}

// Exit marks a process as exited and keeps its tombstone.
func (t *Tracker) Exit(id ID, at time.Time) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	entry, ok := t.nodes[id]
	if !ok {
		return ErrUnknownProcess
	}
	if !entry.node.Exited {
		entry.node.Exited = true
		entry.node.ExitAt = at
	}
	return nil
}

// Reparent moves child and its subtree under newParent.
func (t *Tracker) Reparent(child, newParent ID) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	childNode, ok := t.nodes[child]
	if !ok {
		t.rejected++
		return ErrUnknownProcess
	}
	targetNode, ok := t.nodes[newParent]
	if !ok {
		t.rejected++
		return ErrParentUnknown
	}

	if child == newParent {
		t.rejected++
		return ErrCycle
	}

	// newParent must not live inside the child subtree.
	for cur := newParent; !isZeroID(cur); {
		if cur == child {
			t.rejected++
			return ErrCycle
		}
		cur = t.nodes[cur].node.PPID
	}

	if len(targetNode.children) >= t.cfg.MaxChildren {
		t.rejected++
		return ErrFanoutLimit
	}

	height := 0
	var walk func(id ID, level int)
	walk = func(id ID, level int) {
		if level > height {
			height = level
		}
		for _, sub := range t.nodes[id].children {
			walk(sub, level+1)
		}
	}
	walk(child, 0)
	if targetNode.node.Depth+1+height > t.cfg.MaxDepth {
		t.rejected++
		return ErrDepthLimit
	}

	// All checks passed: mutate the graph only now, so a rejected request
	// never leaves a partially moved subtree.
	oldParent := childNode.node.PPID
	if !isZeroID(oldParent) {
		t.nodes[oldParent].children = removeID(t.nodes[oldParent].children, child)
	}
	childNode.node.PPID = newParent
	childNode.inEdge = "reparent"
	childNode.node.Orphan = targetNode.node.Exited

	delta := targetNode.node.Depth + 1 - childNode.node.Depth
	var shift func(id ID)
	shift = func(id ID) {
		node := t.nodes[id]
		node.node.Depth += delta
		for _, sub := range node.children {
			shift(sub)
		}
	}
	shift(child)

	targetNode.children = append(targetNode.children, child)
	return nil
}

// Ancestry returns the chain from root ancestor to id, root first.
func (t *Tracker) Ancestry(id ID) ([]ProcNode, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	if _, ok := t.nodes[id]; !ok {
		return nil, ErrUnknownProcess
	}
	var reversed []ProcNode
	for cur := id; !isZeroID(cur); {
		entry := t.nodes[cur]
		reversed = append(reversed, entry.node)
		cur = entry.node.PPID
	}
	chain := make([]ProcNode, len(reversed))
	for i, node := range reversed {
		chain[len(reversed)-1-i] = node
	}
	return chain, nil
}

// FromRoot returns nodes within depth levels of root in breadth-first order.
func (t *Tracker) FromRoot(root ID, depth int) ([]ProcNode, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	if _, ok := t.nodes[root]; !ok {
		return nil, ErrUnknownProcess
	}
	if depth < 0 {
		return nil, ErrDepthLimit
	}

	result := []ProcNode{t.nodes[root].node}
	level := []ID{root}
	for d := 0; d < depth && len(level) > 0; d++ {
		var next []ID
		for _, id := range level {
			next = append(next, t.nodes[id].children...)
		}
		sortedIDs(next)
		for _, id := range next {
			result = append(result, t.nodes[id].node)
		}
		level = next
	}
	return result, nil
}

// Prune reclaims expired tombstones and returns how many were removed.
func (t *Tracker) Prune(before time.Time) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	var hasLiveDescendant func(id ID) bool
	hasLiveDescendant = func(id ID) bool {
		for _, sub := range t.nodes[id].children {
			entry := t.nodes[sub]
			if !entry.node.Exited || hasLiveDescendant(sub) {
				return true
			}
		}
		return false
	}

	removed := 0
	for id, entry := range t.nodes {
		if !entry.node.Exited {
			continue
		}
		if !entry.node.ExitAt.Add(t.cfg.TombstoneTTL).Before(before) {
			continue
		}
		if hasLiveDescendant(id) {
			continue
		}
		if !isZeroID(entry.node.PPID) {
			if parent, ok := t.nodes[entry.node.PPID]; ok {
				parent.children = removeID(parent.children, id)
			}
		}
		delete(t.nodes, id)
		removed++
	}
	return removed, nil
}

// ExplainQuery returns the edges from root down to target.
func (t *Tracker) ExplainQuery(root, target ID) ([]Edge, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	if _, ok := t.nodes[root]; !ok {
		return nil, ErrUnknownProcess
	}
	if _, ok := t.nodes[target]; !ok {
		return nil, ErrUnknownProcess
	}

	var reversed []Edge
	found := false
	for cur := target; !isZeroID(cur); {
		if cur == root {
			found = true
			break
		}
		entry := t.nodes[cur]
		reversed = append(reversed, Edge{From: entry.node.PPID, To: cur, Kind: entry.inEdge})
		cur = entry.node.PPID
	}
	if !found {
		return nil, ErrNotReachable
	}

	edges := make([]Edge, len(reversed))
	for i, edge := range reversed {
		edges[len(reversed)-1-i] = edge
	}
	return edges, nil
}

// Node returns one tracked process.
func (t *Tracker) Node(id ID) (ProcNode, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	entry, ok := t.nodes[id]
	if !ok {
		return ProcNode{}, false
	}
	return entry.node, true
}

// Children returns the direct children of id sorted by pid then start.
func (t *Tracker) Children(id ID) ([]ProcNode, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	entry, ok := t.nodes[id]
	if !ok {
		return nil, ErrUnknownProcess
	}
	ids := append([]ID(nil), entry.children...)
	sortedIDs(ids)
	children := make([]ProcNode, 0, len(ids))
	for _, sub := range ids {
		children = append(children, t.nodes[sub].node)
	}
	return children, nil
}

// Rejected reports how many fork or reparent requests were refused.
func (t *Tracker) Rejected() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.rejected
}

// Live reports how many tracked processes have not exited.
func (t *Tracker) Live() int {
	t.mu.RLock()
	defer t.mu.RUnlock()

	live := 0
	for _, entry := range t.nodes {
		if !entry.node.Exited {
			live++
		}
	}
	return live
}

package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-09"
)

func newTracker() *impl.Tracker {
	return impl.NewTracker(impl.Config{MaxChildren: 8, MaxDepth: 16, MaxNodes: 256, TombstoneTTL: time.Hour})
}

func rootID(pid int) impl.ID {
	return impl.ID{Pid: pid, Start: 1000}
}

func TestForkRootRegistersNode(t *testing.T) {
	tr := newTracker()
	id := rootID(1)
	if err := tr.Fork(impl.ProcNode{}, id, time.Unix(50, 0)); err != nil {
		t.Fatalf("fork root: %v", err)
	}
	node, ok := tr.Node(id)
	if !ok {
		t.Fatalf("root not tracked")
	}
	if node.Depth != 0 || node.PPID != (impl.ID{}) || node.Exited || node.Orphan {
		t.Fatalf("unexpected root node: %+v", node)
	}
	if !node.StartAt.Equal(time.Unix(50, 0)) {
		t.Fatalf("start time not recorded: %v", node.StartAt)
	}
	if tr.Live() != 1 {
		t.Fatalf("want 1 live, got %d", tr.Live())
	}
}

func TestForkRejectsUnknownParent(t *testing.T) {
	tr := newTracker()
	err := tr.Fork(impl.ProcNode{ID: impl.ID{Pid: 99, Start: 1}}, impl.ID{Pid: 2, Start: 1}, time.Unix(50, 0))
	if !errors.Is(err, impl.ErrParentUnknown) {
		t.Fatalf("want ErrParentUnknown, got %v", err)
	}
	if tr.Rejected() != 1 {
		t.Fatalf("want 1 rejected, got %d", tr.Rejected())
	}
}

func TestForkRejectsDuplicateIdentity(t *testing.T) {
	tr := newTracker()
	child := impl.ID{Pid: 2, Start: 10}
	if err := tr.Fork(impl.ProcNode{}, child, time.Unix(50, 0)); err != nil {
		t.Fatalf("first fork: %v", err)
	}
	if err := tr.Fork(impl.ProcNode{}, child, time.Unix(51, 0)); !errors.Is(err, impl.ErrDuplicateNode) {
		t.Fatalf("want ErrDuplicateNode, got %v", err)
	}
}

func TestForkRejectsFanoutLimit(t *testing.T) {
	tr := impl.NewTracker(impl.Config{MaxChildren: 1, MaxDepth: 8, MaxNodes: 32})
	root := rootID(1)
	if err := tr.Fork(impl.ProcNode{}, root, time.Unix(50, 0)); err != nil {
		t.Fatalf("fork root: %v", err)
	}
	parent := impl.ProcNode{ID: root}
	if err := tr.Fork(parent, impl.ID{Pid: 2, Start: 1}, time.Unix(51, 0)); err != nil {
		t.Fatalf("first child: %v", err)
	}
	if err := tr.Fork(parent, impl.ID{Pid: 3, Start: 1}, time.Unix(52, 0)); !errors.Is(err, impl.ErrFanoutLimit) {
		t.Fatalf("want ErrFanoutLimit, got %v", err)
	}
	children, err := tr.Children(root)
	if err != nil {
		t.Fatalf("children: %v", err)
	}
	if len(children) != 1 || children[0].ID.Pid != 2 {
		t.Fatalf("unexpected children: %+v", children)
	}
	if tr.Rejected() != 1 {
		t.Fatalf("want 1 rejected, got %d", tr.Rejected())
	}
}

func TestForkRejectsDepthLimit(t *testing.T) {
	tr := impl.NewTracker(impl.Config{MaxChildren: 8, MaxDepth: 1, MaxNodes: 32})
	root := rootID(1)
	if err := tr.Fork(impl.ProcNode{}, root, time.Unix(50, 0)); err != nil {
		t.Fatalf("fork root: %v", err)
	}
	child := impl.ID{Pid: 2, Start: 1}
	if err := tr.Fork(impl.ProcNode{ID: root}, child, time.Unix(51, 0)); err != nil {
		t.Fatalf("fork child: %v", err)
	}
	grand := impl.ID{Pid: 3, Start: 1}
	if err := tr.Fork(impl.ProcNode{ID: child}, grand, time.Unix(52, 0)); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("want ErrDepthLimit, got %v", err)
	}
}

func TestAncestryReturnsRootFirst(t *testing.T) {
	tr := newTracker()
	root := rootID(1)
	child := impl.ID{Pid: 2, Start: 1}
	grand := impl.ID{Pid: 3, Start: 1}
	if err := tr.Fork(impl.ProcNode{}, root, time.Unix(50, 0)); err != nil {
		t.Fatalf("fork root: %v", err)
	}
	if err := tr.Fork(impl.ProcNode{ID: root}, child, time.Unix(51, 0)); err != nil {
		t.Fatalf("fork child: %v", err)
	}
	if err := tr.Fork(impl.ProcNode{ID: child}, grand, time.Unix(52, 0)); err != nil {
		t.Fatalf("fork grand: %v", err)
	}
	chain, err := tr.Ancestry(grand)
	if err != nil {
		t.Fatalf("ancestry: %v", err)
	}
	if len(chain) != 3 {
		t.Fatalf("want 3 nodes, got %d", len(chain))
	}
	wantPids := []int{1, 2, 3}
	for i, node := range chain {
		if node.ID.Pid != wantPids[i] {
			t.Fatalf("ancestry %d: want pid %d, got %d", i, wantPids[i], node.ID.Pid)
		}
		if node.Depth != i {
			t.Fatalf("ancestry %d: want depth %d, got %d", i, i, node.Depth)
		}
	}
}

func TestAncestryUnknownProcess(t *testing.T) {
	tr := newTracker()
	if _, err := tr.Ancestry(impl.ID{Pid: 42, Start: 9}); !errors.Is(err, impl.ErrUnknownProcess) {
		t.Fatalf("want ErrUnknownProcess, got %v", err)
	}
}

func TestReparentMovesSubtree(t *testing.T) {
	tr := newTracker()
	rootA := rootID(1)
	rootB := rootID(9)
	child := impl.ID{Pid: 2, Start: 1}
	grand := impl.ID{Pid: 3, Start: 1}
	if err := tr.Fork(impl.ProcNode{}, rootA, time.Unix(50, 0)); err != nil {
		t.Fatalf("fork rootA: %v", err)
	}
	if err := tr.Fork(impl.ProcNode{}, rootB, time.Unix(50, 0)); err != nil {
		t.Fatalf("fork rootB: %v", err)
	}
	if err := tr.Fork(impl.ProcNode{ID: rootA}, child, time.Unix(51, 0)); err != nil {
		t.Fatalf("fork child: %v", err)
	}
	if err := tr.Fork(impl.ProcNode{ID: child}, grand, time.Unix(52, 0)); err != nil {
		t.Fatalf("fork grand: %v", err)
	}
	if err := tr.Reparent(child, rootB); err != nil {
		t.Fatalf("reparent: %v", err)
	}
	chain, err := tr.Ancestry(grand)
	if err != nil {
		t.Fatalf("ancestry: %v", err)
	}
	if len(chain) != 3 || chain[0].ID != rootB || chain[1].ID != child || chain[2].ID != grand {
		t.Fatalf("subtree not moved: %+v", chain)
	}
	if got, _ := tr.Children(rootA); len(got) != 0 {
		t.Fatalf("old parent still lists child: %+v", got)
	}
	moved, _ := tr.Children(rootB)
	if len(moved) != 1 || moved[0].ID != child {
		t.Fatalf("new parent missing child: %+v", moved)
	}
}

func TestReparentRejectsCycle(t *testing.T) {
	tr := newTracker()
	root := rootID(1)
	child := impl.ID{Pid: 2, Start: 1}
	grand := impl.ID{Pid: 3, Start: 1}
	if err := tr.Fork(impl.ProcNode{}, root, time.Unix(50, 0)); err != nil {
		t.Fatalf("fork root: %v", err)
	}
	if err := tr.Fork(impl.ProcNode{ID: root}, child, time.Unix(51, 0)); err != nil {
		t.Fatalf("fork child: %v", err)
	}
	if err := tr.Fork(impl.ProcNode{ID: child}, grand, time.Unix(52, 0)); err != nil {
		t.Fatalf("fork grand: %v", err)
	}
	if err := tr.Reparent(root, grand); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("want ErrCycle, got %v", err)
	}
	if node, ok := tr.Node(root); !ok || node.PPID != (impl.ID{}) {
		t.Fatalf("root parent changed after rejected reparent: %+v", node)
	}
}

func TestExitMarksTombstone(t *testing.T) {
	tr := newTracker()
	root := rootID(1)
	child := impl.ID{Pid: 2, Start: 1}
	if err := tr.Fork(impl.ProcNode{}, root, time.Unix(50, 0)); err != nil {
		t.Fatalf("fork root: %v", err)
	}
	if err := tr.Fork(impl.ProcNode{ID: root}, child, time.Unix(51, 0)); err != nil {
		t.Fatalf("fork child: %v", err)
	}
	exitAt := time.Unix(60, 0)
	if err := tr.Exit(child, exitAt); err != nil {
		t.Fatalf("exit: %v", err)
	}
	node, ok := tr.Node(child)
	if !ok || !node.Exited || !node.ExitAt.Equal(exitAt) {
		t.Fatalf("tombstone not recorded: %+v", node)
	}
	if tr.Live() != 1 {
		t.Fatalf("want 1 live, got %d", tr.Live())
	}
	if err := tr.Exit(child, exitAt.Add(time.Hour)); err != nil {
		t.Fatalf("second exit: %v", err)
	}
	node, _ = tr.Node(child)
	if !node.ExitAt.Equal(exitAt) {
		t.Fatalf("second exit overwrote tombstone time: %v", node.ExitAt)
	}
}

func TestPruneRemovesExpiredTombstones(t *testing.T) {
	tr := impl.NewTracker(impl.Config{MaxChildren: 8, MaxDepth: 8, MaxNodes: 64, TombstoneTTL: time.Hour})
	root := rootID(1)
	child := impl.ID{Pid: 2, Start: 1}
	if err := tr.Fork(impl.ProcNode{}, root, time.Unix(50, 0)); err != nil {
		t.Fatalf("fork root: %v", err)
	}
	if err := tr.Fork(impl.ProcNode{ID: root}, child, time.Unix(51, 0)); err != nil {
		t.Fatalf("fork child: %v", err)
	}
	exitAt := time.Unix(60, 0)
	if err := tr.Exit(child, exitAt); err != nil {
		t.Fatalf("exit: %v", err)
	}
	removed, err := tr.Prune(exitAt.Add(2 * time.Hour))
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if removed != 1 {
		t.Fatalf("want 1 removed, got %d", removed)
	}
	if _, ok := tr.Node(child); ok {
		t.Fatalf("tombstone still present")
	}
	if _, ok := tr.Node(root); !ok {
		t.Fatalf("live root was pruned")
	}
}

func TestPruneKeepsAncestorOfLive(t *testing.T) {
	tr := impl.NewTracker(impl.Config{MaxChildren: 8, MaxDepth: 8, MaxNodes: 64, TombstoneTTL: time.Hour})
	root := rootID(1)
	child := impl.ID{Pid: 2, Start: 1}
	if err := tr.Fork(impl.ProcNode{}, root, time.Unix(50, 0)); err != nil {
		t.Fatalf("fork root: %v", err)
	}
	if err := tr.Fork(impl.ProcNode{ID: root}, child, time.Unix(51, 0)); err != nil {
		t.Fatalf("fork child: %v", err)
	}
	if err := tr.Exit(root, time.Unix(60, 0)); err != nil {
		t.Fatalf("exit root: %v", err)
	}
	removed, err := tr.Prune(time.Unix(60, 0).Add(2 * time.Hour))
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if removed != 0 {
		t.Fatalf("ancestor of live node must be kept, removed %d", removed)
	}
	if _, ok := tr.Node(root); !ok {
		t.Fatalf("root tombstone missing")
	}
}

func TestFromRootDepthLimited(t *testing.T) {
	tr := newTracker()
	root := rootID(1)
	if err := tr.Fork(impl.ProcNode{}, root, time.Unix(50, 0)); err != nil {
		t.Fatalf("fork root: %v", err)
	}
	for _, pid := range []int{3, 2} {
		child := impl.ID{Pid: pid, Start: 1}
		if err := tr.Fork(impl.ProcNode{ID: root}, child, time.Unix(51, 0)); err != nil {
			t.Fatalf("fork child %d: %v", pid, err)
		}
	}
	grand := impl.ID{Pid: 4, Start: 1}
	if err := tr.Fork(impl.ProcNode{ID: impl.ID{Pid: 2, Start: 1}}, grand, time.Unix(52, 0)); err != nil {
		t.Fatalf("fork grand: %v", err)
	}
	got, err := tr.FromRoot(root, 1)
	if err != nil {
		t.Fatalf("from root: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("want 3 nodes, got %d", len(got))
	}
	wantPids := []int{1, 2, 3}
	for i, node := range got {
		if node.ID.Pid != wantPids[i] {
			t.Fatalf("node %d: want pid %d, got %d", i, wantPids[i], node.ID.Pid)
		}
	}
}

func TestExplainQueryEdges(t *testing.T) {
	tr := newTracker()
	root := rootID(1)
	other := rootID(9)
	child := impl.ID{Pid: 2, Start: 1}
	rootNode := impl.ProcNode{ID: root}
	if err := tr.Fork(impl.ProcNode{}, root, time.Unix(50, 0)); err != nil {
		t.Fatalf("fork root: %v", err)
	}
	if err := tr.Fork(impl.ProcNode{}, other, time.Unix(50, 0)); err != nil {
		t.Fatalf("fork other: %v", err)
	}
	if err := tr.Fork(rootNode, child, time.Unix(51, 0)); err != nil {
		t.Fatalf("fork child: %v", err)
	}
	edges, err := tr.ExplainQuery(root, child)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	if len(edges) != 1 || edges[0].From != root || edges[0].To != child || edges[0].Kind != "fork" {
		t.Fatalf("unexpected fork edge: %+v", edges)
	}
	if err := tr.Reparent(child, other); err != nil {
		t.Fatalf("reparent: %v", err)
	}
	edges, err = tr.ExplainQuery(other, child)
	if err != nil {
		t.Fatalf("explain after reparent: %v", err)
	}
	if len(edges) != 1 || edges[0].From != other || edges[0].To != child || edges[0].Kind != "reparent" {
		t.Fatalf("unexpected reparent edge: %+v", edges)
	}
	if _, err := tr.ExplainQuery(root, child); !errors.Is(err, impl.ErrNotReachable) {
		t.Fatalf("want ErrNotReachable, got %v", err)
	}
}

func TestConcurrentForkIsSafe(t *testing.T) {
	tr := impl.NewTracker(impl.Config{MaxChildren: 32, MaxDepth: 8, MaxNodes: 128})
	root := rootID(1)
	if err := tr.Fork(impl.ProcNode{}, root, time.Unix(50, 0)); err != nil {
		t.Fatalf("fork root: %v", err)
	}
	errs := make(chan error, 16)
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			child := impl.ID{Pid: 100 + worker, Start: 1}
			if err := tr.Fork(impl.ProcNode{ID: root}, child, time.Unix(51, 0)); err != nil {
				errs <- err
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent fork: %v", err)
	}
	children, err := tr.Children(root)
	if err != nil {
		t.Fatalf("children: %v", err)
	}
	if len(children) != 8 {
		t.Fatalf("want 8 children, got %d", len(children))
	}
	if tr.Live() != 9 {
		t.Fatalf("want 9 live, got %d", tr.Live())
	}
	if tr.Rejected() != 0 {
		t.Fatalf("want 0 rejected, got %d", tr.Rejected())
	}
}

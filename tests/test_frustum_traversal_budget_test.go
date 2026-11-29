package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-b-04"
)

func unitFrustum() [6]impl.Plane {
	return [6]impl.Plane{
		{NX: 1, D: 10},
		{NX: -1, D: 10},
		{NY: 1, D: 10},
		{NY: -1, D: 10},
		{NZ: 1, D: 10},
		{NZ: -1, D: 10},
	}
}

func insideBox() impl.Box {
	return impl.Box{MinX: -1, MinY: -1, MinZ: -1, MaxX: 1, MaxY: 1, MaxZ: 1}
}

func leaf(id uint32, box impl.Box) *impl.BVHNode {
	return &impl.BVHNode{ID: id, Bounds: box}
}

func TestBuildRejectsNilTree(t *testing.T) {
	f := impl.NewFrustumTraversal()
	if err := f.Build(nil); !errors.Is(err, impl.ErrInvalidTree) {
		t.Fatalf("build nil err = %v, want ErrInvalidTree", err)
	}
}

func TestBuildRejectsDuplicateNodeIDs(t *testing.T) {
	root := &impl.BVHNode{
		ID:     1,
		Bounds: impl.Box{MinX: -5, MinY: -5, MinZ: -5, MaxX: 5, MaxY: 5, MaxZ: 5},
		Children: []*impl.BVHNode{
			leaf(2, insideBox()),
			leaf(2, insideBox()),
		},
	}
	f := impl.NewFrustumTraversal()
	if err := f.Build(root); !errors.Is(err, impl.ErrDuplicateNode) {
		t.Fatalf("build duplicate ids err = %v, want ErrDuplicateNode", err)
	}
}

func TestBeginFrameRejectsBadBudget(t *testing.T) {
	f := impl.NewFrustumTraversal()
	if err := f.Build(leaf(1, insideBox())); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := f.BeginFrame(unitFrustum(), 0); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("zero budget err = %v, want ErrInvalidBudget", err)
	}
}

func TestBeginFrameRejectsDegeneratePlane(t *testing.T) {
	f := impl.NewFrustumTraversal()
	if err := f.Build(leaf(1, insideBox())); err != nil {
		t.Fatalf("build: %v", err)
	}
	planes := unitFrustum()
	planes[2] = impl.Plane{D: 10}
	if err := f.BeginFrame(planes, 4); !errors.Is(err, impl.ErrInvalidPlane) {
		t.Fatalf("degenerate plane err = %v, want ErrInvalidPlane", err)
	}
}

func TestVisitRequiresFrame(t *testing.T) {
	f := impl.NewFrustumTraversal()
	if err := f.Build(leaf(1, insideBox())); err != nil {
		t.Fatalf("build: %v", err)
	}
	if _, err := f.Visit(1); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("visit before frame err = %v, want ErrNoFrame", err)
	}
}

func TestVisitRejectsUnknownNode(t *testing.T) {
	f := impl.NewFrustumTraversal()
	if err := f.Build(leaf(1, insideBox())); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := f.BeginFrame(unitFrustum(), 4); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if _, err := f.Visit(42); !errors.Is(err, impl.ErrUnknownNode) {
		t.Fatalf("visit unknown node err = %v, want ErrUnknownNode", err)
	}
}

func TestVisitCullsOutsideNode(t *testing.T) {
	far := impl.Box{MinX: 100, MinY: -1, MinZ: -1, MaxX: 120, MaxY: 1, MaxZ: 1}
	f := impl.NewFrustumTraversal()
	if err := f.Build(leaf(1, far)); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := f.BeginFrame(unitFrustum(), 4); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	visit, err := f.Visit(1)
	if err != nil {
		t.Fatalf("visit: %v", err)
	}
	if visit.State != impl.VisitOutside {
		t.Fatalf("state = %v, want VisitOutside", visit.State)
	}
	if got := f.Visible(); len(got) != 0 {
		t.Fatalf("visible = %v, want empty", got)
	}
}

func TestVisitClassifiesInsideNode(t *testing.T) {
	f := impl.NewFrustumTraversal()
	if err := f.Build(leaf(6, insideBox())); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := f.BeginFrame(unitFrustum(), 4); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	visit, err := f.Visit(6)
	if err != nil {
		t.Fatalf("visit: %v", err)
	}
	if visit.State != impl.VisitInside {
		t.Fatalf("state = %v, want VisitInside", visit.State)
	}
	if got := f.Visible(); len(got) != 1 || got[0] != 6 {
		t.Fatalf("visible = %v, want [6]", got)
	}
}

func TestVisitCrossingNodeEnqueuesChildren(t *testing.T) {
	root := &impl.BVHNode{
		ID:     1,
		Bounds: impl.Box{MinX: -10, MinY: -1, MinZ: -1, MaxX: 20, MaxY: 1, MaxZ: 1},
		Children: []*impl.BVHNode{
			leaf(9, impl.Box{MinX: -5, MinY: -1, MinZ: -1, MaxX: 5, MaxY: 1, MaxZ: 1}),
			leaf(3, impl.Box{MinX: 15, MinY: -1, MinZ: -1, MaxX: 18, MaxY: 1, MaxZ: 1}),
		},
	}
	f := impl.NewFrustumTraversal()
	if err := f.Build(root); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := f.BeginFrame(unitFrustum(), 8); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	visit, err := f.Visit(1)
	if err != nil {
		t.Fatalf("visit root: %v", err)
	}
	if visit.State != impl.VisitCrossing {
		t.Fatalf("root state = %v, want VisitCrossing", visit.State)
	}
	if got := f.Pending(); len(got) != 2 || got[0] != 3 || got[1] != 9 {
		t.Fatalf("pending = %v, want [3 9]", got)
	}
	inner, err := f.Visit(9)
	if err != nil {
		t.Fatalf("visit child 9: %v", err)
	}
	if inner.State != impl.VisitInside {
		t.Fatalf("child 9 state = %v, want VisitInside", inner.State)
	}
	outer, err := f.Visit(3)
	if err != nil {
		t.Fatalf("visit child 3: %v", err)
	}
	if outer.State != impl.VisitOutside {
		t.Fatalf("child 3 state = %v, want VisitOutside", outer.State)
	}
	if got := f.Pending(); len(got) != 0 {
		t.Fatalf("pending after descent = %v, want empty", got)
	}
}

func TestVisitIsIdempotentWithinFrame(t *testing.T) {
	f := impl.NewFrustumTraversal()
	if err := f.Build(leaf(4, insideBox())); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := f.BeginFrame(unitFrustum(), 3); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if _, err := f.Visit(4); err != nil {
		t.Fatalf("first visit: %v", err)
	}
	left := f.BudgetLeft()
	again, err := f.Visit(4)
	if err != nil {
		t.Fatalf("second visit: %v", err)
	}
	if again.Spend != 0 {
		t.Fatalf("second visit spend = %d, want 0", again.Spend)
	}
	if got := f.BudgetLeft(); got != left {
		t.Fatalf("budget left = %d after repeat, want %d", got, left)
	}
}

func TestVisitExhaustsBudget(t *testing.T) {
	root := &impl.BVHNode{
		ID:     1,
		Bounds: impl.Box{MinX: -8, MinY: -8, MinZ: -8, MaxX: 8, MaxY: 8, MaxZ: 8},
		Children: []*impl.BVHNode{
			leaf(2, insideBox()),
			leaf(3, impl.Box{MinX: -2, MinY: -2, MinZ: -2, MaxX: 2, MaxY: 2, MaxZ: 2}),
		},
	}
	f := impl.NewFrustumTraversal()
	if err := f.Build(root); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := f.BeginFrame(unitFrustum(), 1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if _, err := f.Visit(2); err != nil {
		t.Fatalf("first visit: %v", err)
	}
	visit, err := f.Visit(3)
	if !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("second visit err = %v, want ErrBudgetExhausted", err)
	}
	if visit.State != impl.VisitUnknown {
		t.Fatalf("second visit state = %v, want VisitUnknown", visit.State)
	}
	if got := f.Visible(); len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Fatalf("visible = %v, want [2 3]", got)
	}
}

func TestVisibleIsSorted(t *testing.T) {
	root := &impl.BVHNode{
		ID:     7,
		Bounds: impl.Box{MinX: -5, MinY: -5, MinZ: -5, MaxX: 5, MaxY: 5, MaxZ: 5},
		Children: []*impl.BVHNode{
			leaf(9, insideBox()),
			leaf(2, insideBox()),
			leaf(5, insideBox()),
		},
	}
	f := impl.NewFrustumTraversal()
	if err := f.Build(root); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := f.BeginFrame(unitFrustum(), 8); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if _, err := f.Visit(7); err != nil {
		t.Fatalf("visit root: %v", err)
	}
	got := f.Visible()
	want := []uint32{2, 5, 7, 9}
	if len(got) != len(want) {
		t.Fatalf("visible = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("visible = %v, want %v", got, want)
		}
	}
}

func TestReuseLastFrameRetestsAncestors(t *testing.T) {
	root := &impl.BVHNode{
		ID:     1,
		Bounds: impl.Box{MinX: -4, MinY: -4, MinZ: -4, MaxX: 4, MaxY: 4, MaxZ: 4},
		Children: []*impl.BVHNode{
			leaf(2, insideBox()),
		},
	}
	f := impl.NewFrustumTraversal()
	if err := f.Build(root); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := f.BeginFrame(unitFrustum(), 6); err != nil {
		t.Fatalf("frame 1: %v", err)
	}
	if _, err := f.Visit(1); err != nil {
		t.Fatalf("visit root: %v", err)
	}
	if got := f.Visible(); len(got) != 2 {
		t.Fatalf("frame 1 visible = %v, want two nodes", got)
	}
	moved := unitFrustum()
	moved[0] = impl.Plane{NX: 1, D: -1000}
	moved[1] = impl.Plane{NX: -1, D: -1000}
	if err := f.BeginFrame(moved, 6); err != nil {
		t.Fatalf("frame 2: %v", err)
	}
	if err := f.ReuseLastFrame(); err != nil {
		t.Fatalf("reuse last frame: %v", err)
	}
	if got := f.Visible(); len(got) != 0 {
		t.Fatalf("frame 2 visible = %v, want empty", got)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	f := impl.NewFrustumTraversal()
	if err := f.Build(leaf(5, insideBox())); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := f.BeginFrame(unitFrustum(), 5); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if _, err := f.Visit(5); err != nil {
		t.Fatalf("visit: %v", err)
	}
	snap := f.Snapshot()

	other := impl.NewFrustumTraversal()
	if err := other.Build(leaf(5, insideBox())); err != nil {
		t.Fatalf("build on other: %v", err)
	}
	if err := other.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := other.BudgetLeft(); got != f.BudgetLeft() {
		t.Fatalf("restored budget left = %d, want %d", got, f.BudgetLeft())
	}
	if got := other.Visible(); len(got) != 1 || got[0] != 5 {
		t.Fatalf("restored visible = %v, want [5]", got)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	f := impl.NewFrustumTraversal()
	if err := f.Build(leaf(1, insideBox())); err != nil {
		t.Fatalf("build: %v", err)
	}
	overBudget := impl.CullSnapshot{Frame: 1, Visible: []uint32{1}, Budget: 4, Remaining: 7}
	if err := f.Restore(overBudget); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("remaining beyond budget err = %v, want ErrInvalidSnapshot", err)
	}
	unsorted := impl.CullSnapshot{Frame: 1, Visible: []uint32{5, 3}, Budget: 4, Remaining: 2}
	if err := f.Restore(unsorted); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("unsorted visible err = %v, want ErrInvalidSnapshot", err)
	}
}

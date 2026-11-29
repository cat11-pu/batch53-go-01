package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-d-r2"
)

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestAddUnitRegistersUnit(t *testing.T) {
	g := impl.NewUnitDependencyGuard(impl.UnitPolicy{MaxUnits: 4, MaxEdges: 8})
	if err := g.AddUnit(impl.UnitSpec{Name: "web"}); err != nil {
		t.Fatalf("add unit: %v", err)
	}
	if st := g.Stats(); st.Units != 1 {
		t.Fatalf("units = %d, want 1", st.Units)
	}
	if got := g.Units(); !equalStrings(got, []string{"web"}) {
		t.Fatalf("units = %v, want [web]", got)
	}
}

func TestAddUnitRejectsDuplicate(t *testing.T) {
	g := impl.NewUnitDependencyGuard(impl.UnitPolicy{MaxUnits: 4, MaxEdges: 8})
	if err := g.AddUnit(impl.UnitSpec{Name: "web"}); err != nil {
		t.Fatalf("first add: %v", err)
	}
	if err := g.AddUnit(impl.UnitSpec{Name: "web"}); !errors.Is(err, impl.ErrDuplicateUnit) {
		t.Fatalf("err = %v, want ErrDuplicateUnit", err)
	}
	if st := g.Stats(); st.Units != 1 || st.Rejects != 1 {
		t.Fatalf("stats = %+v, want units 1 rejects 1", st)
	}
}

func TestAddUnitRejectsInvalidName(t *testing.T) {
	g := impl.NewUnitDependencyGuard(impl.UnitPolicy{MaxUnits: 4, MaxEdges: 8})
	for _, name := range []string{"", "bad name", "a/b"} {
		if err := g.AddUnit(impl.UnitSpec{Name: name}); !errors.Is(err, impl.ErrInvalidUnit) {
			t.Fatalf("name %q err = %v, want ErrInvalidUnit", name, err)
		}
	}
	if got := g.Units(); len(got) != 0 {
		t.Fatalf("units = %v, want none", got)
	}
}

func TestAddUnitEnforcesLimit(t *testing.T) {
	g := impl.NewUnitDependencyGuard(impl.UnitPolicy{MaxUnits: 2, MaxEdges: 8})
	if err := g.AddUnit(impl.UnitSpec{Name: "a"}); err != nil {
		t.Fatalf("a: %v", err)
	}
	if err := g.AddUnit(impl.UnitSpec{Name: "b"}); err != nil {
		t.Fatalf("b: %v", err)
	}
	if err := g.AddUnit(impl.UnitSpec{Name: "c"}); !errors.Is(err, impl.ErrUnitLimit) {
		t.Fatalf("err = %v, want ErrUnitLimit", err)
	}
	if got := g.Units(); len(got) != 2 {
		t.Fatalf("units = %v, want 2", got)
	}
}

func TestAddEdgeRejectsUnknownUnit(t *testing.T) {
	g := impl.NewUnitDependencyGuard(impl.UnitPolicy{MaxUnits: 4, MaxEdges: 8})
	if err := g.AddUnit(impl.UnitSpec{Name: "web"}); err != nil {
		t.Fatalf("add unit: %v", err)
	}
	if err := g.AddEdge("web", "db", impl.EdgeRequires); !errors.Is(err, impl.ErrUnknownUnit) {
		t.Fatalf("err = %v, want ErrUnknownUnit", err)
	}
	if st := g.Stats(); st.Edges != 0 {
		t.Fatalf("edges = %d, want 0", st.Edges)
	}
}

func TestAddEdgeRejectsSelfDependency(t *testing.T) {
	g := impl.NewUnitDependencyGuard(impl.UnitPolicy{MaxUnits: 4, MaxEdges: 8})
	if err := g.AddUnit(impl.UnitSpec{Name: "db"}); err != nil {
		t.Fatalf("add unit: %v", err)
	}
	if err := g.AddEdge("db", "db", impl.EdgeRequires); !errors.Is(err, impl.ErrSelfDependency) {
		t.Fatalf("err = %v, want ErrSelfDependency", err)
	}
}

func TestAddEdgeRejectsNonCriticalPullingCritical(t *testing.T) {
	g := impl.NewUnitDependencyGuard(impl.UnitPolicy{MaxUnits: 8, MaxEdges: 8})
	if err := g.AddUnit(impl.UnitSpec{Name: "web"}); err != nil {
		t.Fatalf("web: %v", err)
	}
	if err := g.AddUnit(impl.UnitSpec{Name: "auditd", Critical: true}); err != nil {
		t.Fatalf("auditd: %v", err)
	}
	if err := g.AddEdge("web", "auditd", impl.EdgeRequires); !errors.Is(err, impl.ErrCriticalDependency) {
		t.Fatalf("err = %v, want ErrCriticalDependency", err)
	}
	if err := g.AddUnit(impl.UnitSpec{Name: "core", Critical: true}); err != nil {
		t.Fatalf("core: %v", err)
	}
	if err := g.AddEdge("core", "web", impl.EdgeRequires); err != nil {
		t.Fatalf("critical to non-critical edge: %v", err)
	}
	if st := g.Stats(); st.Edges != 1 {
		t.Fatalf("edges = %d, want 1", st.Edges)
	}
}

func TestStrongCycleDetectedByValidate(t *testing.T) {
	g := impl.NewUnitDependencyGuard(impl.UnitPolicy{MaxUnits: 8, MaxEdges: 8})
	if err := g.AddUnit(impl.UnitSpec{Name: "a"}); err != nil {
		t.Fatalf("a: %v", err)
	}
	if err := g.AddUnit(impl.UnitSpec{Name: "b"}); err != nil {
		t.Fatalf("b: %v", err)
	}
	if err := g.AddEdge("a", "b", impl.EdgeRequires); err != nil {
		t.Fatalf("a->b: %v", err)
	}
	if err := g.AddEdge("b", "a", impl.EdgeRequires); err != nil {
		t.Fatalf("b->a: %v", err)
	}
	viol, err := g.Validate()
	if !errors.Is(err, impl.ErrStrongCycle) {
		t.Fatalf("validate err = %v, want ErrStrongCycle", err)
	}
	found := false
	for _, v := range viol {
		if v.Kind == impl.ViolationStrongCycle {
			found = true
		}
	}
	if !found {
		t.Fatalf("violations = %+v, want ViolationStrongCycle", viol)
	}
	if _, err := g.StartPlan(); !errors.Is(err, impl.ErrStrongCycle) {
		t.Fatalf("start plan err = %v, want ErrStrongCycle", err)
	}
}

func TestStartPlanOrdersDependenciesFirst(t *testing.T) {
	g := impl.NewUnitDependencyGuard(impl.UnitPolicy{MaxUnits: 8, MaxEdges: 8})
	for _, name := range []string{"a", "b", "c"} {
		if err := g.AddUnit(impl.UnitSpec{Name: name}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := g.AddEdge("a", "b", impl.EdgeRequires); err != nil {
		t.Fatalf("a->b: %v", err)
	}
	if err := g.AddEdge("b", "c", impl.EdgeRequires); err != nil {
		t.Fatalf("b->c: %v", err)
	}
	viol, err := g.Validate()
	if err != nil || len(viol) != 0 {
		t.Fatalf("validate = %v, %v; want clean graph", viol, err)
	}
	plan, err := g.StartPlan()
	if err != nil {
		t.Fatalf("start plan: %v", err)
	}
	if !equalStrings(plan, []string{"c", "b", "a"}) {
		t.Fatalf("plan = %v, want [c b a]", plan)
	}
}

func TestStartPlanOrdersWeakEdges(t *testing.T) {
	g := impl.NewUnitDependencyGuard(impl.UnitPolicy{MaxUnits: 8, MaxEdges: 8})
	if err := g.AddUnit(impl.UnitSpec{Name: "a"}); err != nil {
		t.Fatalf("a: %v", err)
	}
	if err := g.AddUnit(impl.UnitSpec{Name: "b"}); err != nil {
		t.Fatalf("b: %v", err)
	}
	if err := g.AddEdge("a", "b", impl.EdgeWants); err != nil {
		t.Fatalf("a->b: %v", err)
	}
	plan, err := g.StartPlan()
	if err != nil {
		t.Fatalf("start plan: %v", err)
	}
	if !equalStrings(plan, []string{"b", "a"}) {
		t.Fatalf("plan = %v, want [b a]", plan)
	}
}

func TestStartPlanTieBreakAlphabetical(t *testing.T) {
	g := impl.NewUnitDependencyGuard(impl.UnitPolicy{MaxUnits: 8, MaxEdges: 8})
	for _, name := range []string{"charlie", "alpha", "bravo"} {
		if err := g.AddUnit(impl.UnitSpec{Name: name}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	plan, err := g.StartPlan()
	if err != nil {
		t.Fatalf("start plan: %v", err)
	}
	if !equalStrings(plan, []string{"alpha", "bravo", "charlie"}) {
		t.Fatalf("plan = %v, want alphabetical order", plan)
	}
}

func TestStopPlanReverseOrder(t *testing.T) {
	g := impl.NewUnitDependencyGuard(impl.UnitPolicy{MaxUnits: 8, MaxEdges: 8})
	for _, name := range []string{"a", "b", "c"} {
		if err := g.AddUnit(impl.UnitSpec{Name: name}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := g.AddEdge("a", "b", impl.EdgeRequires); err != nil {
		t.Fatalf("a->b: %v", err)
	}
	if err := g.AddEdge("b", "c", impl.EdgeRequires); err != nil {
		t.Fatalf("b->c: %v", err)
	}
	plan, err := g.StopPlan("c")
	if err != nil {
		t.Fatalf("stop plan: %v", err)
	}
	if !equalStrings(plan, []string{"a", "b", "c"}) {
		t.Fatalf("stop plan = %v, want [a b c]", plan)
	}
	only, err := g.StopPlan("a")
	if err != nil {
		t.Fatalf("stop leaf: %v", err)
	}
	if !equalStrings(only, []string{"a"}) {
		t.Fatalf("stop leaf = %v, want [a]", only)
	}
}

func TestStopPlanRejectsUnknownUnit(t *testing.T) {
	g := impl.NewUnitDependencyGuard(impl.UnitPolicy{MaxUnits: 4, MaxEdges: 8})
	if _, err := g.StopPlan("ghost"); !errors.Is(err, impl.ErrUnknownUnit) {
		t.Fatalf("err = %v, want ErrUnknownUnit", err)
	}
}

func TestSnapshotRestorePreservesGraph(t *testing.T) {
	cfg := impl.UnitPolicy{MaxUnits: 8, MaxEdges: 8}
	g := impl.NewUnitDependencyGuard(cfg)
	for _, name := range []string{"a", "b", "c"} {
		if err := g.AddUnit(impl.UnitSpec{Name: name, Critical: name == "c"}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := g.AddEdge("a", "b", impl.EdgeRequires); err != nil {
		t.Fatalf("a->b: %v", err)
	}
	if err := g.AddEdge("b", "c", impl.EdgeWants); err != nil {
		t.Fatalf("b->c: %v", err)
	}
	plan, err := g.StartPlan()
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("snapshot is empty")
	}
	st1 := g.Stats()
	g2 := impl.NewUnitDependencyGuard(cfg)
	if err := g2.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := g2.Units(); !equalStrings(got, g.Units()) {
		t.Fatalf("units = %v, want %v", got, g.Units())
	}
	if st2 := g2.Stats(); st2 != st1 {
		t.Fatalf("stats = %+v, want %+v", st2, st1)
	}
	plan2, err := g2.StartPlan()
	if err != nil {
		t.Fatalf("restored plan: %v", err)
	}
	if !equalStrings(plan2, plan) {
		t.Fatalf("plan = %v, want %v", plan2, plan)
	}
}

func TestConcurrentAddUnitSingleWinner(t *testing.T) {
	g := impl.NewUnitDependencyGuard(impl.UnitPolicy{MaxUnits: 8, MaxEdges: 8})
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := g.AddUnit(impl.UnitSpec{Name: "dup"})
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
				return
			}
			if !errors.Is(err, impl.ErrDuplicateUnit) {
				t.Errorf("err = %v, want ErrDuplicateUnit", err)
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		t.Fatalf("successful adds = %d, want 1", ok)
	}
	if got := g.Units(); !equalStrings(got, []string{"dup"}) {
		t.Fatalf("units = %v, want [dup]", got)
	}
}

package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch53-go-game-b-10"
)

func sortLimits() impl.SortLimits {
	return impl.SortLimits{MaxPasses: 8, MaxDepsPerPass: 4}
}

func registerPass(t *testing.T, s *impl.Sorter, name string) {
	t.Helper()
	if err := s.Register(impl.PostFxPass{Name: name, Enabled: true}); err != nil {
		t.Fatalf("register %q: %v", name, err)
	}
}

func TestRegisterRejectsEmptyName(t *testing.T) {
	s := impl.NewSorter(sortLimits())
	err := s.Register(impl.PostFxPass{Name: "", Enabled: true})
	if !errors.Is(err, impl.ErrInvalidPass) {
		t.Fatalf("want ErrInvalidPass, got %v", err)
	}
}

func TestRegisterRejectsDuplicate(t *testing.T) {
	s := impl.NewSorter(sortLimits())
	registerPass(t, s, "bloom")
	err := s.Register(impl.PostFxPass{Name: "bloom", Enabled: true})
	if !errors.Is(err, impl.ErrDuplicate) {
		t.Fatalf("want ErrDuplicate, got %v", err)
	}
}

func TestRegisterRejectsPassLimit(t *testing.T) {
	s := impl.NewSorter(impl.SortLimits{MaxPasses: 2, MaxDepsPerPass: 4})
	registerPass(t, s, "a")
	registerPass(t, s, "b")
	err := s.Register(impl.PostFxPass{Name: "c", Enabled: true})
	if !errors.Is(err, impl.ErrPassLimit) {
		t.Fatalf("want ErrPassLimit, got %v", err)
	}
}

func TestAddDependencyUnknownPass(t *testing.T) {
	s := impl.NewSorter(sortLimits())
	registerPass(t, s, "a")
	err := s.AddDependency("a", "b")
	if !errors.Is(err, impl.ErrUnknownPass) {
		t.Fatalf("want ErrUnknownPass, got %v", err)
	}
}

func TestAddDependencyRejectsSelf(t *testing.T) {
	s := impl.NewSorter(sortLimits())
	registerPass(t, s, "a")
	err := s.AddDependency("a", "a")
	if !errors.Is(err, impl.ErrSelfDependency) {
		t.Fatalf("want ErrSelfDependency, got %v", err)
	}
}

func TestAddDependencyRejectsReverseConflict(t *testing.T) {
	s := impl.NewSorter(sortLimits())
	registerPass(t, s, "a")
	registerPass(t, s, "b")
	if err := s.AddDependency("a", "b"); err != nil {
		t.Fatalf("add a before b: %v", err)
	}
	err := s.AddDependency("b", "a")
	if !errors.Is(err, impl.ErrConflictingEdge) {
		t.Fatalf("want ErrConflictingEdge, got %v", err)
	}
	order, err := s.Order()
	if err != nil {
		t.Fatalf("order: %v", err)
	}
	if !reflect.DeepEqual(order, []string{"a", "b"}) {
		t.Fatalf("order = %v, want [a b]", order)
	}
}

func TestAddDependencyRespectsLimit(t *testing.T) {
	s := impl.NewSorter(impl.SortLimits{MaxPasses: 4, MaxDepsPerPass: 1})
	registerPass(t, s, "a")
	registerPass(t, s, "b")
	registerPass(t, s, "c")
	if err := s.AddDependency("a", "b"); err != nil {
		t.Fatalf("first dependency: %v", err)
	}
	err := s.AddDependency("a", "c")
	if !errors.Is(err, impl.ErrDependencyLimit) {
		t.Fatalf("want ErrDependencyLimit, got %v", err)
	}
}

func TestOrderAutoEdgesFromResources(t *testing.T) {
	s := impl.NewSorter(sortLimits())
	if err := s.Register(impl.PostFxPass{Name: "grade", Reads: []string{"bloom_tex"}, Enabled: true}); err != nil {
		t.Fatalf("register grade: %v", err)
	}
	if err := s.Register(impl.PostFxPass{Name: "bloom", Writes: []string{"bloom_tex"}, Enabled: true}); err != nil {
		t.Fatalf("register bloom: %v", err)
	}
	order, err := s.Order()
	if err != nil {
		t.Fatalf("order: %v", err)
	}
	if !reflect.DeepEqual(order, []string{"bloom", "grade"}) {
		t.Fatalf("order = %v, want [bloom grade]", order)
	}
}

func TestOrderStableForEqualInDegree(t *testing.T) {
	s := impl.NewSorter(sortLimits())
	registerPass(t, s, "b")
	registerPass(t, s, "a")
	registerPass(t, s, "c")
	order, err := s.Order()
	if err != nil {
		t.Fatalf("order: %v", err)
	}
	if !reflect.DeepEqual(order, []string{"b", "a", "c"}) {
		t.Fatalf("order = %v, want registration order [b a c]", order)
	}
}

func TestOrderRespectsExplicitDependency(t *testing.T) {
	s := impl.NewSorter(sortLimits())
	registerPass(t, s, "c")
	registerPass(t, s, "b")
	registerPass(t, s, "a")
	if err := s.AddDependency("a", "b"); err != nil {
		t.Fatalf("add a before b: %v", err)
	}
	if err := s.AddDependency("b", "c"); err != nil {
		t.Fatalf("add b before c: %v", err)
	}
	order, err := s.Order()
	if err != nil {
		t.Fatalf("order: %v", err)
	}
	if !reflect.DeepEqual(order, []string{"a", "b", "c"}) {
		t.Fatalf("order = %v, want [a b c]", order)
	}
}

func TestDisableRemovesLeafPass(t *testing.T) {
	s := impl.NewSorter(sortLimits())
	registerPass(t, s, "a")
	registerPass(t, s, "b")
	registerPass(t, s, "c")
	if err := s.AddDependency("a", "b"); err != nil {
		t.Fatalf("add a before b: %v", err)
	}
	if err := s.SetEnabled("b", false); err != nil {
		t.Fatalf("disable b: %v", err)
	}
	order, err := s.Order()
	if err != nil {
		t.Fatalf("order: %v", err)
	}
	if !reflect.DeepEqual(order, []string{"a", "c"}) {
		t.Fatalf("order = %v, want [a c]", order)
	}
	if stats := s.Stats(); stats.Disabled != 1 {
		t.Fatalf("stats.Disabled = %d, want 1", stats.Disabled)
	}
}

func TestCycleDetectedAndReported(t *testing.T) {
	s := impl.NewSorter(sortLimits())
	registerPass(t, s, "a")
	registerPass(t, s, "b")
	registerPass(t, s, "c")
	if err := s.AddDependency("a", "b"); err != nil {
		t.Fatalf("add a before b: %v", err)
	}
	if err := s.AddDependency("b", "c"); err != nil {
		t.Fatalf("add b before c: %v", err)
	}
	err := s.AddDependency("c", "a")
	if !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("want ErrCycle, got %v", err)
	}
	ring := s.Cycle()
	if len(ring) != 3 {
		t.Fatalf("cycle length = %d, want 3 (%v)", len(ring), ring)
	}
	seen := map[string]bool{}
	for _, name := range ring {
		seen[name] = true
	}
	for _, name := range []string{"a", "b", "c"} {
		if !seen[name] {
			t.Fatalf("cycle %v missing %q", ring, name)
		}
	}
	order, err := s.Order()
	if err != nil {
		t.Fatalf("order after rejected cycle edge: %v", err)
	}
	if !reflect.DeepEqual(order, []string{"a", "b", "c"}) {
		t.Fatalf("order = %v, want previous valid order [a b c]", order)
	}
}

func TestSnapshotRestoreKeepsOrder(t *testing.T) {
	s := impl.NewSorter(sortLimits())
	registerPass(t, s, "a")
	registerPass(t, s, "b")
	if err := s.AddDependency("a", "b"); err != nil {
		t.Fatalf("add a before b: %v", err)
	}
	snap := s.Snapshot()
	other := impl.NewSorter(sortLimits())
	if err := other.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	order, err := other.Order()
	if err != nil {
		t.Fatalf("order after restore: %v", err)
	}
	if !reflect.DeepEqual(order, []string{"a", "b"}) {
		t.Fatalf("order after restore = %v, want [a b]", order)
	}
	stats := other.Stats()
	if stats.Passes != 2 {
		t.Fatalf("stats.Passes = %d, want 2", stats.Passes)
	}
	if stats.Edges != 1 {
		t.Fatalf("stats.Edges = %d, want 1", stats.Edges)
	}
}

func TestStatsCountsPassesAndEdges(t *testing.T) {
	s := impl.NewSorter(sortLimits())
	registerPass(t, s, "a")
	registerPass(t, s, "b")
	registerPass(t, s, "c")
	if err := s.AddDependency("a", "b"); err != nil {
		t.Fatalf("add a before b: %v", err)
	}
	if err := s.AddDependency("b", "c"); err != nil {
		t.Fatalf("add b before c: %v", err)
	}
	stats := s.Stats()
	if stats.Passes != 3 {
		t.Fatalf("stats.Passes = %d, want 3", stats.Passes)
	}
	if stats.Edges != 2 {
		t.Fatalf("stats.Edges = %d, want 2", stats.Edges)
	}
	if stats.Ordered != 3 {
		t.Fatalf("stats.Ordered = %d, want 3", stats.Ordered)
	}
}

func TestDependentsListsDirectChildren(t *testing.T) {
	s := impl.NewSorter(sortLimits())
	registerPass(t, s, "a")
	registerPass(t, s, "b")
	registerPass(t, s, "c")
	if err := s.AddDependency("a", "b"); err != nil {
		t.Fatalf("add a before b: %v", err)
	}
	if err := s.AddDependency("a", "c"); err != nil {
		t.Fatalf("add a before c: %v", err)
	}
	deps := s.Dependents("a")
	if !reflect.DeepEqual(deps, []string{"b", "c"}) {
		t.Fatalf("dependents of a = %v, want [b c]", deps)
	}
	if got := s.Dependents("b"); len(got) != 0 {
		t.Fatalf("dependents of b = %v, want empty", got)
	}
}

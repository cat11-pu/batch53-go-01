package task

import (
	"errors"
	"sort"
	"testing"

	impl "gsb/batch53-go-game-b-13"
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

func refs(names ...string) []impl.ResourceRef {
	out := make([]impl.ResourceRef, 0, len(names))
	for _, n := range names {
		out = append(out, impl.ResourceRef{Name: n})
	}
	return out
}

func TestAddPassRejectsDuplicate(t *testing.T) {
	g := impl.NewGraph(impl.GraphLimits{MaxPasses: 8, MaxRefsPerPass: 4, MaxVersions: 32})
	if err := g.AddPass("gbuffer", refs("depth"), nil); err != nil {
		t.Fatalf("first add: %v", err)
	}
	if err := g.AddPass("gbuffer", nil, refs("albedo")); !errors.Is(err, impl.ErrDuplicate) {
		t.Fatalf("want ErrDuplicate, got %v", err)
	}
	if got := g.Passes(); !equalStrings(got, []string{"gbuffer"}) {
		t.Fatalf("passes = %v", got)
	}
}

func TestAddPassRejectsEmptyNames(t *testing.T) {
	g := impl.NewGraph(impl.GraphLimits{MaxPasses: 8, MaxRefsPerPass: 4, MaxVersions: 32})
	if err := g.AddPass("", nil, refs("color")); !errors.Is(err, impl.ErrInvalidPass) {
		t.Fatalf("empty pass: want ErrInvalidPass, got %v", err)
	}
	if err := g.AddPass("main", nil, refs("")); !errors.Is(err, impl.ErrInvalidResource) {
		t.Fatalf("empty resource: want ErrInvalidResource, got %v", err)
	}
	if got := len(g.Passes()); got != 0 {
		t.Fatalf("rejected passes registered %d entries", got)
	}
}

func TestAddPassEnforcesRefLimit(t *testing.T) {
	g := impl.NewGraph(impl.GraphLimits{MaxPasses: 8, MaxRefsPerPass: 2, MaxVersions: 32})
	if err := g.AddPass("wide", refs("a", "b", "c"), nil); !errors.Is(err, impl.ErrTooManyRefs) {
		t.Fatalf("want ErrTooManyRefs, got %v", err)
	}
	if err := g.AddPass("tight", refs("a"), refs("b")); err != nil {
		t.Fatalf("two refs must be accepted: %v", err)
	}
}

func TestAddPassEnforcesPassLimit(t *testing.T) {
	g := impl.NewGraph(impl.GraphLimits{MaxPasses: 2, MaxRefsPerPass: 4, MaxVersions: 32})
	if err := g.AddPass("a", nil, refs("x")); err != nil {
		t.Fatalf("add a: %v", err)
	}
	if err := g.AddPass("b", nil, refs("y")); err != nil {
		t.Fatalf("add b: %v", err)
	}
	if err := g.AddPass("c", nil, refs("z")); !errors.Is(err, impl.ErrPassLimit) {
		t.Fatalf("want ErrPassLimit, got %v", err)
	}
}

func TestBuildConnectsReadsToFinalWriter(t *testing.T) {
	g := impl.NewGraph(impl.GraphLimits{MaxPasses: 8, MaxRefsPerPass: 4, MaxVersions: 32})
	if err := g.AddPass("shadow", nil, refs("depth")); err != nil {
		t.Fatalf("add shadow: %v", err)
	}
	if err := g.AddPass("main", refs("depth"), refs("color")); err != nil {
		t.Fatalf("add main: %v", err)
	}
	if err := g.AddPass("post", refs("depth"), nil); err != nil {
		t.Fatalf("add post: %v", err)
	}
	vs, err := g.Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(vs) != 3 {
		t.Fatalf("vertices = %d, want 3", len(vs))
	}
	for _, v := range vs {
		if v.Name != "main" {
			continue
		}
		if !equalStrings(v.Deps, []string{"shadow"}) {
			t.Fatalf("main deps = %v, want [shadow]", v.Deps)
		}
		if v.Depth != 1 {
			t.Fatalf("main depth = %d, want 1", v.Depth)
		}
	}
	deps, err := g.Depends("post")
	if err != nil {
		t.Fatalf("depends post: %v", err)
	}
	if !equalStrings(deps, []string{"shadow"}) {
		t.Fatalf("post deps = %v, want [shadow]", deps)
	}
	if v, err := g.Version("depth"); err != nil || v != 1 {
		t.Fatalf("version depth = %d err=%v, want 1", v, err)
	}
	if _, err := g.Version("never-written"); !errors.Is(err, impl.ErrUnknownResource) {
		t.Fatalf("want ErrUnknownResource, got %v", err)
	}
}

func TestBuildSerializesWriters(t *testing.T) {
	g := impl.NewGraph(impl.GraphLimits{MaxPasses: 8, MaxRefsPerPass: 4, MaxVersions: 32})
	if err := g.AddPass("first", nil, refs("hdr")); err != nil {
		t.Fatalf("add first: %v", err)
	}
	if err := g.AddPass("second", nil, refs("hdr")); err != nil {
		t.Fatalf("add second: %v", err)
	}
	if _, err := g.Build(); err != nil {
		t.Fatalf("build: %v", err)
	}
	deps, err := g.Depends("second")
	if err != nil {
		t.Fatalf("depends: %v", err)
	}
	if !equalStrings(deps, []string{"first"}) {
		t.Fatalf("second deps = %v, want [first]", deps)
	}
	if v, err := g.Version("hdr"); err != nil || v != 2 {
		t.Fatalf("version hdr = %d err=%v, want 2", v, err)
	}
}

func TestBuildTreatsReadWithoutWriterAsExternal(t *testing.T) {
	g := impl.NewGraph(impl.GraphLimits{MaxPasses: 8, MaxRefsPerPass: 4, MaxVersions: 32})
	if err := g.AddPass("tonemap", refs("backbuffer"), nil); err != nil {
		t.Fatalf("add: %v", err)
	}
	if _, err := g.Build(); err != nil {
		t.Fatalf("build: %v", err)
	}
	deps, err := g.Depends("tonemap")
	if err != nil {
		t.Fatalf("depends: %v", err)
	}
	if len(deps) != 0 {
		t.Fatalf("external read must not gain producers: %v", deps)
	}
	if v, err := g.Version("backbuffer"); err != nil || v != 0 {
		t.Fatalf("version backbuffer = %d err=%v, want 0", v, err)
	}
}

func TestBuildDetectsCycle(t *testing.T) {
	g := impl.NewGraph(impl.GraphLimits{MaxPasses: 8, MaxRefsPerPass: 4, MaxVersions: 32})
	if err := g.AddPass("a", refs("y"), refs("x")); err != nil {
		t.Fatalf("add a: %v", err)
	}
	if err := g.AddPass("b", refs("x"), refs("y")); err != nil {
		t.Fatalf("add b: %v", err)
	}
	vs, err := g.Build()
	if !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("want ErrCycle, got %v", err)
	}
	names := make([]string, 0, len(vs))
	for _, v := range vs {
		names = append(names, v.Name)
	}
	sort.Strings(names)
	if !equalStrings(names, []string{"a", "b"}) {
		t.Fatalf("cycle members = %v, want [a b]", names)
	}
}

func TestCycleKeepsPreviousTopoOrder(t *testing.T) {
	g := impl.NewGraph(impl.GraphLimits{MaxPasses: 8, MaxRefsPerPass: 4, MaxVersions: 32})
	if err := g.AddPass("a", refs("y"), refs("x")); err != nil {
		t.Fatalf("add a: %v", err)
	}
	order, err := g.TopoOrder()
	if err != nil {
		t.Fatalf("topo: %v", err)
	}
	if !equalStrings(order, []string{"a"}) {
		t.Fatalf("order = %v, want [a]", order)
	}
	if err := g.AddPass("b", refs("x"), refs("y")); err != nil {
		t.Fatalf("add b: %v", err)
	}
	if _, err := g.Build(); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("want ErrCycle, got %v", err)
	}
	order, err = g.TopoOrder()
	if err != nil {
		t.Fatalf("topo after cycle: %v", err)
	}
	if !equalStrings(order, []string{"a"}) {
		t.Fatalf("published order must survive a failed build: %v", order)
	}
}

func TestTopoOrderTieBreaksByName(t *testing.T) {
	g := impl.NewGraph(impl.GraphLimits{MaxPasses: 8, MaxRefsPerPass: 4, MaxVersions: 32})
	for _, name := range []string{"c", "a", "b"} {
		if err := g.AddPass(name, nil, nil); err != nil {
			t.Fatalf("add %s: %v", name, err)
		}
	}
	order, err := g.TopoOrder()
	if err != nil {
		t.Fatalf("topo: %v", err)
	}
	if !equalStrings(order, []string{"a", "b", "c"}) {
		t.Fatalf("order = %v, want [a b c]", order)
	}
}

func TestCullRemovesDeadPass(t *testing.T) {
	g := impl.NewGraph(impl.GraphLimits{MaxPasses: 8, MaxRefsPerPass: 4, MaxVersions: 32})
	if err := g.AddPass("shadow", nil, refs("depth")); err != nil {
		t.Fatalf("add shadow: %v", err)
	}
	if err := g.AddPass("main", refs("depth"), refs("@present")); err != nil {
		t.Fatalf("add main: %v", err)
	}
	if err := g.AddPass("dead", nil, refs("scratch")); err != nil {
		t.Fatalf("add dead: %v", err)
	}
	culled, err := g.Cull()
	if err != nil {
		t.Fatalf("cull: %v", err)
	}
	if !equalStrings(culled, []string{"dead"}) {
		t.Fatalf("culled = %v, want [dead]", culled)
	}
	if got := g.Passes(); !equalStrings(got, []string{"shadow", "main"}) {
		t.Fatalf("passes after cull = %v", got)
	}
	again, err := g.Cull()
	if err != nil {
		t.Fatalf("second cull: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("second cull removed %v", again)
	}
}

func TestCullKeepsSideEffectPasses(t *testing.T) {
	g := impl.NewGraph(impl.GraphLimits{MaxPasses: 8, MaxRefsPerPass: 4, MaxVersions: 32})
	if err := g.AddPass("present", nil, refs("@present")); err != nil {
		t.Fatalf("add present: %v", err)
	}
	culled, err := g.Cull()
	if err != nil {
		t.Fatalf("cull: %v", err)
	}
	if len(culled) != 0 {
		t.Fatalf("side-effect pass was culled: %v", culled)
	}
	if got := g.Passes(); !equalStrings(got, []string{"present"}) {
		t.Fatalf("passes = %v", got)
	}
}

func TestSnapshotRestorePreservesVersions(t *testing.T) {
	g := impl.NewGraph(impl.GraphLimits{MaxPasses: 8, MaxRefsPerPass: 4, MaxVersions: 32})
	if err := g.AddPass("a", nil, refs("x")); err != nil {
		t.Fatalf("add a: %v", err)
	}
	if err := g.AddPass("b", nil, refs("x")); err != nil {
		t.Fatalf("add b: %v", err)
	}
	snap := g.Snapshot()
	if err := g.AddPass("c", nil, refs("x")); err != nil {
		t.Fatalf("add c: %v", err)
	}
	if v, err := g.Version("x"); err != nil || v != 3 {
		t.Fatalf("version before restore = %d err=%v, want 3", v, err)
	}
	if err := g.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if v, err := g.Version("x"); err != nil || v != 2 {
		t.Fatalf("version after restore = %d err=%v, want 2", v, err)
	}
	if got := g.Passes(); !equalStrings(got, []string{"a", "b"}) {
		t.Fatalf("passes after restore = %v", got)
	}
	order, err := g.TopoOrder()
	if err != nil {
		t.Fatalf("topo after restore: %v", err)
	}
	if !equalStrings(order, []string{"a", "b"}) {
		t.Fatalf("order after restore = %v", order)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	g := impl.NewGraph(impl.GraphLimits{MaxPasses: 8, MaxRefsPerPass: 4, MaxVersions: 32})
	if err := g.AddPass("a", nil, refs("x")); err != nil {
		t.Fatalf("add a: %v", err)
	}
	before := g.Passes()
	bad := impl.GraphSnapshot{
		Passes:   []impl.PassSpec{{Name: "a", Writes: []string{"x"}}},
		Versions: map[string]int{"x": -2},
	}
	if err := g.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("want ErrBadSnapshot, got %v", err)
	}
	if got := g.Passes(); !equalStrings(got, before) {
		t.Fatalf("passes changed: %v -> %v", before, got)
	}
	if v, err := g.Version("x"); err != nil || v != 1 {
		t.Fatalf("version after rejected restore = %d err=%v, want 1", v, err)
	}
}

func TestRemovePassDropsWriter(t *testing.T) {
	g := impl.NewGraph(impl.GraphLimits{MaxPasses: 8, MaxRefsPerPass: 4, MaxVersions: 32})
	if err := g.AddPass("a", nil, refs("x")); err != nil {
		t.Fatalf("add a: %v", err)
	}
	if err := g.AddPass("b", refs("x"), nil); err != nil {
		t.Fatalf("add b: %v", err)
	}
	deps, err := g.Depends("b")
	if err != nil {
		t.Fatalf("depends: %v", err)
	}
	if !equalStrings(deps, []string{"a"}) {
		t.Fatalf("b deps = %v, want [a]", deps)
	}
	if err := g.RemovePass("a"); err != nil {
		t.Fatalf("remove a: %v", err)
	}
	deps, err = g.Depends("b")
	if err != nil {
		t.Fatalf("depends after remove: %v", err)
	}
	if len(deps) != 0 {
		t.Fatalf("b deps after remove = %v, want empty", deps)
	}
	if err := g.RemovePass("zzz"); !errors.Is(err, impl.ErrUnknownPass) {
		t.Fatalf("want ErrUnknownPass, got %v", err)
	}
}

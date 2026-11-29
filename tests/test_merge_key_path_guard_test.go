package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-09"
)

func TestParseKeySplitsSegments(t *testing.T) {
	g := impl.NewGuard()
	kp, err := g.ParseKey("a.b.c")
	if err != nil {
		t.Fatalf("ParseKey: %v", err)
	}
	if kp.Raw != "a.b.c" || kp.Depth != 3 || len(kp.Segments) != 3 {
		t.Fatalf("want raw a.b.c depth 3, got %+v", kp)
	}
	for i, want := range []string{"a", "b", "c"} {
		if kp.Segments[i] != want {
			t.Fatalf("segment %d want %q, got %q", i, want, kp.Segments[i])
		}
	}
}

func TestParseKeyRejectsEmptyPath(t *testing.T) {
	g := impl.NewGuard()
	if _, err := g.ParseKey(""); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("empty path want ErrInvalidPath, got %v", err)
	}
	if _, err := g.ParseKey("a..b"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("double dot want ErrInvalidPath, got %v", err)
	}
}

func TestParseKeyRejectsProtoSegment(t *testing.T) {
	g := impl.NewGuard()
	if _, err := g.ParseKey("a.__proto__.b"); !errors.Is(err, impl.ErrProtoKey) {
		t.Fatalf("want ErrProtoKey, got %v", err)
	}
}

func TestParseKeyRejectsConstructorSegment(t *testing.T) {
	g := impl.NewGuard()
	if _, err := g.ParseKey("constructor.x"); !errors.Is(err, impl.ErrProtoKey) {
		t.Fatalf("want ErrProtoKey, got %v", err)
	}
}

func TestCheckAcceptsPlainPath(t *testing.T) {
	g := impl.NewGuard()
	v, err := g.Check(impl.KeyPath{Raw: "a.b", Segments: []string{"a", "b"}, Depth: 2})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !v.OK || v.Code != "" {
		t.Fatalf("plain path want ok with empty code, got %+v", v)
	}
}

func TestCheckRejectsPrototypeSegment(t *testing.T) {
	g := impl.NewGuard()
	v, err := g.Check(impl.KeyPath{Raw: "prototype", Segments: []string{"prototype"}, Depth: 1})
	if !errors.Is(err, impl.ErrProtoKey) {
		t.Fatalf("want ErrProtoKey, got %v", err)
	}
	if v.OK || v.Code != "proto-key" {
		t.Fatalf("want ok=false code=proto-key, got %+v", v)
	}
}

func TestDeepMergeCombinesNestedMaps(t *testing.T) {
	g := impl.NewGuard()
	dst := map[string]any{
		"a":      1,
		"nested": map[string]any{"x": 1},
	}
	src := map[string]any{
		"b":      2,
		"nested": map[string]any{"y": 2},
	}
	merged, err := g.DeepMerge(dst, src)
	if err != nil {
		t.Fatalf("DeepMerge: %v", err)
	}
	if merged["a"] != 1 || merged["b"] != 2 {
		t.Fatalf("top level merge wrong: %v", merged)
	}
	nested, ok := merged["nested"].(map[string]any)
	if !ok {
		t.Fatalf("nested want map, got %T", merged["nested"])
	}
	if nested["x"] != 1 || nested["y"] != 2 {
		t.Fatalf("nested merge want x=1 y=2, got %v", nested)
	}
	if _, leaked := dst["b"]; leaked {
		t.Fatalf("dst must stay untouched, got %v", dst)
	}
	if _, leaked := dst["nested"].(map[string]any)["y"]; leaked {
		t.Fatalf("dst nested must stay untouched, got %v", dst)
	}
}

func TestDeepMergeOverwritesScalar(t *testing.T) {
	g := impl.NewGuard()
	merged, err := g.DeepMerge(map[string]any{"a": 1}, map[string]any{"a": 2})
	if err != nil {
		t.Fatalf("DeepMerge: %v", err)
	}
	if merged["a"] != 2 {
		t.Fatalf("src scalar must win, got %v", merged["a"])
	}
}

func TestDeepMergeRejectsProtoKey(t *testing.T) {
	g := impl.NewGuard()
	dst := map[string]any{"a": 1}
	src := map[string]any{
		"__proto__": map[string]any{"polluted": true},
	}
	if _, err := g.DeepMerge(dst, src); !errors.Is(err, impl.ErrProtoKey) {
		t.Fatalf("want ErrProtoKey, got %v", err)
	}
	if len(dst) != 1 {
		t.Fatalf("rejected merge must leave dst intact, got %v", dst)
	}
	if _, bad := dst["__proto__"]; bad {
		t.Fatalf("half key left behind: %v", dst)
	}
}

func TestDeepMergeEnforcesDepthBudget(t *testing.T) {
	g := impl.NewGuard(impl.WithMaxDepth(2))
	dst := map[string]any{"a": 1}
	src := map[string]any{
		"x": map[string]any{"y": map[string]any{"z": 1}},
	}
	if _, err := g.DeepMerge(dst, src); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("want ErrDepthExceeded, got %v", err)
	}
	if len(dst) != 1 {
		t.Fatalf("budget rejection must leave dst intact, got %v", dst)
	}
}

func TestCloneIsolatesNestedReferences(t *testing.T) {
	g := impl.NewGuard()
	orig := map[string]any{"nested": map[string]any{"x": 1}}
	cp, err := g.Clone(orig)
	if err != nil {
		t.Fatalf("Clone: %v", err)
	}
	cpMap, ok := cp.(map[string]any)
	if !ok {
		t.Fatalf("clone want map, got %T", cp)
	}
	cpMap["nested"].(map[string]any)["x"] = 99
	if orig["nested"].(map[string]any)["x"] != 1 {
		t.Fatalf("clone must not share nested map, orig mutated: %v", orig)
	}
	merged, err := g.DeepMerge(map[string]any{}, map[string]any{"n": map[string]any{"v": 1}})
	if err != nil {
		t.Fatalf("DeepMerge: %v", err)
	}
	merged["n"].(map[string]any)["v"] = 7
	if merged["n"].(map[string]any)["v"] != 7 {
		t.Fatalf("merged result must be mutable")
	}
}

func TestDiffReportsChanges(t *testing.T) {
	g := impl.NewGuard()
	a := map[string]any{"a": 1, "keep": 2}
	b := map[string]any{"a": 9, "keep": 2, "b": 3}
	p, err := g.Diff(a, b)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	want := []string{"add:b", "change:a"}
	if len(p.Ops) != len(want) {
		t.Fatalf("want ops %v, got %v", want, p.Ops)
	}
	for i := range want {
		if p.Ops[i] != want[i] {
			t.Fatalf("ops want %v, got %v", want, p.Ops)
		}
	}
	if p.Added != 1 || p.Changed != 1 || p.Removed != 0 {
		t.Fatalf("counters want added 1 changed 1 removed 0, got %+v", p)
	}
	if p.Values["a"] != 9 || p.Values["b"] != 3 {
		t.Fatalf("values want a=9 b=3, got %v", p.Values)
	}
}

func TestApplyPatchLeavesSourceIntact(t *testing.T) {
	g := impl.NewGuard()
	a := map[string]any{"a": 1, "keep": 2}
	b := map[string]any{"a": 9, "keep": 2, "b": 3}
	p, err := g.Diff(a, b)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	out, err := g.Apply(p, a)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if out["a"] != 9 || out["b"] != 3 || out["keep"] != 2 {
		t.Fatalf("applied map wrong: %v", out)
	}
	if a["a"] != 1 || len(a) != 2 {
		t.Fatalf("source map must stay intact, got %v", a)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	g := impl.NewGuard()
	merged, err := g.DeepMerge(map[string]any{"a": 1}, map[string]any{"b": map[string]any{"c": 2}})
	if err != nil {
		t.Fatalf("DeepMerge: %v", err)
	}
	st, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if st.Leaves != 2 || st.Depth != 2 {
		t.Fatalf("want leaves 2 depth 2, got %+v", st)
	}
	g2 := impl.NewGuard()
	if err := g2.Restore(st); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	d, err := g2.Diff(merged, st.Tree)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if len(d.Ops) != 0 {
		t.Fatalf("restored tree must equal merged tree, diff %v", d.Ops)
	}
}

func TestConcurrentMergeKeepsSnapshotWhole(t *testing.T) {
	g := impl.NewGuard()
	const n = 12
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			dst := map[string]any{"base": 0}
			src := map[string]any{"k": i}
			merged, err := g.DeepMerge(dst, src)
			if err != nil {
				errs[i] = err
				return
			}
			if merged["k"] != i || merged["base"] != 0 {
				errs[i] = errors.New("merged content mismatch")
			}
		}(i)
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("goroutine %d: %v", i, errs[i])
		}
	}
	st, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if st.Leaves != 1 {
		t.Fatalf("want single whole snapshot with 1 leaf, got %+v", st)
	}
}

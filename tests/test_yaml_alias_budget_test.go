package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-safety-b-22"
)

func scalarNode(s string) *impl.Node { return &impl.Node{Kind: impl.KindScalar, Text: s} }

func mapNode(keys []string, values []*impl.Node) *impl.Node {
	return &impl.Node{Kind: impl.KindMap, Keys: keys, Values: values}
}

func aliasNode(name string) *impl.Node { return &impl.Node{Alias: name} }

func TestScanCountsAnchorsAndDocs(t *testing.T) {
	g, err := impl.Scan([]byte("alpha: &x hello\nbeta: world\n"))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if g.Docs != 1 {
		t.Fatalf("docs: want 1, got %d", g.Docs)
	}
	if len(g.Anchors) != 1 {
		t.Fatalf("anchors: want 1, got %d", len(g.Anchors))
	}
	if g.Anchors["x"] == nil {
		t.Fatalf("anchor x must be registered")
	}
	if g.Root == nil || g.Root.Kind != impl.KindMap {
		t.Fatalf("root must be a map")
	}
	if len(g.Root.Keys) != 2 || g.Root.Keys[0] != "alpha" || g.Root.Keys[1] != "beta" {
		t.Fatalf("keys out of order: %v", g.Root.Keys)
	}
}

func TestScanRejectsTabIndent(t *testing.T) {
	if _, err := impl.Scan([]byte("alpha:\n\tbeta: 1\n")); !errors.Is(err, impl.ErrBadIndent) {
		t.Fatalf("want ErrBadIndent, got %v", err)
	}
}

func TestScanCollectsAliasOrder(t *testing.T) {
	src := "first: &x one\nsecond: *x\nthird: *x\n"
	g, err := impl.Scan([]byte(src))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(g.Aliases) != 2 {
		t.Fatalf("aliases: want 2, got %d", len(g.Aliases))
	}
	if g.Aliases[0] != "x" || g.Aliases[1] != "x" {
		t.Fatalf("alias order: %v", g.Aliases)
	}
}

func TestScanSeparatesDocuments(t *testing.T) {
	g, err := impl.Scan([]byte("a: 1\n---\nb: 2\n"))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if g.Docs != 2 {
		t.Fatalf("docs: want 2, got %d", g.Docs)
	}
	if g.Root == nil {
		t.Fatalf("root must not be nil")
	}
}

func TestAnalyzeCountsNodesAndDepth(t *testing.T) {
	root := mapNode([]string{"a", "b", "c"}, []*impl.Node{scalarNode("1"), scalarNode("2"), scalarNode("3")})
	g := impl.AnchorGraph{Root: root, Anchors: map[string]*impl.Node{}, Docs: 1}
	cost, err := impl.Analyze(g)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if cost.Nodes != 4 {
		t.Fatalf("nodes: want 4, got %d", cost.Nodes)
	}
	if cost.Depth != 2 {
		t.Fatalf("depth: want 2, got %d", cost.Depth)
	}
	if cost.Aliases != 0 || cost.Multiplier != 0 {
		t.Fatalf("unexpected alias cost: %+v", cost)
	}
}

func TestAnalyzeCountsMultiplier(t *testing.T) {
	anchor := scalarNode("v")
	root := mapNode([]string{"a", "b", "c"}, []*impl.Node{aliasNode("x"), aliasNode("x"), aliasNode("x")})
	g := impl.AnchorGraph{Root: root, Anchors: map[string]*impl.Node{"x": anchor}, Aliases: []string{"x", "x", "x"}, Docs: 1}
	cost, err := impl.Analyze(g)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if cost.Aliases != 3 {
		t.Fatalf("aliases: want 3, got %d", cost.Aliases)
	}
	if cost.Multiplier != 3 {
		t.Fatalf("multiplier: want 3, got %d", cost.Multiplier)
	}
}

func TestAnalyzeRejectsUndefinedAnchor(t *testing.T) {
	root := mapNode([]string{"a"}, []*impl.Node{aliasNode("zz")})
	g := impl.AnchorGraph{Root: root, Anchors: map[string]*impl.Node{}, Aliases: []string{"zz"}, Docs: 1}
	if _, err := impl.Analyze(g); !errors.Is(err, impl.ErrUndefinedAnchor) {
		t.Fatalf("want ErrUndefinedAnchor, got %v", err)
	}
}

func TestExpandMaterializesAlias(t *testing.T) {
	root := mapNode([]string{"k"}, []*impl.Node{aliasNode("x")})
	g := impl.AnchorGraph{Root: root, Anchors: map[string]*impl.Node{"x": scalarNode("v")}, Aliases: []string{"x"}, Docs: 1}
	b := impl.Budget{MaxNodes: 10, MaxDepth: 8, MaxMultiplier: 8}
	out, err := impl.Expand(g, b)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if len(out.Anchors) != 0 {
		t.Fatalf("expanded graph must not keep anchors: %v", out.Anchors)
	}
	if len(out.Root.Values) != 1 {
		t.Fatalf("values: want 1, got %d", len(out.Root.Values))
	}
	got := out.Root.Values[0]
	if got.Alias != "" {
		t.Fatalf("alias must be resolved: %q", got.Alias)
	}
	if got.Kind != impl.KindScalar || got.Text != "v" {
		t.Fatalf("want scalar v, got kind=%v text=%q", got.Kind, got.Text)
	}
}

func TestExpandRejectsOverNodeBudget(t *testing.T) {
	children := make([]*impl.Node, 0, 9)
	keys := make([]string, 0, 9)
	for i := 0; i < 9; i++ {
		keys = append(keys, "k")
		children = append(children, scalarNode("v"))
	}
	anchor := mapNode(keys, children)
	root := mapNode([]string{"a", "b"}, []*impl.Node{aliasNode("big"), aliasNode("big")})
	g := impl.AnchorGraph{Root: root, Anchors: map[string]*impl.Node{"big": anchor}, Aliases: []string{"big", "big"}, Docs: 1}
	b := impl.Budget{MaxNodes: 10, MaxDepth: 8, MaxMultiplier: 8}
	if _, err := impl.Expand(g, b); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("want ErrBudgetExceeded, got %v", err)
	}
}

func TestAdmitAllowsWithinBudget(t *testing.T) {
	root := mapNode([]string{"k"}, []*impl.Node{aliasNode("x")})
	g := impl.AnchorGraph{Root: root, Anchors: map[string]*impl.Node{"x": scalarNode("v")}, Aliases: []string{"x"}, Docs: 1}
	b := impl.Budget{MaxNodes: 10, MaxDepth: 8, MaxMultiplier: 8}
	v, err := impl.Admit(g, b)
	if err != nil {
		t.Fatalf("Admit: %v", err)
	}
	if !v.Allowed {
		t.Fatalf("want allowed, reason=%q", v.Reason)
	}
	if v.Reason != "" {
		t.Fatalf("allowed verdict must have empty reason: %q", v.Reason)
	}
	if v.Cost.Nodes != 2 {
		t.Fatalf("nodes: want 2, got %d", v.Cost.Nodes)
	}
}

func TestAdmitRejectsMultiplierOverBudget(t *testing.T) {
	root := mapNode([]string{"a", "b", "c"}, []*impl.Node{aliasNode("x"), aliasNode("x"), aliasNode("x")})
	g := impl.AnchorGraph{Root: root, Anchors: map[string]*impl.Node{"x": scalarNode("v")}, Aliases: []string{"x", "x", "x"}, Docs: 1}
	b := impl.Budget{MaxNodes: 100, MaxDepth: 8, MaxMultiplier: 2}
	v, err := impl.Admit(g, b)
	if err != nil {
		t.Fatalf("Admit: %v", err)
	}
	if v.Allowed {
		t.Fatalf("want rejected")
	}
	if v.Reason != "multiplier" {
		t.Fatalf("reason: want multiplier, got %q", v.Reason)
	}
	if v.Cost.Multiplier != 3 {
		t.Fatalf("multiplier: want 3, got %d", v.Cost.Multiplier)
	}
}

func TestAdmitRejectsDepthOverBudget(t *testing.T) {
	inner := mapNode([]string{"c"}, []*impl.Node{scalarNode("v")})
	middle := mapNode([]string{"b"}, []*impl.Node{inner})
	root := mapNode([]string{"a"}, []*impl.Node{middle})
	g := impl.AnchorGraph{Root: root, Anchors: map[string]*impl.Node{}, Docs: 1}
	b := impl.Budget{MaxNodes: 100, MaxDepth: 2, MaxMultiplier: 8}
	v, err := impl.Admit(g, b)
	if err != nil {
		t.Fatalf("Admit: %v", err)
	}
	if v.Allowed {
		t.Fatalf("want rejected")
	}
	if v.Reason != "depth" {
		t.Fatalf("reason: want depth, got %q", v.Reason)
	}
	if v.Cost.Depth != 4 {
		t.Fatalf("depth: want 4, got %d", v.Cost.Depth)
	}
}

func TestGuardDecodeRejectsOverBudget(t *testing.T) {
	g := impl.NewGuard(impl.Budget{MaxNodes: 3, MaxDepth: 8, MaxMultiplier: 8})
	var out map[string]any
	src := []byte("a: &x 1\nb: *x\nc: *x\nd: *x\n")
	err := g.Decode(src, &out)
	if !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("want ErrBudgetExceeded, got %v", err)
	}
	if out != nil {
		t.Fatalf("destination must stay untouched, got %v", out)
	}
	if g.Rejected() != 1 {
		t.Fatalf("rejected counter: want 1, got %d", g.Rejected())
	}
}

func TestGuardDecodeCachesDigest(t *testing.T) {
	g := impl.NewGuard(impl.Budget{MaxNodes: 100, MaxDepth: 8, MaxMultiplier: 8})
	src := []byte("name: alpha\n")
	var first map[string]any
	if err := g.Decode(src, &first); err != nil {
		t.Fatalf("first decode: %v", err)
	}
	if first["name"] != "alpha" {
		t.Fatalf("name: want alpha, got %v", first["name"])
	}
	var second map[string]any
	if err := g.Decode(src, &second); err != nil {
		t.Fatalf("second decode: %v", err)
	}
	if second["name"] != "alpha" {
		t.Fatalf("cached decode: want alpha, got %v", second["name"])
	}
	if g.Cached() != 1 {
		t.Fatalf("cached: want 1, got %d", g.Cached())
	}
	if g.Decoded() != 1 {
		t.Fatalf("decoded: want 1, got %d", g.Decoded())
	}
}

func TestGuardSnapshotRestoreCache(t *testing.T) {
	g := impl.NewGuard(impl.Budget{MaxNodes: 100, MaxDepth: 8, MaxMultiplier: 8})
	var a, b map[string]any
	if err := g.Decode([]byte("a: 1\n"), &a); err != nil {
		t.Fatalf("decode a: %v", err)
	}
	if err := g.Decode([]byte("b: 2\n"), &b); err != nil {
		t.Fatalf("decode b: %v", err)
	}
	st, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(st.Digests) != 2 || st.Decoded != 2 {
		t.Fatalf("unexpected state: %+v", st)
	}
	g2 := impl.NewGuard(impl.Budget{MaxNodes: 100, MaxDepth: 8, MaxMultiplier: 8})
	if err := g2.Restore(st); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if g2.Cached() != 2 {
		t.Fatalf("cached after restore: want 2, got %d", g2.Cached())
	}
	if g2.Decoded() != 2 {
		t.Fatalf("decoded after restore: want 2, got %d", g2.Decoded())
	}
}

package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-06"
)

func mustParse(t *testing.T, e *impl.Escaper, src string) []impl.TemplateAction {
	t.Helper()
	acts, err := e.Parse(src)
	if err != nil {
		t.Fatalf("Parse(%q) unexpected error: %v", src, err)
	}
	return acts
}

func TestParseSplitsTagAndText(t *testing.T) {
	e := impl.NewEscaper()
	acts := mustParse(t, e, "<div>a</div>")
	if len(acts) != 3 {
		t.Fatalf("want 3 nodes, got %d (%+v)", len(acts), acts)
	}
	if acts[0].Kind != impl.KindTag || acts[0].Raw != "<div>" {
		t.Fatalf("node0 want tag <div>, got kind=%v raw=%q", acts[0].Kind, acts[0].Raw)
	}
	if acts[1].Kind != impl.KindText || acts[1].Raw != "a" || acts[1].Index != 1 {
		t.Fatalf("node1 want text %q index 1, got %+v", "a", acts[1])
	}
	if acts[2].Kind != impl.KindTag || acts[2].Raw != "</div>" || acts[2].Index != 2 {
		t.Fatalf("node2 want tag </div> index 2, got %+v", acts[2])
	}
}

func TestParseTextOnlySingleNode(t *testing.T) {
	e := impl.NewEscaper()
	acts := mustParse(t, e, "plain text")
	if len(acts) != 1 {
		t.Fatalf("want 1 node, got %d (%+v)", len(acts), acts)
	}
	if acts[0].Kind != impl.KindText || acts[0].Raw != "plain text" || acts[0].Index != 0 {
		t.Fatalf("want single text node index 0, got %+v", acts[0])
	}
}

func TestParseRejectsUnclosedAction(t *testing.T) {
	e := impl.NewEscaper()
	if _, err := e.Parse("hello {{ name"); !errors.Is(err, impl.ErrUnclosedAction) {
		t.Fatalf("want ErrUnclosedAction, got %v", err)
	}
}

func TestParseEnforcesDepthBudget(t *testing.T) {
	deep := impl.NewEscaper(impl.WithMaxDepth(2))
	if _, err := deep.Parse("<a><b><c>x</c></b></a>"); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("want ErrDepthExceeded, got %v", err)
	}
	shallow := impl.NewEscaper(impl.WithMaxDepth(4))
	if _, err := shallow.Parse("<a><b>x</b></a>"); err != nil {
		t.Fatalf("depth 2 under budget must pass, got %v", err)
	}
}

func TestContextMarksAttributeNodes(t *testing.T) {
	e := impl.NewEscaper()
	acts := mustParse(t, e, `<a href="{{u}}">t</a>`)
	out, err := e.Context(acts)
	if err != nil {
		t.Fatalf("Context: %v", err)
	}
	found := false
	for _, a := range out {
		if a.Key != "u" {
			continue
		}
		found = true
		if a.Kind != impl.KindAttr {
			t.Fatalf("placeholder in attribute want KindAttr, got %v", a.Kind)
		}
	}
	if !found {
		t.Fatalf("placeholder u missing from %+v", out)
	}
}

func TestEscapeTextEntity(t *testing.T) {
	e := impl.NewEscaper()
	out, err := e.Escape(impl.TemplateAction{Index: 0, Kind: impl.KindText, Raw: "<b>&"}, impl.KindText)
	if err != nil {
		t.Fatalf("Escape: %v", err)
	}
	if out.Body != "&lt;b&gt;&amp;" {
		t.Fatalf("want entity escaped body, got %q", out.Body)
	}
	if out.Raw != "<b>&" {
		t.Fatalf("raw must stay untouched, got %q", out.Raw)
	}
}

func TestEscapeAttrQuotes(t *testing.T) {
	e := impl.NewEscaper()
	out, err := e.Escape(impl.TemplateAction{Kind: impl.KindAttr, Raw: `"x"`}, impl.KindAttr)
	if err != nil {
		t.Fatalf("Escape: %v", err)
	}
	if out.Body != "&#34;x&#34;" {
		t.Fatalf("want &#34;x&#34;, got %q", out.Body)
	}
}

func TestEscapeScriptHexEscapes(t *testing.T) {
	e := impl.NewEscaper()
	out, err := e.Escape(impl.TemplateAction{Kind: impl.KindScript, Raw: "</script>"}, impl.KindScript)
	if err != nil {
		t.Fatalf("Escape: %v", err)
	}
	if out.Body != `\x3c/script\x3e` {
		t.Fatalf("want \\x3c/script\\x3e, got %q", out.Body)
	}
}

func TestEscapeURLPercentEncodes(t *testing.T) {
	e := impl.NewEscaper()
	out, err := e.Escape(impl.TemplateAction{Kind: impl.KindAttrURL, Raw: "a b&c"}, impl.KindAttrURL)
	if err != nil {
		t.Fatalf("Escape: %v", err)
	}
	if out.Body != "a%20b%26c" {
		t.Fatalf("want a%%20b%%26c, got %q", out.Body)
	}
}

func TestRenderSubstitutesData(t *testing.T) {
	e := impl.NewEscaper()
	acts := []impl.TemplateAction{
		{Index: 0, Kind: impl.KindText, Raw: "hello "},
		{Index: 1, Kind: impl.KindText, Raw: "{{u}}", Key: "u"},
	}
	out, err := e.Render(acts, map[string]any{"u": "world"})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if out != "hello world" {
		t.Fatalf("want %q, got %q", "hello world", out)
	}
}

func TestRenderUnknownKeyRejected(t *testing.T) {
	e := impl.NewEscaper()
	acts := []impl.TemplateAction{{Index: 0, Kind: impl.KindText, Raw: "{{u}}", Key: "u"}}
	if _, err := e.Render(acts, map[string]any{}); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("want ErrUnknownKey, got %v", err)
	}
}

func TestRenderEnforcesByteBudget(t *testing.T) {
	e := impl.NewEscaper()
	big := make([]byte, 9000)
	for i := range big {
		big[i] = 'x'
	}
	acts := []impl.TemplateAction{{Index: 0, Kind: impl.KindText, Raw: "{{k}}", Key: "k"}}
	if _, err := e.Render(acts, map[string]any{"k": string(big)}); !errors.Is(err, impl.ErrBytesExceeded) {
		t.Fatalf("want ErrBytesExceeded, got %v", err)
	}
}

func TestAuditFlagsUnescapedScript(t *testing.T) {
	e := impl.NewEscaper()
	acts := []impl.TemplateAction{{Index: 0, Kind: impl.KindScript, Raw: "{{v}}", Key: "v"}}
	v, err := e.Audit(acts)
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	if v.OK {
		t.Fatalf("unescaped script node must not pass audit")
	}
	if v.Code != "unescaped-script" {
		t.Fatalf("want code unescaped-script, got %q", v.Code)
	}
	if v.Count != 1 {
		t.Fatalf("want count 1, got %d", v.Count)
	}
}

func TestAuditApprovesEscapedNodes(t *testing.T) {
	e := impl.NewEscaper()
	acts := []impl.TemplateAction{
		{Index: 0, Kind: impl.KindText, Raw: "hi"},
		{Index: 1, Kind: impl.KindEscaped, Raw: "{{a}}", Key: "a", Body: "x"},
	}
	v, err := e.Audit(acts)
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	if !v.OK || v.Count != 0 {
		t.Fatalf("escaped nodes want ok/count 0, got ok=%v count=%d", v.OK, v.Count)
	}
}

func TestCompileConcurrentCacheAndSnapshot(t *testing.T) {
	e := impl.NewEscaper()
	const n = 32
	errs := make([]error, n)
	lens := make([]int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			acts, err := e.Compile("k1", "<p>{{x}}</p>")
			errs[i] = err
			lens[i] = len(acts)
		}(i)
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("compile %d: %v", i, errs[i])
		}
		if lens[i] != lens[0] {
			t.Fatalf("compile %d inconsistent node count %d vs %d", i, lens[i], lens[0])
		}
	}
	st, ok := e.Cached("k1")
	if !ok {
		t.Fatalf("Cached(k1) want hit")
	}
	if st.Bytes == 0 || len(st.Nodes) != lens[0] {
		t.Fatalf("cached state want bytes>0 nodes=%d, got %+v", lens[0], st)
	}
	snap, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.Bytes != st.Bytes || len(snap.Nodes) != len(st.Nodes) {
		t.Fatalf("snapshot %+v differs from cached %+v", snap, st)
	}
}

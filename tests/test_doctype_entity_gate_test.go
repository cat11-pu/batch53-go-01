package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-04"
)

const (
	plainDoc    = `<html><body/></html>`
	internalDoc = `<!DOCTYPE note [<!ENTITY a "x"><!ENTITY b "y">]><note/>`
	paramDoc    = `<!DOCTYPE note [<!ENTITY % p "x"><!ENTITY a "y">]><note/>`
	externalDoc = `<!DOCTYPE html SYSTEM "about:legacy-compat"><html/>`
)

func TestScanDetectsNoDoctype(t *testing.T) {
	d, err := impl.Scan(strings.NewReader(plainDoc))
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if d.Present {
		t.Fatalf("present must be false for a plain document")
	}
	if d.Name != "" || d.SystemID != "" {
		t.Fatalf("doctype = %+v, want empty", d)
	}
}

func TestScanParsesInternalSubsetEntities(t *testing.T) {
	d, err := impl.Scan(strings.NewReader(internalDoc))
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if !d.Present {
		t.Fatalf("present must be true")
	}
	if d.Name != "note" {
		t.Fatalf("name = %q, want note", d.Name)
	}
	if d.Entities != 2 {
		t.Fatalf("entities = %d, want 2", d.Entities)
	}
	if d.ParamEntities != 0 {
		t.Fatalf("parameter entities = %d, want 0", d.ParamEntities)
	}
	if d.Flags&impl.FlagExternal != 0 {
		t.Fatalf("internal subset must not be flagged external")
	}
}

func TestScanCountsParameterEntities(t *testing.T) {
	d, err := impl.Scan(strings.NewReader(paramDoc))
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if d.ParamEntities != 1 {
		t.Fatalf("parameter entities = %d, want 1", d.ParamEntities)
	}
	if d.Entities != 1 {
		t.Fatalf("general entities = %d, want 1", d.Entities)
	}
	if d.Flags&impl.FlagParam == 0 {
		t.Fatalf("parameter entity flag must be set")
	}
}

func TestScanParsesSystemIdentifier(t *testing.T) {
	d, err := impl.Scan(strings.NewReader(externalDoc))
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if d.SystemID != "about:legacy-compat" {
		t.Fatalf("system id = %q, want about:legacy-compat", d.SystemID)
	}
	if d.Flags&impl.FlagExternal == 0 {
		t.Fatalf("external flag must be set")
	}
	if d.Name != "html" {
		t.Fatalf("name = %q, want html", d.Name)
	}
}

func TestScanRejectsMalformedDoctype(t *testing.T) {
	if _, err := impl.Scan(strings.NewReader(`<!DOCTYPE><html/>`)); !errors.Is(err, impl.ErrBadDoctype) {
		t.Fatalf("want ErrBadDoctype, got %v", err)
	}
	if _, err := impl.Scan(strings.NewReader(`<!DOCTYPE note [`)); !errors.Is(err, impl.ErrBadDoctype) {
		t.Fatalf("want ErrBadDoctype for unterminated subset, got %v", err)
	}
}

func TestDecideAllowsPlainDocument(t *testing.T) {
	g := impl.NewEntityGate()
	v, err := g.Decide(impl.Doctype{Present: false}, impl.Policy{})
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if !v.Allowed {
		t.Fatalf("plain document must be allowed")
	}
	if v.Level != impl.LevelNone {
		t.Fatalf("level = %v, want none", v.Level)
	}
}

func TestDecideRejectsExternalSubsetByDefault(t *testing.T) {
	d, err := impl.Scan(strings.NewReader(externalDoc))
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	pol := impl.Policy{AllowInternalSubset: true, AllowExternalSubset: true}
	closed := impl.NewEntityGate()
	v, err := closed.Decide(d, pol)
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if v.Allowed {
		t.Fatalf("external subset must be denied while external loading is off")
	}
	open := impl.NewEntityGate(impl.WithExternalEntities(true))
	if _, err := open.Decide(d, pol); err != nil {
		t.Fatalf("decide with external on: %v", err)
	}
}

func TestDecideRejectsParameterEntities(t *testing.T) {
	d, err := impl.Scan(strings.NewReader(paramDoc))
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	g := impl.NewEntityGate(impl.WithExternalEntities(true))
	denied, err := g.Decide(d, impl.Policy{AllowInternalSubset: true, AllowExternalSubset: true})
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if denied.Allowed {
		t.Fatalf("parameter entities must be denied when the policy disallows them")
	}
	allowed, err := g.Decide(d, impl.Policy{
		AllowInternalSubset: true,
		AllowExternalSubset: true,
		AllowParamEntities:  true,
	})
	if err != nil {
		t.Fatalf("decide allowing parameter entities: %v", err)
	}
	if allowed.Allowed {
		t.Fatalf("cached denial must not be downgraded by a later lax policy")
	}
}

func TestDecideCachesStrictestLevel(t *testing.T) {
	d := impl.Doctype{
		Present:       true,
		Name:          "note",
		ParamEntities: 1,
		Flags:         impl.FlagParam,
		Entities:      1,
	}
	g := impl.NewEntityGate(impl.WithExternalEntities(true))
	strict := impl.Policy{AllowInternalSubset: true, AllowExternalSubset: true}
	if v, err := g.Decide(d, strict); err != nil || v.Allowed {
		t.Fatalf("strict decision = %+v err=%v, want denial", v, err)
	}
	lax := impl.Policy{AllowInternalSubset: true, AllowExternalSubset: true, AllowParamEntities: true}
	v, err := g.Decide(d, lax)
	if err != nil {
		t.Fatalf("lax decision: %v", err)
	}
	if v.Allowed {
		t.Fatalf("first denial must stay cached for the same digest")
	}
	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if snap.Docs != 1 || snap.Rejects != 1 {
		t.Fatalf("docs = %d rejects = %d, want 1/1", snap.Docs, snap.Rejects)
	}
}

func TestEntityBudgetRejectsOverLimit(t *testing.T) {
	g := impl.NewEntityGate()
	d := impl.Doctype{Present: true, Name: "note", Entities: 5, Offset: 12}
	got, err := g.EntityBudget(d, 3)
	if !errors.Is(err, impl.ErrEntityBudget) {
		t.Fatalf("want ErrEntityBudget, got %v", err)
	}
	if got.Entities != 3 {
		t.Fatalf("entities = %d, want clamped to 3", got.Entities)
	}
	if got.Flags&impl.FlagOverflow == 0 {
		t.Fatalf("overflow flag must be set")
	}
	if got.OverflowOffset < 0 {
		t.Fatalf("overflow offset = %d, want a concrete offset", got.OverflowOffset)
	}
}

func TestEntityBudgetRejectsBadMax(t *testing.T) {
	g := impl.NewEntityGate()
	if _, err := g.EntityBudget(impl.Doctype{Present: true, Entities: 1}, 0); !errors.Is(err, impl.ErrBadMax) {
		t.Fatalf("want ErrBadMax, got %v", err)
	}
}

func TestRewriteStripsSystemIdentifier(t *testing.T) {
	g := impl.NewEntityGate()
	d, err := impl.Scan(strings.NewReader(externalDoc))
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	out, err := g.Rewrite(d)
	if err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	if string(out) != "<!DOCTYPE html>" {
		t.Fatalf("rewritten = %q, want <!DOCTYPE html>", string(out))
	}
}

func TestRewriteRejectsNoDoctype(t *testing.T) {
	g := impl.NewEntityGate()
	if _, err := g.Rewrite(impl.Doctype{Present: false}); !errors.Is(err, impl.ErrNoDoctype) {
		t.Fatalf("want ErrNoDoctype, got %v", err)
	}
}

func TestExplainReportsExternalSubset(t *testing.T) {
	g := impl.NewEntityGate()
	d, err := impl.Scan(strings.NewReader(externalDoc))
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	reasons, err := g.Explain(d)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	found := false
	for _, r := range reasons {
		if r.Code == "external-subset" {
			found = true
		}
	}
	if !found {
		t.Fatalf("reasons = %v, want external-subset", reasons)
	}
}

func TestConcurrentDecideCachesSingleDigest(t *testing.T) {
	d, err := impl.Scan(strings.NewReader(paramDoc))
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	g := impl.NewEntityGate(impl.WithExternalEntities(true))
	strict := impl.Policy{AllowInternalSubset: true, AllowExternalSubset: true}
	lax := impl.Policy{AllowInternalSubset: true, AllowExternalSubset: true, AllowParamEntities: true}
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			pol := strict
			if i%2 == 1 {
				pol = lax
			}
			if _, err := g.Decide(d, pol); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent decide: %v", err)
	}
	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if snap.Docs != 1 {
		t.Fatalf("docs = %d, want one digest", snap.Docs)
	}
	if snap.Rejects != 1 {
		t.Fatalf("rejects = %d, want one rejected digest", snap.Rejects)
	}
	v, err := g.Decide(d, lax)
	if err != nil {
		t.Fatalf("final decide: %v", err)
	}
	if v.Allowed {
		t.Fatalf("cached rejection must survive later lax decisions")
	}
}

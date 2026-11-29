package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-c-19"
)

func backendOf(id string) impl.Backend {
	return impl.Backend{ID: id, Address: id + ".origin.internal:8443", TLS13: true}
}

func wideMatcher() *impl.Matcher {
	return impl.NewMatcher(impl.RouteLimits{MaxRules: 16, MaxLabels: 8, MaxPatternLen: 128})
}

func TestAddRuleStoresExactPattern(t *testing.T) {
	m := wideMatcher()
	be := backendOf("blue")
	if err := m.AddRule("api.example.com", be); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	if got := m.Len(); got != 1 {
		t.Fatalf("len = %d, want 1", got)
	}
	if got := m.Wildcards(); got != 0 {
		t.Fatalf("wildcards = %d, want 0", got)
	}
	got, ok := m.Lookup("api.example.com")
	if !ok || got.ID != "blue" || got.Address != be.Address {
		t.Fatalf("lookup = %+v ok = %v, want the stored backend", got, ok)
	}
	rules := m.Rules()
	if len(rules) != 1 || rules[0].Pattern != "api.example.com" || rules[0].Target.ID != "blue" {
		t.Fatalf("rules = %+v, want the stored rule", rules)
	}
}

func TestAddRuleRejectsEmptyTarget(t *testing.T) {
	m := wideMatcher()
	if err := m.AddRule("api.example.com", backendOf("blue")); err != nil {
		t.Fatalf("baseline rule: %v", err)
	}
	if err := m.AddRule("shop.example.com", impl.Backend{ID: "", Address: "host:8443"}); !errors.Is(err, impl.ErrBadTarget) {
		t.Fatalf("empty backend id must report ErrBadTarget, got %v", err)
	}
	if err := m.AddRule("shop.example.com", impl.Backend{ID: "green", Address: ""}); !errors.Is(err, impl.ErrBadTarget) {
		t.Fatalf("empty backend address must report ErrBadTarget, got %v", err)
	}
	if got := m.Len(); got != 1 {
		t.Fatalf("len = %d, want 1", got)
	}
}

func TestAddRuleRejectsMalformedPattern(t *testing.T) {
	m := wideMatcher()
	if err := m.AddRule("api.example.com", backendOf("blue")); err != nil {
		t.Fatalf("baseline rule: %v", err)
	}
	for _, pattern := range []string{
		"",
		"api.*.com",
		"*.*.example.com",
		".example.com",
		"api..example.com",
	} {
		if err := m.AddRule(pattern, backendOf("green")); !errors.Is(err, impl.ErrBadPattern) {
			t.Fatalf("pattern %q must report ErrBadPattern, got %v", pattern, err)
		}
	}
	if got := m.Len(); got != 1 {
		t.Fatalf("rejected patterns must not be stored, len = %d", got)
	}
}

func TestAddRuleStopsAtRuleLimit(t *testing.T) {
	m := impl.NewMatcher(impl.RouteLimits{MaxRules: 2, MaxLabels: 8, MaxPatternLen: 128})
	if err := m.AddRule("api.example.com", backendOf("blue")); err != nil {
		t.Fatalf("first rule: %v", err)
	}
	if err := m.AddRule("shop.example.com", backendOf("green")); err != nil {
		t.Fatalf("second rule: %v", err)
	}
	err := m.AddRule("pay.example.com", backendOf("gray"))
	if !errors.Is(err, impl.ErrTooManyRules) {
		t.Fatalf("third rule must report ErrTooManyRules, got %v", err)
	}
	if got := m.Len(); got != 2 {
		t.Fatalf("len = %d, want 2", got)
	}
}

func TestAddRuleChecksLabelAndLengthLimits(t *testing.T) {
	narrow := impl.NewMatcher(impl.RouteLimits{MaxRules: 8, MaxLabels: 2, MaxPatternLen: 128})
	if err := narrow.AddRule("example.test", backendOf("blue")); err != nil {
		t.Fatalf("baseline rule: %v", err)
	}
	if err := narrow.AddRule("*.example.com", backendOf("green")); !errors.Is(err, impl.ErrBadPattern) {
		t.Fatalf("three labels over a limit of two must report ErrBadPattern, got %v", err)
	}
	short := impl.NewMatcher(impl.RouteLimits{MaxRules: 8, MaxLabels: 8, MaxPatternLen: 12})
	if err := short.AddRule("api.example", backendOf("blue")); err != nil {
		t.Fatalf("baseline rule: %v", err)
	}
	if err := short.AddRule("api.example.com", backendOf("green")); !errors.Is(err, impl.ErrBadPattern) {
		t.Fatalf("pattern longer than the limit must report ErrBadPattern, got %v", err)
	}
}

func TestAddRuleRejectsConflictAndIsIdempotent(t *testing.T) {
	m := wideMatcher()
	if err := m.AddRule("api.example.com", backendOf("blue")); err != nil {
		t.Fatalf("first add: %v", err)
	}
	if err := m.AddRule("api.example.com", backendOf("blue")); err != nil {
		t.Fatalf("same bind must be idempotent: %v", err)
	}
	if got := m.Len(); got != 1 {
		t.Fatalf("len = %d, want 1", got)
	}
	if err := m.AddRule("api.example.com", backendOf("green")); !errors.Is(err, impl.ErrPatternConflict) {
		t.Fatalf("rebinding must report ErrPatternConflict, got %v", err)
	}
	got, ok := m.Lookup("api.example.com")
	if !ok || got.ID != "blue" {
		t.Fatalf("lookup = %+v ok = %v, want blue", got, ok)
	}
}

func TestMatchPrefersExactOverWildcard(t *testing.T) {
	m := wideMatcher()
	if err := m.AddRule("*.example.com", backendOf("wild")); err != nil {
		t.Fatalf("wildcard rule: %v", err)
	}
	if err := m.AddRule("api.example.com", backendOf("exact")); err != nil {
		t.Fatalf("exact rule: %v", err)
	}
	got, ok := m.Match("api.example.com")
	if !ok || got.ID != "exact" {
		t.Fatalf("match = %+v ok = %v, want exact", got, ok)
	}
}

func TestMatchPrefersLongestWildcard(t *testing.T) {
	m := wideMatcher()
	if err := m.AddRule("*.example.com", backendOf("wide")); err != nil {
		t.Fatalf("wide rule: %v", err)
	}
	if err := m.AddRule("*.a.example.com", backendOf("narrow")); err != nil {
		t.Fatalf("narrow rule: %v", err)
	}
	got, ok := m.Match("x.a.example.com")
	if !ok || got.ID != "narrow" {
		t.Fatalf("match = %+v ok = %v, want narrow", got, ok)
	}
	shallow, ok := m.Match("y.example.com")
	if !ok || shallow.ID != "wide" {
		t.Fatalf("shallow match = %+v ok = %v, want wide", shallow, ok)
	}
}

func TestMatchWildcardCoversOneLabel(t *testing.T) {
	m := wideMatcher()
	if err := m.AddRule("*.example.com", backendOf("wild")); err != nil {
		t.Fatalf("wildcard rule: %v", err)
	}
	got, ok := m.Match("shop.example.com")
	if !ok || got.ID != "wild" {
		t.Fatalf("match = %+v ok = %v, want wild", got, ok)
	}
	if got := m.Wildcards(); got != 1 {
		t.Fatalf("wildcards = %d, want 1", got)
	}
}

func TestMatchFallsBackToDefaultAndRejectsUnusableSNI(t *testing.T) {
	m := wideMatcher()
	fallback := backendOf("fallback")
	if err := m.SetDefault(fallback); err != nil {
		t.Fatalf("set default: %v", err)
	}
	got, ok := m.Match("nothing.test")
	if !ok || got.ID != "fallback" {
		t.Fatalf("default match = %+v ok = %v, want fallback", got, ok)
	}
	for _, sni := range []string{"", "bad host.test", "a/b.test"} {
		if _, ok := m.Match(sni); ok {
			t.Fatalf("unusable sni %q must not match", sni)
		}
	}
	stored, ok := m.Default()
	if !ok || stored.ID != "fallback" {
		t.Fatalf("default = %+v ok = %v, want fallback", stored, ok)
	}
}

func TestRemoveDropsPatternAndFallsBack(t *testing.T) {
	m := wideMatcher()
	if err := m.SetDefault(backendOf("fallback")); err != nil {
		t.Fatalf("set default: %v", err)
	}
	if err := m.AddRule("api.example.com", backendOf("blue")); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	if !m.Remove("api.example.com") {
		t.Fatalf("remove of a stored pattern must report true")
	}
	if m.Remove("api.example.com") {
		t.Fatalf("second remove must report false")
	}
	got, ok := m.Match("api.example.com")
	if !ok || got.ID != "fallback" {
		t.Fatalf("match after remove = %+v ok = %v, want fallback", got, ok)
	}
}

func TestReloadReplacesWholeRuleSet(t *testing.T) {
	m := wideMatcher()
	if err := m.AddRule("api.example.com", backendOf("blue")); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	err := m.Reload([]impl.RouteRule{
		{Pattern: "*.example.com", Target: backendOf("green")},
		{Pattern: "pay.example.org", Target: backendOf("gray")},
	})
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := m.Len(); got != 2 {
		t.Fatalf("len = %d, want 2", got)
	}
	if _, ok := m.Lookup("api.example.com"); ok {
		t.Fatalf("the old exact rule must be gone after reload")
	}
	got, ok := m.Match("api.example.com")
	if !ok || got.ID != "green" {
		t.Fatalf("match = %+v ok = %v, want green through the wildcard", got, ok)
	}
}

func TestReloadRejectsDuplicatePattern(t *testing.T) {
	m := wideMatcher()
	if err := m.AddRule("api.example.com", backendOf("blue")); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	err := m.Reload([]impl.RouteRule{
		{Pattern: "*.example.com", Target: backendOf("green")},
		{Pattern: "*.example.com", Target: backendOf("gray")},
	})
	if !errors.Is(err, impl.ErrPatternConflict) {
		t.Fatalf("duplicate pattern must report ErrPatternConflict, got %v", err)
	}
	if err := m.Reload([]impl.RouteRule{{Pattern: "*.example.com", Target: backendOf("green")}}); err != nil {
		t.Fatalf("valid reload: %v", err)
	}
	got, ok := m.Match("shop.example.com")
	if !ok || got.ID != "green" {
		t.Fatalf("match = %+v ok = %v, want green", got, ok)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	m := wideMatcher()
	if err := m.AddRule("api.example.com", backendOf("blue")); err != nil {
		t.Fatalf("add rule a: %v", err)
	}
	if err := m.AddRule("*.internal.test", backendOf("green")); err != nil {
		t.Fatalf("add rule b: %v", err)
	}
	snap, err := m.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snap) != 2 {
		t.Fatalf("snapshot rules = %d, want 2", len(snap))
	}
	clone := wideMatcher()
	if err := clone.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := clone.Len(); got != 2 {
		t.Fatalf("len after restore = %d, want 2", got)
	}
	if got, ok := clone.Match("box.internal.test"); !ok || got.ID != "green" {
		t.Fatalf("restored wildcard match = %+v ok = %v, want green", got, ok)
	}
	dup := []impl.RouteRule{
		{Pattern: "api.example.com", Target: backendOf("blue")},
		{Pattern: "api.example.com", Target: backendOf("green")},
	}
	if err := clone.Restore(dup); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("duplicate snapshot must report ErrBadSnapshot, got %v", err)
	}
	if err := clone.Restore([]impl.RouteRule{{Pattern: "pay.example.org", Target: backendOf("gray")}}); err != nil {
		t.Fatalf("valid restore after a rejected one: %v", err)
	}
	if got := clone.Len(); got != 1 {
		t.Fatalf("len = %d, want 1", got)
	}
}

func TestMatchDuringReloadSeesWholeRuleSets(t *testing.T) {
	m := wideMatcher()
	blue, green := backendOf("blue"), backendOf("green")
	if err := m.AddRule("api.example.com", blue); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	bad := make(chan string, 32)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for n := 0; n < 200; n++ {
				got, ok := m.Match("api.example.com")
				if !ok || (got.ID != "blue" && got.ID != "green") {
					bad <- got.ID
					return
				}
			}
		}()
	}
	close(start)
	for n := 0; n < 40; n++ {
		target := blue
		if n%2 == 1 {
			target = green
		}
		if err := m.Reload([]impl.RouteRule{{Pattern: "api.example.com", Target: target}}); err != nil {
			t.Fatalf("reload %d: %v", n, err)
		}
	}
	wg.Wait()
	close(bad)
	for id := range bad {
		t.Fatalf("match during reload saw an unusable target %q", id)
	}
}

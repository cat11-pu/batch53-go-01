package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-07"
)

func newCompiler(t *testing.T, cfg impl.Config, rules []impl.PathRule) *impl.Compiler {
	t.Helper()
	c, err := impl.NewCompiler(cfg)
	if err != nil {
		t.Fatalf("new compiler: %v", err)
	}
	set, err := impl.Compile(rules)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if err := c.Install(set); err != nil {
		t.Fatalf("install: %v", err)
	}
	if err := c.Use(set.Profile()); err != nil {
		t.Fatalf("use: %v", err)
	}
	return c
}

func TestParseAcceptsDenyFlag(t *testing.T) {
	r, err := impl.Parse("docker /etc/ssl/** rwk deny")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Profile != "docker" {
		t.Fatalf("want profile docker, got %q", r.Profile)
	}
	if r.Pattern != "/etc/ssl/**" {
		t.Fatalf("want pattern /etc/ssl/**, got %q", r.Pattern)
	}
	want := impl.MaskRead | impl.MaskWrite | impl.MaskLock
	if r.Mask != want {
		t.Fatalf("want mask %d, got %d", want, r.Mask)
	}
	if !r.Deny {
		t.Fatalf("want deny flag true")
	}
}

func TestParseRejectsUnknownMaskLetter(t *testing.T) {
	if _, err := impl.Parse("svc /var/log rqz"); !errors.Is(err, impl.ErrBadMask) {
		t.Fatalf("want ErrBadMask, got %v", err)
	}
}

func TestParseRejectsPatternWithoutSlash(t *testing.T) {
	if _, err := impl.Parse("svc etc/passwd r"); !errors.Is(err, impl.ErrBadPattern) {
		t.Fatalf("want ErrBadPattern, got %v", err)
	}
}

func TestExpandExpandsVariablesInOrder(t *testing.T) {
	r := impl.PathRule{Profile: "svc", Pattern: "/@{HOME}/@{T}/x", Mask: impl.MaskRead, Deny: true}
	got, err := impl.Expand(map[string][]string{
		"HOME": {"/home/a", "/home/b"},
		"T":    {"r", "w"},
	}, r)
	if err != nil {
		t.Fatalf("expand: %v", err)
	}
	want := []string{
		"/home/a/r/x",
		"/home/a/w/x",
		"/home/b/r/x",
		"/home/b/w/x",
	}
	if len(got) != len(want) {
		t.Fatalf("want %d rules, got %d", len(want), len(got))
	}
	for i := range want {
		if got[i].Pattern != want[i] {
			t.Fatalf("rule %d: want %q, got %q", i, want[i], got[i].Pattern)
		}
		if got[i].Profile != "svc" || got[i].Mask != impl.MaskRead || !got[i].Deny {
			t.Fatalf("rule %d lost fields: %+v", i, got[i])
		}
	}
}

func TestExpandRejectsUndefinedVar(t *testing.T) {
	r := impl.PathRule{Profile: "svc", Pattern: "/@{MISSING}/x", Mask: impl.MaskRead}
	if _, err := impl.Expand(map[string][]string{"HOME": {"/home/a"}}, r); !errors.Is(err, impl.ErrUndefinedVar) {
		t.Fatalf("want ErrUndefinedVar, got %v", err)
	}
}

func TestCompileRejectsEmptySet(t *testing.T) {
	if _, err := impl.Compile(nil); !errors.Is(err, impl.ErrEmptySet) {
		t.Fatalf("want ErrEmptySet, got %v", err)
	}
}

func TestCompileReportsLenAndProfile(t *testing.T) {
	set, err := impl.Compile([]impl.PathRule{
		{Profile: "app", Pattern: "/etc/**", Mask: impl.MaskRead},
		{Profile: "app", Pattern: "/var/log/*", Mask: impl.MaskWrite},
	})
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if set.Len() != 2 {
		t.Fatalf("want Len 2, got %d", set.Len())
	}
	if set.Profile() != "app" {
		t.Fatalf("want profile app, got %q", set.Profile())
	}
	rules := set.Rules()
	if len(rules) != 2 || rules[0].Pattern != "/etc/**" || rules[1].Pattern != "/var/log/*" {
		t.Fatalf("rules not preserved in order: %+v", rules)
	}
}

func TestMatchDenyOverridesAllow(t *testing.T) {
	c := newCompiler(t, impl.Config{MaxBacktracks: 64, CacheCapacity: 4}, []impl.PathRule{
		{Profile: "app", Pattern: "/etc/**", Mask: impl.MaskRead},
		{Profile: "app", Pattern: "/etc/shadow", Mask: impl.MaskRead, Deny: true},
	})
	if v, ok := c.Match("/etc/shadow", impl.MaskRead); v != impl.VerdictDeny || !ok {
		t.Fatalf("want deny,true, got %v,%v", v, ok)
	}
	if v, ok := c.Match("/etc/hosts", impl.MaskRead); v != impl.VerdictAllow || !ok {
		t.Fatalf("want allow,true, got %v,%v", v, ok)
	}
}

func TestMatchReturnsAbstainWhenNothingMatches(t *testing.T) {
	c, err := impl.NewCompiler(impl.Config{MaxBacktracks: 64, CacheCapacity: 4})
	if err != nil {
		t.Fatalf("new compiler: %v", err)
	}
	if v, ok := c.Match("/etc/hosts", impl.MaskRead); v != impl.VerdictAbstain || ok {
		t.Fatalf("no active profile: want abstain,false, got %v,%v", v, ok)
	}
	set, err := impl.Compile([]impl.PathRule{
		{Profile: "app", Pattern: "/etc/**", Mask: impl.MaskRead},
	})
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if err := c.Install(set); err != nil {
		t.Fatalf("install: %v", err)
	}
	if err := c.Use("app"); err != nil {
		t.Fatalf("use: %v", err)
	}
	if v, ok := c.Match("/var/log/syslog", impl.MaskRead); v != impl.VerdictAbstain || ok {
		t.Fatalf("want abstain,false, got %v,%v", v, ok)
	}
}

func TestMatchPrefersLiteralSegmentsOverGlob(t *testing.T) {
	c := newCompiler(t, impl.Config{MaxBacktracks: 64, CacheCapacity: 4}, []impl.PathRule{
		{Profile: "app", Pattern: "/etc/**", Mask: impl.MaskRead},
		{Profile: "app", Pattern: "/etc/conf/*", Mask: impl.MaskRead},
	})
	if v, ok := c.Match("/etc/conf/app.conf", impl.MaskRead); v != impl.VerdictAllow || !ok {
		t.Fatalf("want allow,true, got %v,%v", v, ok)
	}
	trace := c.Trace("/etc/conf/app.conf")
	if len(trace) != 2 {
		t.Fatalf("want 2 trace steps, got %d", len(trace))
	}
	if trace[0].Rule.Pattern != "/etc/conf/*" || !trace[0].Matched {
		t.Fatalf("most literal rule should be evaluated first, got %+v", trace[0])
	}
}

func TestMatchRespectsMaskBits(t *testing.T) {
	c := newCompiler(t, impl.Config{MaxBacktracks: 64, CacheCapacity: 4}, []impl.PathRule{
		{Profile: "app", Pattern: "/etc/**", Mask: impl.MaskRead},
	})
	if v, ok := c.Match("/etc/hosts", impl.MaskWrite); v != impl.VerdictAbstain || ok {
		t.Fatalf("write query: want abstain,false, got %v,%v", v, ok)
	}
	if v, ok := c.Match("/etc/hosts", impl.MaskRead|impl.MaskWrite); v != impl.VerdictAllow || !ok {
		t.Fatalf("combined query: want allow,true, got %v,%v", v, ok)
	}
}

func TestMatchBacktrackBudgetLimited(t *testing.T) {
	c := newCompiler(t, impl.Config{MaxBacktracks: 1, CacheCapacity: 4}, []impl.PathRule{
		{Profile: "app", Pattern: "/a/**/z", Mask: impl.MaskRead},
	})
	if v, ok := c.Match("/a/b/c/z", impl.MaskRead); v != impl.VerdictAbstain || ok {
		t.Fatalf("budget must block deep recursion, got %v,%v", v, ok)
	}
	if c.Backtracks() < 1 {
		t.Fatalf("want consumed budget >= 1, got %d", c.Backtracks())
	}
	if v, ok := c.Match("/a/b/z", impl.MaskRead); v != impl.VerdictAllow || !ok {
		t.Fatalf("single level within budget: want allow,true, got %v,%v", v, ok)
	}
}

func TestOverrideTakesEffectImmediately(t *testing.T) {
	c := newCompiler(t, impl.Config{MaxBacktracks: 64, CacheCapacity: 4}, []impl.PathRule{
		{Profile: "app", Pattern: "/etc/**", Mask: impl.MaskRead},
	})
	override := impl.PathRule{Profile: "app", Pattern: "/etc/secret", Mask: impl.MaskRead, Deny: true}
	if err := c.Override(override, time.Unix(1000, 0)); err != nil {
		t.Fatalf("override: %v", err)
	}
	if v, ok := c.Match("/etc/secret", impl.MaskRead); v != impl.VerdictDeny || !ok {
		t.Fatalf("override not effective: %v,%v", v, ok)
	}
	if v, ok := c.Match("/etc/other", impl.MaskRead); v != impl.VerdictAllow || !ok {
		t.Fatalf("compiled rule lost: %v,%v", v, ok)
	}
}

func TestCacheTracksHitsAndMisses(t *testing.T) {
	c := newCompiler(t, impl.Config{MaxBacktracks: 64, CacheCapacity: 4}, []impl.PathRule{
		{Profile: "app", Pattern: "/etc/**", Mask: impl.MaskRead},
	})
	if err := c.Use("app"); err != nil {
		t.Fatalf("second use: %v", err)
	}
	if err := c.Use("ghost"); !errors.Is(err, impl.ErrProfileUnknown) {
		t.Fatalf("want ErrProfileUnknown, got %v", err)
	}
	hits, misses, evictions := c.CacheStats()
	if hits != 2 || misses != 1 || evictions != 0 {
		t.Fatalf("want 2/1/0, got %d/%d/%d", hits, misses, evictions)
	}
}

func TestConcurrentMatchAndInstallSafe(t *testing.T) {
	c, err := impl.NewCompiler(impl.Config{MaxBacktracks: 64, CacheCapacity: 4})
	if err != nil {
		t.Fatalf("new compiler: %v", err)
	}
	set, err := impl.Compile([]impl.PathRule{
		{Profile: "app", Pattern: "/etc/**", Mask: impl.MaskRead},
	})
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if err := c.Install(set); err != nil {
		t.Fatalf("install: %v", err)
	}
	if err := c.Use("app"); err != nil {
		t.Fatalf("use: %v", err)
	}
	failures := make(chan string, 64)
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for round := 0; round < 30; round++ {
				if v, ok := c.Match("/etc/hosts", impl.MaskRead); v != impl.VerdictAllow || !ok {
					failures <- "unexpected verdict"
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for round := 0; round < 30; round++ {
			if err := c.Install(set); err != nil {
				failures <- "install failed"
				return
			}
		}
	}()
	wg.Wait()
	close(failures)
	for msg := range failures {
		t.Fatalf("%s", msg)
	}
}

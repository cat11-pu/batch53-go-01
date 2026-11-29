package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-16"
)

func TestCompileRejectsEmptyExpression(t *testing.T) {
	impl.Reset()
	if _, err := impl.Compile(""); !errors.Is(err, impl.ErrEmptyExpr) {
		t.Fatalf("want ErrEmptyExpr, got %v", err)
	}
}

func TestCompileRejectsOversizedExpression(t *testing.T) {
	impl.Reset()
	expr := strings.Repeat("a", impl.MaxExprBytes+1)
	if _, err := impl.Compile(expr); !errors.Is(err, impl.ErrExprTooLong) {
		t.Fatalf("want ErrExprTooLong, got %v", err)
	}
}

func TestCompileRejectsUnbalancedGroup(t *testing.T) {
	impl.Reset()
	if _, err := impl.Compile("(ab"); !errors.Is(err, impl.ErrBadSyntax) {
		t.Fatalf("want ErrBadSyntax, got %v", err)
	}
	if _, err := impl.Compile("a|"); !errors.Is(err, impl.ErrBadSyntax) {
		t.Fatalf("want ErrBadSyntax for empty arm, got %v", err)
	}
}

func TestCompileRejectsDeepQuantifierNesting(t *testing.T) {
	impl.Reset()
	if _, err := impl.Compile("(((a+)+)+)+"); !errors.Is(err, impl.ErrNestingLimit) {
		t.Fatalf("want ErrNestingLimit, got %v", err)
	}
}

func TestEstimateCountsNestingBranchesSteps(t *testing.T) {
	impl.Reset()
	cases := []struct {
		expr string
		want impl.Cost
	}{
		{"(a+)+", impl.Cost{Nesting: 2, Branches: 0, Steps: 64}},
		{"(a|b)*", impl.Cost{Nesting: 1, Branches: 2, Steps: 24}},
		{"(a|b|c)", impl.Cost{Nesting: 0, Branches: 3, Steps: 3}},
	}
	for _, tc := range cases {
		rs, err := impl.Compile(tc.expr)
		if err != nil {
			t.Fatalf("compile %q: %v", tc.expr, err)
		}
		got, err := impl.Estimate(rs)
		if err != nil {
			t.Fatalf("estimate %q: %v", tc.expr, err)
		}
		if got.Nesting != tc.want.Nesting || got.Branches != tc.want.Branches || got.Steps != tc.want.Steps {
			t.Fatalf("%q: got %+v want %+v", tc.expr, got, tc.want)
		}
	}
}

func TestCompileReusesCachedSpec(t *testing.T) {
	impl.Reset()
	first, err := impl.Compile("ab*")
	if err != nil {
		t.Fatalf("first compile: %v", err)
	}
	second, err := impl.Compile("ab*")
	if err != nil {
		t.Fatalf("second compile: %v", err)
	}
	if first.Cost != second.Cost {
		t.Fatalf("cached cost changed: %+v vs %+v", first.Cost, second.Cost)
	}
	if impl.CacheLen() != 1 {
		t.Fatalf("want one cached entry, got %d", impl.CacheLen())
	}
	if err := impl.Configure(impl.WithMaxEntries(8)); err != nil {
		t.Fatalf("configure: %v", err)
	}
	if impl.CacheLen() != 0 {
		t.Fatalf("configure must clear the cache, got %d entries", impl.CacheLen())
	}
}

func TestEstimateRejectsUncompiledSpec(t *testing.T) {
	impl.Reset()
	if _, err := impl.Estimate(impl.RegexSpec{}); !errors.Is(err, impl.ErrUncompiled) {
		t.Fatalf("want ErrUncompiled from Estimate, got %v", err)
	}
	if _, err := impl.Explain(impl.RegexSpec{}); !errors.Is(err, impl.ErrUncompiled) {
		t.Fatalf("want ErrUncompiled from Explain, got %v", err)
	}
}

func TestMatchLiteralAndClass(t *testing.T) {
	impl.Reset()
	rs, err := impl.Compile("[a-z]+4")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	v, err := impl.Match(rs, "abc4")
	if err != nil {
		t.Fatalf("match hit: %v", err)
	}
	if !v.Matched || v.TimedOut || v.Steps <= 0 {
		t.Fatalf("want a stepped-out hit, got %+v", v)
	}
	miss, err := impl.Match(rs, "abc5")
	if err != nil {
		t.Fatalf("match miss: %v", err)
	}
	if miss.Matched || miss.TimedOut {
		t.Fatalf("want plain miss, got %+v", miss)
	}
}

func TestMatchAlternation(t *testing.T) {
	impl.Reset()
	rs, err := impl.Compile("(cat|dog)s")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	hit, err := impl.Match(rs, "dogs")
	if err != nil {
		t.Fatalf("match dogs: %v", err)
	}
	if !hit.Matched {
		t.Fatalf("dogs must match, got %+v", hit)
	}
	miss, err := impl.Match(rs, "cows")
	if err != nil {
		t.Fatalf("match cows: %v", err)
	}
	if miss.Matched {
		t.Fatalf("cows must not match, got %+v", miss)
	}
}

func TestMatchStepBudgetInterrupts(t *testing.T) {
	impl.Reset()
	rs, err := impl.Compile("(ab)+cd")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	tight, err := impl.Budget(rs, impl.BudgetArgs{MaxSteps: 3, MaxBytes: 64})
	if err != nil {
		t.Fatalf("budget: %v", err)
	}
	if tight.MaxSteps != 3 {
		t.Fatalf("want step cap 3, got %d", tight.MaxSteps)
	}
	v, err := impl.Match(tight, "ababcd")
	if !errors.Is(err, impl.ErrStepBudget) {
		t.Fatalf("want ErrStepBudget, got %v", err)
	}
	if v.Steps != 3 || !v.TimedOut || v.Matched {
		t.Fatalf("want timeout at step 3, got %+v", v)
	}
}

func TestBudgetClampsToDefaults(t *testing.T) {
	impl.Reset()
	rs, err := impl.Compile("a+")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	loose, err := impl.Budget(rs, impl.BudgetArgs{MaxSteps: 999999, MaxBytes: 999999})
	if err != nil {
		t.Fatalf("budget: %v", err)
	}
	if loose.MaxSteps != impl.DefaultMaxSteps || loose.MaxBytes != impl.DefaultMaxInput {
		t.Fatalf("want defaults %d/%d, got %d/%d", impl.DefaultMaxSteps, impl.DefaultMaxInput, loose.MaxSteps, loose.MaxBytes)
	}
	if loose.Cost.Steps != 8 {
		t.Fatalf("derived spec lost its estimate: %+v", loose.Cost)
	}
	if err := impl.Configure(impl.WithMaxSteps(700)); err != nil {
		t.Fatalf("configure: %v", err)
	}
	tight, err := impl.Budget(rs, impl.BudgetArgs{MaxSteps: 9000, MaxBytes: 100})
	if err != nil {
		t.Fatalf("budget after configure: %v", err)
	}
	if tight.MaxSteps != 700 {
		t.Fatalf("want clamp to 700, got %d", tight.MaxSteps)
	}
	if _, err := impl.Budget(rs, impl.BudgetArgs{MaxSteps: 0, MaxBytes: 16}); !errors.Is(err, impl.ErrBadBudget) {
		t.Fatalf("want ErrBadBudget for zero steps, got %v", err)
	}
	if _, err := impl.Budget(rs, impl.BudgetArgs{MaxSteps: 10, MaxBytes: -1}); !errors.Is(err, impl.ErrBadBudget) {
		t.Fatalf("want ErrBadBudget for negative bytes, got %v", err)
	}
}

func TestMatchRejectsOversizedInput(t *testing.T) {
	impl.Reset()
	rs, err := impl.Compile("a+")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	tight, err := impl.Budget(rs, impl.BudgetArgs{MaxSteps: 100, MaxBytes: 4})
	if err != nil {
		t.Fatalf("budget: %v", err)
	}
	if _, err := impl.Match(tight, "aaaaa"); !errors.Is(err, impl.ErrInputTooLong) {
		t.Fatalf("want ErrInputTooLong, got %v", err)
	}
}

func TestExplainFormat(t *testing.T) {
	impl.Reset()
	rs, err := impl.Compile("(a+)+")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	got, err := impl.Explain(rs)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	want := "expr=(a+)+ nesting=2 branches=0 steps=64"
	if got != want {
		t.Fatalf("want %q, got %q", want, got)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	impl.Reset()
	if err := impl.Configure(impl.WithMaxSteps(3000)); err != nil {
		t.Fatalf("configure: %v", err)
	}
	if _, err := impl.Compile("a+"); err != nil {
		t.Fatalf("compile: %v", err)
	}
	state, err := impl.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if state.MaxSteps != 3000 {
		t.Fatalf("want snapshot step cap 3000, got %d", state.MaxSteps)
	}
	if len(state.Entries) != 1 || state.Entries[0].Expr != "a+" {
		t.Fatalf("want one entry for a+, got %+v", state.Entries)
	}
	impl.Reset()
	if err := impl.Restore(state); err != nil {
		t.Fatalf("restore: %v", err)
	}
	rs, err := impl.Compile("a+")
	if err != nil {
		t.Fatalf("compile after restore: %v", err)
	}
	cost, err := impl.Estimate(rs)
	if err != nil {
		t.Fatalf("estimate after restore: %v", err)
	}
	if cost.Steps != 8 {
		t.Fatalf("want restored estimate 8, got %+v", cost)
	}
	if impl.CacheLen() != 1 {
		t.Fatalf("restore must reuse the cached entry, got %d", impl.CacheLen())
	}
	if err := impl.Restore(impl.CacheState{MaxEntries: -1}); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("want ErrBadState, got %v", err)
	}
}

func TestConcurrentCompileCreatesOneEntry(t *testing.T) {
	impl.Reset()
	const n = 32
	errs := make([]error, n)
	costs := make([]impl.Cost, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			rs, err := impl.Compile("(a|b)+")
			if err != nil {
				errs[i] = err
				return
			}
			costs[i], errs[i] = impl.Estimate(rs)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: %v", i, err)
		}
	}
	if got := impl.CacheLen(); got != 1 {
		t.Fatalf("want one cached entry, got %d", got)
	}
	for i := 1; i < n; i++ {
		if costs[i] != costs[0] {
			t.Fatalf("cost mismatch at %d: %+v vs %+v", i, costs[i], costs[0])
		}
	}
}

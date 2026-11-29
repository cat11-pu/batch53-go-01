package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-17"
)

func TestParseRejectsEmptyDocument(t *testing.T) {
	impl.Reset()
	if _, err := impl.Parse(""); !errors.Is(err, impl.ErrEmptyDoc) {
		t.Fatalf("want ErrEmptyDoc, got %v", err)
	}
}

func TestParseRejectsUnbalancedBrace(t *testing.T) {
	impl.Reset()
	if _, err := impl.Parse("{ a "); !errors.Is(err, impl.ErrBadSyntax) {
		t.Fatalf("want ErrBadSyntax, got %v", err)
	}
}

func TestParseRejectsMutation(t *testing.T) {
	impl.Reset()
	if _, err := impl.Parse("mutation { a }"); !errors.Is(err, impl.ErrUnsupportedOp) {
		t.Fatalf("want ErrUnsupportedOp, got %v", err)
	}
}

func TestParseRejectsDuplicateFragment(t *testing.T) {
	impl.Reset()
	doc := "query { a } fragment F on T { x } fragment F on T { y }"
	if _, err := impl.Parse(doc); !errors.Is(err, impl.ErrDuplicateFragment) {
		t.Fatalf("want ErrDuplicateFragment, got %v", err)
	}
}

func TestParseCachesByDocument(t *testing.T) {
	impl.Reset()
	doc := "query Q { a { b } }"
	if _, err := impl.Parse(doc); err != nil {
		t.Fatalf("first parse: %v", err)
	}
	if _, err := impl.Parse(doc); err != nil {
		t.Fatalf("second parse: %v", err)
	}
	if got := impl.CacheLen(); got != 1 {
		t.Fatalf("want one cached document, got %d", got)
	}
}

func TestDepthCountsSelectionNesting(t *testing.T) {
	impl.Reset()
	op, err := impl.Parse("{ a { b { c } } }")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	d, err := impl.Depth(op)
	if err != nil {
		t.Fatalf("depth: %v", err)
	}
	if d != 3 {
		t.Fatalf("want depth 3, got %d", d)
	}
}

func TestExpandRejectsFragmentCycle(t *testing.T) {
	impl.Reset()
	doc := "query { ...A } fragment A on T { ...B } fragment B on T { ...A }"
	op, err := impl.Parse(doc)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, err := impl.Expand(op); !errors.Is(err, impl.ErrFragmentCycle) {
		t.Fatalf("want ErrFragmentCycle, got %v", err)
	}
}

func TestExpandRejectsUnknownFragment(t *testing.T) {
	impl.Reset()
	op, err := impl.Parse("query { a { ...Missing } }")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, err := impl.Expand(op); !errors.Is(err, impl.ErrUnknownFragment) {
		t.Fatalf("want ErrUnknownFragment, got %v", err)
	}
}

func TestExpandInlinesFragmentFields(t *testing.T) {
	impl.Reset()
	doc := "query { a { ...F } } fragment F on T { b c }"
	op, err := impl.Parse(doc)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	cost, err := impl.Charge(op, impl.Budget{MaxDepth: 10, MaxAliases: 10, MaxFields: 10})
	if err != nil {
		t.Fatalf("charge: %v", err)
	}
	if cost.Fields != 3 {
		t.Fatalf("want 3 expanded fields, got %d", cost.Fields)
	}
	if cost.Aliases != 0 {
		t.Fatalf("want no aliases, got %d", cost.Aliases)
	}
}

func TestChargeCountsAliases(t *testing.T) {
	impl.Reset()
	op, err := impl.Parse("{ x: a y: b }")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	cost, err := impl.Charge(op, impl.Budget{MaxDepth: 4, MaxAliases: 4, MaxFields: 4})
	if err != nil {
		t.Fatalf("charge: %v", err)
	}
	if cost.Aliases != 2 || cost.Fields != 2 || cost.Depth != 1 {
		t.Fatalf("want 2 aliases, 2 fields, depth 1, got %+v", cost)
	}
}

func TestChargeRejectsZeroBudget(t *testing.T) {
	impl.Reset()
	op, err := impl.Parse("{ a }")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, err := impl.Charge(op, impl.Budget{}); !errors.Is(err, impl.ErrBadBudget) {
		t.Fatalf("want ErrBadBudget, got %v", err)
	}
}

func TestAdmitRejectsDeepQuery(t *testing.T) {
	impl.Reset()
	op, err := impl.Parse("{ a { b { c { d } } } }")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	v, err := impl.Admit(op, impl.Budget{MaxDepth: 3, MaxAliases: 10, MaxFields: 10})
	if err != nil {
		t.Fatalf("admit: %v", err)
	}
	if v.Admitted {
		t.Fatalf("depth 4 must not be admitted: %+v", v)
	}
	if v.Reason != "depth" {
		t.Fatalf("want reason depth, got %q", v.Reason)
	}
	if len(v.FirstOver) != 1 || v.FirstOver[0] != "a.b.c.d" {
		t.Fatalf("want first over node a.b.c.d, got %v", v.FirstOver)
	}
}

func TestAdmitRejectsTooManyFields(t *testing.T) {
	impl.Reset()
	op, err := impl.Parse("{ a b { c d } }")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	v, err := impl.Admit(op, impl.Budget{MaxDepth: 10, MaxAliases: 10, MaxFields: 3})
	if err != nil {
		t.Fatalf("admit: %v", err)
	}
	if v.Admitted || v.Reason != "fields" {
		t.Fatalf("want field rejection, got %+v", v)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	impl.Reset()
	doc := "{ a { b { c } } }"
	if _, err := impl.Parse(doc); err != nil {
		t.Fatalf("parse: %v", err)
	}
	state, err := impl.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(state.Entries) != 1 || state.Entries[0].Digest != doc {
		t.Fatalf("want one entry for the document, got %+v", state.Entries)
	}
	impl.Reset()
	if err := impl.Restore(state); err != nil {
		t.Fatalf("restore: %v", err)
	}
	op, err := impl.Parse(doc)
	if err != nil {
		t.Fatalf("parse after restore: %v", err)
	}
	d, err := impl.Depth(op)
	if err != nil {
		t.Fatalf("depth after restore: %v", err)
	}
	if d != 3 {
		t.Fatalf("want depth 3 after restore, got %d", d)
	}
	if got := impl.CacheLen(); got != 1 {
		t.Fatalf("restore must reuse the cached document, got %d", got)
	}
	if err := impl.Restore(impl.DocState{MaxDepth: -1}); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("want ErrBadState, got %v", err)
	}
}

func TestConcurrentParseCreatesOneEntry(t *testing.T) {
	impl.Reset()
	const n = 32
	doc := "query { a { b } }"
	errs := make([]error, n)
	depths := make([]int, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			op, err := impl.Parse(doc)
			if err != nil {
				errs[i] = err
				return
			}
			depths[i], errs[i] = impl.Depth(op)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: %v", i, err)
		}
	}
	if got := impl.CacheLen(); got != 1 {
		t.Fatalf("want one cached document, got %d", got)
	}
	for i := 1; i < n; i++ {
		if depths[i] != depths[0] {
			t.Fatalf("depth mismatch at %d: %d vs %d", i, depths[i], depths[0])
		}
	}
}

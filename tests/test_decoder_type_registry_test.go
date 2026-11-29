package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-05"
)

func newChainRegistry(t *testing.T) *impl.DecoderRegistry {
	t.Helper()
	r := impl.NewDecoderRegistry(impl.WithMaxTypes(16))
	descriptors := []impl.TypeDescriptor{
		{Name: "a", Package: "model", Kind: impl.KindStruct, Wraps: []string{"b"}},
		{Name: "b", Package: "model", Kind: impl.KindStruct, Wraps: []string{"c"}},
		{Name: "c", Package: "model", Kind: impl.KindStruct},
	}
	for _, td := range descriptors {
		if err := r.Register(td); err != nil {
			t.Fatalf("register %s: %v", td.Name, err)
		}
	}
	return r
}

func TestRegisterThenLookupExactName(t *testing.T) {
	r := impl.NewDecoderRegistry(impl.WithMaxTypes(8))
	td := impl.TypeDescriptor{Name: "Order", Package: "shop", Kind: impl.KindStruct, Fields: []string{"Amount"}}
	if err := r.Register(td); err != nil {
		t.Fatalf("register: %v", err)
	}
	got, ok := r.Lookup("Order")
	if !ok {
		t.Fatalf("lookup Order: not found")
	}
	if got.Package != "shop" || got.Kind != impl.KindStruct {
		t.Fatalf("descriptor = %+v, want shop struct", got)
	}
	if len(got.Fields) != 1 || got.Fields[0] != "Amount" {
		t.Fatalf("fields = %v, want [Amount]", got.Fields)
	}
	if _, ok := r.Lookup("Missing"); ok {
		t.Fatalf("lookup Missing must not succeed")
	}
}

func TestRegisterRejectsEmptyName(t *testing.T) {
	r := impl.NewDecoderRegistry()
	if err := r.Register(impl.TypeDescriptor{Kind: impl.KindStruct}); !errors.Is(err, impl.ErrEmptyName) {
		t.Fatalf("want ErrEmptyName, got %v", err)
	}
}

func TestRegisterRejectsBadKind(t *testing.T) {
	r := impl.NewDecoderRegistry()
	if err := r.Register(impl.TypeDescriptor{Name: "X", Kind: impl.Kind(0)}); !errors.Is(err, impl.ErrBadKind) {
		t.Fatalf("want ErrBadKind, got %v", err)
	}
}

func TestRegisterRejectsOverMaxTypes(t *testing.T) {
	r := impl.NewDecoderRegistry(impl.WithMaxTypes(2))
	for _, name := range []string{"a", "b"} {
		if err := r.Register(impl.TypeDescriptor{Name: name, Kind: impl.KindStruct}); err != nil {
			t.Fatalf("register %s: %v", name, err)
		}
	}
	if err := r.Register(impl.TypeDescriptor{Name: "third", Kind: impl.KindStruct}); !errors.Is(err, impl.ErrMaxTypes) {
		t.Fatalf("want ErrMaxTypes, got %v", err)
	}
	if _, ok := r.Lookup("third"); ok {
		t.Fatalf("rejected descriptor must not be visible")
	}
	snap, err := r.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snap.Names) != 2 {
		t.Fatalf("names = %v, want 2 entries", snap.Names)
	}
}

func TestFreezeReturnsSortedNames(t *testing.T) {
	r := impl.NewDecoderRegistry(impl.WithMaxTypes(8))
	for _, name := range []string{"b", "a"} {
		if err := r.Register(impl.TypeDescriptor{Name: name, Kind: impl.KindStruct}); err != nil {
			t.Fatalf("register %s: %v", name, err)
		}
	}
	reg, err := r.Freeze()
	if err != nil {
		t.Fatalf("freeze: %v", err)
	}
	if !reg.Frozen {
		t.Fatalf("frozen flag must be set")
	}
	if reg.Count != 2 {
		t.Fatalf("count = %d, want 2", reg.Count)
	}
	if len(reg.Names) != 2 || reg.Names[0] != "a" || reg.Names[1] != "b" {
		t.Fatalf("names = %v, want sorted [a b]", reg.Names)
	}
	if reg.Version < 1 {
		t.Fatalf("version = %d, want at least 1", reg.Version)
	}
}

func TestFreezeIsIdempotent(t *testing.T) {
	r := impl.NewDecoderRegistry(impl.WithMaxTypes(8))
	if err := r.Register(impl.TypeDescriptor{Name: "a", Kind: impl.KindStruct}); err != nil {
		t.Fatalf("register: %v", err)
	}
	first, err := r.Freeze()
	if err != nil {
		t.Fatalf("first freeze: %v", err)
	}
	second, err := r.Freeze()
	if err != nil {
		t.Fatalf("second freeze: %v", err)
	}
	if first.Version != second.Version || first.Count != second.Count {
		t.Fatalf("second freeze = %+v, want version %d count %d", second, first.Version, first.Count)
	}
}

func TestFreezeBlocksLaterWrites(t *testing.T) {
	r := impl.NewDecoderRegistry(impl.WithMaxTypes(8))
	if err := r.Register(impl.TypeDescriptor{Name: "a", Kind: impl.KindStruct}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := r.Freeze(); err != nil {
		t.Fatalf("freeze: %v", err)
	}
	if err := r.Register(impl.TypeDescriptor{Name: "late", Kind: impl.KindStruct}); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("want ErrFrozen, got %v", err)
	}
	if _, ok := r.Lookup("late"); ok {
		t.Fatalf("write after freeze must not be visible")
	}
	snap, err := r.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snap.Names) != 1 {
		t.Fatalf("names = %v, want 1 entry without partial writes", snap.Names)
	}
}

func TestClosureWithinDepth(t *testing.T) {
	r := newChainRegistry(t)
	got, err := r.Closure("a", 1)
	if err != nil {
		t.Fatalf("closure: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("closure size = %d, want root plus one level", len(got))
	}
	names := map[string]bool{}
	for _, td := range got {
		names[td.Name] = true
	}
	if !names["a"] || !names["b"] || names["c"] {
		t.Fatalf("closure = %v, want a and b only", names)
	}
}

func TestClosureRejectsDepthExceeded(t *testing.T) {
	r := newChainRegistry(t)
	if _, err := r.Closure("a", impl.MaxClosureDepth+1); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("want ErrDepthExceeded, got %v", err)
	}
}

func TestClosureRejectsMissingType(t *testing.T) {
	r := impl.NewDecoderRegistry(impl.WithMaxTypes(8))
	if err := r.Register(impl.TypeDescriptor{Name: "a", Kind: impl.KindStruct, Wraps: []string{"ghost"}}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := r.Closure("a", 2); !errors.Is(err, impl.ErrMissingType) {
		t.Fatalf("want ErrMissingType, got %v", err)
	}
}

func TestAdmitAllowsRegisteredRoot(t *testing.T) {
	r := newChainRegistry(t)
	v, err := r.Admit("a", impl.Budget{MaxDepth: 2, MaxTypes: 4})
	if err != nil {
		t.Fatalf("admit: %v", err)
	}
	if !v.Allowed {
		t.Fatalf("registered root must be admitted")
	}
	if v.Missing != "" {
		t.Fatalf("missing = %q, want empty", v.Missing)
	}
}

func TestAdmitRejectsUnregistered(t *testing.T) {
	r := newChainRegistry(t)
	v, err := r.Admit("ghost", impl.Budget{})
	if !errors.Is(err, impl.ErrUnregistered) {
		t.Fatalf("want ErrUnregistered, got %v", err)
	}
	if v.Allowed {
		t.Fatalf("unknown root must not be admitted")
	}
	if v.Missing != "ghost" {
		t.Fatalf("missing = %q, want ghost", v.Missing)
	}
}

func TestAdmitRejectsBudgetOverflow(t *testing.T) {
	r := newChainRegistry(t)
	if _, err := r.Admit("a", impl.Budget{MaxInstances: 2}); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("want ErrBudgetExceeded for instance budget, got %v", err)
	}
	if _, err := r.Admit("a", impl.Budget{MaxDepth: 1}); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("want ErrBudgetExceeded for depth budget, got %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	r := newChainRegistry(t)
	if _, err := r.Freeze(); err != nil {
		t.Fatalf("freeze: %v", err)
	}
	snap, err := r.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if !snap.Frozen || len(snap.Names) != 3 {
		t.Fatalf("snapshot = %+v, want frozen with three names", snap)
	}
	other := impl.NewDecoderRegistry(impl.WithMaxTypes(2))
	if err := other.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	got, err := other.Snapshot()
	if err != nil {
		t.Fatalf("snapshot after restore: %v", err)
	}
	if got.Version != snap.Version || got.MaxTypes != 16 {
		t.Fatalf("restored state = %+v, want version %d maxTypes 16", got, snap.Version)
	}
	if len(got.Names) != 3 {
		t.Fatalf("names = %v, want three entries", got.Names)
	}
	if err := other.Register(impl.TypeDescriptor{Name: "late", Kind: impl.KindStruct}); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("restored frozen registry must reject writes, got %v", err)
	}
}

func TestConcurrentRegisterAndFreezeIsAtomic(t *testing.T) {
	r := impl.NewDecoderRegistry(impl.WithMaxTypes(64))
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers+1)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			td := impl.TypeDescriptor{Name: fmt.Sprintf("t%d", i), Kind: impl.KindStruct}
			if err := r.Register(td); err != nil && !errors.Is(err, impl.ErrFrozen) {
				errs <- fmt.Errorf("register t%d: %w", i, err)
			}
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := r.Freeze(); err != nil {
			errs <- fmt.Errorf("freeze: %w", err)
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent phase: %v", err)
	}
	snap, err := r.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if !snap.Frozen {
		t.Fatalf("registry must end frozen")
	}
	seen := map[string]bool{}
	for _, name := range snap.Names {
		if seen[name] {
			t.Fatalf("duplicate name %q in snapshot", name)
		}
		seen[name] = true
	}
	if len(snap.Names) != len(seen) {
		t.Fatalf("names = %v, want unique entries", snap.Names)
	}
	if err := r.Register(impl.TypeDescriptor{Name: "late", Kind: impl.KindStruct}); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("post-freeze write must return ErrFrozen, got %v", err)
	}
}

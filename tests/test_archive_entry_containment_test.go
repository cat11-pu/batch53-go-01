package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-08"
)

func mustRegister(t *testing.T, x *impl.Extractor, e impl.ArchiveEntry) {
	t.Helper()
	if err := x.Register(e); err != nil {
		t.Fatalf("Register(%+v): %v", e, err)
	}
}

func TestNormalizeCleansSegments(t *testing.T) {
	x := impl.NewExtractor()
	out, err := x.Normalize(impl.ArchiveEntry{Index: 0, Name: "a/./b//c", Kind: "file"})
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if out.Name != "a/b/c" {
		t.Fatalf("want a/b/c, got %q", out.Name)
	}
}

func TestNormalizeRejectsParentEscape(t *testing.T) {
	x := impl.NewExtractor()
	if _, err := x.Normalize(impl.ArchiveEntry{Name: "../etc/passwd", Kind: "file"}); !errors.Is(err, impl.ErrEscapesRoot) {
		t.Fatalf("want ErrEscapesRoot, got %v", err)
	}
}

func TestNormalizeRejectsAbsoluteName(t *testing.T) {
	x := impl.NewExtractor()
	if _, err := x.Normalize(impl.ArchiveEntry{Name: "/etc/passwd", Kind: "file"}); !errors.Is(err, impl.ErrAbsoluteName) {
		t.Fatalf("want ErrAbsoluteName, got %v", err)
	}
}

func TestNormalizeRejectsEmptyName(t *testing.T) {
	x := impl.NewExtractor()
	if _, err := x.Normalize(impl.ArchiveEntry{Name: "", Kind: "file"}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("want ErrInvalidEntry, got %v", err)
	}
}

func TestContainAcceptsNestedName(t *testing.T) {
	x := impl.NewExtractor()
	v, err := x.Contain(impl.ArchiveEntry{Index: 1, Name: "a/b.txt", Kind: "file"}, "/srv/data")
	if err != nil {
		t.Fatalf("Contain: %v", err)
	}
	if !v.OK || v.Path != "/srv/data/a/b.txt" {
		t.Fatalf("want ok /srv/data/a/b.txt, got %+v", v)
	}
}

func TestContainNormalizesRootTrailingSlash(t *testing.T) {
	x := impl.NewExtractor()
	v, err := x.Contain(impl.ArchiveEntry{Name: "a/b.txt", Kind: "file"}, "/srv/data/")
	if err != nil {
		t.Fatalf("Contain: %v", err)
	}
	if v.Path != "/srv/data/a/b.txt" {
		t.Fatalf("want /srv/data/a/b.txt, got %q", v.Path)
	}
}

func TestLinkTargetJoinsUnderRoot(t *testing.T) {
	x := impl.NewExtractor()
	target, err := x.LinkTarget(impl.ArchiveEntry{Name: "link", Kind: "symlink", LinkTarget: "a/b.txt"}, "/srv/data")
	if err != nil {
		t.Fatalf("LinkTarget: %v", err)
	}
	if target != "/srv/data/a/b.txt" {
		t.Fatalf("want /srv/data/a/b.txt, got %q", target)
	}
}

func TestLinkTargetRejectsOutside(t *testing.T) {
	x := impl.NewExtractor()
	if _, err := x.LinkTarget(impl.ArchiveEntry{Name: "link", Kind: "symlink", LinkTarget: "../../etc"}, "/srv/data"); !errors.Is(err, impl.ErrEscapesRoot) {
		t.Fatalf("want ErrEscapesRoot, got %v", err)
	}
}

func TestRegisterDuplicateFirstWins(t *testing.T) {
	x := impl.NewExtractor()
	mustRegister(t, x, impl.ArchiveEntry{Index: 0, Name: "a.txt", Kind: "file", Size: 3})
	err := x.Register(impl.ArchiveEntry{Index: 1, Name: "a.txt", Kind: "file", Size: 9})
	if !errors.Is(err, impl.ErrDuplicateEntry) {
		t.Fatalf("want ErrDuplicateEntry, got %v", err)
	}
	seq, err := x.Sequence()
	if err != nil {
		t.Fatalf("Sequence: %v", err)
	}
	if len(seq) != 1 || seq[0] != 0 {
		t.Fatalf("first registration must win, sequence %v", seq)
	}
}

func TestRegisterEnforcesEntryLimit(t *testing.T) {
	x := impl.NewExtractor(impl.WithMaxEntries(2))
	mustRegister(t, x, impl.ArchiveEntry{Index: 0, Name: "a", Kind: "file"})
	mustRegister(t, x, impl.ArchiveEntry{Index: 1, Name: "b", Kind: "file"})
	if err := x.Register(impl.ArchiveEntry{Index: 2, Name: "c", Kind: "file"}); !errors.Is(err, impl.ErrEntryLimit) {
		t.Fatalf("want ErrEntryLimit, got %v", err)
	}
	seq, _ := x.Sequence()
	if len(seq) != 2 {
		t.Fatalf("kept entries want 2, got %v", seq)
	}
}

func TestSequenceSortedByIndex(t *testing.T) {
	x := impl.NewExtractor()
	mustRegister(t, x, impl.ArchiveEntry{Index: 2, Name: "c", Kind: "file"})
	mustRegister(t, x, impl.ArchiveEntry{Index: 0, Name: "a", Kind: "file"})
	mustRegister(t, x, impl.ArchiveEntry{Index: 1, Name: "b", Kind: "file"})
	seq, err := x.Sequence()
	if err != nil {
		t.Fatalf("Sequence: %v", err)
	}
	want := []int{0, 1, 2}
	if len(seq) != len(want) {
		t.Fatalf("want %v, got %v", want, seq)
	}
	for i := range want {
		if seq[i] != want[i] {
			t.Fatalf("sequence want %v, got %v", want, seq)
		}
	}
}

func TestExtractReportsPartialOnByteBudget(t *testing.T) {
	x := impl.NewExtractor(impl.WithMaxEntryBytes(1024))
	st, err := x.Extract(impl.ArchiveEntry{Index: 0, Name: "big.bin", Kind: "file", Size: 4096}, "/srv/data")
	if !errors.Is(err, impl.ErrBytesExceeded) {
		t.Fatalf("want ErrBytesExceeded, got %v", err)
	}
	if !st.Partial {
		t.Fatalf("oversized entry must be marked partial, got %+v", st)
	}
}

func TestSnapshotReportsRegisteredTotals(t *testing.T) {
	x := impl.NewExtractor()
	mustRegister(t, x, impl.ArchiveEntry{Index: 0, Name: "a", Kind: "file", Size: 10})
	mustRegister(t, x, impl.ArchiveEntry{Index: 1, Name: "b", Kind: "file", Size: 20})
	st, err := x.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if st.Entries != 2 || st.Bytes != 30 {
		t.Fatalf("want entries 2 bytes 30, got %+v", st)
	}
	if len(st.Order) != 2 || st.Order[0] != 0 || st.Order[1] != 1 {
		t.Fatalf("want order [0 1], got %v", st.Order)
	}
}

func TestRestoreRoundTrip(t *testing.T) {
	x := impl.NewExtractor()
	mustRegister(t, x, impl.ArchiveEntry{Index: 0, Name: "a", Kind: "file", Size: 10})
	mustRegister(t, x, impl.ArchiveEntry{Index: 1, Name: "b", Kind: "file", Size: 20})
	st, err := x.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	y := impl.NewExtractor()
	if err := y.Restore(st); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	got, err := y.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after restore: %v", err)
	}
	if got.Entries != st.Entries || got.Bytes != st.Bytes || len(got.Order) != len(st.Order) {
		t.Fatalf("restored state %+v differs from %+v", got, st)
	}
}

func TestConcurrentRegisterUniqueNames(t *testing.T) {
	x := impl.NewExtractor()
	const n = 8
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := "f"
			name += string(rune('0' + i))
			errs[i] = x.Register(impl.ArchiveEntry{Index: i, Name: name, Kind: "file", Size: int64(i)})
		}(i)
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("register %d: %v", i, errs[i])
		}
	}
	seq, err := x.Sequence()
	if err != nil {
		t.Fatalf("Sequence: %v", err)
	}
	if len(seq) != n {
		t.Fatalf("want %d entries, got %v", n, seq)
	}
	for i := 0; i < n; i++ {
		if seq[i] != i {
			t.Fatalf("sequence[%d] want %d, got %d", i, i, seq[i])
		}
	}
	if err := x.Register(impl.ArchiveEntry{Index: 99, Name: "f0", Kind: "file"}); !errors.Is(err, impl.ErrDuplicateEntry) {
		t.Fatalf("duplicate after concurrent register want ErrDuplicateEntry, got %v", err)
	}
}

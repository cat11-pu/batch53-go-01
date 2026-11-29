package task

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"

	impl "gsb/batch53-go-safety-d-14"
)

func walkConfig(root string, maxSeg, maxHops, retry int) impl.Config {
	return impl.Config{Root: root, MaxSegments: maxSeg, MaxHops: maxHops, RetryBudget: retry}
}

func mkTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "a", "b", "c"), 0o755); err != nil {
		t.Fatalf("mkdir tree: %v", err)
	}
	return root
}

func ids(t *testing.T, path string) (uint64, impl.Ino) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %q: %v", path, err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("stat %q has no syscall identity", path)
	}
	return uint64(st.Dev), impl.Ino(st.Ino)
}

func TestWalkRejectsEmptyRoot(t *testing.T) {
	w := impl.NewWalker(impl.Config{MaxSegments: 4, MaxHops: 4, RetryBudget: 2})
	if _, err := w.Walk("/"); !errors.Is(err, impl.ErrInvalidRoot) {
		t.Fatalf("want ErrInvalidRoot, got %v", err)
	}
}

func TestWalkRootOnly(t *testing.T) {
	root := mkTree(t)
	w := impl.NewWalker(walkConfig(root, 4, 4, 3))
	p, err := w.Walk("/")
	if err != nil {
		t.Fatalf("walk root: %v", err)
	}
	if len(p.Parts) != 0 {
		t.Fatalf("want no parts, got %v", p.Parts)
	}
	if !p.Final {
		t.Fatal("root walk not marked final")
	}
	dev, ino := ids(t, root)
	if p.Finger.Dev != dev || p.Finger.Ino != ino {
		t.Fatalf("want fingerprint %d/%d, got %d/%d", dev, ino, p.Finger.Dev, p.Finger.Ino)
	}
}

func TestWalkTwoLevels(t *testing.T) {
	root := mkTree(t)
	w := impl.NewWalker(walkConfig(root, 4, 4, 5))
	p, err := w.Walk("/a/b")
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if len(p.Parts) != 2 || p.Parts[0] != "a" || p.Parts[1] != "b" {
		t.Fatalf("unexpected parts %v", p.Parts)
	}
	if len(p.Hops) != 2 || p.Hops[0].Name != "a" || p.Hops[1].Name != "b" {
		t.Fatalf("unexpected hops %+v", p.Hops)
	}
	dev, ino := ids(t, filepath.Join(root, "a", "b"))
	if p.Finger.Dev != dev || p.Finger.Ino != ino {
		t.Fatalf("want fingerprint %d/%d, got %d/%d", dev, ino, p.Finger.Dev, p.Finger.Ino)
	}
	if got := w.RetryBudget(p); got != 5 {
		t.Fatalf("want budget 5, got %d", got)
	}
	explained := w.Explain(p)
	if len(explained) != 2 || explained[1].Name != "b" {
		t.Fatalf("unexpected explanation %+v", explained)
	}
}

func TestWalkRejectsDotDot(t *testing.T) {
	root := mkTree(t)
	w := impl.NewWalker(walkConfig(root, 4, 8, 2))
	if _, err := w.Walk("/a/../etc"); !errors.Is(err, impl.ErrPathEscape) {
		t.Fatalf("want ErrPathEscape, got %v", err)
	}
}

func TestWalkRejectsFileComponent(t *testing.T) {
	root := mkTree(t)
	if err := os.WriteFile(filepath.Join(root, "plain"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	w := impl.NewWalker(walkConfig(root, 4, 8, 2))
	if _, err := w.Walk("/plain"); !errors.Is(err, impl.ErrNotDirectory) {
		t.Fatalf("want ErrNotDirectory, got %v", err)
	}
}

func TestWalkRejectsMissingPath(t *testing.T) {
	root := mkTree(t)
	w := impl.NewWalker(walkConfig(root, 4, 8, 2))
	if _, err := w.Walk("/nope"); !errors.Is(err, impl.ErrPathGone) {
		t.Fatalf("want ErrPathGone, got %v", err)
	}
}

func TestWalkRespectsSegmentLimit(t *testing.T) {
	root := mkTree(t)
	w := impl.NewWalker(walkConfig(root, 2, 8, 2))
	if _, err := w.Walk("/a/b/c"); !errors.Is(err, impl.ErrSegmentLimit) {
		t.Fatalf("want ErrSegmentLimit, got %v", err)
	}
}

func TestStepAppendsComponent(t *testing.T) {
	root := mkTree(t)
	w := impl.NewWalker(walkConfig(root, 4, 8, 3))
	p, err := w.Walk("/")
	if err != nil {
		t.Fatalf("walk root: %v", err)
	}
	p, err = w.Step(p, "a")
	if err != nil {
		t.Fatalf("step a: %v", err)
	}
	if len(p.Parts) != 1 || p.Parts[0] != "a" || len(p.Hops) != 1 || p.Hops[0].Name != "a" {
		t.Fatalf("unexpected walk state %+v", p)
	}
	dev, ino := ids(t, filepath.Join(root, "a"))
	if p.Finger.Dev != dev || p.Finger.Ino != ino {
		t.Fatalf("want fingerprint %d/%d, got %d/%d", dev, ino, p.Finger.Dev, p.Finger.Ino)
	}
	p, err = w.Step(p, "b")
	if err != nil {
		t.Fatalf("step b: %v", err)
	}
	if len(p.Parts) != 2 || p.Parts[1] != "b" {
		t.Fatalf("unexpected parts %v", p.Parts)
	}
}

func TestStepRejectsMultiSegment(t *testing.T) {
	root := mkTree(t)
	w := impl.NewWalker(walkConfig(root, 4, 8, 2))
	p, err := w.Walk("/")
	if err != nil {
		t.Fatalf("walk root: %v", err)
	}
	if _, err := w.Step(p, "a/b"); !errors.Is(err, impl.ErrSegmentLimit) {
		t.Fatalf("want ErrSegmentLimit, got %v", err)
	}
}

func TestStepRespectsHopLimit(t *testing.T) {
	root := mkTree(t)
	w := impl.NewWalker(walkConfig(root, 8, 2, 2))
	p, err := w.Walk("/")
	if err != nil {
		t.Fatalf("walk root: %v", err)
	}
	for _, name := range []string{"a", "b"} {
		p, err = w.Step(p, name)
		if err != nil {
			t.Fatalf("step %s: %v", name, err)
		}
	}
	if _, err := w.Step(p, "c"); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("want ErrBudgetExhausted, got %v", err)
	}
}

func TestRevalidateDetectsSwap(t *testing.T) {
	root := mkTree(t)
	w := impl.NewWalker(walkConfig(root, 4, 8, 2))
	p, err := w.Walk("/a")
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if err := os.Rename(filepath.Join(root, "a"), filepath.Join(root, "moved")); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := os.Mkdir(filepath.Join(root, "a"), 0o755); err != nil {
		t.Fatalf("mkdir replacement: %v", err)
	}
	ok, err := w.Revalidate(p)
	if err != nil {
		t.Fatalf("revalidate: %v", err)
	}
	if ok {
		t.Fatal("revalidate accepted swapped directory")
	}
}

func TestRevalidateReportsRemovedPath(t *testing.T) {
	root := mkTree(t)
	w := impl.NewWalker(walkConfig(root, 4, 8, 2))
	p, err := w.Walk("/a")
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(root, "a")); err != nil {
		t.Fatalf("remove: %v", err)
	}
	ok, err := w.Revalidate(p)
	if ok {
		t.Fatal("revalidate accepted removed directory")
	}
	if !errors.Is(err, impl.ErrPathGone) {
		t.Fatalf("want ErrPathGone, got %v", err)
	}
}

func TestResolveChecksInode(t *testing.T) {
	root := mkTree(t)
	w := impl.NewWalker(walkConfig(root, 4, 8, 2))
	p, err := w.Walk("/a")
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	_, ino := ids(t, filepath.Join(root, "a"))
	if err := w.Resolve(p, ino); err != nil {
		t.Fatalf("resolve matching inode: %v", err)
	}
	if err := w.Resolve(p, ino+1); !errors.Is(err, impl.ErrInodeMismatch) {
		t.Fatalf("want ErrInodeMismatch, got %v", err)
	}
}

func TestJoinReturnsAbsolutePath(t *testing.T) {
	root := mkTree(t)
	w := impl.NewWalker(walkConfig(root, 4, 8, 2))
	p, err := w.Walk("/a/b")
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	want := filepath.Join(root, "a", "b")
	if got := w.Join(p); got != want {
		t.Fatalf("want %q, got %q", want, got)
	}
}

func TestConcurrentWalkSameTree(t *testing.T) {
	root := mkTree(t)
	w := impl.NewWalker(walkConfig(root, 4, 8, 2))
	_, want := ids(t, filepath.Join(root, "a", "b"))
	type result struct {
		ino impl.Ino
		err error
	}
	const workers = 8
	results := make(chan result, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := w.Walk("/a/b")
			results <- result{ino: p.Finger.Ino, err: err}
		}()
	}
	wg.Wait()
	close(results)
	for r := range results {
		if r.err != nil {
			t.Fatalf("concurrent walk: %v", r.err)
		}
		if r.ino != want {
			t.Fatalf("want inode %d, got %d", want, r.ino)
		}
	}
}

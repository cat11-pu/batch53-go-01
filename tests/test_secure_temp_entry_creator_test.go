package task

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-13"
)

func testCreator(maxNames, retry int, ttl time.Duration) *impl.Creator {
	return impl.NewCreator(impl.Config{MaxNames: maxNames, RetryBudget: retry, TTL: ttl})
}

func TestCreateRejectsInvalidArguments(t *testing.T) {
	c := testCreator(4, 2, time.Hour)
	if _, err := c.Create("", 1); !errors.Is(err, impl.ErrInvalidDir) {
		t.Fatalf("want ErrInvalidDir, got %v", err)
	}
	if _, err := c.Create(t.TempDir(), 0); !errors.Is(err, impl.ErrInvalidCount) {
		t.Fatalf("want ErrInvalidCount, got %v", err)
	}
}

func TestCreateRejectsCountAboveCap(t *testing.T) {
	c := testCreator(2, 2, time.Hour)
	if _, err := c.Create(t.TempDir(), 3); !errors.Is(err, impl.ErrDirFull) {
		t.Fatalf("want ErrDirFull, got %v", err)
	}
}

func TestCreateMakesExclusiveFiles(t *testing.T) {
	dir := t.TempDir()
	c := testCreator(8, 3, time.Hour)
	entries, err := c.Create(dir, 2)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("want 2 entries, got %d", len(entries))
	}
	seen := make(map[string]bool, 2)
	for _, e := range entries {
		if e.Dir || e.Closed {
			t.Fatalf("unexpected flags %+v", e)
		}
		if filepath.Dir(e.Path) != dir {
			t.Fatalf("entry %q not under %q", e.Path, dir)
		}
		if e.Ino == 0 || e.Dev == 0 {
			t.Fatalf("identity not filled: %+v", e)
		}
		if e.UID != uint32(os.Getuid()) {
			t.Fatalf("want uid %d, got %d", os.Getuid(), e.UID)
		}
		if e.Mode.Perm() != 0o600 {
			t.Fatalf("want mode 0600, got %v", e.Mode.Perm())
		}
		info, statErr := os.Stat(e.Path)
		if statErr != nil {
			t.Fatalf("stat %q: %v", e.Path, statErr)
		}
		if !info.Mode().IsRegular() {
			t.Fatalf("entry %q is not a regular file", e.Path)
		}
		seen[e.Path] = true
	}
	if len(seen) != 2 {
		t.Fatalf("want 2 distinct paths, got %d", len(seen))
	}
}

func TestCreateHonorsDirCap(t *testing.T) {
	dir := t.TempDir()
	c := testCreator(3, 2, time.Hour)
	if _, err := c.Create(dir, 2); err != nil {
		t.Fatalf("first create: %v", err)
	}
	if _, err := c.Create(dir, 2); !errors.Is(err, impl.ErrDirFull) {
		t.Fatalf("want ErrDirFull, got %v", err)
	}
	if got := c.Names(dir); got != 2 {
		t.Fatalf("want 2 names, got %d", got)
	}
}

func TestCreateDirMakesDirectories(t *testing.T) {
	dir := t.TempDir()
	c := testCreator(4, 2, time.Hour)
	entries, err := c.CreateDir(dir, 1)
	if err != nil {
		t.Fatalf("create dir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("want 1 entry, got %d", len(entries))
	}
	e := entries[0]
	if !e.Dir {
		t.Fatalf("entry not marked as directory: %+v", e)
	}
	if e.Mode.Perm() != 0o700 {
		t.Fatalf("want mode 0700, got %v", e.Mode.Perm())
	}
	info, statErr := os.Stat(e.Path)
	if statErr != nil {
		t.Fatalf("stat %q: %v", e.Path, statErr)
	}
	if !info.IsDir() {
		t.Fatalf("entry %q is not a directory", e.Path)
	}
}

func TestNamesCountsPerDirectory(t *testing.T) {
	d1 := t.TempDir()
	d2 := t.TempDir()
	c := testCreator(8, 2, time.Hour)
	if _, err := c.Create(d1, 2); err != nil {
		t.Fatalf("create d1: %v", err)
	}
	if _, err := c.Create(d2, 1); err != nil {
		t.Fatalf("create d2: %v", err)
	}
	if got := c.Names(d1); got != 2 {
		t.Fatalf("want 2 names in d1, got %d", got)
	}
	if got := c.Names(d2); got != 1 {
		t.Fatalf("want 1 name in d2, got %d", got)
	}
}

func TestCloseRemovesEntry(t *testing.T) {
	dir := t.TempDir()
	c := testCreator(4, 2, time.Hour)
	entries, err := c.Create(dir, 1)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := c.Close(entries[0]); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, statErr := os.Stat(entries[0].Path); !os.IsNotExist(statErr) {
		t.Fatalf("entry still present: %v", statErr)
	}
	if err := c.Close(entries[0]); !errors.Is(err, impl.ErrEntryClosed) {
		t.Fatalf("want ErrEntryClosed, got %v", err)
	}
}

func TestSweepReclaimsExpiredEntries(t *testing.T) {
	dir := t.TempDir()
	c := testCreator(4, 2, time.Hour)
	entries, err := c.Create(dir, 2)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	swept := c.Sweep(time.Now().Add(2 * time.Hour))
	if len(swept) != 2 {
		t.Fatalf("want 2 swept entries, got %d", len(swept))
	}
	for _, e := range entries {
		if _, statErr := os.Stat(e.Path); !os.IsNotExist(statErr) {
			t.Fatalf("entry %q still present: %v", e.Path, statErr)
		}
	}
	if got := c.Stats().Swept; got != 2 {
		t.Fatalf("want swept count 2, got %d", got)
	}
}

func TestSweepKeepsFreshEntries(t *testing.T) {
	dir := t.TempDir()
	c := testCreator(4, 2, 24*time.Hour)
	if _, err := c.Create(dir, 2); err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := c.Stats().Created; got != 2 {
		t.Fatalf("want created 2, got %d", got)
	}
	swept := c.Sweep(time.Now())
	if len(swept) != 0 {
		t.Fatalf("want nothing swept, got %d", len(swept))
	}
}

func TestReverifyDetectsReplacedEntry(t *testing.T) {
	dir := t.TempDir()
	c := testCreator(4, 2, time.Hour)
	entries, err := c.Create(dir, 1)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	path := entries[0].Path
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0o600); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if err := c.Reverify(entries[0]); !errors.Is(err, impl.ErrEntryMismatch) {
		t.Fatalf("want ErrEntryMismatch, got %v", err)
	}
}

func TestReverifyReportsMissingEntry(t *testing.T) {
	dir := t.TempDir()
	c := testCreator(4, 2, time.Hour)
	entries, err := c.Create(dir, 1)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := os.Remove(entries[0].Path); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := c.Reverify(entries[0]); !errors.Is(err, impl.ErrEntryGone) {
		t.Fatalf("want ErrEntryGone, got %v", err)
	}
}

func TestAdoptRecordsOwner(t *testing.T) {
	dir := t.TempDir()
	c := testCreator(4, 2, time.Hour)
	entries, err := c.Create(dir, 1)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := c.Adopt(entries[0], "svc-a"); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	got, ok := c.Lookup(entries[0].Path)
	if !ok || got.Owner != "svc-a" {
		t.Fatalf("want owner svc-a ok=true, got %q ok=%v", got.Owner, ok)
	}
	if err := c.Adopt(entries[0], ""); !errors.Is(err, impl.ErrOwnerInvalid) {
		t.Fatalf("want ErrOwnerInvalid, got %v", err)
	}
}

func TestReverifyRejectsUntrackedPath(t *testing.T) {
	c := testCreator(4, 2, time.Hour)
	path := filepath.Join(t.TempDir(), "stray")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatalf("write stray: %v", err)
	}
	if err := c.Reverify(impl.TempEntry{Path: path}); !errors.Is(err, impl.ErrEntryUnknown) {
		t.Fatalf("want ErrEntryUnknown, got %v", err)
	}
}

func TestConcurrentCreateRespectsCap(t *testing.T) {
	dir := t.TempDir()
	c := testCreator(2, 2, time.Hour)
	const workers = 6
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := c.Create(dir, 1)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	okCount, fullCount := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, impl.ErrDirFull):
			fullCount++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if okCount != 2 || fullCount != 4 {
		t.Fatalf("want 2 ok and 4 full, got %d ok and %d full", okCount, fullCount)
	}
	if got := c.Names(dir); got != 2 {
		t.Fatalf("want 2 names, got %d", got)
	}
}

func TestStatsAndNamesAfterClose(t *testing.T) {
	dir := t.TempDir()
	c := testCreator(4, 2, time.Hour)
	entries, err := c.Create(dir, 2)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := c.Close(entries[0]); err != nil {
		t.Fatalf("close: %v", err)
	}
	if got := c.Stats().Created; got != 2 {
		t.Fatalf("want created 2, got %d", got)
	}
	if got := c.Names(dir); got != 1 {
		t.Fatalf("want 1 remaining name, got %d", got)
	}
	if got := c.Stats().Swept; got != 0 {
		t.Fatalf("want swept 0, got %d", got)
	}
}

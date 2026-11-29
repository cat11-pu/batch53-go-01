package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-02"
)

func d2Config() impl.Config {
	return impl.Config{
		Window:      time.Minute,
		MaxWindow:   4,
		Burst:       8,
		Refill:      time.Hour,
		RenameGrace: 5 * time.Second,
	}
}

func d2Base() time.Time {
	return time.Date(2026, 6, 2, 10, 0, 0, 0, time.UTC)
}

func d2find(orphans []impl.Orphan, path string) (impl.Orphan, bool) {
	for _, o := range orphans {
		if o.Path == path {
			return o, true
		}
	}
	return impl.Orphan{}, false
}

func d2hasPath(events []impl.WatchEvent, path string) bool {
	for _, ev := range events {
		if ev.Path == path {
			return true
		}
	}
	return false
}

func TestObserveEmitsFirstEvent(t *testing.T) {
	d := impl.NewDeduper(d2Config())
	base := d2Base()
	emit, ok := d.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskCreate, Path: "/data/a", At: base})
	if !ok {
		t.Fatal("first event was not dispatched")
	}
	if emit.Kind != impl.KindCreate || emit.Path != "/data/a" || emit.Wd != 1 || emit.Count != 1 {
		t.Fatalf("unexpected emit %+v", emit)
	}
	st := d.Stats()
	if st.Observed != 1 || st.Emitted != 1 {
		t.Fatalf("unexpected stats %+v", st)
	}
}

func TestObserveSuppressesDuplicateInWindow(t *testing.T) {
	d := impl.NewDeduper(d2Config())
	base := d2Base()
	if _, ok := d.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskCreate, Path: "/data/a", At: base}); !ok {
		t.Fatal("first event was not dispatched")
	}
	emit, ok := d.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskCreate, Path: "/data/a", At: base.Add(10 * time.Second)})
	if ok {
		t.Fatalf("duplicate was dispatched again: %+v", emit)
	}
	if emit.Count != 2 {
		t.Fatalf("want suppressed count 2, got %d", emit.Count)
	}
	st := d.Stats()
	if st.Suppressed != 1 || st.Emitted != 1 {
		t.Fatalf("unexpected stats %+v", st)
	}
}

func TestObserveEmitsAgainAfterWindowExpires(t *testing.T) {
	d := impl.NewDeduper(d2Config())
	base := d2Base()
	d.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskModify, Path: "/data/a", At: base})
	d.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskModify, Path: "/data/a", At: base.Add(10 * time.Second)})
	emit, ok := d.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskModify, Path: "/data/a", At: base.Add(61 * time.Second)})
	if !ok {
		t.Fatal("event after window expiry was not dispatched")
	}
	if emit.Count != 1 {
		t.Fatalf("want fresh count 1, got %d", emit.Count)
	}
	if st := d.Stats(); st.Emitted != 2 {
		t.Fatalf("want 2 emits, got %+v", st)
	}
}

func TestWindowCapacityEvictsOldestEntry(t *testing.T) {
	cfg := d2Config()
	cfg.MaxWindow = 2
	d := impl.NewDeduper(cfg)
	base := d2Base()
	for _, p := range []string{"/data/a", "/data/b"} {
		if _, ok := d.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskModify, Path: p, At: base}); !ok {
			t.Fatalf("first %s was not dispatched", p)
		}
	}
	if _, ok := d.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskModify, Path: "/data/c", At: base.Add(time.Second)}); !ok {
		t.Fatal("third distinct path was not dispatched")
	}
	if st := d.Stats(); st.Dropped != 1 {
		t.Fatalf("want one evicted window entry, got %+v", st)
	}
	if _, ok := d.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskModify, Path: "/data/a", At: base.Add(2 * time.Second)}); !ok {
		t.Fatal("evicted path was still suppressed")
	}
	if st := d.Stats(); st.Emitted != 4 {
		t.Fatalf("want 4 emits, got %+v", st)
	}
}

func TestRateLimitQueuesBeyondBurst(t *testing.T) {
	cfg := d2Config()
	cfg.Burst = 1
	d := impl.NewDeduper(cfg)
	base := d2Base()
	if _, ok := d.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskCreate, Path: "/data/a", At: base}); !ok {
		t.Fatal("first event was not dispatched")
	}
	if _, ok := d.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskCreate, Path: "/data/b", At: base.Add(time.Second)}); ok {
		t.Fatal("second event should have been rate limited")
	}
	if st := d.Stats(); st.Throttled != 1 || st.Emitted != 1 {
		t.Fatalf("unexpected stats %+v", st)
	}
	pending := d.Pending(1)
	if len(pending) != 1 || pending[0].Path != "/data/b" {
		t.Fatalf("want queued /data/b, got %+v", pending)
	}
}

func TestResetClearsPendingAndWindow(t *testing.T) {
	cfg := d2Config()
	cfg.Burst = 1
	d := impl.NewDeduper(cfg)
	base := d2Base()
	d.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskCreate, Path: "/data/a", At: base})
	if err := d.MarkOverflow(1); err != nil {
		t.Fatalf("mark overflow: %v", err)
	}
	if _, ok := d.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskCreate, Path: "/data/c", At: base.Add(2 * time.Second)}); ok {
		t.Fatal("event dispatched while watch needed a rescan")
	}
	if got := d.Pending(1); len(got) != 1 || got[0].Path != "/data/c" {
		t.Fatalf("want the overflowed event accounted once, got %+v", got)
	}
	if err := d.Reset(1); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if got := d.Pending(1); len(got) != 0 {
		t.Fatalf("pending survived reset: %+v", got)
	}
	if _, ok := d.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskCreate, Path: "/data/c", At: base.Add(3 * time.Second)}); !ok {
		t.Fatal("event after reset was not dispatched")
	}
	if err := d.Reset(9); !errors.Is(err, impl.ErrWatchUnknown) {
		t.Fatalf("want ErrWatchUnknown, got %v", err)
	}
}

func TestObserveAfterOverflowDoesNotDispatch(t *testing.T) {
	d := impl.NewDeduper(d2Config())
	base := d2Base()
	if err := d.MarkOverflow(2); err != nil {
		t.Fatalf("mark overflow: %v", err)
	}
	watches := d.Watches()
	if len(watches) != 1 || watches[0] != 2 {
		t.Fatalf("want watches [2], got %v", watches)
	}
	if _, ok := d.Observe(impl.WatchEvent{Wd: 2, Mask: impl.MaskCreate, Path: "/data/x", At: base}); ok {
		t.Fatal("event dispatched while the watch was overflowing")
	}
	if st := d.Stats(); st.Emitted != 0 || st.Observed != 1 {
		t.Fatalf("unexpected stats %+v", st)
	}
	if !d2hasPath(d.Pending(2), "/data/x") {
		t.Fatalf("overflowed event missing from accounting: %+v", d.Pending(2))
	}
}

func TestPairRenameMergesHalves(t *testing.T) {
	d := impl.NewDeduper(d2Config())
	base := d2Base()
	if _, ok := d.Observe(impl.WatchEvent{Wd: 3, Mask: impl.MaskMoveFrom, Cookie: 9, Path: "/data/old", At: base}); ok {
		t.Fatal("move-from half must not be dispatched on its own")
	}
	if _, ok := d.Observe(impl.WatchEvent{Wd: 3, Mask: impl.MaskMoveTo, Cookie: 9, Path: "/data/new", At: base}); ok {
		t.Fatal("move-to half must not be dispatched on its own")
	}
	if err := d.PairRename(9, "/data/old", "/data/new", base.Add(time.Second)); err != nil {
		t.Fatalf("pair rename: %v", err)
	}
	renames := d.Renames()
	if len(renames) != 1 {
		t.Fatalf("want one paired rename, got %+v", renames)
	}
	got := renames[0]
	if got.Kind != impl.KindMoved || got.Path != "/data/new" || got.From != "/data/old" || got.Wd != 3 || got.Count != 1 {
		t.Fatalf("unexpected paired emit %+v", got)
	}
	if st := d.Stats(); st.Emitted != 0 || st.Coalesced != 1 {
		t.Fatalf("unexpected stats %+v", st)
	}
}

func TestPairRenameRejectsUnknownCookie(t *testing.T) {
	d := impl.NewDeduper(d2Config())
	if err := d.PairRename(42, "/data/old", "/data/new", d2Base()); !errors.Is(err, impl.ErrPairUnknown) {
		t.Fatalf("want ErrPairUnknown, got %v", err)
	}
}

func TestPairRenameRejectsMismatchAndOutOfOrder(t *testing.T) {
	d := impl.NewDeduper(d2Config())
	base := d2Base()
	d.Observe(impl.WatchEvent{Wd: 3, Mask: impl.MaskMoveFrom, Cookie: 9, Path: "/data/old", At: base})
	d.Observe(impl.WatchEvent{Wd: 3, Mask: impl.MaskMoveTo, Cookie: 9, Path: "/data/new", At: base.Add(time.Second)})
	if err := d.PairRename(9, "/data/old", "/data/other", base.Add(2*time.Second)); !errors.Is(err, impl.ErrPairMismatch) {
		t.Fatalf("want ErrPairMismatch, got %v", err)
	}
	if err := d.PairRename(9, "/data/old", "/data/new", base.Add(-time.Second)); !errors.Is(err, impl.ErrPairOutOfOrder) {
		t.Fatalf("want ErrPairOutOfOrder, got %v", err)
	}
	if err := d.PairRename(9, "/data/old", "/data/new", base.Add(2*time.Second)); err != nil {
		t.Fatalf("pair rename after rejected attempts: %v", err)
	}
}

func TestPairRenameRetiresCookie(t *testing.T) {
	d := impl.NewDeduper(d2Config())
	base := d2Base()
	d.Observe(impl.WatchEvent{Wd: 3, Mask: impl.MaskMoveFrom, Cookie: 9, Path: "/data/old", At: base})
	d.Observe(impl.WatchEvent{Wd: 3, Mask: impl.MaskMoveTo, Cookie: 9, Path: "/data/new", At: base})
	if err := d.PairRename(9, "/data/old", "/data/new", base.Add(time.Second)); err != nil {
		t.Fatalf("pair rename: %v", err)
	}
	if err := d.PairRename(9, "/data/old", "/data/new", base.Add(2*time.Second)); !errors.Is(err, impl.ErrCookieRetired) {
		t.Fatalf("want ErrCookieRetired, got %v", err)
	}
}

func TestSweepExpiredDowngradesUnpairedMove(t *testing.T) {
	d := impl.NewDeduper(d2Config())
	base := d2Base()
	d.Observe(impl.WatchEvent{Wd: 4, Mask: impl.MaskMoveFrom, Cookie: 5, Path: "/data/old", At: base})
	d.Observe(impl.WatchEvent{Wd: 4, Mask: impl.MaskMoveTo, Cookie: 6, Path: "/data/new", At: base})
	orphans := d.SweepExpired(base.Add(6 * time.Second))
	if len(orphans) != 2 {
		t.Fatalf("want 2 orphans, got %+v", orphans)
	}
	from, ok := d2find(orphans, "/data/old")
	if !ok || from.Kind != impl.KindDelete || from.Cookie != 5 {
		t.Fatalf("want /data/old downgraded to delete, got %+v", from)
	}
	to, ok := d2find(orphans, "/data/new")
	if !ok || to.Kind != impl.KindCreate || to.Cookie != 6 {
		t.Fatalf("want /data/new downgraded to create, got %+v", to)
	}
	if again := d.SweepExpired(base.Add(7 * time.Second)); len(again) != 0 {
		t.Fatalf("orphans swept twice: %+v", again)
	}
}

func TestWatchesListsRegisteredWatches(t *testing.T) {
	d := impl.NewDeduper(d2Config())
	base := d2Base()
	d.Observe(impl.WatchEvent{Wd: 7, Mask: impl.MaskCreate, Path: "/data/g", At: base})
	d.Observe(impl.WatchEvent{Wd: 2, Mask: impl.MaskCreate, Path: "/data/b", At: base})
	watches := d.Watches()
	if len(watches) != 2 || watches[0] != 2 || watches[1] != 7 {
		t.Fatalf("want watches [2 7], got %v", watches)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	d := impl.NewDeduper(d2Config())
	base := d2Base()
	d.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskCreate, Path: "/data/a", At: base})
	d.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskCreate, Path: "/data/a", At: base.Add(time.Second)})
	d.Observe(impl.WatchEvent{Wd: 3, Mask: impl.MaskMoveFrom, Cookie: 9, Path: "/data/old", At: base})
	d.Observe(impl.WatchEvent{Wd: 3, Mask: impl.MaskMoveTo, Cookie: 9, Path: "/data/new", At: base})
	if err := d.PairRename(9, "/data/old", "/data/new", base.Add(time.Second)); err != nil {
		t.Fatalf("pair rename: %v", err)
	}
	state := d.Snapshot()
	fresh := impl.NewDeduper(d2Config())
	if err := fresh.Restore(state); err != nil {
		t.Fatalf("restore: %v", err)
	}
	watches := fresh.Watches()
	if len(watches) != 2 || watches[0] != 1 || watches[1] != 3 {
		t.Fatalf("want watches [1 3] after restore, got %v", watches)
	}
	if st := fresh.Stats(); st.Suppressed != 1 || st.Coalesced != 1 {
		t.Fatalf("counters not restored: %+v", st)
	}
	if renames := fresh.Renames(); len(renames) != 1 || renames[0].Path != "/data/new" {
		t.Fatalf("renames not restored: %+v", renames)
	}
	if _, ok := fresh.Observe(impl.WatchEvent{Wd: 1, Mask: impl.MaskCreate, Path: "/data/a", At: base.Add(2 * time.Second)}); ok {
		t.Fatal("restored window did not suppress the duplicate")
	}
	if st := fresh.Stats(); st.Suppressed != 2 {
		t.Fatalf("want suppressed 2 after restore, got %+v", st)
	}
}

func TestRestoreRejectsInvalidState(t *testing.T) {
	d := impl.NewDeduper(d2Config())
	if err := d.Restore(impl.State{Stats: impl.Stats{Observed: -1}}); !errors.Is(err, impl.ErrStateInvalid) {
		t.Fatalf("want ErrStateInvalid for negative counters, got %v", err)
	}
	bad := impl.State{Windows: map[int][]impl.WindowEntry{1: {{Path: "/data/a", Kind: "bogus"}}}}
	if err := d.Restore(bad); !errors.Is(err, impl.ErrStateInvalid) {
		t.Fatalf("want ErrStateInvalid for unknown kind, got %v", err)
	}
}

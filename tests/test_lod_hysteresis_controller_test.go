package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch53-go-game-b-05"
)

func newController() *impl.LodHysteresisController {
	return impl.NewController(
		[]float32{0.6, 0.3},
		impl.LodLimits{UpRatio: 0.1, DownRatio: 0.05, MaxPerLevel: 4},
	)
}

func TestUpdateRejectsBadConfig(t *testing.T) {
	badLevels := impl.NewController([]float32{0.3, 0.6}, impl.LodLimits{UpRatio: 0.1, DownRatio: 0.05, MaxPerLevel: 4})
	if _, err := badLevels.Update(1, 0.5); !errors.Is(err, impl.ErrInvalidLevels) {
		t.Fatalf("increasing levels err = %v, want ErrInvalidLevels", err)
	}
	badLimits := impl.NewController([]float32{0.6}, impl.LodLimits{UpRatio: 0.1, DownRatio: 0.2, MaxPerLevel: 4})
	if _, err := badLimits.Update(1, 0.5); !errors.Is(err, impl.ErrInvalidLimits) {
		t.Fatalf("down ratio above up ratio err = %v, want ErrInvalidLimits", err)
	}
}

func TestUpdateRejectsBadCoverage(t *testing.T) {
	c := newController()
	for _, coverage := range []float32{-0.1, 1.5, float32(math.NaN())} {
		if _, err := c.Update(1, coverage); !errors.Is(err, impl.ErrInvalidCoverage) {
			t.Fatalf("coverage %v err = %v, want ErrInvalidCoverage", coverage, err)
		}
	}
	if _, err := c.Update(0, 0.5); !errors.Is(err, impl.ErrInvalidObject) {
		t.Fatalf("zero object id err = %v, want ErrInvalidObject", err)
	}
}

func TestUpdateFirstEvaluationPicksLevel(t *testing.T) {
	c := newController()
	cases := []struct {
		obj      uint32
		coverage float32
		want     int
	}{{1, 0.7, 0}, {2, 0.4, 1}, {3, 0.1, 2}}
	for _, tc := range cases {
		slot, err := c.Update(tc.obj, tc.coverage)
		if err != nil {
			t.Fatalf("update %d: %v", tc.obj, err)
		}
		if slot.Level != tc.want || slot.Target != tc.want || slot.Pending {
			t.Fatalf("update %d slot = %+v, want level %d target %d not pending", tc.obj, slot, tc.want, tc.want)
		}
	}
}

func TestUpgradeNeedsHysteresisHeadroom(t *testing.T) {
	c := newController()
	if _, err := c.Update(1, 0.4); err != nil {
		t.Fatalf("initial update: %v", err)
	}
	slot, err := c.Update(1, 0.62)
	if err != nil {
		t.Fatalf("update inside band: %v", err)
	}
	if slot.Level != 1 {
		t.Fatalf("inside band level = %d, want 1", slot.Level)
	}
	if got := c.Stats().Held; got != 1 {
		t.Fatalf("held counter = %d, want 1", got)
	}
	slot, err = c.Update(1, 0.7)
	if err != nil {
		t.Fatalf("update beyond band: %v", err)
	}
	if slot.Level != 0 {
		t.Fatalf("beyond band level = %d, want 0", slot.Level)
	}
	if got := c.Stats().Switches; got != 1 {
		t.Fatalf("switch counter = %d, want 1", got)
	}
}

func TestDowngradeNeedsHysteresisHeadroom(t *testing.T) {
	c := newController()
	if _, err := c.Update(1, 0.7); err != nil {
		t.Fatalf("initial update: %v", err)
	}
	slot, err := c.Update(1, 0.58)
	if err != nil {
		t.Fatalf("update inside band: %v", err)
	}
	if slot.Level != 0 {
		t.Fatalf("inside band level = %d, want 0", slot.Level)
	}
	if got := c.Stats().Held; got != 1 {
		t.Fatalf("held counter = %d, want 1", got)
	}
	slot, err = c.Update(1, 0.5)
	if err != nil {
		t.Fatalf("update beyond band: %v", err)
	}
	if slot.Level != 1 {
		t.Fatalf("beyond band level = %d, want 1", slot.Level)
	}
}

func TestQuotaRejectsUpgrade(t *testing.T) {
	c := impl.NewController(
		[]float32{0.6, 0.3},
		impl.LodLimits{UpRatio: 0.1, DownRatio: 0.05, MaxPerLevel: 1},
	)
	if _, err := c.Update(1, 0.7); err != nil {
		t.Fatalf("object 1 update: %v", err)
	}
	if _, err := c.Update(2, 0.4); err != nil {
		t.Fatalf("object 2 update: %v", err)
	}
	slot, err := c.Update(2, 0.9)
	if err != nil {
		t.Fatalf("upgrade attempt: %v", err)
	}
	if slot.Level != 1 || slot.Target != 1 || slot.Pending {
		t.Fatalf("rejected upgrade slot = %+v, want level 1 target 1", slot)
	}
	if got := c.Stats().Rejected; got != 1 {
		t.Fatalf("rejected counter = %d, want 1", got)
	}
}

func TestLevelFullWhenNoFallback(t *testing.T) {
	c := impl.NewController(
		[]float32{0.6},
		impl.LodLimits{UpRatio: 0.1, DownRatio: 0.05, MaxPerLevel: 1},
	)
	if _, err := c.Update(1, 0.7); err != nil {
		t.Fatalf("object 1: %v", err)
	}
	if _, err := c.Update(2, 0.7); err != nil {
		t.Fatalf("object 2: %v", err)
	}
	if _, err := c.Update(3, 0.7); !errors.Is(err, impl.ErrLevelFull) {
		t.Fatalf("object 3 err = %v, want ErrLevelFull", err)
	}
}

func TestPendingKeepsOldLevel(t *testing.T) {
	c := newController()
	if _, err := c.Update(1, 0.4); err != nil {
		t.Fatalf("initial update: %v", err)
	}
	if err := c.SetReady(0, false); err != nil {
		t.Fatalf("set level 0 not ready: %v", err)
	}
	slot, err := c.Update(1, 0.9)
	if err != nil {
		t.Fatalf("update toward unready level: %v", err)
	}
	if slot.Level != 1 || slot.Target != 0 || !slot.Pending {
		t.Fatalf("slot = %+v, want level 1 target 0 pending", slot)
	}
	pending := c.Pending()
	if len(pending) != 1 || pending[0].Object != 1 || pending[0].Target != 0 {
		t.Fatalf("pending = %+v, want one slot for object 1 target 0", pending)
	}
	if got := c.Stats().Pending; got != 1 {
		t.Fatalf("pending counter = %d, want 1", got)
	}
}

func TestPendingMergesRepeatedRequests(t *testing.T) {
	c := newController()
	if _, err := c.Update(1, 0.4); err != nil {
		t.Fatalf("initial update: %v", err)
	}
	if err := c.SetReady(0, false); err != nil {
		t.Fatalf("set level 0 not ready: %v", err)
	}
	if _, err := c.Update(1, 0.9); err != nil {
		t.Fatalf("first pending update: %v", err)
	}
	if _, err := c.Update(1, 0.95); err != nil {
		t.Fatalf("second pending update: %v", err)
	}
	if got := c.Pending(); len(got) != 1 {
		t.Fatalf("pending len = %d, want 1", len(got))
	}
	if got := c.Stats().Pending; got != 1 {
		t.Fatalf("pending counter = %d, want 1", got)
	}
}

func TestCommitAppliesPending(t *testing.T) {
	c := newController()
	if _, err := c.Update(1, 0.4); err != nil {
		t.Fatalf("initial update: %v", err)
	}
	if err := c.SetReady(0, false); err != nil {
		t.Fatalf("set not ready: %v", err)
	}
	if _, err := c.Update(1, 0.9); err != nil {
		t.Fatalf("pending update: %v", err)
	}
	if err := c.SetReady(0, true); err != nil {
		t.Fatalf("set ready: %v", err)
	}
	if err := c.Commit(1, 0); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if got, ok := c.Level(1); !ok || got != 0 {
		t.Fatalf("level after commit = %d ok=%v, want 0", got, ok)
	}
	if got := c.Pending(); len(got) != 0 {
		t.Fatalf("pending after commit = %+v, want empty", got)
	}
	if got := c.Stats().Committed; got != 1 {
		t.Fatalf("committed counter = %d, want 1", got)
	}
	if err := c.Commit(1, 0); !errors.Is(err, impl.ErrNoPending) {
		t.Fatalf("second commit err = %v, want ErrNoPending", err)
	}
}

func TestCommitRejectsMismatch(t *testing.T) {
	c := newController()
	if _, err := c.Update(1, 0.4); err != nil {
		t.Fatalf("initial update: %v", err)
	}
	if err := c.Commit(1, 0); !errors.Is(err, impl.ErrNoPending) {
		t.Fatalf("commit without pending err = %v, want ErrNoPending", err)
	}
	if err := c.SetReady(0, false); err != nil {
		t.Fatalf("set not ready: %v", err)
	}
	if _, err := c.Update(1, 0.9); err != nil {
		t.Fatalf("pending update: %v", err)
	}
	if err := c.SetReady(0, true); err != nil {
		t.Fatalf("set ready: %v", err)
	}
	if err := c.Commit(1, 1); !errors.Is(err, impl.ErrLevelMismatch) {
		t.Fatalf("commit wrong level err = %v, want ErrLevelMismatch", err)
	}
}

func TestCancelClearsPending(t *testing.T) {
	c := newController()
	if _, err := c.Update(1, 0.4); err != nil {
		t.Fatalf("initial update: %v", err)
	}
	if err := c.SetReady(0, false); err != nil {
		t.Fatalf("set not ready: %v", err)
	}
	if _, err := c.Update(1, 0.9); err != nil {
		t.Fatalf("pending update: %v", err)
	}
	if err := c.Cancel(1); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if got := c.Pending(); len(got) != 0 {
		t.Fatalf("pending after cancel = %+v, want empty", got)
	}
	if got, ok := c.Level(1); !ok || got != 1 {
		t.Fatalf("level after cancel = %d ok=%v, want 1", got, ok)
	}
	if got := c.Stats().Canceled; got != 1 {
		t.Fatalf("canceled counter = %d, want 1", got)
	}
	if err := c.Cancel(1); !errors.Is(err, impl.ErrNoPending) {
		t.Fatalf("second cancel err = %v, want ErrNoPending", err)
	}
}

func TestCommitPendingStableOrder(t *testing.T) {
	c := impl.NewController(
		[]float32{0.6, 0.3},
		impl.LodLimits{UpRatio: 0.1, DownRatio: 0.05, MaxPerLevel: 2},
	)
	for _, id := range []uint32{1, 2, 3} {
		if _, err := c.Update(id, 0.4); err != nil {
			t.Fatalf("update %d: %v", id, err)
		}
	}
	if _, err := c.Update(3, 0.7); err != nil {
		t.Fatalf("promote object 3: %v", err)
	}
	if err := c.SetReady(0, false); err != nil {
		t.Fatalf("set not ready: %v", err)
	}
	for _, id := range []uint32{2, 1} {
		if _, err := c.Update(id, 0.9); err != nil {
			t.Fatalf("pending update %d: %v", id, err)
		}
	}
	if err := c.SetReady(0, true); err != nil {
		t.Fatalf("set ready: %v", err)
	}
	applied, err := c.CommitPending()
	if err != nil {
		t.Fatalf("commit pending: %v", err)
	}
	if len(applied) != 1 || applied[0].Object != 1 {
		t.Fatalf("applied = %+v, want single slot for object 1", applied)
	}
	remaining := c.Pending()
	if len(remaining) != 1 || remaining[0].Object != 2 {
		t.Fatalf("remaining pending = %+v, want object 2", remaining)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	src := newController()
	if _, err := src.Update(1, 0.4); err != nil {
		t.Fatalf("update: %v", err)
	}
	if err := src.SetReady(0, false); err != nil {
		t.Fatalf("set not ready: %v", err)
	}
	if _, err := src.Update(1, 0.9); err != nil {
		t.Fatalf("pending update: %v", err)
	}
	snap := src.Snapshot()

	dst := newController()
	if err := dst.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got, ok := dst.Level(1); !ok || got != 1 {
		t.Fatalf("restored level = %d ok=%v, want 1", got, ok)
	}
	pending := dst.Pending()
	if len(pending) != 1 || pending[0].Object != 1 || pending[0].Target != 0 {
		t.Fatalf("restored pending = %+v, want object 1 target 0", pending)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	c := newController()
	badLevels := impl.LodSnapshot{Levels: []float32{0.3, 0.6}, States: map[uint32]impl.LodState{}}
	if err := c.Restore(badLevels); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("non decreasing levels err = %v, want ErrInvalidSnapshot", err)
	}
	badState := impl.LodSnapshot{
		Levels: []float32{0.6},
		States: map[uint32]impl.LodState{3: {Level: 9}},
	}
	if err := c.Restore(badState); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("out of range level err = %v, want ErrInvalidSnapshot", err)
	}
}

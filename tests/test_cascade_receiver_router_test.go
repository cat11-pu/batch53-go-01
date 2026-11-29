package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-b-03"
)

func limits(cap int) impl.CascadeLimits {
	return impl.CascadeLimits{MaxCascades: 4, PerCascadeCap: cap, Hysteresis: 0}
}

func routerWithSplits(t *testing.T, splits []float32, cap int) *impl.CascadeReceiverRouter {
	t.Helper()
	r := impl.NewRouter(limits(cap))
	if err := r.SetSplits(splits); err != nil {
		t.Fatalf("set splits %v: %v", splits, err)
	}
	return r
}

func TestSetSplitsEstablishesCascades(t *testing.T) {
	r := impl.NewRouter(limits(8))
	if err := r.SetSplits([]float32{10, 20}); err != nil {
		t.Fatalf("set splits: %v", err)
	}
	if got := r.CascadeCount(); got != 3 {
		t.Fatalf("cascade count = %d, want 3", got)
	}
}

func TestSetSplitsRejectsNonIncreasing(t *testing.T) {
	cases := [][]float32{
		nil,
		{0},
		{10, 10},
		{20, 10},
	}
	for _, splits := range cases {
		r := impl.NewRouter(limits(8))
		if err := r.SetSplits(splits); !errors.Is(err, impl.ErrInvalidSplits) {
			t.Fatalf("set splits %v err = %v, want ErrInvalidSplits", splits, err)
		}
	}
}

func TestSetSplitsRejectsTooMany(t *testing.T) {
	r := impl.NewRouter(impl.CascadeLimits{MaxCascades: 2, PerCascadeCap: 4, Hysteresis: 0})
	if err := r.SetSplits([]float32{5, 10}); !errors.Is(err, impl.ErrInvalidSplits) {
		t.Fatalf("set splits with 3 cascades err = %v, want ErrInvalidSplits", err)
	}
}

func TestBeginFrameRejectsBadView(t *testing.T) {
	r := routerWithSplits(t, []float32{10}, 8)
	if err := r.BeginFrame(impl.ViewDesc{FarPlane: 0, Frame: 1}); !errors.Is(err, impl.ErrInvalidView) {
		t.Fatalf("frame with zero far plane err = %v, want ErrInvalidView", err)
	}
	fresh := impl.NewRouter(limits(8))
	if err := fresh.BeginFrame(impl.ViewDesc{FarPlane: 100, Frame: 1}); !errors.Is(err, impl.ErrNoSplits) {
		t.Fatalf("frame without splits err = %v, want ErrNoSplits", err)
	}
}

func TestAssignRequiresFrame(t *testing.T) {
	r := routerWithSplits(t, []float32{10}, 8)
	if _, err := r.Assign(1, impl.Sphere{CenterZ: 5}); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("assign before frame err = %v, want ErrNoFrame", err)
	}
}

func TestAssignRejectsBadBounds(t *testing.T) {
	r := routerWithSplits(t, []float32{10}, 8)
	if err := r.BeginFrame(impl.ViewDesc{FarPlane: 100, Frame: 1}); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if _, err := r.Assign(1, impl.Sphere{CenterZ: 5, Radius: -1}); !errors.Is(err, impl.ErrInvalidBounds) {
		t.Fatalf("negative radius err = %v, want ErrInvalidBounds", err)
	}
	if _, err := r.Assign(0, impl.Sphere{CenterZ: 5}); !errors.Is(err, impl.ErrInvalidObject) {
		t.Fatalf("zero object id err = %v, want ErrInvalidObject", err)
	}
}

func TestAssignPicksCascadeByNearDepth(t *testing.T) {
	r := routerWithSplits(t, []float32{10, 20}, 8)
	if err := r.BeginFrame(impl.ViewDesc{FarPlane: 100, Frame: 1}); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	want := map[uint32]int{1: 0, 2: 1, 3: 2}
	depths := map[uint32]float32{1: 5, 2: 15, 3: 25}
	for id, depth := range depths {
		pick, err := r.Assign(id, impl.Sphere{CenterZ: depth, Radius: 0.5})
		if err != nil {
			t.Fatalf("assign %d: %v", id, err)
		}
		if pick.Cascade != want[id] {
			t.Fatalf("object %d cascade = %d, want %d", id, pick.Cascade, want[id])
		}
	}
}

func TestAssignComputesWeight(t *testing.T) {
	r := routerWithSplits(t, []float32{10, 20, 40}, 8)
	if err := r.BeginFrame(impl.ViewDesc{FarPlane: 100, Frame: 1}); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	pick, err := r.Assign(4, impl.Sphere{CenterZ: 15})
	if err != nil {
		t.Fatalf("assign: %v", err)
	}
	if pick.Cascade != 1 {
		t.Fatalf("cascade = %d, want 1", pick.Cascade)
	}
	if pick.Weight < 0.49 || pick.Weight > 0.51 {
		t.Fatalf("weight = %v, want 0.5", pick.Weight)
	}
}

func TestHysteresisKeepsPreviousCascade(t *testing.T) {
	r := impl.NewRouter(impl.CascadeLimits{MaxCascades: 4, PerCascadeCap: 8, Hysteresis: 0.2})
	if err := r.SetSplits([]float32{10, 20}); err != nil {
		t.Fatalf("set splits: %v", err)
	}
	if err := r.BeginFrame(impl.ViewDesc{FarPlane: 100, Frame: 1}); err != nil {
		t.Fatalf("frame 1: %v", err)
	}
	if pick, err := r.Assign(1, impl.Sphere{CenterZ: 5}); err != nil || pick.Cascade != 0 {
		t.Fatalf("frame 1 pick = %+v err = %v, want cascade 0", pick, err)
	}
	if err := r.BeginFrame(impl.ViewDesc{FarPlane: 100, Frame: 2}); err != nil {
		t.Fatalf("frame 2: %v", err)
	}
	pick, err := r.Assign(1, impl.Sphere{CenterZ: 11.5})
	if err != nil {
		t.Fatalf("frame 2 assign: %v", err)
	}
	if pick.Cascade != 0 {
		t.Fatalf("inside hysteresis band cascade = %d, want 0", pick.Cascade)
	}
	if got := r.Stats().Switches; got != 0 {
		t.Fatalf("switches inside band = %d, want 0", got)
	}
	pick, err = r.Assign(1, impl.Sphere{CenterZ: 13})
	if err != nil {
		t.Fatalf("frame 2 reassign: %v", err)
	}
	if pick.Cascade != 1 {
		t.Fatalf("beyond hysteresis band cascade = %d, want 1", pick.Cascade)
	}
	if got := r.Stats().Switches; got != 1 {
		t.Fatalf("switches after leaving band = %d, want 1", got)
	}
}

func TestCascadeCapDegradesToCoarser(t *testing.T) {
	r := impl.NewRouter(impl.CascadeLimits{MaxCascades: 2, PerCascadeCap: 1, Hysteresis: 0})
	if err := r.SetSplits([]float32{10}); err != nil {
		t.Fatalf("set splits: %v", err)
	}
	if err := r.BeginFrame(impl.ViewDesc{FarPlane: 100, Frame: 1}); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if _, err := r.Assign(1, impl.Sphere{CenterZ: 5}); err != nil {
		t.Fatalf("first assign: %v", err)
	}
	pick, err := r.Assign(2, impl.Sphere{CenterZ: 6})
	if err != nil {
		t.Fatalf("second assign: %v", err)
	}
	if pick.Cascade != 1 || !pick.Degraded {
		t.Fatalf("degraded pick = %+v, want cascade 1 degraded", pick)
	}
	if got := r.Stats().Degraded; got != 1 {
		t.Fatalf("degraded counter = %d, want 1", got)
	}
}

func TestCascadeFullWhenAllFull(t *testing.T) {
	r := impl.NewRouter(impl.CascadeLimits{MaxCascades: 2, PerCascadeCap: 1, Hysteresis: 0})
	if err := r.SetSplits([]float32{10}); err != nil {
		t.Fatalf("set splits: %v", err)
	}
	if err := r.BeginFrame(impl.ViewDesc{FarPlane: 100, Frame: 1}); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	for _, id := range []uint32{1, 2} {
		if _, err := r.Assign(id, impl.Sphere{CenterZ: 5}); err != nil {
			t.Fatalf("assign %d: %v", id, err)
		}
	}
	if _, err := r.Assign(3, impl.Sphere{CenterZ: 5}); !errors.Is(err, impl.ErrCascadeFull) {
		t.Fatalf("third assign err = %v, want ErrCascadeFull", err)
	}
	if got := r.Stats().Full; got != 1 {
		t.Fatalf("full counter = %d, want 1", got)
	}
}

func TestPicksAreSortedAndExclusive(t *testing.T) {
	r := routerWithSplits(t, []float32{10, 20}, 8)
	if err := r.BeginFrame(impl.ViewDesc{FarPlane: 100, Frame: 1}); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	for _, id := range []uint32{9, 2, 5} {
		if _, err := r.Assign(id, impl.Sphere{CenterZ: 5}); err != nil {
			t.Fatalf("assign %d: %v", id, err)
		}
	}
	if got := r.Picks(0); len(got) != 3 || got[0] != 2 || got[1] != 5 || got[2] != 9 {
		t.Fatalf("cascade 0 picks = %v, want [2 5 9]", got)
	}
	if _, err := r.Assign(2, impl.Sphere{CenterZ: 15}); err != nil {
		t.Fatalf("reassign object 2: %v", err)
	}
	if got := r.Picks(0); len(got) != 2 || got[0] != 5 || got[1] != 9 {
		t.Fatalf("cascade 0 picks after move = %v, want [5 9]", got)
	}
	if got := r.Picks(1); len(got) != 1 || got[0] != 2 {
		t.Fatalf("cascade 1 picks = %v, want [2]", got)
	}
	if got := r.Stats().Assigned; got != 3 {
		t.Fatalf("assigned counter = %d, want 3", got)
	}
	if got := r.Picks(7); len(got) != 0 {
		t.Fatalf("out of range picks = %v, want empty", got)
	}
}

func TestPickReturnsLastAssignment(t *testing.T) {
	r := routerWithSplits(t, []float32{10}, 8)
	if err := r.BeginFrame(impl.ViewDesc{FarPlane: 100, Frame: 1}); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if _, err := r.Assign(4, impl.Sphere{CenterZ: 15}); err != nil {
		t.Fatalf("assign: %v", err)
	}
	pick, ok := r.Pick(4)
	if !ok {
		t.Fatalf("pick(4) not found")
	}
	if pick.Object != 4 || pick.Cascade != 1 {
		t.Fatalf("pick(4) = %+v, want object 4 cascade 1", pick)
	}
	if _, ok := r.Pick(77); ok {
		t.Fatalf("pick(77) reported found")
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	r := routerWithSplits(t, []float32{10, 20}, 8)
	if err := r.BeginFrame(impl.ViewDesc{FarPlane: 100, Frame: 9}); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	for id, depth := range map[uint32]float32{3: 5, 4: 15, 8: 25} {
		if _, err := r.Assign(id, impl.Sphere{CenterZ: depth}); err != nil {
			t.Fatalf("assign %d: %v", id, err)
		}
	}
	snap := r.Snapshot()

	other := impl.NewRouter(limits(8))
	if err := other.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := other.CascadeCount(); got != 3 {
		t.Fatalf("restored cascade count = %d, want 3", got)
	}
	if got := other.Picks(1); len(got) != 1 || got[0] != 4 {
		t.Fatalf("restored cascade 1 picks = %v, want [4]", got)
	}
	pick, ok := other.Pick(8)
	if !ok || pick.Cascade != 2 {
		t.Fatalf("restored pick(8) = %+v ok=%v, want cascade 2", pick, ok)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	r := impl.NewRouter(limits(8))
	badSplits := impl.RouterSnapshot{Frame: 1, Splits: []float32{20, 10}, Picks: map[uint32]impl.CascadePick{}}
	if err := r.Restore(badSplits); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("non increasing splits err = %v, want ErrInvalidSnapshot", err)
	}
	badCascade := impl.RouterSnapshot{
		Frame:  1,
		Splits: []float32{10},
		Picks:  map[uint32]impl.CascadePick{3: {Object: 3, Cascade: 5}},
	}
	if err := r.Restore(badCascade); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("out of range cascade err = %v, want ErrInvalidSnapshot", err)
	}
}

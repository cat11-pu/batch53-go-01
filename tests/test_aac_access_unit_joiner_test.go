package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch53-go-game-c-05"
)

func newTestJoiner(t *testing.T, maxAUBytes, maxPending int) *impl.AccessUnit {
	t.Helper()
	j, err := impl.NewAccessUnit(impl.JoinerConfig{MaxAUBytes: maxAUBytes, MaxPending: maxPending, FragmentTimeout: 20 * time.Millisecond})
	if err != nil {
		t.Fatalf("new joiner: %v", err)
	}
	return j
}

func frag(index uint32, offset int, data string) impl.Fragment {
	return impl.Fragment{AUIndex: index, Offset: offset, Size: len(data), Data: []byte(data)}
}

func TestNewAccessUnitRejectsZeroLimits(t *testing.T) {
	_, err := impl.NewAccessUnit(impl.JoinerConfig{MaxAUBytes: 0, MaxPending: 4, FragmentTimeout: time.Second})
	if !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("want ErrInvalidConfig, got %v", err)
	}
}

func TestPushFragmentRejectsNegativeOffset(t *testing.T) {
	j := newTestJoiner(t, 64, 4)
	if err := j.PushFragment(impl.Fragment{AUIndex: 0, Offset: -1, Size: 4, Data: []byte("abcd")}); !errors.Is(err, impl.ErrInvalidFragment) {
		t.Fatalf("want ErrInvalidFragment, got %v", err)
	}
}

func TestPushFragmentRejectsDataSizeMismatch(t *testing.T) {
	j := newTestJoiner(t, 64, 4)
	if err := j.PushFragment(impl.Fragment{AUIndex: 0, Offset: 0, Size: 4, Data: []byte("abc")}); !errors.Is(err, impl.ErrInvalidFragment) {
		t.Fatalf("want ErrInvalidFragment, got %v", err)
	}
}

func TestAssembleOutOfOrderFragments(t *testing.T) {
	j := newTestJoiner(t, 64, 4)
	if err := j.PushFragment(frag(0, 4, "efgh")); err != nil {
		t.Fatalf("push tail: %v", err)
	}
	if err := j.PushFragment(frag(0, 0, "abcd")); err != nil {
		t.Fatalf("push head: %v", err)
	}
	au, ok := j.NextAU()
	if !ok {
		t.Fatalf("complete unit not emitted")
	}
	if au.Index != 0 {
		t.Fatalf("want index 0, got %d", au.Index)
	}
	if string(au.Data) != "abcdefgh" {
		t.Fatalf("want assembled payload, got %q", string(au.Data))
	}
	if au.Fragments != 2 {
		t.Fatalf("want 2 fragments, got %d", au.Fragments)
	}
}

func TestIncompleteCoverageNotEmitted(t *testing.T) {
	j := newTestJoiner(t, 64, 4)
	if err := j.PushFragment(frag(0, 0, "abcd")); err != nil {
		t.Fatalf("push head: %v", err)
	}
	if _, ok := j.NextAU(); ok {
		t.Fatalf("incomplete unit must not be emitted")
	}
	if got := j.Pending(); got != 1 {
		t.Fatalf("want 1 pending unit, got %d", got)
	}
}

func TestDuplicateIdenticalFragmentAcceptedOnce(t *testing.T) {
	j := newTestJoiner(t, 64, 4)
	if err := j.PushFragment(frag(0, 0, "abcd")); err != nil {
		t.Fatalf("push head: %v", err)
	}
	if err := j.PushFragment(frag(0, 0, "abcd")); err != nil {
		t.Fatalf("duplicate head rejected: %v", err)
	}
	if err := j.PushFragment(frag(0, 4, "efgh")); err != nil {
		t.Fatalf("push tail: %v", err)
	}
	au, ok := j.NextAU()
	if !ok {
		t.Fatalf("complete unit not emitted")
	}
	if au.Fragments != 2 {
		t.Fatalf("duplicate must not be counted twice, got %d fragments", au.Fragments)
	}
	if string(au.Data) != "abcdefgh" {
		t.Fatalf("want assembled payload, got %q", string(au.Data))
	}
}

func TestOverlappingDifferentBytesRejected(t *testing.T) {
	j := newTestJoiner(t, 64, 4)
	if err := j.PushFragment(frag(0, 0, "abcd")); err != nil {
		t.Fatalf("push head: %v", err)
	}
	if err := j.PushFragment(frag(0, 2, "ZZZZZ")); !errors.Is(err, impl.ErrFragmentConflict) {
		t.Fatalf("want ErrFragmentConflict, got %v", err)
	}
}

func TestAUSizeExceeded(t *testing.T) {
	j := newTestJoiner(t, 8, 4)
	if err := j.PushFragment(frag(0, 8, "abcd")); !errors.Is(err, impl.ErrAUSizeExceeded) {
		t.Fatalf("want ErrAUSizeExceeded, got %v", err)
	}
}

func TestTooManyPendingAUs(t *testing.T) {
	j := newTestJoiner(t, 64, 2)
	if err := j.PushFragment(frag(0, 0, "aaaa")); err != nil {
		t.Fatalf("push unit 0: %v", err)
	}
	if err := j.PushFragment(frag(1, 0, "bbbb")); err != nil {
		t.Fatalf("push unit 1: %v", err)
	}
	if err := j.PushFragment(frag(2, 0, "cccc")); !errors.Is(err, impl.ErrTooManyPending) {
		t.Fatalf("want ErrTooManyPending, got %v", err)
	}
}

func TestTickDropsSuspendedAUs(t *testing.T) {
	j := newTestJoiner(t, 64, 4)
	if err := j.SetFragmentTimeout(20 * time.Millisecond); err != nil {
		t.Fatalf("set timeout: %v", err)
	}
	if err := j.PushFragment(frag(0, 0, "abcd")); err != nil {
		t.Fatalf("push partial: %v", err)
	}
	if dropped := j.Tick(time.Now().Add(time.Second)); dropped != 1 {
		t.Fatalf("want 1 dropped unit, got %d", dropped)
	}
	if got := j.Pending(); got != 0 {
		t.Fatalf("want empty pending set, got %d", got)
	}
	if err := j.PushFragment(frag(1, 0, "wxyz")); err != nil {
		t.Fatalf("push next unit: %v", err)
	}
	au, ok := j.NextAU()
	if !ok {
		t.Fatalf("next unit not emitted after drop")
	}
	if au.Index != 1 {
		t.Fatalf("want index 1 after drop, got %d", au.Index)
	}
}

func TestDropUntilAdvances(t *testing.T) {
	j := newTestJoiner(t, 64, 8)
	for i := uint32(0); i < 3; i++ {
		if err := j.PushFragment(frag(i, 0, "data")); err != nil {
			t.Fatalf("push unit %d: %v", i, err)
		}
	}
	if dropped := j.DropUntil(3); dropped != 3 {
		t.Fatalf("want 3 dropped units, got %d", dropped)
	}
	if got := j.Pending(); got != 0 {
		t.Fatalf("want empty pending set, got %d", got)
	}
	if err := j.PushFragment(frag(3, 0, "next")); err != nil {
		t.Fatalf("push unit 3: %v", err)
	}
	au, ok := j.NextAU()
	if !ok {
		t.Fatalf("unit 3 not emitted")
	}
	if au.Index != 3 {
		t.Fatalf("want index 3, got %d", au.Index)
	}
}

func TestNextAUStrictPlusOne(t *testing.T) {
	j := newTestJoiner(t, 64, 8)
	if err := j.PushFragment(frag(0, 0, "zero")); err != nil {
		t.Fatalf("push unit 0: %v", err)
	}
	if err := j.PushFragment(frag(1, 0, "one!")); err != nil {
		t.Fatalf("push unit 1: %v", err)
	}
	for _, w := range []uint32{0, 1} {
		au, ok := j.NextAU()
		if !ok {
			t.Fatalf("unit %d not emitted", w)
		}
		if au.Index != w {
			t.Fatalf("want index %d, got %d", w, au.Index)
		}
	}
	if _, ok := j.NextAU(); ok {
		t.Fatalf("no further unit expected")
	}
}

func TestSnapshotRestorePending(t *testing.T) {
	src := newTestJoiner(t, 64, 4)
	if err := src.PushFragment(frag(0, 0, "abcd")); err != nil {
		t.Fatalf("push head: %v", err)
	}
	snap := src.Snapshot()
	if len(snap.Pending) != 1 {
		t.Fatalf("want 1 pending unit in snapshot, got %d", len(snap.Pending))
	}
	dst := newTestJoiner(t, 64, 4)
	if err := dst.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := dst.Pending(); got != 1 {
		t.Fatalf("want 1 pending unit after restore, got %d", got)
	}
	if err := dst.PushFragment(frag(0, 4, "efgh")); err != nil {
		t.Fatalf("push tail: %v", err)
	}
	au, ok := dst.NextAU()
	if !ok {
		t.Fatalf("unit not emitted after restore")
	}
	if string(au.Data) != "abcdefgh" {
		t.Fatalf("want assembled payload, got %q", string(au.Data))
	}
}

func TestRestoreRejectsOverLimit(t *testing.T) {
	j := newTestJoiner(t, 64, 2)
	snap := impl.JoinerSnapshot{NextIndex: 0, Pending: map[uint32][]impl.Fragment{}}
	for i := uint32(0); i < 3; i++ {
		snap.Pending[i] = []impl.Fragment{frag(i, 0, "part")}
	}
	if err := j.Restore(snap); !errors.Is(err, impl.ErrTooManyPending) {
		t.Fatalf("want ErrTooManyPending, got %v", err)
	}
}

func TestStatsAssembledAndDropped(t *testing.T) {
	j := newTestJoiner(t, 64, 8)
	if err := j.PushFragment(frag(0, 0, "zero")); err != nil {
		t.Fatalf("push unit 0: %v", err)
	}
	if _, ok := j.NextAU(); !ok {
		t.Fatalf("unit 0 not emitted")
	}
	if dropped := j.DropUntil(2); dropped != 1 {
		t.Fatalf("want 1 skipped unit, got %d", dropped)
	}
	st := j.Stats()
	if st.Assembled != 1 {
		t.Fatalf("want 1 assembled unit, got %d", st.Assembled)
	}
	if st.Dropped != 1 {
		t.Fatalf("want 1 dropped unit, got %d", st.Dropped)
	}
}

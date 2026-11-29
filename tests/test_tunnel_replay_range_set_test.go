package task

import (
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-21"
)

var baseTime = time.Unix(1731000000, 0)

func newWindow(retain uint64, maxIntervals int) *impl.ReplayWindow {
	return impl.NewWindow(impl.WindowLimits{RetainSpan: retain, MaxIntervals: maxIntervals})
}

func closeTo(t *testing.T, got, want float64, label string) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
}

func TestAcceptFirstSequence(t *testing.T) {
	w := newWindow(512, 8)
	ok, err := w.Accept(1000, baseTime)
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if !ok {
		t.Fatalf("the first sequence number must be accepted")
	}
	if !w.Seen(1000) {
		t.Fatalf("1000 must be marked as seen")
	}
	if w.Seen(1001) {
		t.Fatalf("1001 must not be marked as seen")
	}
	if got := w.Top(); got != 1001 {
		t.Fatalf("top = %d, want 1001", got)
	}
	if got := w.IntervalCount(); got != 1 {
		t.Fatalf("interval count = %d, want 1", got)
	}
	closeTo(t, w.Coverage(), 1.0/1001.0, "coverage")
}

func TestAcceptRejectsDuplicate(t *testing.T) {
	w := newWindow(512, 8)
	if ok, err := w.Accept(1000, baseTime); err != nil || !ok {
		t.Fatalf("first accept: ok = %v err = %v", ok, err)
	}
	ok, err := w.Accept(1000, baseTime)
	if err != nil {
		t.Fatalf("duplicate accept must not report an error, got %v", err)
	}
	if ok {
		t.Fatalf("a duplicate sequence number must be rejected")
	}
	if got := w.IntervalCount(); got != 1 {
		t.Fatalf("interval count = %d, want 1", got)
	}
	if got := w.GapBelow(); got != 1000 {
		t.Fatalf("gap below = %d, want 1000", got)
	}
}

func TestAcceptRejectsBelowLowerEdge(t *testing.T) {
	w := newWindow(512, 8)
	if got := w.Advance(999); got != 0 {
		t.Fatalf("advance below the top dropped %d, want 0", got)
	}
	if got := w.LowerEdge(); got != 1000 {
		t.Fatalf("lower edge = %d, want 1000", got)
	}
	if ok, err := w.Accept(1000, baseTime); err != nil || !ok {
		t.Fatalf("accept on the lower edge: ok = %v err = %v", ok, err)
	}
	if got := w.Advance(1000); got != 1 {
		t.Fatalf("advance dropped %d, want 1", got)
	}
	if got := w.LowerEdge(); got != 1001 {
		t.Fatalf("lower edge = %d, want 1001", got)
	}
	ok, err := w.Accept(1000, baseTime)
	if err != nil {
		t.Fatalf("accept below the lower edge must not report an error, got %v", err)
	}
	if ok {
		t.Fatalf("a sequence number below the lower edge must be rejected")
	}
	if w.Seen(1000) {
		t.Fatalf("1000 must be gone after the lower edge moved past it")
	}
}

func TestAcceptKeepsOutOfOrderHoles(t *testing.T) {
	w := newWindow(512, 8)
	if ok, err := w.Accept(1010, baseTime); err != nil || !ok {
		t.Fatalf("accept 1010: ok = %v err = %v", ok, err)
	}
	if ok, err := w.Accept(1012, baseTime); err != nil || !ok {
		t.Fatalf("accept 1012: ok = %v err = %v", ok, err)
	}
	if got := w.IntervalCount(); got != 2 {
		t.Fatalf("interval count = %d, want 2", got)
	}
	if got := w.Top(); got != 1013 {
		t.Fatalf("top = %d, want 1013", got)
	}
	if got := w.GapBelow(); got != 1011 {
		t.Fatalf("gap below = %d, want 1011", got)
	}
	closeTo(t, w.Coverage(), 2.0/1013.0, "coverage")
}

func TestAcceptMergesAdjacentRanges(t *testing.T) {
	w := newWindow(512, 8)
	for _, seq := range []uint64{1010, 1012, 1011} {
		if ok, err := w.Accept(seq, baseTime); err != nil || !ok {
			t.Fatalf("accept %d: ok = %v err = %v", seq, ok, err)
		}
	}
	if got := w.IntervalCount(); got != 1 {
		t.Fatalf("interval count = %d, want 1 after the hole closed", got)
	}
	if got := w.GapBelow(); got != 1010 {
		t.Fatalf("gap below = %d, want 1010", got)
	}
	closeTo(t, w.Coverage(), 3.0/1013.0, "coverage")
	if !w.Seen(1011) {
		t.Fatalf("1011 must be seen")
	}
}

func TestAcceptRejectsBeyondRetention(t *testing.T) {
	w := newWindow(32, 8)
	if ok, err := w.Accept(1100, baseTime); err != nil || !ok {
		t.Fatalf("accept 1100: ok = %v err = %v", ok, err)
	}
	ok, err := w.Accept(1060, baseTime)
	if err != nil {
		t.Fatalf("stale accept must not report an error, got %v", err)
	}
	if ok {
		t.Fatalf("a sequence number 41 behind the top must be rejected")
	}
	if ok, err := w.Accept(1080, baseTime); err != nil || !ok {
		t.Fatalf("accept 1080: ok = %v err = %v", ok, err)
	}
	if got := w.IntervalCount(); got != 2 {
		t.Fatalf("interval count = %d, want 2", got)
	}
}

func TestAdvanceMovesLowerEdgeForward(t *testing.T) {
	w := newWindow(512, 8)
	for _, seq := range []uint64{1000, 1002} {
		if ok, err := w.Accept(seq, baseTime); err != nil || !ok {
			t.Fatalf("accept %d: ok = %v err = %v", seq, ok, err)
		}
	}
	if got := w.Advance(999); got != 0 {
		t.Fatalf("advance below the lower edge dropped %d, want 0", got)
	}
	if got := w.LowerEdge(); got != 1000 {
		t.Fatalf("lower edge = %d, want 1000", got)
	}
	if got := w.Advance(1000); got != 1 {
		t.Fatalf("advance dropped %d, want 1", got)
	}
	if got := w.LowerEdge(); got != 1001 {
		t.Fatalf("lower edge = %d, want 1001", got)
	}
	if w.Seen(1000) {
		t.Fatalf("1000 must be dropped from the window")
	}
	if got := w.Advance(999); got != 0 {
		t.Fatalf("advance must never move the lower edge back, dropped %d", got)
	}
	if got := w.LowerEdge(); got != 1001 {
		t.Fatalf("lower edge = %d, want 1001", got)
	}
}

func TestAdvanceSplitsRange(t *testing.T) {
	w := newWindow(512, 8)
	for _, seq := range []uint64{1000, 1001, 1002} {
		if ok, err := w.Accept(seq, baseTime); err != nil || !ok {
			t.Fatalf("accept %d: ok = %v err = %v", seq, ok, err)
		}
	}
	if got := w.IntervalCount(); got != 1 {
		t.Fatalf("interval count = %d, want 1", got)
	}
	if got := w.Advance(1001); got != 2 {
		t.Fatalf("advance dropped %d, want 2", got)
	}
	if got := w.LowerEdge(); got != 1002 {
		t.Fatalf("lower edge = %d, want 1002", got)
	}
	if got := w.IntervalCount(); got != 1 {
		t.Fatalf("interval count = %d, want 1", got)
	}
	if !w.Seen(1002) || w.Seen(1001) {
		t.Fatalf("only 1002 must survive the split")
	}
	closeTo(t, w.Coverage(), 1.0, "coverage")
}

func TestGapBelowTracksHoles(t *testing.T) {
	w := newWindow(512, 8)
	for _, seq := range []uint64{1000, 1005} {
		if ok, err := w.Accept(seq, baseTime); err != nil || !ok {
			t.Fatalf("accept %d: ok = %v err = %v", seq, ok, err)
		}
	}
	if got := w.GapBelow(); got != 1004 {
		t.Fatalf("gap below = %d, want 1004", got)
	}
	if got := w.Advance(1004); got != 1 {
		t.Fatalf("advance dropped %d, want 1", got)
	}
	if got := w.GapBelow(); got != 0 {
		t.Fatalf("gap below = %d, want 0", got)
	}
	if got := w.LowerEdge(); got != 1005 {
		t.Fatalf("lower edge = %d, want 1005", got)
	}
}

func TestCoverageIsRatioInsideWindow(t *testing.T) {
	w := newWindow(512, 8)
	if got := w.Advance(999); got != 0 {
		t.Fatalf("baseline advance dropped %d, want 0", got)
	}
	for _, seq := range []uint64{1000, 1002} {
		if ok, err := w.Accept(seq, baseTime); err != nil || !ok {
			t.Fatalf("accept %d: ok = %v err = %v", seq, ok, err)
		}
	}
	closeTo(t, w.Coverage(), 2.0/3.0, "coverage")
	empty := newWindow(512, 8)
	closeTo(t, empty.Coverage(), 0, "empty coverage")
}

func TestResetRequiresNewerEpoch(t *testing.T) {
	w := newWindow(512, 8)
	if ok, err := w.Accept(1000, baseTime); err != nil || !ok {
		t.Fatalf("accept: ok = %v err = %v", ok, err)
	}
	if err := w.Reset(5); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if got := w.Epoch(); got != 5 {
		t.Fatalf("epoch = %d, want 5", got)
	}
	if got := w.Top(); got != 0 {
		t.Fatalf("top after reset = %d, want 0", got)
	}
	if got := w.IntervalCount(); got != 0 {
		t.Fatalf("interval count after reset = %d, want 0", got)
	}
	if w.Seen(1000) {
		t.Fatalf("reset must drop every tracked sequence number")
	}
	if err := w.Reset(5); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("same epoch must report ErrStaleEpoch, got %v", err)
	}
	if err := w.Reset(3); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("older epoch must report ErrStaleEpoch, got %v", err)
	}
	if got := w.Epoch(); got != 5 {
		t.Fatalf("epoch = %d, want 5", got)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	w := newWindow(512, 8)
	for _, seq := range []uint64{1010, 1013} {
		if ok, err := w.Accept(seq, baseTime); err != nil || !ok {
			t.Fatalf("accept %d: ok = %v err = %v", seq, ok, err)
		}
	}
	if err := w.Reset(9); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if ok, err := w.Accept(1010, baseTime); err != nil || !ok {
		t.Fatalf("accept after reset: ok = %v err = %v", ok, err)
	}
	snap, err := w.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if snap.Epoch != 9 || snap.Top != 1011 || snap.Accepted != 1 || len(snap.Ranges) != 1 {
		t.Fatalf("snapshot = %+v, want one accepted range in epoch 9", snap)
	}
	clone := newWindow(512, 8)
	if err := clone.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := clone.Epoch(); got != 9 {
		t.Fatalf("restored epoch = %d, want 9", got)
	}
	if got := clone.Top(); got != 1011 {
		t.Fatalf("restored top = %d, want 1011", got)
	}
	if !clone.Seen(1010) || clone.IntervalCount() != 1 {
		t.Fatalf("restored window lost its range")
	}
	if ok, err := clone.Accept(1012, baseTime); err != nil || !ok {
		t.Fatalf("accept after restore: ok = %v err = %v", ok, err)
	}
	if got := clone.IntervalCount(); got != 2 {
		t.Fatalf("interval count = %d, want 2", got)
	}
}

func TestRestoreRejectsInconsistentState(t *testing.T) {
	w := newWindow(512, 8)
	if ok, err := w.Accept(1000, baseTime); err != nil || !ok {
		t.Fatalf("accept: ok = %v err = %v", ok, err)
	}
	overlap := impl.WindowState{
		Epoch:     1,
		LowerEdge: 0,
		Top:       20,
		Ranges:    []impl.SeqRange{{Lo: 5, Hi: 9}, {Lo: 8, Hi: 12}},
		Accepted:  10,
	}
	if err := w.Restore(overlap); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("overlapping ranges must report ErrBadSnapshot, got %v", err)
	}
	miscounted := impl.WindowState{
		Epoch:     1,
		LowerEdge: 0,
		Top:       20,
		Ranges:    []impl.SeqRange{{Lo: 5, Hi: 9}},
		Accepted:  99,
	}
	if err := w.Restore(miscounted); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("accepted counter mismatch must report ErrBadSnapshot, got %v", err)
	}
	if !w.Seen(1000) || w.IntervalCount() != 1 {
		t.Fatalf("a rejected restore must keep the current window")
	}
}

func TestSnapshotReturnsIndependentCopy(t *testing.T) {
	w := newWindow(512, 8)
	if ok, err := w.Accept(1000, baseTime); err != nil || !ok {
		t.Fatalf("accept: ok = %v err = %v", ok, err)
	}
	snap, err := w.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snap.Ranges) != 1 {
		t.Fatalf("snapshot ranges = %d, want 1", len(snap.Ranges))
	}
	snap.Ranges[0].Hi = 5000
	snap.Accepted = 42
	if w.Seen(1001) {
		t.Fatalf("mutating the snapshot must not leak into the window")
	}
	if !w.Seen(1000) || w.IntervalCount() != 1 {
		t.Fatalf("window changed after the snapshot was mutated")
	}
}

func TestConcurrentAcceptKeepsOneRange(t *testing.T) {
	w := newWindow(4096, 8)
	const workers = 40
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			ok, err := w.Accept(uint64(1000+n), baseTime)
			if err != nil {
				errs <- err
				return
			}
			if !ok {
				errs <- errors.New("distinct sequence number rejected")
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent accept: %v", err)
	}
	if got := w.IntervalCount(); got != 1 {
		t.Fatalf("interval count = %d, want 1", got)
	}
	if got := w.Top(); got != 1040 {
		t.Fatalf("top = %d, want 1040", got)
	}
	closeTo(t, w.Coverage(), 40.0/1040.0, "coverage")
	if got := w.GapBelow(); got != 1000 {
		t.Fatalf("gap below = %d, want 1000", got)
	}
}

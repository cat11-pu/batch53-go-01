package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-c-13"
)

const wrapPeriod = uint64(1) << 33

func tsConfig() impl.TimestampConfig {
	return impl.TimestampConfig{
		WrapPeriod:          wrapPeriod,
		MaxJump:             10000,
		MaxWrapBase:         1 << 34,
		RegressionTolerance: 3,
	}
}

func TestUnwrapRejectsOutOfRangeRaw(t *testing.T) {
	ts := impl.NewTimestamp(tsConfig())
	if _, err := ts.Unwrap(wrapPeriod); !errors.Is(err, impl.ErrBadPTS) {
		t.Fatalf("want ErrBadPTS, got %v", err)
	}
	if _, err := ts.Unwrap(wrapPeriod + 7); !errors.Is(err, impl.ErrBadPTS) {
		t.Fatalf("want ErrBadPTS for oversized value, got %v", err)
	}
}

func TestFirstUnwrapAppliesEpoch(t *testing.T) {
	ts := impl.NewTimestamp(tsConfig())
	if err := ts.SetWrapEpoch(1000); err != nil {
		t.Fatalf("set epoch: %v", err)
	}
	got, err := ts.Unwrap(1200)
	if err != nil {
		t.Fatalf("first unwrap: %v", err)
	}
	if got != 200 {
		t.Fatalf("want 200, got %d", got)
	}
}

func TestUnwrapDetectsWrapAtHalfPeriod(t *testing.T) {
	ts := impl.NewTimestamp(tsConfig())
	if _, err := ts.Unwrap(wrapPeriod - 10); err != nil {
		t.Fatalf("pre-wrap sample: %v", err)
	}
	got, err := ts.Unwrap(5)
	if err != nil {
		t.Fatalf("wrapped sample: %v", err)
	}
	want := int64(5) + int64(wrapPeriod)
	if got != want {
		t.Fatalf("want %d after wrap, got %d", want, got)
	}
	if base := ts.WrapBase(); base != int64(wrapPeriod) {
		t.Fatalf("want wrap base %d, got %d", int64(wrapPeriod), base)
	}
}

func TestUnwrapHoldsLastValueForRegression(t *testing.T) {
	ts := impl.NewTimestamp(tsConfig())
	if _, err := ts.Unwrap(1000); err != nil {
		t.Fatalf("first sample: %v", err)
	}
	got, err := ts.Unwrap(990)
	if err != nil {
		t.Fatalf("small regression must be tolerated: %v", err)
	}
	if got != 1000 {
		t.Fatalf("regressed sample must reuse last value: want 1000, got %d", got)
	}
	if n := ts.Regressions(); n != 1 {
		t.Fatalf("want 1 regression, got %d", n)
	}
}

func TestUnwrapRejectsExcessRegression(t *testing.T) {
	cfg := tsConfig()
	cfg.RegressionTolerance = 1
	ts := impl.NewTimestamp(cfg)
	if _, err := ts.Unwrap(1000); err != nil {
		t.Fatalf("first sample: %v", err)
	}
	if _, err := ts.Unwrap(990); err != nil {
		t.Fatalf("first regression must be tolerated: %v", err)
	}
	if _, err := ts.Unwrap(980); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("want ErrOutOfOrder, got %v", err)
	}
	if n := ts.Regressions(); n != 2 {
		t.Fatalf("want 2 regressions, got %d", n)
	}
}

func TestUnwrapRejectsHugeJump(t *testing.T) {
	cfg := tsConfig()
	cfg.MaxJump = 100
	ts := impl.NewTimestamp(cfg)
	if _, err := ts.Unwrap(1000); err != nil {
		t.Fatalf("first sample: %v", err)
	}
	if _, err := ts.Unwrap(1200); !errors.Is(err, impl.ErrJumpTooLarge) {
		t.Fatalf("want ErrJumpTooLarge, got %v", err)
	}
}

func TestMarkDiscontinuityReanchorsForward(t *testing.T) {
	ts := impl.NewTimestamp(tsConfig())
	if _, err := ts.Unwrap(5000); err != nil {
		t.Fatalf("first sample: %v", err)
	}
	if err := ts.MarkDiscontinuity(); err != nil {
		t.Fatalf("mark discontinuity: %v", err)
	}
	got, err := ts.Unwrap(10)
	if err != nil {
		t.Fatalf("anchored sample: %v", err)
	}
	if got != 5001 {
		t.Fatalf("anchored sample must stay ahead of the timeline: want 5001, got %d", got)
	}
	next, err := ts.Unwrap(20)
	if err != nil {
		t.Fatalf("sample after anchor: %v", err)
	}
	if next != 5011 {
		t.Fatalf("want 5011, got %d", next)
	}
}

func TestObserveProgramClockSetsOutputBase(t *testing.T) {
	ts := impl.NewTimestamp(tsConfig())
	if err := ts.ObserveProgramClock(5000); err != nil {
		t.Fatalf("observe pcr: %v", err)
	}
	got, err := ts.Unwrap(5100)
	if err != nil {
		t.Fatalf("unwrap: %v", err)
	}
	if got != 100 {
		t.Fatalf("want 100 relative to pcr base, got %d", got)
	}
	if off := ts.Offset(); off != -5000 {
		t.Fatalf("want offset -5000, got %d", off)
	}
}

func TestObserveProgramClockRejectsOutOfRange(t *testing.T) {
	ts := impl.NewTimestamp(tsConfig())
	if err := ts.ObserveProgramClock(wrapPeriod); !errors.Is(err, impl.ErrBadPTS) {
		t.Fatalf("want ErrBadPTS, got %v", err)
	}
}

func TestSetWrapEpochShiftsFollowingSamples(t *testing.T) {
	ts := impl.NewTimestamp(tsConfig())
	if err := ts.SetWrapEpoch(1000); err != nil {
		t.Fatalf("set epoch: %v", err)
	}
	if _, err := ts.Unwrap(1500); err != nil {
		t.Fatalf("first sample: %v", err)
	}
	if err := ts.SetWrapEpoch(2000); err != nil {
		t.Fatalf("second epoch: %v", err)
	}
	got, err := ts.Unwrap(2600)
	if err != nil {
		t.Fatalf("unwrap after epoch shift: %v", err)
	}
	if got != 600 {
		t.Fatalf("want 600, got %d", got)
	}
	if off := ts.Offset(); off != -2000 {
		t.Fatalf("want offset -2000, got %d", off)
	}
}

func TestSetWrapEpochRejectsBackwardsSample(t *testing.T) {
	ts := impl.NewTimestamp(tsConfig())
	if err := ts.SetWrapEpoch(1000); err != nil {
		t.Fatalf("set epoch: %v", err)
	}
	if _, err := ts.Unwrap(1500); err != nil {
		t.Fatalf("first sample: %v", err)
	}
	if err := ts.SetWrapEpoch(2000); err != nil {
		t.Fatalf("second epoch: %v", err)
	}
	if _, err := ts.Unwrap(1600); !errors.Is(err, impl.ErrTimelineBackwards) {
		t.Fatalf("want ErrTimelineBackwards, got %v", err)
	}
}

func TestOffsetTracksWrapBaseAndEpoch(t *testing.T) {
	ts := impl.NewTimestamp(tsConfig())
	if err := ts.SetWrapEpoch(1000); err != nil {
		t.Fatalf("set epoch: %v", err)
	}
	if off := ts.Offset(); off != -1000 {
		t.Fatalf("initial offset: want -1000, got %d", off)
	}
	if _, err := ts.Unwrap(wrapPeriod - 10); err != nil {
		t.Fatalf("pre-wrap sample: %v", err)
	}
	if _, err := ts.Unwrap(5); err != nil {
		t.Fatalf("wrapped sample: %v", err)
	}
	want := int64(wrapPeriod) - 1000
	if off := ts.Offset(); off != want {
		t.Fatalf("offset after wrap: want %d, got %d", want, off)
	}
}

func TestSnapshotRestoreContinuesTimeline(t *testing.T) {
	src := impl.NewTimestamp(tsConfig())
	if _, err := src.Unwrap(wrapPeriod - 10); err != nil {
		t.Fatalf("pre-wrap sample: %v", err)
	}
	if _, err := src.Unwrap(5); err != nil {
		t.Fatalf("wrapped sample: %v", err)
	}
	snap := src.Snapshot()
	dst := impl.NewTimestamp(tsConfig())
	if err := dst.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	got, err := dst.Unwrap(10)
	if err != nil {
		t.Fatalf("unwrap after restore: %v", err)
	}
	if want := int64(10) + int64(wrapPeriod); got != want {
		t.Fatalf("want %d after restore, got %d", want, got)
	}
	if base := dst.WrapBase(); base != int64(wrapPeriod) {
		t.Fatalf("restored wrap base: want %d, got %d", int64(wrapPeriod), base)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	ts := impl.NewTimestamp(tsConfig())
	if err := ts.Restore(impl.UnwrapSnapshot{Regressions: -1}); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("want ErrBadSnapshot, got %v", err)
	}
	if off := ts.Offset(); off != 0 {
		t.Fatalf("failed restore changed state: offset %d", off)
	}
}

func TestDiscontinuityCounterAccumulates(t *testing.T) {
	ts := impl.NewTimestamp(tsConfig())
	if _, err := ts.Unwrap(100); err != nil {
		t.Fatalf("first sample: %v", err)
	}
	if err := ts.MarkDiscontinuity(); err != nil {
		t.Fatalf("first mark: %v", err)
	}
	if err := ts.MarkDiscontinuity(); err != nil {
		t.Fatalf("second mark: %v", err)
	}
	if n := ts.Discontinuities(); n != 2 {
		t.Fatalf("want 2 discontinuities, got %d", n)
	}
}

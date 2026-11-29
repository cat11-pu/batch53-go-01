package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-17"
)

func newTestDetector(maxUnits, maxRuns, missCycles, freqWindow int) *impl.Detector {
	return impl.NewDetector(impl.Config{
		MaxUnits:      maxUnits,
		MaxRuns:       maxRuns,
		MissCycles:    missCycles,
		FreqWindow:    freqWindow,
		FreqTolerance: 0.25,
	})
}

func testNow() time.Time {
	return time.Date(2026, 5, 4, 8, 0, 0, 0, time.UTC)
}

func TestDeclareStageRevision(t *testing.T) {
	det := newTestDetector(8, 16, 2, 3)
	rev, err := det.Declare([]impl.CronEntry{{Unit: "backup.timer", Interval: time.Hour}})
	if err != nil {
		t.Fatalf("declare: %v", err)
	}
	if rev != 1 {
		t.Fatalf("revision: want 1 got %d", rev)
	}
	if got := det.ActiveRev(); got != 0 {
		t.Fatalf("active revision before evaluate: want 0 got %d", got)
	}
	if got := det.Declared(); len(got) != 0 {
		t.Fatalf("declared before evaluate: want empty got %d", len(got))
	}
	base := testNow()
	det.Evaluate(base)
	if got := det.ActiveRev(); got != 1 {
		t.Fatalf("active revision after evaluate: want 1 got %d", got)
	}
	active := det.Declared()
	if len(active) != 1 || active[0].Unit != "backup.timer" {
		t.Fatalf("declared after evaluate: got %+v", active)
	}
}

func TestDeclareRejectsDuplicateUnit(t *testing.T) {
	det := newTestDetector(8, 16, 2, 3)
	entries := []impl.CronEntry{
		{Unit: "dup.timer", Interval: time.Minute},
		{Unit: "dup.timer", Interval: 2 * time.Minute},
	}
	if _, err := det.Declare(entries); !errors.Is(err, impl.ErrDuplicateUnit) {
		t.Fatalf("want ErrDuplicateUnit, got %v", err)
	}
}

func TestDeclareRejectsZeroInterval(t *testing.T) {
	det := newTestDetector(8, 16, 2, 3)
	if _, err := det.Declare([]impl.CronEntry{{Unit: "zero.timer"}}); !errors.Is(err, impl.ErrInvalidInterval) {
		t.Fatalf("want ErrInvalidInterval, got %v", err)
	}
}

func TestDeclareRespectsUnitLimit(t *testing.T) {
	det := newTestDetector(2, 16, 2, 3)
	entries := []impl.CronEntry{
		{Unit: "a.timer", Interval: time.Minute},
		{Unit: "b.timer", Interval: time.Minute},
		{Unit: "c.timer", Interval: time.Minute},
	}
	if _, err := det.Declare(entries); !errors.Is(err, impl.ErrUnitLimit) {
		t.Fatalf("want ErrUnitLimit, got %v", err)
	}
}

func TestEvaluateReportsMissedUnit(t *testing.T) {
	det := newTestDetector(8, 16, 2, 3)
	base := testNow()
	if _, err := det.Declare([]impl.CronEntry{{Unit: "backup.timer", Interval: time.Hour}}); err != nil {
		t.Fatalf("declare: %v", err)
	}
	det.Evaluate(base)
	if err := det.ObserveRun("backup.timer", base); err != nil {
		t.Fatalf("observe run: %v", err)
	}
	drifts := det.Evaluate(base.Add(5 * time.Hour))
	if len(drifts) != 1 {
		t.Fatalf("want 1 drift got %d", len(drifts))
	}
	if drifts[0].Kind != impl.KindMissed {
		t.Fatalf("kind: want %s got %s", impl.KindMissed, drifts[0].Kind)
	}
	if drifts[0].Missed != 3 {
		t.Fatalf("missed: want 3 got %d", drifts[0].Missed)
	}
	if drifts[0].Severity != impl.SeverityHigh {
		t.Fatalf("severity: want %s got %s", impl.SeverityHigh, drifts[0].Severity)
	}
	if drifts[0].Expected != time.Hour {
		t.Fatalf("expected: want 1h got %s", drifts[0].Expected)
	}
}

func TestEvaluateReportsFrequencyDrift(t *testing.T) {
	det := newTestDetector(8, 16, 2, 3)
	base := testNow()
	if _, err := det.Declare([]impl.CronEntry{{Unit: "sync.timer", Interval: time.Minute}}); err != nil {
		t.Fatalf("declare: %v", err)
	}
	det.Evaluate(base)
	for i := 0; i < 4; i++ {
		if err := det.ObserveRun("sync.timer", base.Add(time.Duration(i)*90*time.Second)); err != nil {
			t.Fatalf("observe run %d: %v", i, err)
		}
	}
	drifts := det.Evaluate(base.Add(270 * time.Second))
	if len(drifts) != 1 {
		t.Fatalf("want 1 drift got %d", len(drifts))
	}
	if drifts[0].Kind != impl.KindFrequency {
		t.Fatalf("kind: want %s got %s", impl.KindFrequency, drifts[0].Kind)
	}
	if drifts[0].Observed != 90*time.Second {
		t.Fatalf("observed: want 90s got %s", drifts[0].Observed)
	}
	if drifts[0].Severity != impl.SeverityLow {
		t.Fatalf("severity: want %s got %s", impl.SeverityLow, drifts[0].Severity)
	}
}

func TestClassifySeverityBands(t *testing.T) {
	det := newTestDetector(8, 16, 2, 3)
	if got := det.Classify(impl.Drift{Kind: impl.KindMissed, Missed: 1}); got != impl.SeverityMedium {
		t.Fatalf("missed once: want %s got %s", impl.SeverityMedium, got)
	}
	if got := det.Classify(impl.Drift{Kind: impl.KindMissed, Missed: 3}); got != impl.SeverityHigh {
		t.Fatalf("missed thrice: want %s got %s", impl.SeverityHigh, got)
	}
	if got := det.Classify(impl.Drift{Kind: impl.KindGhost}); got != impl.SeverityHigh {
		t.Fatalf("ghost: want %s got %s", impl.SeverityHigh, got)
	}
	mild := impl.Drift{Kind: impl.KindFrequency, Expected: time.Minute, Observed: 70 * time.Second}
	if got := det.Classify(mild); got != impl.SeverityLow {
		t.Fatalf("mild frequency: want %s got %s", impl.SeverityLow, got)
	}
}

func TestEvaluateIgnoresHealthyUnit(t *testing.T) {
	det := newTestDetector(8, 16, 2, 2)
	base := testNow()
	if _, err := det.Declare([]impl.CronEntry{{Unit: "clean.timer", Interval: time.Hour}}); err != nil {
		t.Fatalf("declare: %v", err)
	}
	det.Evaluate(base)
	for i := 0; i < 3; i++ {
		if err := det.ObserveRun("clean.timer", base.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatalf("observe run %d: %v", i, err)
		}
	}
	if drifts := det.Evaluate(base.Add(2*time.Hour + 10*time.Minute)); len(drifts) != 0 {
		t.Fatalf("healthy unit reported %d drifts", len(drifts))
	}
}

func TestObserveRunKeepsRecentWindow(t *testing.T) {
	det := newTestDetector(8, 3, 2, 3)
	base := testNow()
	if _, err := det.Declare([]impl.CronEntry{{Unit: "window.timer", Interval: time.Minute}}); err != nil {
		t.Fatalf("declare: %v", err)
	}
	for i := 0; i < 5; i++ {
		if err := det.ObserveRun("window.timer", base.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatalf("observe run %d: %v", i, err)
		}
	}
	runs := det.Runs("window.timer", 10)
	if len(runs) != 3 {
		t.Fatalf("retained runs: want 3 got %d", len(runs))
	}
	want := base.Add(2 * time.Minute)
	if !runs[0].Equal(want) {
		t.Fatalf("oldest retained: want %s got %s", want, runs[0])
	}
	if !runs[2].Equal(base.Add(4 * time.Minute)) {
		t.Fatalf("newest retained: want %s got %s", base.Add(4*time.Minute), runs[2])
	}
}

func TestObserveRunRejectsOutOfOrder(t *testing.T) {
	det := newTestDetector(8, 16, 2, 3)
	base := testNow()
	det.Declare([]impl.CronEntry{{Unit: "order.timer", Interval: time.Minute}})
	if err := det.ObserveRun("order.timer", base.Add(2*time.Minute)); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if err := det.ObserveRun("order.timer", base.Add(time.Minute)); !errors.Is(err, impl.ErrRunOutOfOrder) {
		t.Fatalf("want ErrRunOutOfOrder, got %v", err)
	}
}

func TestGhostsListsObservedUndeclaredUnits(t *testing.T) {
	det := newTestDetector(8, 16, 2, 3)
	base := testNow()
	if _, err := det.Declare([]impl.CronEntry{{Unit: "declared.timer", Interval: time.Hour}}); err != nil {
		t.Fatalf("declare: %v", err)
	}
	det.Evaluate(base)
	if err := det.ObserveRun("rogue.timer", base); err != nil {
		t.Fatalf("observe rogue run: %v", err)
	}
	ghosts := det.Ghosts()
	if len(ghosts) != 1 || ghosts[0] != "rogue.timer" {
		t.Fatalf("ghosts: want [rogue.timer] got %v", ghosts)
	}
}

func TestAckSuppressesRepeatDrift(t *testing.T) {
	det := newTestDetector(8, 16, 2, 3)
	base := testNow()
	if _, err := det.Declare([]impl.CronEntry{{Unit: "ack.timer", Interval: time.Hour}}); err != nil {
		t.Fatalf("declare: %v", err)
	}
	det.Evaluate(base)
	if err := det.ObserveRun("ack.timer", base); err != nil {
		t.Fatalf("observe run: %v", err)
	}
	if drifts := det.Evaluate(base.Add(5 * time.Hour)); len(drifts) != 1 {
		t.Fatalf("first evaluate: want 1 drift got %d", len(drifts))
	}
	if err := det.Ack("ack.timer", 1); err != nil {
		t.Fatalf("ack: %v", err)
	}
	if drifts := det.Evaluate(base.Add(5 * time.Hour)); len(drifts) != 0 {
		t.Fatalf("after ack: want 0 drifts got %d", len(drifts))
	}
	if err := det.ObserveRun("ack.timer", base.Add(5*time.Hour)); err != nil {
		t.Fatalf("observe new run: %v", err)
	}
	if drifts := det.Evaluate(base.Add(9 * time.Hour)); len(drifts) != 1 {
		t.Fatalf("after new run: want 1 drift got %d", len(drifts))
	}
}

func TestAckRejectsStaleRevision(t *testing.T) {
	det := newTestDetector(8, 16, 2, 3)
	base := testNow()
	if _, err := det.Declare([]impl.CronEntry{{Unit: "rev.timer", Interval: time.Hour}}); err != nil {
		t.Fatalf("declare: %v", err)
	}
	det.Evaluate(base)
	if err := det.Ack("rev.timer", 7); !errors.Is(err, impl.ErrRevMismatch) {
		t.Fatalf("want ErrRevMismatch, got %v", err)
	}
}

func TestIntervalReturnsDeclaredCadence(t *testing.T) {
	det := newTestDetector(8, 16, 2, 3)
	base := testNow()
	if _, err := det.Declare([]impl.CronEntry{{Unit: "cadence.timer", Interval: 90 * time.Second}}); err != nil {
		t.Fatalf("declare: %v", err)
	}
	det.Evaluate(base)
	got, err := det.Interval("cadence.timer")
	if err != nil {
		t.Fatalf("interval: %v", err)
	}
	if got != 90*time.Second {
		t.Fatalf("interval: want 90s got %s", got)
	}
	if _, err := det.Interval("missing.timer"); !errors.Is(err, impl.ErrUnknownUnit) {
		t.Fatalf("want ErrUnknownUnit, got %v", err)
	}
}

func TestSnapshotRestoreKeepsRuns(t *testing.T) {
	det := newTestDetector(8, 16, 2, 3)
	base := testNow()
	if _, err := det.Declare([]impl.CronEntry{{Unit: "snap.timer", Interval: time.Minute}}); err != nil {
		t.Fatalf("declare: %v", err)
	}
	det.Evaluate(base)
	for i := 0; i < 3; i++ {
		if err := det.ObserveRun("snap.timer", base.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatalf("observe run %d: %v", i, err)
		}
	}
	snap, err := det.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newTestDetector(8, 16, 2, 3)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := restored.ActiveRev(); got != 1 {
		t.Fatalf("restored revision: want 1 got %d", got)
	}
	runs := restored.Runs("snap.timer", 10)
	if len(runs) != 3 {
		t.Fatalf("restored runs: want 3 got %d", len(runs))
	}
	if !runs[0].Equal(base) {
		t.Fatalf("restored oldest run: want %s got %s", base, runs[0])
	}
}

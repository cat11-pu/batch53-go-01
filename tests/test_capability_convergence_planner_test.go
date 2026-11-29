package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-05"
)

func d5Config() impl.Config {
	return impl.Config{
		MaxDropPerBatch: 2,
		ObserveWindow:   10 * time.Second,
		MaxBatches:      10,
	}
}

func d5Base() time.Time {
	return time.Date(2026, 9, 5, 6, 0, 0, 0, time.UTC)
}

func d5want(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("want %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("want %v, got %v", want, got)
		}
	}
}

func TestPlanSplitsRemovalsIntoBatches(t *testing.T) {
	p := impl.NewPlanner(d5Config())
	cur := impl.NewCapSet("CAP_SYS_PTRACE", "CAP_DAC_READ_SEARCH", "CAP_NET_RAW", "CAP_SYS_ADMIN")
	batches, err := p.Plan(cur, impl.NewCapSet())
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(batches) != 2 {
		t.Fatalf("want 2 batches, got %+v", batches)
	}
	if batches[0].ID != "b01" || batches[0].Index != 1 || batches[0].Remaining != 2 {
		t.Fatalf("unexpected first batch %+v", batches[0])
	}
	d5want(t, batches[0].Drop, []string{"CAP_DAC_READ_SEARCH", "CAP_NET_RAW"})
	if batches[1].ID != "b02" || batches[1].Index != 2 || batches[1].Remaining != 0 {
		t.Fatalf("unexpected second batch %+v", batches[1])
	}
	d5want(t, batches[1].Drop, []string{"CAP_SYS_ADMIN", "CAP_SYS_PTRACE"})
}

func TestPlanRejectsUnknownTarget(t *testing.T) {
	p := impl.NewPlanner(d5Config())
	_, err := p.Plan(impl.NewCapSet("CAP_NET_RAW"), impl.NewCapSet("CAP_SYS_ADMIN"))
	if !errors.Is(err, impl.ErrCapUnknownTarget) {
		t.Fatalf("want ErrCapUnknownTarget, got %v", err)
	}
}

func TestPlanRejectsDependencyConflict(t *testing.T) {
	cfg := d5Config()
	cfg.DependsOn = map[string][]string{"CAP_SYS_ADMIN": {"CAP_NET_RAW"}}
	p := impl.NewPlanner(cfg)
	_, err := p.Plan(impl.NewCapSet("CAP_NET_RAW", "CAP_SYS_ADMIN"), impl.NewCapSet("CAP_SYS_ADMIN"))
	if !errors.Is(err, impl.ErrDependencyConflict) {
		t.Fatalf("want ErrDependencyConflict, got %v", err)
	}
}

func TestPlanRejectsDependencyCycle(t *testing.T) {
	cfg := d5Config()
	cfg.DependsOn = map[string][]string{
		"CAP_NET_RAW":   {"CAP_SYS_ADMIN"},
		"CAP_SYS_ADMIN": {"CAP_NET_RAW"},
	}
	p := impl.NewPlanner(cfg)
	_, err := p.Plan(impl.NewCapSet("CAP_NET_RAW", "CAP_SYS_ADMIN"), impl.NewCapSet())
	if !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatalf("want ErrDependencyCycle, got %v", err)
	}
}

func TestPlanRejectsBatchLimit(t *testing.T) {
	cfg := d5Config()
	cfg.MaxDropPerBatch = 1
	cfg.MaxBatches = 2
	p := impl.NewPlanner(cfg)
	_, err := p.Plan(impl.NewCapSet("CAP_NET_RAW", "CAP_SYS_ADMIN", "CAP_SYS_PTRACE"), impl.NewCapSet())
	if !errors.Is(err, impl.ErrBatchLimit) {
		t.Fatalf("want ErrBatchLimit, got %v", err)
	}
}

func TestPlanRejectsNothingToDo(t *testing.T) {
	p := impl.NewPlanner(d5Config())
	_, err := p.Plan(impl.NewCapSet("CAP_NET_RAW"), impl.NewCapSet("CAP_NET_RAW"))
	if !errors.Is(err, impl.ErrNothingToDo) {
		t.Fatalf("want ErrNothingToDo, got %v", err)
	}
}

func TestBeginOnlyFirstBatch(t *testing.T) {
	p := impl.NewPlanner(d5Config())
	cur := impl.NewCapSet("CAP_NET_RAW", "CAP_SYS_ADMIN", "CAP_SYS_PTRACE", "CAP_DAC_READ_SEARCH")
	if _, err := p.Plan(cur, impl.NewCapSet()); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if err := p.Begin("b02"); !errors.Is(err, impl.ErrBatchOutOfOrder) {
		t.Fatalf("want ErrBatchOutOfOrder, got %v", err)
	}
	if err := p.Begin("b01"); err != nil {
		t.Fatalf("begin b01: %v", err)
	}
}

func TestBeginIsIdempotentForActiveBatch(t *testing.T) {
	p := impl.NewPlanner(d5Config())
	cur := impl.NewCapSet("CAP_NET_RAW", "CAP_SYS_ADMIN", "CAP_SYS_PTRACE")
	if _, err := p.Plan(cur, impl.NewCapSet()); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if err := p.Begin("b01"); err != nil {
		t.Fatalf("begin b01: %v", err)
	}
	if err := p.Begin("b01"); err != nil {
		t.Fatalf("repeat begin b01: %v", err)
	}
	if err := p.Begin("b02"); !errors.Is(err, impl.ErrBatchActive) {
		t.Fatalf("want ErrBatchActive, got %v", err)
	}
	if d, ok := p.Window("b01"); ok || d != 0 {
		t.Fatalf("window should not have started, got %v ok=%v", d, ok)
	}
}

func TestObserveRejectsUnknownOrInactiveBatch(t *testing.T) {
	p := impl.NewPlanner(d5Config())
	cur := impl.NewCapSet("CAP_NET_RAW", "CAP_SYS_ADMIN", "CAP_SYS_PTRACE")
	if _, err := p.Plan(cur, impl.NewCapSet()); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if err := p.Begin("b01"); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := p.Observe("b99", impl.Signal{At: d5Base()}); !errors.Is(err, impl.ErrBatchUnknown) {
		t.Fatalf("want ErrBatchUnknown, got %v", err)
	}
	if err := p.Observe("b02", impl.Signal{At: d5Base()}); !errors.Is(err, impl.ErrBatchNotActive) {
		t.Fatalf("want ErrBatchNotActive, got %v", err)
	}
}

func TestCommitRequiresFullWindow(t *testing.T) {
	p := impl.NewPlanner(d5Config())
	if _, err := p.Plan(impl.NewCapSet("CAP_NET_RAW", "CAP_SYS_ADMIN"), impl.NewCapSet()); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if err := p.Begin("b01"); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := p.Observe("b01", impl.Signal{At: d5Base()}); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, err := p.Commit("b01"); !errors.Is(err, impl.ErrWindowShort) {
		t.Fatalf("want ErrWindowShort, got %v", err)
	}
}

func TestCommitRejectsPrivilegeFailure(t *testing.T) {
	p := impl.NewPlanner(d5Config())
	if _, err := p.Plan(impl.NewCapSet("CAP_NET_RAW", "CAP_SYS_ADMIN"), impl.NewCapSet()); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if err := p.Begin("b01"); err != nil {
		t.Fatalf("begin: %v", err)
	}
	base := d5Base()
	if err := p.Observe("b01", impl.Signal{At: base}); err != nil {
		t.Fatalf("observe start: %v", err)
	}
	if err := p.Observe("b01", impl.Signal{At: base.Add(10 * time.Second), PrivilegeFailure: true}); err != nil {
		t.Fatalf("observe failure: %v", err)
	}
	if _, err := p.Commit("b01"); !errors.Is(err, impl.ErrObservationFailed) {
		t.Fatalf("want ErrObservationFailed, got %v", err)
	}
}

func TestCommitAppliesDropsAndIsIdempotent(t *testing.T) {
	p := impl.NewPlanner(d5Config())
	if _, err := p.Plan(impl.NewCapSet("CAP_NET_RAW", "CAP_SYS_ADMIN"), impl.NewCapSet()); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if err := p.Begin("b01"); err != nil {
		t.Fatalf("begin: %v", err)
	}
	base := d5Base()
	p.Observe("b01", impl.Signal{At: base})
	p.Observe("b01", impl.Signal{At: base.Add(10 * time.Second)})
	after, err := p.Commit("b01")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if after.Len() != 0 || len(after.Names()) != 0 {
		t.Fatalf("want empty capability set, got %v", after.Names())
	}
	stage, _ := p.Status()
	if stage != impl.StageCommitted {
		t.Fatalf("want committed stage, got %q", stage)
	}
	again, err := p.Commit("b01")
	if err != nil {
		t.Fatalf("repeat commit: %v", err)
	}
	if again.Len() != 0 {
		t.Fatalf("repeat commit changed the set: %v", again.Names())
	}
}

func TestRollbackRestoresCapSet(t *testing.T) {
	p := impl.NewPlanner(d5Config())
	cur := impl.NewCapSet("CAP_NET_RAW", "CAP_SYS_ADMIN")
	if _, err := p.Plan(cur, impl.NewCapSet()); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if err := p.Begin("b01"); err != nil {
		t.Fatalf("begin: %v", err)
	}
	base := d5Base()
	p.Observe("b01", impl.Signal{At: base})
	p.Observe("b01", impl.Signal{At: base.Add(10 * time.Second), PrivilegeFailure: true})
	if err := p.Rollback("b01"); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	stage, now := p.Status()
	if stage != impl.StageRolledBack {
		t.Fatalf("want rolled back stage, got %q", stage)
	}
	if now.Len() != 2 || !now.Has("CAP_NET_RAW") || !now.Has("CAP_SYS_ADMIN") {
		t.Fatalf("capability set not restored: %v", now.Names())
	}
	if err := p.Rollback("b01"); err != nil {
		t.Fatalf("repeat rollback: %v", err)
	}
}

func TestWindowReportsObservedSpan(t *testing.T) {
	p := impl.NewPlanner(d5Config())
	if _, err := p.Plan(impl.NewCapSet("CAP_NET_RAW", "CAP_SYS_ADMIN"), impl.NewCapSet()); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if err := p.Begin("b01"); err != nil {
		t.Fatalf("begin: %v", err)
	}
	base := d5Base()
	if d, ok := p.Window("b01"); ok || d != 0 {
		t.Fatalf("want closed window, got %v ok=%v", d, ok)
	}
	p.Observe("b01", impl.Signal{At: base})
	if d, ok := p.Window("b01"); !ok || d != 0 {
		t.Fatalf("want zero span after the first signal, got %v ok=%v", d, ok)
	}
	p.Observe("b01", impl.Signal{At: base.Add(5 * time.Second)})
	if d, ok := p.Window("b01"); !ok || d != 5*time.Second {
		t.Fatalf("want 5s span, got %v ok=%v", d, ok)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	p := impl.NewPlanner(d5Config())
	cur := impl.NewCapSet("CAP_NET_RAW", "CAP_SYS_ADMIN", "CAP_SYS_PTRACE", "CAP_DAC_READ_SEARCH")
	if _, err := p.Plan(cur, impl.NewCapSet()); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if err := p.Begin("b01"); err != nil {
		t.Fatalf("begin: %v", err)
	}
	base := d5Base()
	p.Observe("b01", impl.Signal{At: base})
	p.Observe("b01", impl.Signal{At: base.Add(5 * time.Second)})
	state := p.Snapshot()
	fresh := impl.NewPlanner(d5Config())
	if err := fresh.Restore(state); err != nil {
		t.Fatalf("restore: %v", err)
	}
	stage, restored := fresh.Status()
	if stage != impl.StageObserving {
		t.Fatalf("want observing stage after restore, got %q", stage)
	}
	if restored.Len() != 4 {
		t.Fatalf("want 4 capabilities after restore, got %v", restored.Names())
	}
	if d, ok := fresh.Window("b01"); !ok || d != 5*time.Second {
		t.Fatalf("window not restored: %v ok=%v", d, ok)
	}
	if got := fresh.Batches(); len(got) != 2 {
		t.Fatalf("batches not restored: %+v", got)
	}
	if err := fresh.Restore(impl.State{Stage: impl.Stage("bogus")}); !errors.Is(err, impl.ErrStateInvalid) {
		t.Fatalf("want ErrStateInvalid, got %v", err)
	}
}

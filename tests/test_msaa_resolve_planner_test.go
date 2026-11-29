package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-b-19"
)

func newPlanner() *impl.Planner {
	return impl.NewPlanner(impl.ResolveCaps{MaxTargets: 8, MaxSamples: 8, MaxResolvesPerFrame: 8})
}

func mustRegister(t *testing.T, p *impl.Planner, id uint32, samples int, format impl.Format) {
	t.Helper()
	if err := p.RegisterTarget(id, samples, format); err != nil {
		t.Fatalf("register target %d: %v", id, err)
	}
}

func TestRegisterAcceptsCompatibleSamples(t *testing.T) {
	p := newPlanner()
	mustRegister(t, p, 3, 2, impl.FormatDepth32F)
	mustRegister(t, p, 1, 4, impl.FormatRGBA8)
	mustRegister(t, p, 2, 8, impl.FormatRGBA16F)
	if got := p.Stats().Targets; got != 3 {
		t.Fatalf("targets = %d, want 3", got)
	}
	targets := p.Targets()
	if len(targets) != 3 {
		t.Fatalf("targets list = %d, want 3", len(targets))
	}
	want := []impl.SampleTarget{
		{ID: 1, Samples: 4, Format: impl.FormatRGBA8},
		{ID: 2, Samples: 8, Format: impl.FormatRGBA16F},
		{ID: 3, Samples: 2, Format: impl.FormatDepth32F},
	}
	for i, target := range want {
		if targets[i] != target {
			t.Fatalf("target %d = %+v, want %+v", i, targets[i], target)
		}
	}
}

func TestRegisterRejectsSampleMismatch(t *testing.T) {
	p := newPlanner()
	if err := p.RegisterTarget(1, 8, impl.FormatRGBA8); !errors.Is(err, impl.ErrSampleMismatch) {
		t.Fatalf("rgba8 at 8 samples: want ErrSampleMismatch, got %v", err)
	}
	if err := p.RegisterTarget(1, 8, impl.FormatDepth32F); !errors.Is(err, impl.ErrSampleMismatch) {
		t.Fatalf("depth32f at 8 samples: want ErrSampleMismatch, got %v", err)
	}
	if err := p.RegisterTarget(1, 0, impl.FormatRGBA16F); !errors.Is(err, impl.ErrSampleMismatch) {
		t.Fatalf("zero samples: want ErrSampleMismatch, got %v", err)
	}
	if err := p.RegisterTarget(1, 3, impl.FormatRGBA16F); !errors.Is(err, impl.ErrSampleMismatch) {
		t.Fatalf("three samples: want ErrSampleMismatch, got %v", err)
	}
	if got := p.Stats().Targets; got != 0 {
		t.Fatalf("targets = %d after rejects, want 0", got)
	}
}

func TestRegisterRejectsUnknownFormat(t *testing.T) {
	p := newPlanner()
	if err := p.RegisterTarget(1, 4, impl.Format(99)); !errors.Is(err, impl.ErrBadFormat) {
		t.Fatalf("format 99: want ErrBadFormat, got %v", err)
	}
	if err := p.RegisterTarget(1, 4, impl.Format(0)); !errors.Is(err, impl.ErrBadFormat) {
		t.Fatalf("format 0: want ErrBadFormat, got %v", err)
	}
	if got := p.Stats().Targets; got != 0 {
		t.Fatalf("targets = %d, want 0", got)
	}
}

func TestRegisterRejectsDuplicateTarget(t *testing.T) {
	p := newPlanner()
	mustRegister(t, p, 1, 4, impl.FormatRGBA8)
	if err := p.RegisterTarget(1, 4, impl.FormatRGBA8); err != nil {
		t.Fatalf("identical re-register must be idempotent: %v", err)
	}
	if err := p.RegisterTarget(1, 2, impl.FormatRGBA8); !errors.Is(err, impl.ErrDuplicateTarget) {
		t.Fatalf("changed samples: want ErrDuplicateTarget, got %v", err)
	}
	if got := p.Stats().Targets; got != 1 {
		t.Fatalf("targets = %d, want 1", got)
	}
}

func TestRegisterRejectsOverCapacity(t *testing.T) {
	p := impl.NewPlanner(impl.ResolveCaps{MaxTargets: 2, MaxSamples: 4, MaxResolvesPerFrame: 4})
	mustRegister(t, p, 1, 4, impl.FormatRGBA8)
	mustRegister(t, p, 2, 4, impl.FormatRGBA8)
	if err := p.RegisterTarget(3, 4, impl.FormatRGBA8); !errors.Is(err, impl.ErrTooManyTargets) {
		t.Fatalf("third target: want ErrTooManyTargets, got %v", err)
	}
	if got := p.Stats().Targets; got != 2 {
		t.Fatalf("targets = %d, want 2", got)
	}
}

func TestUseRejectsUnknownTarget(t *testing.T) {
	p := newPlanner()
	if err := p.Use(9, "gbuffer", true); !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("unknown target: want ErrUnknownTarget, got %v", err)
	}
}

func TestUseRejectsEmptyPass(t *testing.T) {
	p := newPlanner()
	mustRegister(t, p, 1, 4, impl.FormatRGBA8)
	if err := p.Use(1, "", true); !errors.Is(err, impl.ErrInvalidPass) {
		t.Fatalf("empty pass: want ErrInvalidPass, got %v", err)
	}
}

func TestPlanOrdersResolveBeforeFirstPass(t *testing.T) {
	p := newPlanner()
	mustRegister(t, p, 1, 4, impl.FormatRGBA8)
	mustRegister(t, p, 2, 2, impl.FormatDepth32F)
	if err := p.Use(1, "gbuffer", true); err != nil {
		t.Fatalf("use target 1: %v", err)
	}
	if err := p.Use(2, "shadow", true); err != nil {
		t.Fatalf("use target 2: %v", err)
	}
	ops, err := p.Plan([]string{"gbuffer", "shadow"})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(ops) != 2 {
		t.Fatalf("ops = %d, want 2", len(ops))
	}
	want := []impl.ResolveOp{
		{Target: 1, Samples: 4, Format: impl.FormatRGBA8, At: 0},
		{Target: 2, Samples: 2, Format: impl.FormatDepth32F, At: 1},
	}
	for i, op := range want {
		if ops[i] != op {
			t.Fatalf("op %d = %+v, want %+v", i, ops[i], op)
		}
	}
}

func TestPlanDeduplicatesSharedTarget(t *testing.T) {
	p := newPlanner()
	mustRegister(t, p, 1, 4, impl.FormatRGBA8)
	if err := p.Use(1, "gbuffer", true); err != nil {
		t.Fatalf("use gbuffer: %v", err)
	}
	if err := p.Use(1, "post", true); err != nil {
		t.Fatalf("use post: %v", err)
	}
	ops, err := p.Plan([]string{"gbuffer", "post"})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(ops) != 1 || ops[0].Target != 1 || ops[0].At != 0 {
		t.Fatalf("ops = %+v, want a single op for target 1 before pass 0", ops)
	}
}

func TestPlanSecondCallReusesSameFrame(t *testing.T) {
	p := newPlanner()
	mustRegister(t, p, 1, 4, impl.FormatRGBA8)
	if err := p.Use(1, "gbuffer", true); err != nil {
		t.Fatalf("use: %v", err)
	}
	first, err := p.Plan([]string{"gbuffer"})
	if err != nil {
		t.Fatalf("first plan: %v", err)
	}
	if len(first) != 1 {
		t.Fatalf("first plan ops = %d, want 1", len(first))
	}
	second, err := p.Plan([]string{"gbuffer"})
	if err != nil {
		t.Fatalf("second plan: %v", err)
	}
	if len(second) != 0 {
		t.Fatalf("second plan ops = %d, want 0 in the same frame", len(second))
	}
	if got := p.Stats().Scheduled; got != 1 {
		t.Fatalf("scheduled = %d, want 1", got)
	}
}

func TestPlanDefersOverBudget(t *testing.T) {
	p := impl.NewPlanner(impl.ResolveCaps{MaxTargets: 8, MaxSamples: 4, MaxResolvesPerFrame: 2})
	for i := uint32(1); i <= 3; i++ {
		mustRegister(t, p, i, 4, impl.FormatRGBA8)
	}
	passes := []string{"a", "b", "c"}
	for i, pass := range passes {
		if err := p.Use(uint32(i+1), pass, true); err != nil {
			t.Fatalf("use %s: %v", pass, err)
		}
	}
	ops, err := p.Plan(passes)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(ops) != 3 {
		t.Fatalf("ops = %d, want 3", len(ops))
	}
	if ops[0].Target != 1 || ops[0].At != 0 || ops[0].Deferred {
		t.Fatalf("op 0 = %+v, want target 1 before pass 0 without deferral", ops[0])
	}
	if ops[1].Target != 2 || ops[1].At != 1 || ops[1].Deferred {
		t.Fatalf("op 1 = %+v, want target 2 before pass 1 without deferral", ops[1])
	}
	if ops[2].Target != 3 || ops[2].At != 3 || !ops[2].Deferred {
		t.Fatalf("op 2 = %+v, want target 3 deferred to frame end", ops[2])
	}
	if got := p.Stats().Deferred; got != 1 {
		t.Fatalf("deferred = %d, want 1", got)
	}
}

func TestMarkResolvedIdempotent(t *testing.T) {
	p := newPlanner()
	mustRegister(t, p, 1, 4, impl.FormatRGBA8)
	if err := p.MarkResolved(1, 0); err != nil {
		t.Fatalf("first mark: %v", err)
	}
	if err := p.MarkResolved(1, 0); err != nil {
		t.Fatalf("repeated mark must be idempotent: %v", err)
	}
	if got := p.Stats().Resolved; got != 1 {
		t.Fatalf("resolved = %d, want 1", got)
	}
	if err := p.MarkResolved(9, 0); !errors.Is(err, impl.ErrUnknownTarget) {
		t.Fatalf("unknown target: want ErrUnknownTarget, got %v", err)
	}
	if err := p.BeginFrame(1); err != nil {
		t.Fatalf("begin frame 1: %v", err)
	}
	if err := p.MarkResolved(1, 0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("stale frame: want ErrFrameOrder, got %v", err)
	}
	if got := p.Stats().Resolved; got != 0 {
		t.Fatalf("resolved after new frame = %d, want 0", got)
	}
}

func TestInvalidateForcesReplan(t *testing.T) {
	p := newPlanner()
	mustRegister(t, p, 1, 4, impl.FormatRGBA8)
	if err := p.Use(1, "gbuffer", true); err != nil {
		t.Fatalf("use: %v", err)
	}
	first, err := p.Plan([]string{"gbuffer"})
	if err != nil || len(first) != 1 {
		t.Fatalf("first plan = %v err = %v, want one op", first, err)
	}
	if err := p.Invalidate(1); err != nil {
		t.Fatalf("invalidate: %v", err)
	}
	if err := p.Invalidate(1); err != nil {
		t.Fatalf("repeated invalidate: %v", err)
	}
	second, err := p.Plan([]string{"gbuffer"})
	if err != nil {
		t.Fatalf("replan: %v", err)
	}
	if len(second) != 1 || second[0].Target != 1 || second[0].At != 0 {
		t.Fatalf("replan = %+v, want one op before pass 0", second)
	}
}

func TestSnapshotRestoreKeepsPlan(t *testing.T) {
	p := newPlanner()
	mustRegister(t, p, 1, 4, impl.FormatRGBA8)
	mustRegister(t, p, 2, 2, impl.FormatDepth32F)
	if err := p.Use(1, "gbuffer", true); err != nil {
		t.Fatalf("use 1: %v", err)
	}
	if err := p.Use(2, "shadow", true); err != nil {
		t.Fatalf("use 2: %v", err)
	}
	ops, err := p.Plan([]string{"gbuffer", "shadow"})
	if err != nil || len(ops) != 2 {
		t.Fatalf("plan = %v err = %v, want two ops", ops, err)
	}
	before := p.Stats()
	snap := p.Snapshot()
	if len(snap.Targets) != 2 || len(snap.Scheduled) != 2 {
		t.Fatalf("snapshot = %+v, want two targets and two scheduled entries", snap)
	}
	if err := p.Invalidate(1); err != nil {
		t.Fatalf("invalidate 1: %v", err)
	}
	if err := p.Invalidate(2); err != nil {
		t.Fatalf("invalidate 2: %v", err)
	}
	if err := p.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := p.Stats(); got != before {
		t.Fatalf("stats after restore = %+v, want %+v", got, before)
	}
	if got := p.Frame(); got != 0 {
		t.Fatalf("frame after restore = %d, want 0", got)
	}
	again, err := p.Plan([]string{"gbuffer", "shadow"})
	if err != nil {
		t.Fatalf("plan after restore: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("plan after restore = %+v, want the restored schedule reused", again)
	}
}

func TestRestoreRejectsBadSnapshot(t *testing.T) {
	p := newPlanner()
	mustRegister(t, p, 1, 4, impl.FormatRGBA8)
	mustRegister(t, p, 2, 2, impl.FormatDepth32F)
	before := p.Stats()
	snap := p.Snapshot()
	if len(snap.Targets) != 2 {
		t.Fatalf("snapshot targets = %d, want 2", len(snap.Targets))
	}
	snap.Targets[0].Samples = 3
	if err := p.Restore(snap); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad samples: want ErrBadSnapshot, got %v", err)
	}
	if after := p.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
	if got := p.Stats().Targets; got != 2 {
		t.Fatalf("targets after rejected restore = %d, want 2", got)
	}
}

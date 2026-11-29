package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch53-go-game-b-14"
)

func st(res, state string, queue int) impl.ResourceState {
	var sk impl.StateKind
	switch state {
	case "undefined":
		sk = impl.StateUndefined
	case "vertex":
		sk = impl.StateVertexRead
	case "pixel":
		sk = impl.StatePixelWrite
	case "compute":
		sk = impl.StateComputeRead
	case "copy":
		sk = impl.StateCopySource
	}
	q := impl.QueueKind(queue)
	return impl.ResourceState{Resource: res, State: sk, Queue: q}
}

func TestDeclareRejectsEmptyPass(t *testing.T) {
	b := impl.NewBuilder(impl.BarrierLimits{MaxBarriers: 8, MaxPasses: 8})
	if err := b.Declare("", st("color", "undefined", 1), st("color", "pixel", 1)); !errors.Is(err, impl.ErrInvalidPass) {
		t.Fatalf("want ErrInvalidPass, got %v", err)
	}
}

func TestDeclareRejectsInvalidResource(t *testing.T) {
	b := impl.NewBuilder(impl.BarrierLimits{MaxBarriers: 8, MaxPasses: 8})
	err := b.Declare("opaque", st("albedo", "undefined", 1), st("normal", "vertex", 1))
	if !errors.Is(err, impl.ErrInvalidDecl) {
		t.Fatalf("mismatched resources: want ErrInvalidDecl, got %v", err)
	}
	err = b.Declare("opaque", st("", "undefined", 1), st("", "pixel", 1))
	if !errors.Is(err, impl.ErrInvalidDecl) {
		t.Fatalf("empty resource: want ErrInvalidDecl, got %v", err)
	}
	if got := len(b.Passes()); got != 0 {
		t.Fatalf("rejected declarations registered %d passes", got)
	}
}

func TestPlanEmitsOneBarrierPerPass(t *testing.T) {
	b := impl.NewBuilder(impl.BarrierLimits{MaxBarriers: 8, MaxPasses: 8})
	if err := b.Declare("opaque", st("color", "undefined", 1), st("color", "pixel", 1)); err != nil {
		t.Fatalf("declare opaque: %v", err)
	}
	if err := b.Declare("resolve", st("depth", "undefined", 1), st("depth", "copy", 3)); err != nil {
		t.Fatalf("declare resolve: %v", err)
	}
	ops, err := b.Plan([]string{"opaque", "resolve"})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(ops) != 2 {
		t.Fatalf("ops = %d, want 2", len(ops))
	}
	if ops[0].Pass != "opaque" || ops[0].From != st("color", "undefined", 1) || ops[0].To != st("color", "pixel", 1) {
		t.Fatalf("first op = %+v", ops[0])
	}
	if ops[1].Pass != "resolve" || ops[1].From != st("depth", "undefined", 1) || ops[1].To != st("depth", "copy", 3) {
		t.Fatalf("second op = %+v", ops[1])
	}
}

func TestPlanMergesAdjacentCompatible(t *testing.T) {
	b := impl.NewBuilder(impl.BarrierLimits{MaxBarriers: 8, MaxPasses: 8})
	if err := b.Declare("gbuffer", st("color", "undefined", 1), st("color", "vertex", 1)); err != nil {
		t.Fatalf("declare gbuffer: %v", err)
	}
	if err := b.Declare("lighting", st("color", "vertex", 1), st("color", "pixel", 1)); err != nil {
		t.Fatalf("declare lighting: %v", err)
	}
	ops, err := b.Plan([]string{"gbuffer", "lighting"})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(ops) != 1 {
		t.Fatalf("ops = %d, want 1: %+v", len(ops), ops)
	}
	if ops[0].Pass != "lighting" {
		t.Fatalf("merged barrier must stay on the last pass, got %q", ops[0].Pass)
	}
	if ops[0].From != st("color", "undefined", 1) || ops[0].To != st("color", "pixel", 1) {
		t.Fatalf("merged op = %+v", ops[0])
	}
}

func TestPlanKeepsDifferentResourcesApart(t *testing.T) {
	b := impl.NewBuilder(impl.BarrierLimits{MaxBarriers: 8, MaxPasses: 8})
	if err := b.Declare("compose", st("color", "undefined", 1), st("color", "pixel", 1)); err != nil {
		t.Fatalf("declare color: %v", err)
	}
	if err := b.Declare("compose", st("depth", "undefined", 1), st("depth", "pixel", 1)); err != nil {
		t.Fatalf("declare depth: %v", err)
	}
	ops, err := b.Plan([]string{"compose"})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(ops) != 2 {
		t.Fatalf("ops = %d, want 2: %+v", len(ops), ops)
	}
	if ops[0].From.Resource != "color" || ops[1].From.Resource != "depth" {
		t.Fatalf("declaration order not preserved: %+v", ops)
	}
}

func TestPlanRejectsIncompleteOrder(t *testing.T) {
	b := impl.NewBuilder(impl.BarrierLimits{MaxBarriers: 8, MaxPasses: 8})
	if err := b.Declare("a", st("color", "undefined", 1), st("color", "pixel", 1)); err != nil {
		t.Fatalf("declare a: %v", err)
	}
	if err := b.Declare("b", st("depth", "undefined", 1), st("depth", "pixel", 1)); err != nil {
		t.Fatalf("declare b: %v", err)
	}
	if _, err := b.Plan([]string{"a"}); !errors.Is(err, impl.ErrOrderMismatch) {
		t.Fatalf("want ErrOrderMismatch, got %v", err)
	}
}

func TestPlanRejectsDuplicateOrder(t *testing.T) {
	b := impl.NewBuilder(impl.BarrierLimits{MaxBarriers: 8, MaxPasses: 8})
	if err := b.Declare("a", st("color", "undefined", 1), st("color", "pixel", 1)); err != nil {
		t.Fatalf("declare a: %v", err)
	}
	if err := b.Declare("b", st("depth", "undefined", 1), st("depth", "pixel", 1)); err != nil {
		t.Fatalf("declare b: %v", err)
	}
	if _, err := b.Plan([]string{"a", "a", "b"}); !errors.Is(err, impl.ErrDuplicateOrder) {
		t.Fatalf("want ErrDuplicateOrder, got %v", err)
	}
}

func TestPlanRejectsUnknownPass(t *testing.T) {
	b := impl.NewBuilder(impl.BarrierLimits{MaxBarriers: 8, MaxPasses: 8})
	if err := b.Declare("a", st("color", "undefined", 1), st("color", "pixel", 1)); err != nil {
		t.Fatalf("declare a: %v", err)
	}
	if _, err := b.Plan([]string{"a", "ghost"}); !errors.Is(err, impl.ErrUnknownPass) {
		t.Fatalf("want ErrUnknownPass, got %v", err)
	}
}

func TestPlanEnforcesBudget(t *testing.T) {
	b := impl.NewBuilder(impl.BarrierLimits{MaxBarriers: 1, MaxPasses: 8})
	if err := b.Declare("a", st("color", "undefined", 1), st("color", "pixel", 1)); err != nil {
		t.Fatalf("declare a: %v", err)
	}
	if err := b.Declare("b", st("depth", "undefined", 1), st("depth", "pixel", 1)); err != nil {
		t.Fatalf("declare b: %v", err)
	}
	if _, err := b.Plan([]string{"a", "b"}); !errors.Is(err, impl.ErrBarrierBudget) {
		t.Fatalf("want ErrBarrierBudget, got %v", err)
	}
}

func TestDeclareLastWins(t *testing.T) {
	b := impl.NewBuilder(impl.BarrierLimits{MaxBarriers: 8, MaxPasses: 8})
	if err := b.Declare("tonemap", st("hdr", "undefined", 1), st("hdr", "vertex", 1)); err != nil {
		t.Fatalf("first declare: %v", err)
	}
	if err := b.Declare("tonemap", st("hdr", "undefined", 1), st("hdr", "pixel", 1)); err != nil {
		t.Fatalf("second declare: %v", err)
	}
	ops, err := b.Plan([]string{"tonemap"})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(ops) != 1 {
		t.Fatalf("ops = %d, want 1: %+v", len(ops), ops)
	}
	if ops[0].To != st("hdr", "pixel", 1) {
		t.Fatalf("last declaration must win, got %+v", ops[0])
	}
}

func TestMergeCollapsesCompatibleOps(t *testing.T) {
	b := impl.NewBuilder(impl.BarrierLimits{MaxBarriers: 8, MaxPasses: 8})
	ops := []impl.BarrierOp{
		{Pass: "a", From: st("color", "undefined", 1), To: st("color", "vertex", 1)},
		{Pass: "b", From: st("color", "vertex", 1), To: st("color", "pixel", 1)},
		{Pass: "c", From: st("depth", "undefined", 1), To: st("depth", "pixel", 1)},
	}
	merged, err := b.Merge(ops)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if len(merged) != 2 {
		t.Fatalf("merged = %d, want 2: %+v", len(merged), merged)
	}
	if merged[0].Pass != "b" || merged[0].From != st("color", "undefined", 1) || merged[0].To != st("color", "pixel", 1) {
		t.Fatalf("first merged op = %+v", merged[0])
	}
	if merged[1].From.Resource != "depth" {
		t.Fatalf("second merged op = %+v", merged[1])
	}
}

func TestMergeDoesNotCrossQueues(t *testing.T) {
	b := impl.NewBuilder(impl.BarrierLimits{MaxBarriers: 8, MaxPasses: 8})
	ops := []impl.BarrierOp{
		{Pass: "a", From: st("color", "undefined", 1), To: st("color", "compute", 2)},
		{Pass: "b", From: st("color", "compute", 2), To: st("color", "copy", 3)},
	}
	merged, err := b.Merge(ops)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if len(merged) != 2 {
		t.Fatalf("cross-queue barriers must stay split, got %+v", merged)
	}
}

func TestInsertAddsExtraBarrier(t *testing.T) {
	b := impl.NewBuilder(impl.BarrierLimits{MaxBarriers: 8, MaxPasses: 8})
	if err := b.Declare("compose", st("color", "undefined", 1), st("color", "pixel", 1)); err != nil {
		t.Fatalf("declare: %v", err)
	}
	extra := impl.BarrierOp{From: st("color", "pixel", 1), To: st("color", "compute", 2)}
	if err := b.Insert("compose", extra); err != nil {
		t.Fatalf("insert: %v", err)
	}
	ops, err := b.Plan([]string{"compose"})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(ops) != 2 {
		t.Fatalf("ops = %d, want 2: %+v", len(ops), ops)
	}
	if ops[1].Pass != "compose" || ops[1].To != st("color", "compute", 2) {
		t.Fatalf("inserted op = %+v", ops[1])
	}
}

func TestSnapshotRestoreSamePlan(t *testing.T) {
	b := impl.NewBuilder(impl.BarrierLimits{MaxBarriers: 8, MaxPasses: 8})
	if err := b.Declare("gbuffer", st("color", "undefined", 1), st("color", "vertex", 1)); err != nil {
		t.Fatalf("declare gbuffer: %v", err)
	}
	if err := b.Declare("lighting", st("color", "vertex", 1), st("color", "pixel", 1)); err != nil {
		t.Fatalf("declare lighting: %v", err)
	}
	before, err := b.Plan([]string{"gbuffer", "lighting"})
	if err != nil {
		t.Fatalf("plan before: %v", err)
	}
	snap := b.Snapshot()
	if err := b.Declare("lighting", st("color", "vertex", 1), st("color", "compute", 2)); err != nil {
		t.Fatalf("declare after snapshot: %v", err)
	}
	if err := b.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	after, err := b.Plan([]string{"gbuffer", "lighting"})
	if err != nil {
		t.Fatalf("plan after: %v", err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("plan changed across snapshot: %+v -> %+v", before, after)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	b := impl.NewBuilder(impl.BarrierLimits{MaxBarriers: 8, MaxPasses: 8})
	if err := b.Declare("opaque", st("color", "undefined", 1), st("color", "pixel", 1)); err != nil {
		t.Fatalf("declare: %v", err)
	}
	before, err := b.Plan([]string{"opaque"})
	if err != nil {
		t.Fatalf("plan before: %v", err)
	}
	bad := impl.BarrierSnapshot{
		Passes: []impl.PassDecl{{
			Pass: "opaque",
			Ops: []impl.BarrierOp{{
				Pass: "opaque",
				From: impl.ResourceState{State: impl.StateVertexRead, Queue: impl.QueueGraphics},
				To:   impl.ResourceState{Resource: "color", State: impl.StatePixelWrite, Queue: impl.QueueGraphics},
			}},
		}},
	}
	if err := b.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("want ErrBadSnapshot, got %v", err)
	}
	after, err := b.Plan([]string{"opaque"})
	if err != nil {
		t.Fatalf("plan after: %v", err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("rejected restore changed state: %+v -> %+v", before, after)
	}
}

package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-c-10"
)

func newRamp() *impl.Ramp {
	return impl.NewRamp(impl.RampConfig{MaxActive: 4, MaxDurSamples: 4000, Curve: impl.CurveLinear})
}

func phaseGain(curve impl.CurveKind, t float64) (float64, float64) {
	f := t
	if curve == impl.CurveEqualPower {
		f = math.Sin(t * math.Pi / 2)
	}
	return gainAtPhase(f * math.Pi / 2)
}

func gainAtPhase(phase float64) (float64, float64) {
	return math.Cos(phase), math.Sin(phase)
}

func wantGain(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("%s want %.9f got %.9f", label, want, got)
	}
}

func TestBeginRejectsBadArgs(t *testing.T) {
	r := newRamp()
	if _, err := r.Begin("a", "a", 1000, impl.CurveLinear); !errors.Is(err, impl.ErrBadVoices) {
		t.Fatalf("same voice want ErrBadVoices, got %v", err)
	}
	if _, err := r.Begin("", "b", 1000, impl.CurveLinear); !errors.Is(err, impl.ErrBadVoices) {
		t.Fatalf("empty from want ErrBadVoices, got %v", err)
	}
	if _, err := r.Begin("a", "", 1000, impl.CurveLinear); !errors.Is(err, impl.ErrBadVoices) {
		t.Fatalf("empty to want ErrBadVoices, got %v", err)
	}
	if _, err := r.Begin("a", "b", -1, impl.CurveLinear); !errors.Is(err, impl.ErrBadDuration) {
		t.Fatalf("negative duration want ErrBadDuration, got %v", err)
	}
	if _, err := r.Begin("a", "b", 4001, impl.CurveLinear); !errors.Is(err, impl.ErrBadDuration) {
		t.Fatalf("over MaxDurSamples want ErrBadDuration, got %v", err)
	}
	if _, err := r.Begin("a", "b", 1000, "bogus"); !errors.Is(err, impl.ErrBadCurve) {
		t.Fatalf("unknown curve want ErrBadCurve, got %v", err)
	}
	if r.Active() != 0 {
		t.Fatalf("rejected ramps must not be active, got %d", r.Active())
	}
}

func TestBeginTracksActive(t *testing.T) {
	r := newRamp()
	id1, err := r.Begin("a", "b", 1000, impl.CurveLinear)
	if err != nil {
		t.Fatalf("begin 1: %v", err)
	}
	id2, err := r.Begin("c", "d", 1000, impl.CurveLinear)
	if err != nil {
		t.Fatalf("begin 2: %v", err)
	}
	if id1 == id2 || id1 == 0 || id2 == 0 {
		t.Fatalf("ramp ids must be distinct and non-zero, got %d %d", id1, id2)
	}
	if r.Active() != 2 {
		t.Fatalf("active want 2 got %d", r.Active())
	}
	states := r.Ramps()
	if len(states) != 2 || states[0].ID >= states[1].ID {
		t.Fatalf("ramps must be sorted by id, got %+v", states)
	}
	if pos, ok := r.Position(id1); !ok || pos != 0 {
		t.Fatalf("fresh ramp position want 0/true, got %d/%v", pos, ok)
	}
}

func TestActiveLimitAndReentry(t *testing.T) {
	r := impl.NewRamp(impl.RampConfig{MaxActive: 1, MaxDurSamples: 4000, Curve: impl.CurveLinear})
	id, err := r.Begin("a", "b", 1000, impl.CurveLinear)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := r.Begin("c", "d", 1000, impl.CurveLinear); !errors.Is(err, impl.ErrTooManyRamps) {
		t.Fatalf("over MaxActive want ErrTooManyRamps, got %v", err)
	}
	same, err := r.Begin("a", "b", 500, impl.CurveLinear)
	if err != nil {
		t.Fatalf("reentry same pair: %v", err)
	}
	if same == id {
		t.Fatalf("reentry must hand out a new id, got %d", same)
	}
	if _, err := r.Begin("b", "a", 500, impl.CurveLinear); err != nil {
		t.Fatalf("reentry reversed pair: %v", err)
	}
	if r.Active() != 1 {
		t.Fatalf("pair reentry must replace, active got %d", r.Active())
	}
	if r.Completed() != 0 || r.Canceled() != 0 {
		t.Fatalf("superseded ramp must not count, completed=%d canceled=%d", r.Completed(), r.Canceled())
	}
}

func TestAdvanceMultipleRampsSorted(t *testing.T) {
	r := newRamp()
	if _, err := r.Begin("a", "b", 1000, impl.CurveLinear); err != nil {
		t.Fatalf("begin 1: %v", err)
	}
	if _, err := r.Begin("c", "d", 1000, impl.CurveLinear); err != nil {
		t.Fatalf("begin 2: %v", err)
	}
	pairs, err := r.Advance(250)
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if len(pairs) != 2 {
		t.Fatalf("pairs want 2 got %d", len(pairs))
	}
	if pairs[0].ID >= pairs[1].ID {
		t.Fatalf("pairs must be sorted by id, got %+v", pairs)
	}
	wantFrom, wantTo := phaseGain(impl.CurveLinear, 0.25)
	for _, p := range pairs {
		if p.Pos != 250 || p.Done {
			t.Fatalf("ramp %d pos want 250/not done, got %d/%v", p.ID, p.Pos, p.Done)
		}
		wantGain(t, "from", p.FromGain, wantFrom)
		wantGain(t, "to", p.ToGain, wantTo)
	}
}

func TestAdvanceLinearMidpoint(t *testing.T) {
	r := newRamp()
	if _, err := r.Begin("a", "b", 1000, impl.CurveLinear); err != nil {
		t.Fatalf("begin: %v", err)
	}
	pairs, err := r.Advance(500)
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if len(pairs) != 1 {
		t.Fatalf("pairs want 1 got %d", len(pairs))
	}
	p := pairs[0]
	wantFrom, wantTo := phaseGain(impl.CurveLinear, 0.5)
	wantGain(t, "from", p.FromGain, wantFrom)
	wantGain(t, "to", p.ToGain, wantTo)
	if p.From != "a" || p.To != "b" {
		t.Fatalf("voice pair mismatch: %+v", p)
	}
	if math.Abs(p.FromGain*p.FromGain+p.ToGain*p.ToGain-1) > 1e-9 {
		t.Fatalf("equal power broken: %f", p.FromGain*p.FromGain+p.ToGain*p.ToGain)
	}
	if r.Active() != 1 {
		t.Fatalf("active want 1 got %d", r.Active())
	}
}

func TestAdvanceCompletes(t *testing.T) {
	r := newRamp()
	id, err := r.Begin("a", "b", 1000, impl.CurveLinear)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := r.Advance(400); err != nil {
		t.Fatalf("advance 400: %v", err)
	}
	pairs, err := r.Advance(600)
	if err != nil {
		t.Fatalf("advance 600: %v", err)
	}
	if len(pairs) != 1 || !pairs[0].Done {
		t.Fatalf("ramp must complete, got %+v", pairs)
	}
	wantGain(t, "from", pairs[0].FromGain, 0)
	wantGain(t, "to", pairs[0].ToGain, 1)
	if r.Active() != 0 || r.Completed() != 1 {
		t.Fatalf("active/completed want 0/1 got %d/%d", r.Active(), r.Completed())
	}
	if _, ok := r.Position(id); ok {
		t.Fatal("completed ramp must not report a position")
	}
}

func TestAdvanceEqualPower(t *testing.T) {
	r := newRamp()
	if _, err := r.Begin("a", "b", 1000, impl.CurveEqualPower); err != nil {
		t.Fatalf("begin: %v", err)
	}
	pairs, err := r.Advance(500)
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	p := pairs[0]
	wantFrom, wantTo := phaseGain(impl.CurveEqualPower, 0.5)
	wantGain(t, "from", p.FromGain, wantFrom)
	wantGain(t, "to", p.ToGain, wantTo)
	if p.FromGain >= 0.5 {
		t.Fatalf("equal power curve must hold from gain under 0.5 at midpoint, got %f", p.FromGain)
	}
	if p.ToGain <= 0.85 {
		t.Fatalf("equal power curve must push to gain over 0.85 at midpoint, got %f", p.ToGain)
	}
	if math.Abs(p.FromGain*p.FromGain+p.ToGain*p.ToGain-1) > 1e-9 {
		t.Fatalf("equal power broken: %f", p.FromGain*p.FromGain+p.ToGain*p.ToGain)
	}
}

func TestSetCurveValidation(t *testing.T) {
	r := newRamp()
	if err := r.SetCurve("bogus"); !errors.Is(err, impl.ErrBadCurve) {
		t.Fatalf("unknown curve want ErrBadCurve, got %v", err)
	}
	if err := r.SetCurve(impl.CurveEqualPower); err != nil {
		t.Fatalf("set equal power: %v", err)
	}
	if err := r.SetCurve(impl.CurveLinear); err != nil {
		t.Fatalf("set linear: %v", err)
	}
}

func TestCancelReversesEnvelope(t *testing.T) {
	r := newRamp()
	id, err := r.Begin("a", "b", 1000, impl.CurveLinear)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	pairs, err := r.Advance(300)
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	atCancelFrom, atCancelTo := pairs[0].FromGain, pairs[0].ToGain
	if err := r.Cancel(id); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if r.Active() != 1 {
		t.Fatalf("cancel must keep the ramp alive until it returns, active=%d", r.Active())
	}
	held, err := r.Advance(0)
	if err != nil {
		t.Fatalf("advance 0: %v", err)
	}
	wantGain(t, "cancel from continuity", held[0].FromGain, atCancelFrom)
	wantGain(t, "cancel to continuity", held[0].ToGain, atCancelTo)
	half, err := r.Advance(150)
	if err != nil {
		t.Fatalf("advance 150: %v", err)
	}
	phase := 0.3 * math.Pi / 2 * 0.5
	wantFrom, wantTo := gainAtPhase(phase)
	wantGain(t, "reverse midpoint from", half[0].FromGain, wantFrom)
	wantGain(t, "reverse midpoint to", half[0].ToGain, wantTo)
	done, err := r.Advance(150)
	if err != nil {
		t.Fatalf("advance 150 again: %v", err)
	}
	if !done[0].Done {
		t.Fatalf("reverse ramp must finish, got %+v", done[0])
	}
	wantGain(t, "reverse end from", done[0].FromGain, 1)
	wantGain(t, "reverse end to", done[0].ToGain, 0)
	if r.Canceled() != 1 || r.Completed() != 0 || r.Active() != 0 {
		t.Fatalf("canceled/completed/active want 1/0/0 got %d/%d/%d", r.Canceled(), r.Completed(), r.Active())
	}
	if err := r.Cancel(999); !errors.Is(err, impl.ErrUnknownRamp) {
		t.Fatalf("unknown ramp want ErrUnknownRamp, got %v", err)
	}
}

func TestAdvanceRejectsNegative(t *testing.T) {
	r := newRamp()
	if _, err := r.Begin("a", "b", 1000, impl.CurveLinear); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := r.Advance(-1); !errors.Is(err, impl.ErrBadAdvance) {
		t.Fatalf("negative step want ErrBadAdvance, got %v", err)
	}
	pairs, err := r.Advance(0)
	if err != nil {
		t.Fatalf("advance 0: %v", err)
	}
	if len(pairs) != 1 || pairs[0].Pos != 0 {
		t.Fatalf("state must not move, got %+v", pairs)
	}
	if r.Active() != 1 {
		t.Fatalf("active want 1 got %d", r.Active())
	}
}

func TestReentryInheritsGains(t *testing.T) {
	r := newRamp()
	if _, err := r.Begin("a", "b", 1000, impl.CurveLinear); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := r.Advance(500); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if _, err := r.Begin("a", "b", 1000, impl.CurveLinear); err != nil {
		t.Fatalf("reentry: %v", err)
	}
	held, err := r.Advance(0)
	if err != nil {
		t.Fatalf("advance 0: %v", err)
	}
	wantFrom, wantTo := phaseGain(impl.CurveLinear, 0.5)
	wantGain(t, "inherited from", held[0].FromGain, wantFrom)
	wantGain(t, "inherited to", held[0].ToGain, wantTo)
	next, err := r.Advance(500)
	if err != nil {
		t.Fatalf("advance 500: %v", err)
	}
	wantFrom, wantTo = gainAtPhase(math.Pi/4 + (math.Pi/2-math.Pi/4)*0.5)
	wantGain(t, "handover from", next[0].FromGain, wantFrom)
	wantGain(t, "handover to", next[0].ToGain, wantTo)
	if r.Active() != 1 || r.Completed() != 0 || r.Canceled() != 0 {
		t.Fatalf("handover counters mismatch: active=%d completed=%d canceled=%d", r.Active(), r.Completed(), r.Canceled())
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	r := newRamp()
	id1, err := r.Begin("a", "b", 1000, impl.CurveLinear)
	if err != nil {
		t.Fatalf("begin 1: %v", err)
	}
	if _, err := r.Advance(400); err != nil {
		t.Fatalf("advance: %v", err)
	}
	id2, err := r.Begin("c", "d", 800, impl.CurveLinear)
	if err != nil {
		t.Fatalf("begin 2: %v", err)
	}
	if _, err := r.Advance(100); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if err := r.Cancel(id2); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	snap := r.Snapshot()
	if len(snap.Ramps) != 2 || snap.Completed != 0 || snap.Canceled != 0 {
		t.Fatalf("snapshot mismatch: %+v", snap)
	}
	g := newRamp()
	if err := g.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if g.Active() != 2 {
		t.Fatalf("restored active want 2 got %d", g.Active())
	}
	if pos, ok := g.Position(id1); !ok || pos != 400 {
		t.Fatalf("restored ramp1 position want 400/true, got %d/%v", pos, ok)
	}
	if pos, ok := g.Position(id2); !ok || pos != 0 {
		t.Fatalf("restored ramp2 position want 0/true, got %d/%v", pos, ok)
	}
	pairs, err := g.Advance(600)
	if err != nil {
		t.Fatalf("advance after restore: %v", err)
	}
	if len(pairs) != 2 {
		t.Fatalf("pairs want 2 got %d", len(pairs))
	}
	for _, p := range pairs {
		if !p.Done {
			t.Fatalf("both ramps must finish, got %+v", p)
		}
	}
	if g.Completed() != 1 || g.Canceled() != 1 || g.Active() != 0 {
		t.Fatalf("restored counters mismatch: completed=%d canceled=%d active=%d", g.Completed(), g.Canceled(), g.Active())
	}
}

func TestRestoreRejectsInvalidSnapshot(t *testing.T) {
	r := newRamp()
	good := impl.RampState{ID: 1, From: "a", To: "b", Dur: 1000, Pos: 0, Curve: impl.CurveLinear, Phi1: math.Pi / 2}
	badCurve := impl.RampSnapshot{Curve: "bogus", NextID: 2, Ramps: []impl.RampState{good}}
	if err := r.Restore(badCurve); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad curve want ErrBadSnapshot, got %v", err)
	}
	badDur := impl.RampSnapshot{Curve: impl.CurveLinear, NextID: 2, Ramps: []impl.RampState{{ID: 1, From: "a", To: "b", Dur: 0, Pos: 0, Curve: impl.CurveLinear}}}
	if err := r.Restore(badDur); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("zero duration want ErrBadSnapshot, got %v", err)
	}
	badPos := impl.RampSnapshot{Curve: impl.CurveLinear, NextID: 2, Ramps: []impl.RampState{{ID: 1, From: "a", To: "b", Dur: 100, Pos: 101, Curve: impl.CurveLinear}}}
	if err := r.Restore(badPos); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("pos over dur want ErrBadSnapshot, got %v", err)
	}
	badCount := impl.RampSnapshot{Curve: impl.CurveLinear, NextID: 2, Completed: -1}
	if err := r.Restore(badCount); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("negative counter want ErrBadSnapshot, got %v", err)
	}
	if r.Active() != 0 {
		t.Fatalf("failed restore must not change state, active=%d", r.Active())
	}
}

func TestDurationLimit(t *testing.T) {
	r := newRamp()
	id, err := r.Begin("a", "b", 4000, impl.CurveLinear)
	if err != nil {
		t.Fatalf("duration at limit must be accepted: %v", err)
	}
	pairs, err := r.Advance(4000)
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if !pairs[0].Done {
		t.Fatalf("ramp at limit must finish, got %+v", pairs[0])
	}
	if r.Completed() != 1 {
		t.Fatalf("completed want 1 got %d", r.Completed())
	}
	if _, ok := r.Position(id); ok {
		t.Fatal("finished ramp must not report a position")
	}
	if _, err := r.Begin("c", "d", 4001, impl.CurveLinear); !errors.Is(err, impl.ErrBadDuration) {
		t.Fatalf("over limit want ErrBadDuration, got %v", err)
	}
}

func TestConcurrentAdvanceSumsProgress(t *testing.T) {
	r := newRamp()
	id, err := r.Begin("a", "b", 1000, impl.CurveLinear)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	const workers = 8
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := r.Advance(100); err != nil {
				t.Errorf("advance: %v", err)
			}
		}()
	}
	wg.Wait()
	pos, ok := r.Position(id)
	if !ok || pos != 800 {
		t.Fatalf("position want 800/true got %d/%v", pos, ok)
	}
	if r.Active() != 1 {
		t.Fatalf("active want 1 got %d", r.Active())
	}
	pairs, err := r.Advance(0)
	if err != nil {
		t.Fatalf("advance 0: %v", err)
	}
	wantFrom, wantTo := phaseGain(impl.CurveLinear, 0.8)
	wantGain(t, "concurrent from", pairs[0].FromGain, wantFrom)
	wantGain(t, "concurrent to", pairs[0].ToGain, wantTo)
}

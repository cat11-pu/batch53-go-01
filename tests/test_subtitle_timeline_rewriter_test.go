package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-game-c-09"
)

func newTimeline() *impl.Timeline {
	return impl.NewTimeline(impl.TimelineConfig{
		MaxCues:     6,
		MaxSpan:     60 * time.Second,
		MinDuration: 300 * time.Millisecond,
		MinGap:      100 * time.Millisecond,
	})
}

func cue(id string, startMs, endMs int) impl.Cue {
	return impl.Cue{
		ID:    id,
		Start: time.Duration(startMs) * time.Millisecond,
		End:   time.Duration(endMs) * time.Millisecond,
		Text:  id,
	}
}

func ms(v int) time.Duration {
	return time.Duration(v) * time.Millisecond
}

func TestUpsertRejectsBadCue(t *testing.T) {
	tl := newTimeline()
	if err := tl.Upsert(impl.Cue{Start: ms(0), End: ms(100)}); !errors.Is(err, impl.ErrBadCue) {
		t.Fatalf("empty id want ErrBadCue, got %v", err)
	}
	if err := tl.Upsert(cue("zero", 1000, 1000)); !errors.Is(err, impl.ErrBadCue) {
		t.Fatalf("empty range want ErrBadCue, got %v", err)
	}
	if err := tl.Upsert(cue("back", 2000, 1500)); !errors.Is(err, impl.ErrBadCue) {
		t.Fatalf("reversed range want ErrBadCue, got %v", err)
	}
	if err := tl.Upsert(cue("neg", -100, 500)); !errors.Is(err, impl.ErrBadCue) {
		t.Fatalf("negative start want ErrBadCue, got %v", err)
	}
	if got := tl.Count(); got != 0 {
		t.Fatalf("rejected cues must not be stored, got %d", got)
	}
	if err := tl.Upsert(cue("ok", 1000, 2000)); err != nil {
		t.Fatalf("valid cue rejected: %v", err)
	}
	if got := tl.Count(); got != 1 {
		t.Fatalf("count want 1 got %d", got)
	}
}

func TestUpsertReplacesAndSorts(t *testing.T) {
	tl := newTimeline()
	if err := tl.Upsert(cue("b", 2000, 2500)); err != nil {
		t.Fatalf("upsert b: %v", err)
	}
	if err := tl.Upsert(cue("a", 1000, 1500)); err != nil {
		t.Fatalf("upsert a: %v", err)
	}
	cues := tl.Cues()
	if len(cues) != 2 || cues[0].ID != "a" || cues[1].ID != "b" {
		t.Fatalf("cues must be sorted by start, got %+v", cues)
	}
	if err := tl.Upsert(cue("b", 400, 900)); err != nil {
		t.Fatalf("replace b: %v", err)
	}
	if tl.Count() != 2 {
		t.Fatalf("replace must not grow count, got %d", tl.Count())
	}
	cues = tl.Cues()
	if cues[0].ID != "b" || cues[0].Start != ms(400) {
		t.Fatalf("replaced cue must move to front, got %+v", cues[0])
	}
	cues[0].Start = ms(99999)
	if tl.Cues()[0].Start != ms(400) {
		t.Fatal("Cues must return a copy")
	}
}

func TestUpsertEnforcesLimits(t *testing.T) {
	tl := impl.NewTimeline(impl.TimelineConfig{
		MaxCues:     2,
		MaxSpan:     5 * time.Second,
		MinDuration: 300 * time.Millisecond,
		MinGap:      100 * time.Millisecond,
	})
	if err := tl.Upsert(cue("a", 0, 500)); err != nil {
		t.Fatalf("upsert a: %v", err)
	}
	if err := tl.Upsert(cue("b", 1000, 1500)); err != nil {
		t.Fatalf("upsert b: %v", err)
	}
	if err := tl.Upsert(cue("c", 2000, 2500)); !errors.Is(err, impl.ErrOutOfRange) {
		t.Fatalf("over MaxCues want ErrOutOfRange, got %v", err)
	}
	if err := tl.Upsert(cue("a", 0, 800)); err != nil {
		t.Fatalf("replacing existing cue must not hit the cap: %v", err)
	}
	span := impl.NewTimeline(impl.TimelineConfig{
		MaxCues:     6,
		MaxSpan:     5 * time.Second,
		MinDuration: 300 * time.Millisecond,
		MinGap:      100 * time.Millisecond,
	})
	if err := span.Upsert(cue("a", 0, 500)); err != nil {
		t.Fatalf("upsert a: %v", err)
	}
	if err := span.Upsert(cue("far", 9000, 9500)); !errors.Is(err, impl.ErrOutOfRange) {
		t.Fatalf("over MaxSpan want ErrOutOfRange, got %v", err)
	}
	if span.Count() != 1 {
		t.Fatalf("overflowing cue must not be stored, got %d", span.Count())
	}
}

func TestShiftMovesAllCues(t *testing.T) {
	tl := newTimeline()
	if err := tl.Upsert(cue("a", 1000, 2000)); err != nil {
		t.Fatalf("upsert a: %v", err)
	}
	if err := tl.Upsert(cue("b", 3000, 4000)); err != nil {
		t.Fatalf("upsert b: %v", err)
	}
	got, err := tl.Shift(ms(500))
	if err != nil {
		t.Fatalf("shift: %v", err)
	}
	if got.Shifted != 2 || got.Clamped != 0 || got.Skipped != 0 {
		t.Fatalf("shift ledger want 2/0/0 got %+v", got)
	}
	cues := tl.Cues()
	if cues[0].Start != ms(1500) || cues[0].End != ms(2500) {
		t.Fatalf("a want 1500..2500 got %v..%v", cues[0].Start, cues[0].End)
	}
	if cues[1].Start != ms(3500) || cues[1].End != ms(4500) {
		t.Fatalf("b want 3500..4500 got %v..%v", cues[1].Start, cues[1].End)
	}
}

func TestShiftClampsNegativeStart(t *testing.T) {
	tl := newTimeline()
	if err := tl.Upsert(cue("a", 1000, 2000)); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	got, err := tl.Shift(ms(-1500))
	if err != nil {
		t.Fatalf("shift: %v", err)
	}
	if got.Shifted != 1 || got.Clamped != 1 {
		t.Fatalf("shift ledger want shifted=1 clamped=1, got %+v", got)
	}
	cues := tl.Cues()
	if cues[0].Start != 0 {
		t.Fatalf("negative start must clamp to zero, got %v", cues[0].Start)
	}
	if cues[0].End != ms(500) {
		t.Fatalf("clamped cue must keep its duration, end want 500ms got %v", cues[0].End)
	}
	if tl.Clamped() != 1 {
		t.Fatalf("clamped ledger want 1 got %d", tl.Clamped())
	}
}

func TestScaleAroundAnchor(t *testing.T) {
	tl := newTimeline()
	if err := tl.Upsert(cue("a", 2000, 3000)); err != nil {
		t.Fatalf("upsert a: %v", err)
	}
	if err := tl.Upsert(cue("b", 4000, 6000)); err != nil {
		t.Fatalf("upsert b: %v", err)
	}
	if err := tl.Scale(ms(1000), 2.0); err != nil {
		t.Fatalf("scale: %v", err)
	}
	cues := tl.Cues()
	if cues[0].Start != ms(3000) || cues[0].End != ms(5000) {
		t.Fatalf("a want 3000..5000 got %v..%v", cues[0].Start, cues[0].End)
	}
	if cues[1].Start != ms(7000) || cues[1].End != ms(11000) {
		t.Fatalf("b want 7000..11000 got %v..%v", cues[1].Start, cues[1].End)
	}
	if err := tl.Scale(0, 0); !errors.Is(err, impl.ErrBadScale) {
		t.Fatalf("zero factor want ErrBadScale, got %v", err)
	}
	if err := tl.Scale(0, -1.5); !errors.Is(err, impl.ErrBadScale) {
		t.Fatalf("negative factor want ErrBadScale, got %v", err)
	}
	if tl.Cues()[0].Start != ms(3000) {
		t.Fatalf("rejected scale must not move cues, got %v", tl.Cues()[0].Start)
	}
}

func TestScaleRejectsOverflow(t *testing.T) {
	tl := impl.NewTimeline(impl.TimelineConfig{
		MaxCues:     6,
		MaxSpan:     5 * time.Second,
		MinDuration: 300 * time.Millisecond,
		MinGap:      100 * time.Millisecond,
	})
	if err := tl.Upsert(cue("a", 4000, 5000)); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := tl.Scale(0, 3.0); !errors.Is(err, impl.ErrOutOfRange) {
		t.Fatalf("over MaxSpan want ErrOutOfRange, got %v", err)
	}
	if tl.Cues()[0].Start != ms(4000) || tl.Cues()[0].End != ms(5000) {
		t.Fatalf("rejected scale must not move cues, got %v..%v", tl.Cues()[0].Start, tl.Cues()[0].End)
	}
	if err := tl.Scale(0, 1.0); err != nil {
		t.Fatalf("identity scale rejected: %v", err)
	}
}

func TestResolveOverlapsMovesCues(t *testing.T) {
	tl := newTimeline()
	for _, c := range []impl.Cue{cue("a", 1000, 2000), cue("b", 1500, 2500), cue("c", 2400, 2800)} {
		if err := tl.Upsert(c); err != nil {
			t.Fatalf("upsert %s: %v", c.ID, err)
		}
	}
	if got := tl.ResolveOverlaps(ms(100)); got != 2 {
		t.Fatalf("resolve want 2 cue moves, got %d", got)
	}
	cues := tl.Cues()
	if cues[0].Start != ms(1000) || cues[0].End != ms(2000) {
		t.Fatalf("a must stay put, got %v..%v", cues[0].Start, cues[0].End)
	}
	if cues[1].Start != ms(2100) || cues[1].End != ms(3100) {
		t.Fatalf("b want 2100..3100 got %v..%v", cues[1].Start, cues[1].End)
	}
	if cues[2].Start != ms(3200) || cues[2].End != ms(3600) {
		t.Fatalf("c want 3200..3600 got %v..%v", cues[2].Start, cues[2].End)
	}
}

func TestResolveOverlapsExtendsShortCue(t *testing.T) {
	tl := newTimeline()
	if err := tl.Upsert(cue("short", 1000, 1100)); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if got := tl.ResolveOverlaps(ms(100)); got != 1 {
		t.Fatalf("short cue want 1 extension, got %d", got)
	}
	cues := tl.Cues()
	if cues[0].Start != ms(1000) {
		t.Fatalf("extension must keep start, got %v", cues[0].Start)
	}
	if cues[0].End != ms(1300) {
		t.Fatalf("short cue must extend to MinDuration, end want 1300ms got %v", cues[0].End)
	}
}

func TestValidateReportsIssues(t *testing.T) {
	tl := newTimeline()
	for _, c := range []impl.Cue{cue("a", 1000, 2000), cue("b", 1500, 2500), cue("c", 3000, 3100)} {
		if err := tl.Upsert(c); err != nil {
			t.Fatalf("upsert %s: %v", c.ID, err)
		}
	}
	issues := tl.Validate()
	if len(issues) != 2 {
		t.Fatalf("want 2 issues got %d: %+v", len(issues), issues)
	}
	kinds := make(map[string]string, len(issues))
	for _, is := range issues {
		kinds[is.CueID] = is.Kind
	}
	if kinds["b"] != impl.IssueOverlap {
		t.Fatalf("b want overlap issue, got %q", kinds["b"])
	}
	if kinds["c"] != impl.IssueTooShort {
		t.Fatalf("c want too_short issue, got %q", kinds["c"])
	}
	if err := tl.Remove("b"); err != nil {
		t.Fatalf("remove b: %v", err)
	}
	if err := tl.Remove("c"); err != nil {
		t.Fatalf("remove c: %v", err)
	}
	if err := tl.Remove("b"); !errors.Is(err, impl.ErrUnknownCue) {
		t.Fatalf("missing cue want ErrUnknownCue, got %v", err)
	}
	if err := tl.Upsert(cue("d", 3000, 3400)); err != nil {
		t.Fatalf("upsert d: %v", err)
	}
	if got := len(tl.Validate()); got != 0 {
		t.Fatalf("clean timeline want no issues, got %d", got)
	}
}

func TestApplyIsIdempotent(t *testing.T) {
	tl := newTimeline()
	if err := tl.Upsert(cue("a", 1000, 2000)); err != nil {
		t.Fatalf("upsert a: %v", err)
	}
	if err := tl.Upsert(cue("b", 3000, 4000)); err != nil {
		t.Fatalf("upsert b: %v", err)
	}
	op := impl.TimelineOp{OpID: "op-shift-1", Kind: impl.OpShift, Delta: ms(500)}
	first, err := tl.Apply(op)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if first.Replayed || first.Changed != 2 {
		t.Fatalf("first apply want changed=2 replayed=false, got %+v", first)
	}
	second, err := tl.Apply(op)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !second.Replayed || second.Changed != 0 {
		t.Fatalf("replay want replayed=true changed=0, got %+v", second)
	}
	if tl.Cues()[0].Start != ms(1500) {
		t.Fatalf("replay must not shift twice, start got %v", tl.Cues()[0].Start)
	}
	if !tl.HasApplied("op-shift-1") {
		t.Fatal("applied op must be recorded")
	}
}

func TestApplyRejectsBadOp(t *testing.T) {
	tl := newTimeline()
	if err := tl.Upsert(cue("a", 1000, 2000)); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if _, err := tl.Apply(impl.TimelineOp{Kind: impl.OpShift, Delta: 500}); !errors.Is(err, impl.ErrBadOp) {
		t.Fatalf("empty op id want ErrBadOp, got %v", err)
	}
	if _, err := tl.Apply(impl.TimelineOp{OpID: "bad-kind", Kind: "fade"}); !errors.Is(err, impl.ErrBadOp) {
		t.Fatalf("unknown kind want ErrBadOp, got %v", err)
	}
	if _, err := tl.Apply(impl.TimelineOp{OpID: "bad-scale", Kind: impl.OpScale, Anchor: 0, Factor: 0}); !errors.Is(err, impl.ErrBadScale) {
		t.Fatalf("zero factor want ErrBadScale, got %v", err)
	}
	if tl.HasApplied("bad-scale") {
		t.Fatal("failed op must not be recorded as applied")
	}
	if _, err := tl.Apply(impl.TimelineOp{OpID: "bad-scale", Kind: impl.OpScale, Anchor: 0, Factor: 1}); err != nil {
		t.Fatalf("retry with valid factor: %v", err)
	}
	if !tl.HasApplied("bad-scale") {
		t.Fatal("successful retry must be recorded")
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	tl := newTimeline()
	if err := tl.Upsert(cue("a", 1000, 2000)); err != nil {
		t.Fatalf("upsert a: %v", err)
	}
	if err := tl.Upsert(cue("b", 3000, 4000)); err != nil {
		t.Fatalf("upsert b: %v", err)
	}
	if _, err := tl.Shift(ms(-1500)); err != nil {
		t.Fatalf("shift: %v", err)
	}
	if _, err := tl.Apply(impl.TimelineOp{OpID: "op-up", Kind: impl.OpShift, Delta: ms(200)}); err != nil {
		t.Fatalf("apply: %v", err)
	}
	snap := tl.Snapshot()
	if len(snap.Cues) != 2 || len(snap.AppliedOps) != 1 || snap.Clamped != 1 {
		t.Fatalf("snapshot mismatch: %+v", snap)
	}
	g := newTimeline()
	if err := g.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if g.Count() != 2 || g.Clamped() != 1 {
		t.Fatalf("restored counts mismatch: count=%d clamped=%d", g.Count(), g.Clamped())
	}
	if !g.HasApplied("op-up") {
		t.Fatal("applied op must survive restore")
	}
	replay, err := g.Apply(impl.TimelineOp{OpID: "op-up", Kind: impl.OpShift, Delta: ms(200)})
	if err != nil {
		t.Fatalf("replay after restore: %v", err)
	}
	if !replay.Replayed {
		t.Fatal("op must be treated as replayed after restore")
	}
	cues := g.Cues()
	if cues[1].Start != ms(1700) || cues[1].End != ms(2700) {
		t.Fatalf("b want 1700..2700 got %v..%v", cues[1].Start, cues[1].End)
	}
}

func TestRestoreRejectsInvalidSnapshot(t *testing.T) {
	tl := newTimeline()
	duplicate := impl.TimelineSnapshot{Cues: []impl.Cue{cue("a", 1000, 2000), cue("a", 3000, 4000)}}
	if err := tl.Restore(duplicate); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("duplicate cue ids want ErrBadSnapshot, got %v", err)
	}
	empty := impl.TimelineSnapshot{Cues: []impl.Cue{cue("a", 2000, 2000)}}
	if err := tl.Restore(empty); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty range want ErrBadSnapshot, got %v", err)
	}
	negative := impl.TimelineSnapshot{Cues: []impl.Cue{cue("a", 1000, 2000)}, Clamped: -1}
	if err := tl.Restore(negative); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("negative clamped want ErrBadSnapshot, got %v", err)
	}
	if tl.Count() != 0 {
		t.Fatalf("failed restore must not change state, got %d cues", tl.Count())
	}
}

func TestConcurrentApplySameOpOnce(t *testing.T) {
	tl := newTimeline()
	if err := tl.Upsert(cue("a", 1000, 2000)); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	op := impl.TimelineOp{OpID: "op-race", Kind: impl.OpShift, Delta: ms(500)}
	const workers = 8
	var wg sync.WaitGroup
	results := make([]impl.Result, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = tl.Apply(op)
		}(i)
	}
	wg.Wait()
	fresh := 0
	for i, res := range results {
		if errs[i] != nil {
			t.Fatalf("worker %d: %v", i, errs[i])
		}
		if !res.Replayed {
			fresh++
		}
	}
	if fresh != 1 {
		t.Fatalf("want exactly 1 first application, got %d", fresh)
	}
	if tl.Cues()[0].Start != ms(1500) {
		t.Fatalf("op must apply once, start got %v", tl.Cues()[0].Start)
	}
}

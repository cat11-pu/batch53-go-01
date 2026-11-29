package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-game-c-08"
)

func newFollower() *impl.RenderClockFollower {
	return impl.NewRenderClockFollower(impl.FollowerConfig{
		SampleRate:  1000,
		TierSlow:    40 * time.Millisecond,
		TierHard:    120 * time.Millisecond,
		DriftBudget: 300 * time.Millisecond,
		MaxQueued:   4,
		MaxSpan:     2 * time.Second,
		BlankGap:    100 * time.Millisecond,
	})
}

func frame(id string, ptsMs int) impl.VideoFrame {
	return impl.VideoFrame{
		ID:       id,
		PTS:      time.Duration(ptsMs) * time.Millisecond,
		Duration: 40 * time.Millisecond,
	}
}

func TestEnqueueRejectsBadFrame(t *testing.T) {
	f := newFollower()
	if err := f.Enqueue(impl.VideoFrame{PTS: time.Millisecond, Duration: time.Millisecond}); !errors.Is(err, impl.ErrBadFrame) {
		t.Fatalf("empty id want ErrBadFrame, got %v", err)
	}
	if err := f.Enqueue(impl.VideoFrame{ID: "neg", PTS: -time.Millisecond, Duration: time.Millisecond}); !errors.Is(err, impl.ErrBadFrame) {
		t.Fatalf("negative pts want ErrBadFrame, got %v", err)
	}
	if err := f.Enqueue(impl.VideoFrame{ID: "zero-dur", PTS: time.Millisecond}); !errors.Is(err, impl.ErrBadFrame) {
		t.Fatalf("zero duration want ErrBadFrame, got %v", err)
	}
	if got := f.Pending(); got != 0 {
		t.Fatalf("rejected frames must not queue, got %d", got)
	}
	if err := f.Enqueue(frame("ok", 100)); err != nil {
		t.Fatalf("valid frame rejected: %v", err)
	}
	if got := f.Pending(); got != 1 {
		t.Fatalf("pending want 1 got %d", got)
	}
}

func TestEnqueueRejectsDuplicateFrame(t *testing.T) {
	f := newFollower()
	if err := f.Enqueue(frame("dup", 100)); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if err := f.Enqueue(frame("dup", 140)); !errors.Is(err, impl.ErrDuplicateFrame) {
		t.Fatalf("queued duplicate want ErrDuplicateFrame, got %v", err)
	}
	if got := f.Pending(); got != 1 {
		t.Fatalf("duplicate must not queue twice, got %d", got)
	}
	if _, act, ok := f.Next(100); !ok || act != impl.ActionRender {
		t.Fatalf("render want ok, got ok=%v action=%v", ok, act)
	}
	if err := f.Enqueue(frame("dup", 200)); !errors.Is(err, impl.ErrDuplicateFrame) {
		t.Fatalf("presented duplicate want ErrDuplicateFrame, got %v", err)
	}
}

func TestNextRendersDueFrameInOrder(t *testing.T) {
	f := newFollower()
	if err := f.Enqueue(frame("b", 200)); err != nil {
		t.Fatalf("enqueue b: %v", err)
	}
	if err := f.Enqueue(frame("a", 100)); err != nil {
		t.Fatalf("enqueue a: %v", err)
	}
	got, act, ok := f.Next(100)
	if !ok || act != impl.ActionRender {
		t.Fatalf("want render, got ok=%v action=%v", ok, act)
	}
	if got.ID != "a" {
		t.Fatalf("earliest pts must render first, got %q", got.ID)
	}
	if _, act, ok := f.Next(150); ok || act != impl.ActionWait {
		t.Fatalf("frame not due yet, got ok=%v action=%v", ok, act)
	}
	got, act, ok = f.Next(210)
	if !ok || act != impl.ActionRender || got.ID != "b" {
		t.Fatalf("want b rendered, got id=%q ok=%v action=%v", got.ID, ok, act)
	}
	if f.Presented() != 2 || f.Pending() != 0 {
		t.Fatalf("counters mismatch: presented=%d pending=%d", f.Presented(), f.Pending())
	}
}

func TestNextHoldsBeforeDueTime(t *testing.T) {
	f := newFollower()
	if err := f.Enqueue(frame("late", 500)); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	got, act, ok := f.Next(400)
	if ok {
		t.Fatalf("frame at 500ms must not render at 400ms, got %q", got.ID)
	}
	if act != impl.ActionWait {
		t.Fatalf("want ActionWait got %v", act)
	}
	if f.Presented() != 0 || f.Pending() != 1 {
		t.Fatalf("counters mismatch: presented=%d pending=%d", f.Presented(), f.Pending())
	}
}

func TestNextRendersSlightlyLateFrame(t *testing.T) {
	f := newFollower()
	if err := f.Enqueue(frame("a", 100)); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	got, act, ok := f.Next(130)
	if !ok || act != impl.ActionRender || got.ID != "a" {
		t.Fatalf("late 30ms must render, got id=%q ok=%v action=%v", got.ID, ok, act)
	}
	if f.Adjusted() != 0 {
		t.Fatalf("within soft tier must not adjust, got %d", f.Adjusted())
	}
	if f.Dropped() != 0 {
		t.Fatalf("within soft tier must not drop, got %d", f.Dropped())
	}
}

func TestNextAdjustsWithinSoftTier(t *testing.T) {
	f := newFollower()
	if err := f.Enqueue(frame("a", 100)); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if _, act, ok := f.Next(180); !ok || act != impl.ActionRender {
		t.Fatalf("late 80ms must still render, got ok=%v action=%v", ok, act)
	}
	if f.Adjusted() != 1 {
		t.Fatalf("soft tier adjust want 1 got %d", f.Adjusted())
	}
	if err := f.Enqueue(frame("b", 300)); err != nil {
		t.Fatalf("enqueue b: %v", err)
	}
	if got, act, ok := f.Next(310); !ok || act != impl.ActionRender || got.ID != "b" {
		t.Fatalf("want b rendered, got id=%q ok=%v action=%v", got.ID, ok, act)
	}
	if f.Adjusted() != 1 {
		t.Fatalf("on-time frame must not adjust, got %d", f.Adjusted())
	}
}

func TestNextDropsBeyondHardTier(t *testing.T) {
	f := newFollower()
	if err := f.Enqueue(frame("a", 100)); err != nil {
		t.Fatalf("enqueue a: %v", err)
	}
	if err := f.Enqueue(frame("b", 400)); err != nil {
		t.Fatalf("enqueue b: %v", err)
	}
	if err := f.Enqueue(frame("c", 900)); err != nil {
		t.Fatalf("enqueue c: %v", err)
	}
	if _, act, ok := f.Next(300); !ok || act != impl.ActionDrop {
		t.Fatalf("late 200ms want drop, got ok=%v action=%v", ok, act)
	}
	if f.Dropped() != 1 || f.Drift() != 200*time.Millisecond {
		t.Fatalf("want dropped=1 drift=200ms, got dropped=%d drift=%v", f.Dropped(), f.Drift())
	}
	if f.Rebases() != 0 {
		t.Fatalf("drift 200ms under budget 300ms must not rebase, got %d", f.Rebases())
	}
	if _, act, ok := f.Next(650); !ok || act != impl.ActionDrop {
		t.Fatalf("second late frame want drop, got ok=%v action=%v", ok, act)
	}
	if f.Dropped() != 2 {
		t.Fatalf("dropped want 2 got %d", f.Dropped())
	}
	if f.Drift() != 0 || f.Rebases() != 1 {
		t.Fatalf("drift over budget must rebase and clear, got drift=%v rebases=%d", f.Drift(), f.Rebases())
	}
	if f.Pending() != 1 {
		t.Fatalf("only c may survive, got %d pending", f.Pending())
	}
	got, act, ok := f.Next(1350)
	if !ok || act != impl.ActionRender || got.ID != "c" {
		t.Fatalf("rebased c must render at 1350ms, got id=%q ok=%v action=%v", got.ID, ok, act)
	}
}

func TestRebaseAlignsPendingFrames(t *testing.T) {
	f := newFollower()
	if err := f.Enqueue(frame("a", 100)); err != nil {
		t.Fatalf("enqueue a: %v", err)
	}
	if err := f.Enqueue(frame("b", 500)); err != nil {
		t.Fatalf("enqueue b: %v", err)
	}
	if _, act, ok := f.Next(300); !ok || act != impl.ActionDrop {
		t.Fatalf("want drop, got ok=%v action=%v", ok, act)
	}
	if f.Drift() != 200*time.Millisecond {
		t.Fatalf("drift want 200ms got %v", f.Drift())
	}
	if err := f.Rebase(-1); !errors.Is(err, impl.ErrBadClock) {
		t.Fatalf("negative clock want ErrBadClock, got %v", err)
	}
	if err := f.Rebase(600); err != nil {
		t.Fatalf("rebase: %v", err)
	}
	if f.Drift() != 0 {
		t.Fatalf("drift must clear after rebase, got %v", f.Drift())
	}
	if f.Rebases() != 1 {
		t.Fatalf("rebases want 1 got %d", f.Rebases())
	}
	if _, _, ok := f.Next(680); ok {
		t.Fatal("rebased frame at 700ms must not be due at 680ms")
	}
	got, act, ok := f.Next(710)
	if !ok || act != impl.ActionRender || got.ID != "b" {
		t.Fatalf("want b rendered after rebase, got id=%q ok=%v action=%v", got.ID, ok, act)
	}
}

func TestSetDriftTiersValidation(t *testing.T) {
	f := newFollower()
	if err := f.SetDriftTiers(0, 100*time.Millisecond); !errors.Is(err, impl.ErrBadTiers) {
		t.Fatalf("zero slow tier want ErrBadTiers, got %v", err)
	}
	if err := f.SetDriftTiers(100*time.Millisecond, 100*time.Millisecond); !errors.Is(err, impl.ErrBadTiers) {
		t.Fatalf("equal tiers want ErrBadTiers, got %v", err)
	}
	if err := f.SetDriftTiers(120*time.Millisecond, 40*time.Millisecond); !errors.Is(err, impl.ErrBadTiers) {
		t.Fatalf("inverted tiers want ErrBadTiers, got %v", err)
	}
	if err := f.SetDriftTiers(10*time.Millisecond, 20*time.Millisecond); err != nil {
		t.Fatalf("valid tiers rejected: %v", err)
	}
	if err := f.Enqueue(frame("a", 100)); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if _, act, ok := f.Next(125); !ok || act != impl.ActionDrop {
		t.Fatalf("late 25ms over new hard tier want drop, got ok=%v action=%v", ok, act)
	}
}

func TestEnqueueEvictsOnCapacity(t *testing.T) {
	f := impl.NewRenderClockFollower(impl.FollowerConfig{
		SampleRate:  1000,
		TierSlow:    40 * time.Millisecond,
		TierHard:    120 * time.Millisecond,
		DriftBudget: 300 * time.Millisecond,
		MaxQueued:   2,
		MaxSpan:     2 * time.Second,
		BlankGap:    100 * time.Millisecond,
	})
	for _, fr := range []impl.VideoFrame{frame("a", 100), frame("b", 200), frame("c", 300)} {
		if err := f.Enqueue(fr); err != nil {
			t.Fatalf("enqueue %s: %v", fr.ID, err)
		}
	}
	if f.Pending() != 2 {
		t.Fatalf("pending want 2 got %d", f.Pending())
	}
	if f.Evicted() != 1 || f.Dropped() != 1 {
		t.Fatalf("evict ledger want evicted=1 dropped=1, got evicted=%d dropped=%d", f.Evicted(), f.Dropped())
	}
	got, act, ok := f.Next(260)
	if !ok || act != impl.ActionRender || got.ID != "b" {
		t.Fatalf("oldest a must be gone, got id=%q ok=%v action=%v", got.ID, ok, act)
	}
}

func TestEnqueueEnforcesMaxSpan(t *testing.T) {
	f := impl.NewRenderClockFollower(impl.FollowerConfig{
		SampleRate:  1000,
		TierSlow:    40 * time.Millisecond,
		TierHard:    120 * time.Millisecond,
		DriftBudget: 300 * time.Millisecond,
		MaxQueued:   8,
		MaxSpan:     500 * time.Millisecond,
		BlankGap:    100 * time.Millisecond,
	})
	for _, fr := range []impl.VideoFrame{frame("a", 100), frame("b", 300), frame("c", 900)} {
		if err := f.Enqueue(fr); err != nil {
			t.Fatalf("enqueue %s: %v", fr.ID, err)
		}
	}
	if f.Pending() != 1 {
		t.Fatalf("span limit must keep one frame, got %d", f.Pending())
	}
	if f.Evicted() != 2 || f.Dropped() != 2 {
		t.Fatalf("evict ledger want 2, got evicted=%d dropped=%d", f.Evicted(), f.Dropped())
	}
	got, act, ok := f.Next(920)
	if !ok || act != impl.ActionRender || got.ID != "c" {
		t.Fatalf("want c rendered, got id=%q ok=%v action=%v", got.ID, ok, act)
	}
}

func TestNextBlanksOnStarvation(t *testing.T) {
	f := newFollower()
	if err := f.Enqueue(frame("a", 100)); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if _, act, ok := f.Next(100); !ok || act != impl.ActionRender {
		t.Fatalf("want render, got ok=%v action=%v", ok, act)
	}
	if _, act, ok := f.Next(150); ok || act != impl.ActionWait {
		t.Fatalf("gap 50ms must wait, got ok=%v action=%v", ok, act)
	}
	blank, act, ok := f.Next(250)
	if !ok || act != impl.ActionBlank {
		t.Fatalf("starved queue want blank, got ok=%v action=%v", ok, act)
	}
	if blank.ID != "" {
		t.Fatalf("blank slot must not carry a frame id, got %q", blank.ID)
	}
	if f.Blanks() != 1 {
		t.Fatalf("blanks want 1 got %d", f.Blanks())
	}
	if _, act, ok := f.Next(260); ok || act != impl.ActionWait {
		t.Fatalf("blank spacing must hold, got ok=%v action=%v", ok, act)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	f := newFollower()
	if err := f.SetDriftTiers(30*time.Millisecond, 90*time.Millisecond); err != nil {
		t.Fatalf("set tiers: %v", err)
	}
	for _, fr := range []impl.VideoFrame{frame("a", 100), frame("b", 500)} {
		if err := f.Enqueue(fr); err != nil {
			t.Fatalf("enqueue %s: %v", fr.ID, err)
		}
	}
	if _, act, ok := f.Next(300); !ok || act != impl.ActionDrop {
		t.Fatalf("want drop, got ok=%v action=%v", ok, act)
	}
	snap := f.Snapshot()
	if snap.Drift != 200*time.Millisecond || snap.Dropped != 1 || len(snap.Queue) != 1 {
		t.Fatalf("snapshot mismatch: %+v", snap)
	}
	if snap.TierSlow != 30*time.Millisecond || snap.TierHard != 90*time.Millisecond {
		t.Fatalf("snapshot tiers want 30ms/90ms, got %v/%v", snap.TierSlow, snap.TierHard)
	}
	g := newFollower()
	if err := g.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if g.Pending() != 1 || g.Drift() != 200*time.Millisecond || g.Dropped() != 1 {
		t.Fatalf("restored state mismatch: pending=%d drift=%v dropped=%d", g.Pending(), g.Drift(), g.Dropped())
	}
	if _, act, ok := g.Next(600); !ok || act != impl.ActionDrop {
		t.Fatalf("restored hard tier 90ms must drop late 100ms, got ok=%v action=%v", ok, act)
	}
	if g.Dropped() != 2 || g.Drift() != 300*time.Millisecond {
		t.Fatalf("after restore drift want 300ms dropped 2, got drift=%v dropped=%d", g.Drift(), g.Dropped())
	}
}

func TestRestoreRejectsInvalidSnapshot(t *testing.T) {
	f := newFollower()
	badCount := impl.FollowerSnapshot{TierSlow: time.Millisecond, TierHard: 2 * time.Millisecond, Dropped: -1}
	if err := f.Restore(badCount); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("negative counter want ErrBadSnapshot, got %v", err)
	}
	badFrame := impl.FollowerSnapshot{
		TierSlow: time.Millisecond,
		TierHard: 2 * time.Millisecond,
		Queue:    []impl.VideoFrame{{ID: "x", PTS: -time.Millisecond, Duration: time.Millisecond}},
	}
	if err := f.Restore(badFrame); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("negative pts want ErrBadSnapshot, got %v", err)
	}
	badTiers := impl.FollowerSnapshot{}
	if err := f.Restore(badTiers); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("missing tiers want ErrBadSnapshot, got %v", err)
	}
	if f.Pending() != 0 || f.Dropped() != 0 {
		t.Fatalf("failed restore must not change state: pending=%d dropped=%d", f.Pending(), f.Dropped())
	}
	if err := f.Enqueue(frame("still-works", 100)); err != nil {
		t.Fatalf("follower must stay usable: %v", err)
	}
}

func TestConcurrentNextRendersOncePerFrame(t *testing.T) {
	f := newFollower()
	if err := f.SetDriftTiers(time.Second, 2*time.Second); err != nil {
		t.Fatalf("set tiers: %v", err)
	}
	ids := []string{"f1", "f2", "f3", "f4", "f5"}
	for i, id := range ids {
		if err := f.Enqueue(frame(id, 100+40*i)); err != nil {
			t.Fatalf("enqueue %s: %v", id, err)
		}
	}
	const workers = 10
	var wg sync.WaitGroup
	rendered := make([]string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			got, act, ok := f.Next(300)
			if ok && act == impl.ActionRender {
				rendered[i] = got.ID
			}
		}(i)
	}
	wg.Wait()
	seen := make(map[string]int, len(ids))
	for _, id := range rendered {
		if id != "" {
			seen[id]++
		}
	}
	if len(seen) != len(ids) {
		t.Fatalf("want %d distinct frames rendered, got %v", len(ids), seen)
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("frame %q rendered %d times", id, n)
		}
	}
	if f.Presented() != len(ids) {
		t.Fatalf("presented want %d got %d", len(ids), f.Presented())
	}
	if f.Dropped() != 0 {
		t.Fatalf("no drop expected, got %d", f.Dropped())
	}
}

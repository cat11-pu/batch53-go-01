package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-game-c-07"
)

var arbBase = time.Unix(1700000000, 0)

func newArbiter() *impl.SwitchDecision {
	return impl.NewSwitchDecision(impl.AbrConfig{
		MinDwell:         time.Second,
		Cooldown:         2 * time.Second,
		BufferGuardMs:    800,
		BufferLowMs:      300,
		ThroughputMargin: 0.2,
		EmergencyMargin:  0.5,
		StallThreshold:   200 * time.Millisecond,
		MaxRungs:         6,
	})
}

func standardLadder() []impl.Rung {
	return []impl.Rung{
		{Level: 0, BitrateKbps: 400},
		{Level: 1, BitrateKbps: 800},
		{Level: 2, BitrateKbps: 1600},
		{Level: 3, BitrateKbps: 3000},
	}
}

func goodSample(at time.Time) impl.AbrSample {
	return impl.AbrSample{At: at, ThroughputKbps: 5000, BufferMs: 1500}
}

func TestSetLadderRejectsInvalid(t *testing.T) {
	a := newArbiter()
	if err := a.SetLadder(nil); !errors.Is(err, impl.ErrBadLadder) {
		t.Fatalf("empty ladder want ErrBadLadder, got %v", err)
	}
	descending := []impl.Rung{{Level: 0, BitrateKbps: 400}, {Level: 1, BitrateKbps: 300}}
	if err := a.SetLadder(descending); !errors.Is(err, impl.ErrBadLadder) {
		t.Fatalf("descending bitrate want ErrBadLadder, got %v", err)
	}
	duplicate := []impl.Rung{{Level: 0, BitrateKbps: 400}, {Level: 0, BitrateKbps: 800}}
	if err := a.SetLadder(duplicate); !errors.Is(err, impl.ErrBadLadder) {
		t.Fatalf("duplicate level want ErrBadLadder, got %v", err)
	}
	zeroBitrate := []impl.Rung{{Level: 0, BitrateKbps: 0}}
	if err := a.SetLadder(zeroBitrate); !errors.Is(err, impl.ErrBadLadder) {
		t.Fatalf("zero bitrate want ErrBadLadder, got %v", err)
	}
	tooMany := make([]impl.Rung, 0, 7)
	for i := 0; i < 7; i++ {
		tooMany = append(tooMany, impl.Rung{Level: i, BitrateKbps: 200 * (i + 1)})
	}
	if err := a.SetLadder(tooMany); !errors.Is(err, impl.ErrBadLadder) {
		t.Fatalf("over MaxRungs want ErrBadLadder, got %v", err)
	}
	if got := len(a.Ladder()); got != 0 {
		t.Fatalf("invalid ladders must not be installed, got %d rungs", got)
	}
}

func TestSetLadderKeepsLevelAndCopies(t *testing.T) {
	a := newArbiter()
	if err := a.SetLadder(standardLadder()); err != nil {
		t.Fatalf("set ladder: %v", err)
	}
	if a.Level() != 0 {
		t.Fatalf("initial level want 0 got %d", a.Level())
	}
	if _, ok := a.Decide(); ok {
		t.Fatal("no observation yet, decide must hold")
	}
	if err := a.Observe(goodSample(arbBase)); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, ok := a.Decide(); !ok {
		t.Fatal("expected first climb")
	}
	if a.Level() != 1 {
		t.Fatalf("level want 1 got %d", a.Level())
	}
	shrunk := []impl.Rung{
		{Level: 0, BitrateKbps: 500},
		{Level: 1, BitrateKbps: 900},
		{Level: 2, BitrateKbps: 1700},
	}
	if err := a.SetLadder(shrunk); err != nil {
		t.Fatalf("replace ladder: %v", err)
	}
	if a.Level() != 1 {
		t.Fatalf("level must survive when rung still exists, got %d", a.Level())
	}
	copied := a.Ladder()
	if len(copied) != 3 {
		t.Fatalf("ladder want 3 rungs got %d", len(copied))
	}
	copied[0].BitrateKbps = 9999
	if a.Ladder()[0].BitrateKbps != 500 {
		t.Fatalf("Ladder must return a copy, got %d", a.Ladder()[0].BitrateKbps)
	}
}

func TestStartupClimbsOneRungPerDecide(t *testing.T) {
	a := newArbiter()
	if err := a.SetLadder(standardLadder()); err != nil {
		t.Fatalf("set ladder: %v", err)
	}
	want := []struct{ from, to int }{{0, 1}, {1, 2}, {2, 3}}
	for i, step := range want {
		if err := a.Observe(goodSample(arbBase.Add(time.Duration(i) * time.Second))); err != nil {
			t.Fatalf("observe %d: %v", i, err)
		}
		dec, ok := a.Decide()
		if !ok {
			t.Fatalf("step %d: expected climb", i)
		}
		if dec.From != step.from || dec.To != step.to {
			t.Fatalf("step %d: want %d->%d got %d->%d", i, step.from, step.to, dec.From, dec.To)
		}
		if dec.Reason != impl.ReasonUp {
			t.Fatalf("step %d: want ReasonUp got %v", i, dec.Reason)
		}
		if a.Level() != step.to {
			t.Fatalf("step %d: level want %d got %d", i, step.to, a.Level())
		}
	}
	if err := a.Observe(goodSample(arbBase.Add(3 * time.Second))); err != nil {
		t.Fatalf("observe top: %v", err)
	}
	if _, ok := a.Decide(); ok {
		t.Fatal("top rung must not climb further")
	}
	if a.Level() != 3 {
		t.Fatalf("level want 3 got %d", a.Level())
	}
}

func TestDecideRespectsMinDwell(t *testing.T) {
	a := newArbiter()
	if err := a.SetLadder(standardLadder()); err != nil {
		t.Fatalf("set ladder: %v", err)
	}
	if err := a.Observe(goodSample(arbBase)); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, ok := a.Decide(); !ok {
		t.Fatal("expected climb to level 1")
	}
	if err := a.Observe(goodSample(arbBase.Add(500 * time.Millisecond))); err != nil {
		t.Fatalf("observe mid dwell: %v", err)
	}
	if _, ok := a.Decide(); ok {
		t.Fatal("dwell not satisfied, climb must be refused")
	}
	if a.Level() != 1 {
		t.Fatalf("level want 1 got %d", a.Level())
	}
	if err := a.Observe(goodSample(arbBase.Add(1500 * time.Millisecond))); err != nil {
		t.Fatalf("observe after dwell: %v", err)
	}
	if _, ok := a.Decide(); !ok {
		t.Fatal("dwell satisfied, climb expected")
	}
	if a.Level() != 2 {
		t.Fatalf("level want 2 got %d", a.Level())
	}
}

func TestUpRequiresThroughputHeadroom(t *testing.T) {
	a := newArbiter()
	if err := a.SetLadder(standardLadder()); err != nil {
		t.Fatalf("set ladder: %v", err)
	}
	if err := a.Observe(impl.AbrSample{At: arbBase, ThroughputKbps: 900, BufferMs: 1500}); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, ok := a.Decide(); ok {
		t.Fatal("900kbps under 800*1.2 margin, climb must be refused")
	}
	if a.Level() != 0 {
		t.Fatalf("level want 0 got %d", a.Level())
	}
	if err := a.Observe(impl.AbrSample{At: arbBase.Add(time.Second), ThroughputKbps: 1000, BufferMs: 1500}); err != nil {
		t.Fatalf("observe headroom: %v", err)
	}
	if _, ok := a.Decide(); !ok {
		t.Fatal("1000kbps clears the margin, climb expected")
	}
	if a.Level() != 1 {
		t.Fatalf("level want 1 got %d", a.Level())
	}
}

func TestUpRequiresBufferGuard(t *testing.T) {
	a := newArbiter()
	if err := a.SetLadder(standardLadder()); err != nil {
		t.Fatalf("set ladder: %v", err)
	}
	if err := a.Observe(impl.AbrSample{At: arbBase, ThroughputKbps: 5000, BufferMs: 700}); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, ok := a.Decide(); ok {
		t.Fatal("buffer 700 under guard 800, climb must be refused")
	}
	if a.Level() != 0 {
		t.Fatalf("level want 0 got %d", a.Level())
	}
	if err := a.Observe(impl.AbrSample{At: arbBase.Add(time.Second), ThroughputKbps: 5000, BufferMs: 1200}); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, ok := a.Decide(); !ok {
		t.Fatal("buffer above guard, climb expected")
	}
}

func TestBufferLowTriggersDownSwitch(t *testing.T) {
	a := newArbiter()
	if err := a.SetLadder(standardLadder()); err != nil {
		t.Fatalf("set ladder: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := a.Observe(goodSample(arbBase.Add(time.Duration(i) * time.Second))); err != nil {
			t.Fatalf("observe %d: %v", i, err)
		}
		if _, ok := a.Decide(); !ok {
			t.Fatalf("climb %d expected", i)
		}
	}
	if a.Level() != 2 {
		t.Fatalf("level want 2 got %d", a.Level())
	}
	if err := a.Observe(impl.AbrSample{At: arbBase.Add(2 * time.Second), ThroughputKbps: 5000, BufferMs: 100}); err != nil {
		t.Fatalf("observe low buffer: %v", err)
	}
	dec, ok := a.Decide()
	if !ok {
		t.Fatal("buffer under low water, down switch expected")
	}
	if dec.From != 2 || dec.To != 1 {
		t.Fatalf("want 2->1 got %d->%d", dec.From, dec.To)
	}
	if dec.Reason != impl.ReasonBuffer {
		t.Fatalf("want ReasonBuffer got %v", dec.Reason)
	}
	if a.Level() != 1 {
		t.Fatalf("level want 1 got %d", a.Level())
	}
}

func TestStallDownsAndStartsCooldown(t *testing.T) {
	a := newArbiter()
	if err := a.SetLadder(standardLadder()); err != nil {
		t.Fatalf("set ladder: %v", err)
	}
	if err := a.Observe(goodSample(arbBase)); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, ok := a.Decide(); !ok {
		t.Fatal("expected climb to level 1")
	}
	if err := a.OnStall(600 * time.Millisecond); err != nil {
		t.Fatalf("on stall: %v", err)
	}
	if a.StallCount() != 1 {
		t.Fatalf("stall count want 1 got %d", a.StallCount())
	}
	if a.Cooldown() != 2*time.Second {
		t.Fatalf("cooldown want 2s got %v", a.Cooldown())
	}
	dec, ok := a.Decide()
	if !ok {
		t.Fatal("stall must force a down switch")
	}
	if dec.From != 1 || dec.To != 0 {
		t.Fatalf("want 1->0 got %d->%d", dec.From, dec.To)
	}
	if dec.Reason != impl.ReasonStall {
		t.Fatalf("want ReasonStall got %v", dec.Reason)
	}
	if a.Cooldown() != 2*time.Second {
		t.Fatalf("cooldown must keep running, got %v", a.Cooldown())
	}
}

func TestCooldownBlocksUpThenReleases(t *testing.T) {
	a := newArbiter()
	if err := a.SetLadder(standardLadder()); err != nil {
		t.Fatalf("set ladder: %v", err)
	}
	if err := a.Observe(goodSample(arbBase)); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, ok := a.Decide(); !ok {
		t.Fatal("expected climb to level 1")
	}
	if err := a.OnStall(600 * time.Millisecond); err != nil {
		t.Fatalf("on stall: %v", err)
	}
	if _, ok := a.Decide(); !ok {
		t.Fatal("expected stall down switch")
	}
	if a.Level() != 0 {
		t.Fatalf("level want 0 got %d", a.Level())
	}
	if err := a.Observe(goodSample(arbBase.Add(time.Second))); err != nil {
		t.Fatalf("observe in cooldown: %v", err)
	}
	if _, ok := a.Decide(); ok {
		t.Fatal("cooldown must block up switch")
	}
	if a.Cooldown() != time.Second {
		t.Fatalf("cooldown remaining want 1s got %v", a.Cooldown())
	}
	if err := a.Observe(goodSample(arbBase.Add(3 * time.Second))); err != nil {
		t.Fatalf("observe after cooldown: %v", err)
	}
	if _, ok := a.Decide(); !ok {
		t.Fatal("cooldown expired, up switch expected")
	}
	if a.Level() != 1 {
		t.Fatalf("level want 1 got %d", a.Level())
	}
}

func TestObserveRejectsBadSample(t *testing.T) {
	a := newArbiter()
	if err := a.SetLadder(standardLadder()); err != nil {
		t.Fatalf("set ladder: %v", err)
	}
	if err := a.Observe(impl.AbrSample{ThroughputKbps: 1000, BufferMs: 1000}); !errors.Is(err, impl.ErrBadSample) {
		t.Fatalf("zero timestamp want ErrBadSample, got %v", err)
	}
	if err := a.Observe(impl.AbrSample{At: arbBase, ThroughputKbps: 0, BufferMs: 1000}); !errors.Is(err, impl.ErrBadSample) {
		t.Fatalf("zero throughput want ErrBadSample, got %v", err)
	}
	if err := a.Observe(impl.AbrSample{At: arbBase, ThroughputKbps: 1000, BufferMs: -1}); !errors.Is(err, impl.ErrBadSample) {
		t.Fatalf("negative buffer want ErrBadSample, got %v", err)
	}
	if err := a.Observe(impl.AbrSample{At: arbBase, ThroughputKbps: 1000, BufferMs: 1000}); err != nil {
		t.Fatalf("valid sample rejected: %v", err)
	}
	if err := a.Observe(impl.AbrSample{At: arbBase.Add(-time.Second), ThroughputKbps: 1000, BufferMs: 1000}); !errors.Is(err, impl.ErrBadSample) {
		t.Fatalf("backwards clock want ErrBadSample, got %v", err)
	}
	if a.Samples() != 1 {
		t.Fatalf("samples want 1 got %d", a.Samples())
	}
}

func TestStallGuardRejectsInvalidDuration(t *testing.T) {
	a := newArbiter()
	if err := a.SetLadder(standardLadder()); err != nil {
		t.Fatalf("set ladder: %v", err)
	}
	if err := a.Observe(goodSample(arbBase)); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if err := a.OnStall(0); !errors.Is(err, impl.ErrBadStall) {
		t.Fatalf("zero stall want ErrBadStall, got %v", err)
	}
	if err := a.OnStall(-5 * time.Millisecond); !errors.Is(err, impl.ErrBadStall) {
		t.Fatalf("negative stall want ErrBadStall, got %v", err)
	}
	if err := a.OnStall(50 * time.Millisecond); err != nil {
		t.Fatalf("short stall must be ignored without error, got %v", err)
	}
	if a.StallCount() != 0 {
		t.Fatalf("short stall must not count, got %d", a.StallCount())
	}
	if a.Cooldown() != 0 {
		t.Fatalf("short stall must not open cooldown, got %v", a.Cooldown())
	}
}

func TestResetClearsRuntimeState(t *testing.T) {
	a := newArbiter()
	if err := a.SetLadder(standardLadder()); err != nil {
		t.Fatalf("set ladder: %v", err)
	}
	if err := a.Observe(goodSample(arbBase)); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, ok := a.Decide(); !ok {
		t.Fatal("expected climb")
	}
	if err := a.OnStall(600 * time.Millisecond); err != nil {
		t.Fatalf("on stall: %v", err)
	}
	a.Reset()
	if a.Level() != 0 {
		t.Fatalf("level after reset want 0 got %d", a.Level())
	}
	if a.StallCount() != 0 || a.Samples() != 0 || a.Cooldown() != 0 {
		t.Fatalf("reset left state behind: stalls=%d samples=%d cooldown=%v", a.StallCount(), a.Samples(), a.Cooldown())
	}
	if len(a.Ladder()) != 4 {
		t.Fatalf("reset must keep ladder, got %d rungs", len(a.Ladder()))
	}
	if err := a.Observe(goodSample(arbBase.Add(10 * time.Second))); err != nil {
		t.Fatalf("observe after reset: %v", err)
	}
	if _, ok := a.Decide(); !ok {
		t.Fatal("arbiter must work again after reset")
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	a := newArbiter()
	if err := a.SetLadder(standardLadder()); err != nil {
		t.Fatalf("set ladder: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := a.Observe(goodSample(arbBase.Add(time.Duration(i) * time.Second))); err != nil {
			t.Fatalf("observe %d: %v", i, err)
		}
		if _, ok := a.Decide(); !ok {
			t.Fatalf("climb %d expected", i)
		}
	}
	if err := a.OnStall(600 * time.Millisecond); err != nil {
		t.Fatalf("on stall: %v", err)
	}
	snap := a.Snapshot()
	if snap.Level != 2 || snap.StallCount != 1 || snap.Samples != 2 || len(snap.Ladder) != 4 {
		t.Fatalf("snapshot mismatch: %+v", snap)
	}
	b := newArbiter()
	if err := b.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if b.Level() != 2 || b.StallCount() != 1 || b.Samples() != 2 {
		t.Fatalf("restored state mismatch: level=%d stalls=%d samples=%d", b.Level(), b.StallCount(), b.Samples())
	}
	if b.Cooldown() != 2*time.Second {
		t.Fatalf("restored cooldown want 2s got %v", b.Cooldown())
	}
	if len(b.Ladder()) != 4 {
		t.Fatalf("restored ladder want 4 rungs got %d", len(b.Ladder()))
	}
	if err := b.Observe(goodSample(arbBase.Add(4 * time.Second))); err != nil {
		t.Fatalf("observe after restore: %v", err)
	}
	if _, ok := b.Decide(); !ok {
		t.Fatal("restored arbiter must resume climbing after cooldown")
	}
	if b.Level() != 3 {
		t.Fatalf("level want 3 got %d", b.Level())
	}
}

func TestRestoreRejectsInvalidSnapshot(t *testing.T) {
	b := newArbiter()
	if err := b.Restore(impl.AbrSnapshot{}); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty snapshot want ErrBadSnapshot, got %v", err)
	}
	outOfRange := impl.AbrSnapshot{Ladder: standardLadder(), Level: 9}
	if err := b.Restore(outOfRange); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("level out of range want ErrBadSnapshot, got %v", err)
	}
	negative := impl.AbrSnapshot{Ladder: standardLadder(), Level: 1, Samples: -1}
	if err := b.Restore(negative); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("negative samples want ErrBadSnapshot, got %v", err)
	}
	if b.Level() != 0 {
		t.Fatalf("failed restore must not change state, level=%d", b.Level())
	}
	if len(b.Ladder()) != 0 {
		t.Fatalf("failed restore must not install ladder, got %d", len(b.Ladder()))
	}
}

func TestConcurrentDecideSingleSwitch(t *testing.T) {
	a := newArbiter()
	if err := a.SetLadder(standardLadder()); err != nil {
		t.Fatalf("set ladder: %v", err)
	}
	if err := a.Observe(goodSample(arbBase)); err != nil {
		t.Fatalf("observe: %v", err)
	}
	const workers = 8
	var wg sync.WaitGroup
	oks := make([]bool, workers)
	decs := make([]impl.Decision, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			decs[i], oks[i] = a.Decide()
		}(i)
	}
	wg.Wait()
	winners := 0
	winnerTo := -1
	for i, ok := range oks {
		if ok {
			winners++
			winnerTo = decs[i].To
		}
	}
	if winners != 1 {
		t.Fatalf("want exactly 1 switch, got %d", winners)
	}
	if winnerTo != 1 {
		t.Fatalf("winner must land on level 1, got %d", winnerTo)
	}
	if a.Level() != 1 {
		t.Fatalf("level want 1 got %d", a.Level())
	}
}

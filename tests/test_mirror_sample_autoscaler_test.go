package task

import (
	"errors"
	"math"
	"strconv"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-20"
)

var clock = time.Unix(1730000000, 0)

func baseLimits() impl.AutoLimits {
	return impl.AutoLimits{
		MinRate:        0.01,
		MaxRate:        1.0,
		InitialRate:    0.4,
		IncreaseStep:   0.05,
		DecreaseFactor: 0.5,
		MaxStep:        1.0,
		DegradeAfter:   3,
		RecoverWindow:  2,
		DegradedTarget: 5,
	}
}

func rateNear(t *testing.T, got, want impl.SampleRate, label string) {
	t.Helper()
	if math.Abs(float64(got)-float64(want)) > 1e-9 {
		t.Fatalf("%s = %v, want %v", label, float64(got), float64(want))
	}
}

func TestNewAutoscalerStartsAtInitialRate(t *testing.T) {
	a := impl.NewAutoscaler(baseLimits())
	rateNear(t, a.Rate(), 0.4, "rate")
	rateNear(t, a.Ceiling(), 1.0, "ceiling")
	if a.Degraded() {
		t.Fatalf("fresh autoscaler must not be degraded")
	}
	if got := a.Budget(); got != 5 {
		t.Fatalf("budget = %d, want 5", got)
	}
}

func TestSampleRateReadouts(t *testing.T) {
	r := impl.SampleRate(0.25)
	if got := r.Fraction(); math.Abs(got-0.25) > 1e-9 {
		t.Fatalf("fraction = %v, want 0.25", got)
	}
	if got := r.Permille(); got != 250 {
		t.Fatalf("permille = %d, want 250", got)
	}
	if !r.Valid() {
		t.Fatalf("0.25 must be a valid rate")
	}
	if impl.SampleRate(1.5).Valid() {
		t.Fatalf("1.5 must not be a valid rate")
	}
	if impl.SampleRate(-0.1).Valid() {
		t.Fatalf("negative rate must not be valid")
	}
}

func TestDecideRejectsIncompleteFlow(t *testing.T) {
	lim := baseLimits()
	lim.InitialRate = 1.0
	a := impl.NewAutoscaler(lim)
	if _, _, err := a.Decide(impl.FlowKey{Src: "10.0.0.1", Dst: "10.0.0.9"}, clock); !errors.Is(err, impl.ErrBadFlow) {
		t.Fatalf("missing proto must report ErrBadFlow, got %v", err)
	}
	if _, _, err := a.Decide(impl.FlowKey{Src: "", Dst: "10.0.0.9", Proto: "tcp"}, clock); !errors.Is(err, impl.ErrBadFlow) {
		t.Fatalf("missing src must report ErrBadFlow, got %v", err)
	}
	ok, rate, err := a.Decide(impl.FlowKey{Src: "10.0.0.1", Dst: "10.0.0.9", Proto: "tcp"}, clock)
	if err != nil {
		t.Fatalf("complete flow: %v", err)
	}
	if !ok {
		t.Fatalf("rate 1.0 must mirror every flow")
	}
	rateNear(t, rate, 1.0, "returned rate")
}

func TestDecideIsStableForSameFlow(t *testing.T) {
	lim := baseLimits()
	lim.InitialRate = 0.5
	a := impl.NewAutoscaler(lim)
	for i := 0; i < 60; i++ {
		flow := impl.FlowKey{
			Src:      "10.0.1." + strconv.Itoa(i),
			Dst:      "10.0.2.10",
			Proto:    "tcp",
			Priority: i % 3,
		}
		first, rate, err := a.Decide(flow, clock)
		if err != nil {
			t.Fatalf("first decide %d: %v", i, err)
		}
		rateNear(t, rate, 0.5, "returned rate")
		second, _, err := a.Decide(flow, clock)
		if err != nil {
			t.Fatalf("second decide %d: %v", i, err)
		}
		if first != second {
			t.Fatalf("flow %d decided %v then %v at a steady rate", i, first, second)
		}
	}
}

func TestOnLossAppliesMultiplicativeDecrease(t *testing.T) {
	a := impl.NewAutoscaler(baseLimits())
	got := a.OnLoss(clock)
	rateNear(t, got, 0.2, "returned rate")
	rateNear(t, a.Rate(), 0.2, "current rate")
}

func TestOnLossCapsSingleStep(t *testing.T) {
	lim := baseLimits()
	lim.MaxStep = 0.05
	a := impl.NewAutoscaler(lim)
	rateNear(t, a.OnLoss(clock), 0.35, "returned rate")
}

func TestOnLossHonoursMinRate(t *testing.T) {
	lim := baseLimits()
	lim.MinRate = 0.01
	lim.InitialRate = 0.02
	a := impl.NewAutoscaler(lim)
	rateNear(t, a.OnLoss(clock), 0.01, "returned rate")
}

func TestOnDeliveredAddsStepAndStopsAtMaxRate(t *testing.T) {
	a := impl.NewAutoscaler(baseLimits())
	rateNear(t, a.OnDelivered(12, clock), 0.45, "returned rate")
	lim := baseLimits()
	lim.InitialRate = 0.98
	b := impl.NewAutoscaler(lim)
	rateNear(t, b.OnDelivered(12, clock), 1.0, "capped rate")
	rateNear(t, b.Rate(), 1.0, "current rate")
}

func TestSetCeilingCapsCurrentRate(t *testing.T) {
	a := impl.NewAutoscaler(baseLimits())
	if err := a.SetCeiling(0.2); err != nil {
		t.Fatalf("set ceiling: %v", err)
	}
	rateNear(t, a.Ceiling(), 0.2, "ceiling")
	rateNear(t, a.Rate(), 0.2, "rate")
	rateNear(t, a.OnDelivered(12, clock), 0.2, "rate after delivery")
}

func TestSetCeilingRejectsOutOfRange(t *testing.T) {
	a := impl.NewAutoscaler(baseLimits())
	if err := a.SetCeiling(0.001); !errors.Is(err, impl.ErrBadCeiling) {
		t.Fatalf("ceiling below the floor must report ErrBadCeiling, got %v", err)
	}
	if err := a.SetCeiling(2.0); !errors.Is(err, impl.ErrBadCeiling) {
		t.Fatalf("ceiling above the maximum must report ErrBadCeiling, got %v", err)
	}
	rateNear(t, a.Rate(), 0.4, "rate")
	rateNear(t, a.Ceiling(), 1.0, "ceiling")
}

func TestDegradedAfterConsecutiveLosses(t *testing.T) {
	a := impl.NewAutoscaler(baseLimits())
	a.OnLoss(clock)
	if a.Degraded() {
		t.Fatalf("one loss must not degrade the link")
	}
	a.OnLoss(clock)
	if a.Degraded() {
		t.Fatalf("two losses must not degrade the link")
	}
	a.OnLoss(clock)
	if !a.Degraded() {
		t.Fatalf("three losses must degrade the link")
	}
	if got := a.Budget(); got != 5 {
		t.Fatalf("budget after entering the degraded state = %d, want 5", got)
	}
}

func TestRecoverNeedsConsecutiveDeliveries(t *testing.T) {
	lim := baseLimits()
	lim.DegradeAfter = 1
	a := impl.NewAutoscaler(lim)
	a.OnLoss(clock)
	if !a.Degraded() {
		t.Fatalf("one loss must degrade the link")
	}
	a.OnDelivered(12, clock)
	if !a.Degraded() {
		t.Fatalf("one delivery must not clear the degraded state")
	}
	a.OnDelivered(12, clock)
	if a.Degraded() {
		t.Fatalf("two deliveries must clear the degraded state")
	}
	a.OnLoss(clock)
	a.OnDelivered(12, clock)
	a.OnLoss(clock)
	a.OnDelivered(12, clock)
	if !a.Degraded() {
		t.Fatalf("a loss in the middle must restart the recovery window")
	}
	a.OnDelivered(12, clock)
	if a.Degraded() {
		t.Fatalf("two deliveries after the last loss must clear the degraded state")
	}
}

func TestDecideConsumesDegradedBudget(t *testing.T) {
	lim := baseLimits()
	lim.InitialRate = 1.0
	lim.DecreaseFactor = 1.0
	lim.DegradeAfter = 1
	lim.DegradedTarget = 5
	a := impl.NewAutoscaler(lim)
	a.OnLoss(clock)
	if !a.Degraded() {
		t.Fatalf("loss must degrade the link")
	}
	sampled := 0
	for i := 0; i < 20; i++ {
		flow := impl.FlowKey{
			Src:   "10.9.0." + strconv.Itoa(i),
			Dst:   "10.9.1.1",
			Proto: "udp",
		}
		ok, _, err := a.Decide(flow, clock)
		if err != nil {
			t.Fatalf("decide %d: %v", i, err)
		}
		if ok {
			sampled++
		}
	}
	if sampled != 5 {
		t.Fatalf("sampled %d flows in the degraded state, want 5", sampled)
	}
	if got := a.Budget(); got != 0 {
		t.Fatalf("budget = %d, want 0", got)
	}
	ok, _, err := a.Decide(impl.FlowKey{Src: "10.9.5.5", Dst: "10.9.1.1", Proto: "udp"}, clock)
	if err != nil {
		t.Fatalf("decide after the budget is gone: %v", err)
	}
	if ok {
		t.Fatalf("the budget of the degraded state must cut further samples")
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	lim := baseLimits()
	lim.DegradeAfter = 1
	a := impl.NewAutoscaler(lim)
	a.OnLoss(clock)
	snap, err := a.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if !snap.Degraded || snap.LossStreak != 1 {
		t.Fatalf("snapshot = %+v, want degraded with one loss", snap)
	}
	clone := impl.NewAutoscaler(lim)
	if err := clone.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	rateNear(t, clone.Rate(), 0.2, "restored rate")
	if !clone.Degraded() {
		t.Fatalf("restored state must stay degraded")
	}
	broken := snap
	broken.Rate = 2.0
	if err := clone.Restore(broken); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("rate above the maximum must report ErrBadSnapshot, got %v", err)
	}
	rateNear(t, clone.Rate(), 0.2, "rate after a rejected restore")
}

func TestConcurrentAdjustmentsRespectBounds(t *testing.T) {
	lim := baseLimits()
	lim.MaxStep = 0.1
	up := impl.NewAutoscaler(lim)
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			up.OnDelivered(12, clock)
		}()
	}
	wg.Wait()
	rateNear(t, up.Rate(), 1.0, "rate after concurrent deliveries")

	down := impl.NewAutoscaler(lim)
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			down.OnLoss(clock)
		}()
	}
	wg.Wait()
	rateNear(t, down.Rate(), 0.01, "rate after concurrent losses")
	if down.Rate() < 0.01 {
		t.Fatalf("rate %v dropped below the minimum", float64(down.Rate()))
	}
}

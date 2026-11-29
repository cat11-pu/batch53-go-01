package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch53-go-game-c-02"
)

func newTestLimiter(t *testing.T) *impl.Limiter {
	t.Helper()
	l, err := impl.NewLimiter(impl.Config{SampleRate: 48000, MaxLatencyTotal: 9600, MaxBusBuffer: 4096}, "music", "dialogue")
	if err != nil {
		t.Fatalf("new limiter: %v", err)
	}
	return l
}

func block(n int, v float32) []float32 {
	b := make([]float32, n)
	for i := range b {
		b[i] = v
	}
	return b
}

func TestNewLimiterRequiresAtLeastOneBus(t *testing.T) {
	_, err := impl.NewLimiter(impl.Config{SampleRate: 48000, MaxLatencyTotal: 1024, MaxBusBuffer: 4096})
	if !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("want ErrInvalidConfig, got %v", err)
	}
}

func TestNewLimiterRejectsDuplicateBus(t *testing.T) {
	_, err := impl.NewLimiter(impl.Config{SampleRate: 48000, MaxLatencyTotal: 1024, MaxBusBuffer: 4096}, "music", "music")
	if !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("want ErrInvalidConfig, got %v", err)
	}
}

func TestPushBlockReturnsSameLength(t *testing.T) {
	l := newTestLimiter(t)
	in := block(256, 0.1)
	out, err := l.PushBlock("music", in)
	if err != nil {
		t.Fatalf("push block: %v", err)
	}
	if len(out) != len(in) {
		t.Fatalf("want %d samples back, got %d", len(in), len(out))
	}
}

func TestPushBlockUnknownBus(t *testing.T) {
	l := newTestLimiter(t)
	if _, err := l.PushBlock("sfx", block(64, 0.1)); !errors.Is(err, impl.ErrUnknownBus) {
		t.Fatalf("want ErrUnknownBus, got %v", err)
	}
}

func TestPushBlockOverBufferLimit(t *testing.T) {
	l := newTestLimiter(t)
	if _, err := l.PushBlock("music", block(2048, 0.1)); !errors.Is(err, impl.ErrLatencyBudget) {
		t.Fatalf("want ErrLatencyBudget, got %v", err)
	}
	if _, err := l.PushBlock("music", block(256, 0.1)); err != nil {
		t.Fatalf("state must survive rejected block, got %v", err)
	}
}

func TestPushBlockBelowThresholdIsTransparent(t *testing.T) {
	l := newTestLimiter(t)
	if err := l.SetThreshold("music", -6); err != nil {
		t.Fatalf("set threshold: %v", err)
	}
	in := block(512, 0.2)
	out, err := l.PushBlock("music", in)
	if err != nil {
		t.Fatalf("push block: %v", err)
	}
	if len(out) != len(in) {
		t.Fatalf("want %d samples back, got %d", len(in), len(out))
	}
	for i := range in {
		if math.Abs(float64(out[i]-in[i])) > 1e-6 {
			t.Fatalf("sample %d changed: in=%v out=%v", i, in[i], out[i])
		}
	}
	if gr := l.GainReduction("music"); gr != 0 {
		t.Fatalf("want zero gain reduction, got %v", gr)
	}
}

func TestPushBlockAboveThresholdReducesPeak(t *testing.T) {
	l := newTestLimiter(t)
	if err := l.SetThreshold("music", -6); err != nil {
		t.Fatalf("set threshold: %v", err)
	}
	out, err := l.PushBlock("music", block(480, 0.9))
	if err != nil {
		t.Fatalf("push block: %v", err)
	}
	if len(out) != 480 {
		t.Fatalf("want 480 samples back, got %d", len(out))
	}
	peak := 0.0
	for _, v := range out {
		if a := math.Abs(float64(v)); a > peak {
			peak = a
		}
	}
	if peak <= 0 {
		t.Fatalf("output is silent")
	}
	if peak > 0.52 {
		t.Fatalf("peak %v not limited to -6 dBFS", peak)
	}
	if gr := l.GainReduction("music"); gr <= 0 {
		t.Fatalf("want positive gain reduction, got %v", gr)
	}
}

func TestSetThresholdRejectsPositiveDB(t *testing.T) {
	l := newTestLimiter(t)
	if err := l.SetThreshold("music", 3); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("want ErrInvalidConfig, got %v", err)
	}
}

func TestSetAttackReleaseSetsLatencySamples(t *testing.T) {
	l := newTestLimiter(t)
	if err := l.SetAttackRelease("music", 10, 80); err != nil {
		t.Fatalf("set attack release: %v", err)
	}
	if got := l.LatencySamples("music"); got != 480 {
		t.Fatalf("want 480 latency samples, got %d", got)
	}
	if got := l.TotalLatency(); got != 720 {
		t.Fatalf("want total latency 720, got %d", got)
	}
}

func TestSetAttackReleaseRejectsNonPositive(t *testing.T) {
	l := newTestLimiter(t)
	if err := l.SetAttackRelease("music", 0, 80); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("want ErrInvalidConfig, got %v", err)
	}
}

func TestTotalLatencyBudgetEnforced(t *testing.T) {
	l, err := impl.NewLimiter(impl.Config{SampleRate: 48000, MaxLatencyTotal: 600, MaxBusBuffer: 4096}, "music", "dialogue")
	if err != nil {
		t.Fatalf("new limiter: %v", err)
	}
	if err := l.SetAttackRelease("music", 20, 50); !errors.Is(err, impl.ErrLatencyBudget) {
		t.Fatalf("want ErrLatencyBudget, got %v", err)
	}
	if got := l.LatencySamples("music"); got != 240 {
		t.Fatalf("rejected change must keep 240 samples, got %d", got)
	}
}

func TestEnvelopeContinuousAcrossSplitBlocks(t *testing.T) {
	a := newTestLimiter(t)
	b := newTestLimiter(t)
	if err := a.SetThreshold("music", -6); err != nil {
		t.Fatalf("set threshold: %v", err)
	}
	if err := b.SetThreshold("music", -6); err != nil {
		t.Fatalf("set threshold: %v", err)
	}
	whole := block(512, 0.85)
	single, err := a.PushBlock("music", whole)
	if err != nil {
		t.Fatalf("push whole block: %v", err)
	}
	first, err := b.PushBlock("music", whole[:256])
	if err != nil {
		t.Fatalf("push first half: %v", err)
	}
	second, err := b.PushBlock("music", whole[256:])
	if err != nil {
		t.Fatalf("push second half: %v", err)
	}
	split := append(first, second...)
	if len(split) != len(single) {
		t.Fatalf("want %d samples, got %d", len(single), len(split))
	}
	for i := range single {
		if math.Abs(float64(single[i]-split[i])) > 1e-6 {
			t.Fatalf("split output differs at %d: single=%v split=%v", i, single[i], split[i])
		}
	}
}

func TestLinkSidechainCapsSlaveReduction(t *testing.T) {
	l := newTestLimiter(t)
	if err := l.SetThreshold("music", -6); err != nil {
		t.Fatalf("set threshold: %v", err)
	}
	if err := l.SetThreshold("dialogue", -6); err != nil {
		t.Fatalf("set threshold: %v", err)
	}
	if err := l.LinkSidechain("music", "dialogue"); err != nil {
		t.Fatalf("link: %v", err)
	}
	if _, err := l.PushBlock("music", block(480, 0.95)); err != nil {
		t.Fatalf("push master: %v", err)
	}
	if _, err := l.PushBlock("dialogue", block(480, 0.95)); err != nil {
		t.Fatalf("push slave: %v", err)
	}
	master := l.GainReduction("music")
	slave := l.GainReduction("dialogue")
	if master <= 0 {
		t.Fatalf("master must be reduced, got %v", master)
	}
	if slave > master+1e-9 {
		t.Fatalf("slave reduction %v exceeds master %v", slave, master)
	}
}

func TestUnlinkSidechainRestoresSlave(t *testing.T) {
	l := newTestLimiter(t)
	if err := l.SetThreshold("music", -6); err != nil {
		t.Fatalf("set threshold: %v", err)
	}
	if err := l.SetThreshold("dialogue", -6); err != nil {
		t.Fatalf("set threshold: %v", err)
	}
	if err := l.LinkSidechain("music", "dialogue"); err != nil {
		t.Fatalf("link: %v", err)
	}
	if err := l.UnlinkSidechain("music", "dialogue"); err != nil {
		t.Fatalf("unlink: %v", err)
	}
	if _, err := l.PushBlock("music", block(480, 0.95)); err != nil {
		t.Fatalf("push master: %v", err)
	}
	if _, err := l.PushBlock("dialogue", block(480, 0.15)); err != nil {
		t.Fatalf("push slave: %v", err)
	}
	if gr := l.GainReduction("music"); gr <= 0 {
		t.Fatalf("master must still be reduced, got %v", gr)
	}
	if gr := l.GainReduction("dialogue"); gr != 0 {
		t.Fatalf("want slave free of master gain, got %v", gr)
	}
}

func TestSnapshotRestoreKeepsLatency(t *testing.T) {
	a := newTestLimiter(t)
	if err := a.SetAttackRelease("music", 8, 40); err != nil {
		t.Fatalf("set attack release: %v", err)
	}
	snap := a.Snapshot()
	if len(snap.Buses) != 2 {
		t.Fatalf("want 2 bus states in snapshot, got %d", len(snap.Buses))
	}
	b := newTestLimiter(t)
	if err := b.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := b.LatencySamples("music"); got != 384 {
		t.Fatalf("want restored latency 384, got %d", got)
	}
}

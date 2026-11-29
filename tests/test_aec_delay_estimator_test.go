package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-c-12"
)

func tapConfig() impl.AecConfig {
	return impl.AecConfig{
		BufferCapacity:  64,
		SearchWindow:    16,
		DriftThreshold:  2,
		DriftStep:       2,
		MaxCorrection:   2,
		ConfidenceFloor: 0.5,
	}
}

func refSignal(n int) []int16 {
	out := make([]int16, n)
	for i := range out {
		out[i] = int16((i*7919)%1024 - 512)
	}
	return out
}

func delayedSignal(sig []int16, lag int) []int16 {
	out := make([]int16, len(sig))
	for i := range out {
		if i >= lag {
			out[i] = sig[i-lag]
		}
	}
	return out
}

func pushReference(t *testing.T, e *impl.EchoTap, sig []int16) {
	t.Helper()
	const block = 8
	for i := 0; i < len(sig); i += block {
		end := i + block
		if end > len(sig) {
			end = len(sig)
		}
		if err := e.PushReference(sig[i:end]); err != nil {
			t.Fatalf("push reference block %d: %v", i, err)
		}
	}
}

func TestPushReferenceRejectsEmptyBlock(t *testing.T) {
	e := impl.NewEchoTap(tapConfig())
	if err := e.PushReference(nil); !errors.Is(err, impl.ErrEmptyBlock) {
		t.Fatalf("want ErrEmptyBlock, got %v", err)
	}
	if err := e.PushReference([]int16{1, 2}); err != nil {
		t.Fatalf("valid reference block rejected: %v", err)
	}
}

func TestPushCaptureRejectsEmptyBlock(t *testing.T) {
	e := impl.NewEchoTap(tapConfig())
	if err := e.PushReference([]int16{1, 2, 3, 4}); err != nil {
		t.Fatalf("push reference: %v", err)
	}
	if _, err := e.PushCapture(nil); !errors.Is(err, impl.ErrEmptyBlock) {
		t.Fatalf("want ErrEmptyBlock, got %v", err)
	}
}

func TestCapacityEqualsConfiguredSamples(t *testing.T) {
	e := impl.NewEchoTap(tapConfig())
	if got := e.Capacity(); got != 64 {
		t.Fatalf("want capacity 64, got %d", got)
	}
}

func TestPendingTracksReferenceFill(t *testing.T) {
	e := impl.NewEchoTap(tapConfig())
	if got := e.Pending(); got != 0 {
		t.Fatalf("empty buffer pending: want 0, got %d", got)
	}
	if err := e.PushReference([]int16{1, 2, 3, 4}); err != nil {
		t.Fatalf("push reference: %v", err)
	}
	if got := e.Pending(); got != 4 {
		t.Fatalf("after four samples: want 4, got %d", got)
	}
}

func TestEstimateDelayBeforeCaptureIsUnknown(t *testing.T) {
	e := impl.NewEchoTap(tapConfig())
	if err := e.PushReference([]int16{3, 1, 4, 1, 5}); err != nil {
		t.Fatalf("push reference: %v", err)
	}
	delay, conf := e.EstimateDelay()
	if delay != -1 {
		t.Fatalf("want delay -1 before capture, got %d", delay)
	}
	if conf != 0 {
		t.Fatalf("want confidence 0 before capture, got %v", conf)
	}
}

func TestWrapCountCountsOverwrittenSamples(t *testing.T) {
	e := impl.NewEchoTap(tapConfig())
	if err := e.PushReference(refSignal(12)); err != nil {
		t.Fatalf("push reference: %v", err)
	}
	if got := e.WrapCount(); got != 0 {
		t.Fatalf("want 0 overwritten samples, got %d", got)
	}
	if got := e.Pending(); got != 12 {
		t.Fatalf("want 12 pending samples, got %d", got)
	}
	if err := e.PushReference(make([]int16, 60)); err != nil {
		t.Fatalf("push reference: %v", err)
	}
	if got := e.WrapCount(); got != 8 {
		t.Fatalf("want 8 overwritten samples, got %d", got)
	}
}

func TestEstimateDelayFindsThreeSampleLag(t *testing.T) {
	e := impl.NewEchoTap(tapConfig())
	ref := refSignal(64)
	pushReference(t, e, ref)
	capture := delayedSignal(ref, 3)
	residual, err := e.PushCapture(capture)
	if err != nil {
		t.Fatalf("push capture: %v", err)
	}
	if len(residual) != len(capture) {
		t.Fatalf("residual length: want %d, got %d", len(capture), len(residual))
	}
	delay, conf := e.EstimateDelay()
	if delay != 3 {
		t.Fatalf("want delay 3, got %d", delay)
	}
	if conf < 0.9 {
		t.Fatalf("want high confidence, got %v", conf)
	}
}

func TestEstimateDelayTracksFiveSampleLag(t *testing.T) {
	e := impl.NewEchoTap(tapConfig())
	ref := refSignal(64)
	pushReference(t, e, ref)
	if _, err := e.PushCapture(delayedSignal(ref, 5)); err != nil {
		t.Fatalf("push capture: %v", err)
	}
	delay, conf := e.EstimateDelay()
	if delay != 5 {
		t.Fatalf("want delay 5, got %d", delay)
	}
	if conf <= 0 {
		t.Fatalf("want positive confidence, got %v", conf)
	}
}

func TestResidualEqualsCaptureWithoutReference(t *testing.T) {
	e := impl.NewEchoTap(tapConfig())
	capture := []int16{7, -3, 5, 9, -11}
	residual, err := e.PushCapture(capture)
	if err != nil {
		t.Fatalf("push capture: %v", err)
	}
	if len(residual) != len(capture) {
		t.Fatalf("residual length: want %d, got %d", len(capture), len(residual))
	}
	for i := range capture {
		if residual[i] != capture[i] {
			t.Fatalf("sample %d: want %d, got %d", i, capture[i], residual[i])
		}
	}
}

func TestDoubleTalkPassesCaptureThrough(t *testing.T) {
	e := impl.NewEchoTap(tapConfig())
	ref := refSignal(64)
	pushReference(t, e, ref)
	e.SetDoubleTalk(true)
	capture := delayedSignal(ref, 4)
	residual, err := e.PushCapture(capture)
	if err != nil {
		t.Fatalf("push capture: %v", err)
	}
	for i := range capture {
		if residual[i] != capture[i] {
			t.Fatalf("sample %d during double talk: want %d, got %d", i, capture[i], residual[i])
		}
	}
}

func TestFreezeMarksSnapshotFrozen(t *testing.T) {
	e := impl.NewEchoTap(tapConfig())
	if err := e.PushReference([]int16{1, 2, 3, 4}); err != nil {
		t.Fatalf("push reference: %v", err)
	}
	if err := e.Freeze(); err != nil {
		t.Fatalf("freeze: %v", err)
	}
	if !e.Snapshot().Frozen {
		t.Fatalf("snapshot must report frozen state")
	}
	if err := e.Freeze(); err != nil {
		t.Fatalf("repeated freeze must succeed: %v", err)
	}
}

func TestDriftBeyondThresholdStepsGradually(t *testing.T) {
	e := impl.NewEchoTap(tapConfig())
	ref := refSignal(64)
	pushReference(t, e, ref)
	if _, err := e.PushCapture(delayedSignal(ref, 3)); err != nil {
		t.Fatalf("push capture: %v", err)
	}
	if delay, _ := e.EstimateDelay(); delay != 3 {
		t.Fatalf("initial delay: want 3, got %d", delay)
	}
	if _, err := e.PushCapture(delayedSignal(ref, 12)); err != nil {
		t.Fatalf("push capture: %v", err)
	}
	if delay, _ := e.EstimateDelay(); delay != 5 {
		t.Fatalf("first drift step: want 5, got %d", delay)
	}
	if _, err := e.PushCapture(delayedSignal(ref, 12)); err != nil {
		t.Fatalf("push capture: %v", err)
	}
	if delay, _ := e.EstimateDelay(); delay != 7 {
		t.Fatalf("second drift step: want 7, got %d", delay)
	}
}

func TestSnapshotRestoreKeepsDelay(t *testing.T) {
	src := impl.NewEchoTap(tapConfig())
	ref := refSignal(64)
	pushReference(t, src, ref)
	if _, err := src.PushCapture(delayedSignal(ref, 3)); err != nil {
		t.Fatalf("push capture: %v", err)
	}
	snap := src.Snapshot()
	if snap.Delay != 3 {
		t.Fatalf("snapshot delay: want 3, got %d", snap.Delay)
	}
	dst := impl.NewEchoTap(tapConfig())
	if err := dst.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	delay, conf := dst.EstimateDelay()
	if delay != 3 {
		t.Fatalf("restored delay: want 3, got %d", delay)
	}
	if conf != snap.Confidence {
		t.Fatalf("restored confidence: want %v, got %v", snap.Confidence, conf)
	}
}

func TestFrozenTapKeepsDelayUntilUnfreeze(t *testing.T) {
	e := impl.NewEchoTap(tapConfig())
	ref := refSignal(64)
	pushReference(t, e, ref)
	if _, err := e.PushCapture(delayedSignal(ref, 3)); err != nil {
		t.Fatalf("push capture: %v", err)
	}
	if err := e.Freeze(); err != nil {
		t.Fatalf("freeze: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := e.PushCapture(delayedSignal(ref, 12)); err != nil {
			t.Fatalf("push capture while frozen: %v", err)
		}
	}
	if delay, _ := e.EstimateDelay(); delay != 3 {
		t.Fatalf("frozen tap moved delay: want 3, got %d", delay)
	}
	if err := e.Unfreeze(); err != nil {
		t.Fatalf("unfreeze: %v", err)
	}
	if delay, _ := e.EstimateDelay(); delay != 5 {
		t.Fatalf("unfreeze must apply one capped correction: want 5, got %d", delay)
	}
}

func TestRestoreRejectsInconsistentSnapshot(t *testing.T) {
	e := impl.NewEchoTap(tapConfig())
	if err := e.Restore(impl.AecSnapshot{Delay: -9}); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("want ErrBadSnapshot, got %v", err)
	}
	delay, conf := e.EstimateDelay()
	if delay != -1 || conf != 0 {
		t.Fatalf("failed restore changed state: delay=%d conf=%v", delay, conf)
	}
}

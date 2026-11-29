package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-c-03"
)

func newTestResampler(t *testing.T, inRate, outRate, channels, queueLimit int) *impl.Resampler {
	t.Helper()
	r, err := impl.NewResampler(impl.Config{InRate: inRate, OutRate: outRate, Channels: channels, QueueLimit: queueLimit})
	if err != nil {
		t.Fatalf("new resampler: %v", err)
	}
	return r
}

func ramp(n int) []int16 {
	p := make([]int16, n)
	for i := range p {
		p[i] = int16(i % 1000)
	}
	return p
}

func TestNewResamplerRejectsZeroInRate(t *testing.T) {
	_, err := impl.NewResampler(impl.Config{InRate: 0, OutRate: 48000, Channels: 2, QueueLimit: 1024})
	if !errors.Is(err, impl.ErrInvalidRate) {
		t.Fatalf("want ErrInvalidRate, got %v", err)
	}
}

func TestNewResamplerRejectsTooManyChannels(t *testing.T) {
	_, err := impl.NewResampler(impl.Config{InRate: 48000, OutRate: 48000, Channels: 9, QueueLimit: 1024})
	if !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("want ErrInvalidConfig, got %v", err)
	}
}

func TestWriteRejectsMisalignedFrame(t *testing.T) {
	r := newTestResampler(t, 48000, 48000, 2, 1024)
	if err := r.Write([]int16{1, 2, 3, 4, 5}); !errors.Is(err, impl.ErrFrameAlign) {
		t.Fatalf("want ErrFrameAlign, got %v", err)
	}
}

func TestWriteBackpressureWhenQueueFull(t *testing.T) {
	r := newTestResampler(t, 48000, 48000, 1, 32)
	if err := r.Write(ramp(64)); !errors.Is(err, impl.ErrBackpressure) {
		t.Fatalf("want ErrBackpressure, got %v", err)
	}
	if got := r.PendingInput(); got != 0 {
		t.Fatalf("rejected write must leave queue untouched, got %d frames", got)
	}
}

func TestPendingInputCountsFrames(t *testing.T) {
	r := newTestResampler(t, 48000, 48000, 2, 1024)
	if err := r.Write(ramp(200)); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := r.PendingInput(); got != 100 {
		t.Fatalf("want 100 pending frames, got %d", got)
	}
}

func TestAvailableMatchesRatio(t *testing.T) {
	r := newTestResampler(t, 48000, 96000, 1, 1024)
	if err := r.Write(ramp(100)); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := r.Available(); got != 200 {
		t.Fatalf("want 200 available samples, got %d", got)
	}
}

func TestSameRatePassthrough(t *testing.T) {
	r := newTestResampler(t, 48000, 48000, 1, 4096)
	in := ramp(240)
	if err := r.Write(in); err != nil {
		t.Fatalf("write: %v", err)
	}
	dst := make([]int16, 240)
	n, err := r.Read(dst)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if n != 240 {
		t.Fatalf("want 240 samples, got %d", n)
	}
	for i := range in {
		if dst[i] != in[i] {
			t.Fatalf("sample %d not preserved: want %d got %d", i, in[i], dst[i])
		}
	}
}

func TestDownsampleOutputCount(t *testing.T) {
	r := newTestResampler(t, 48000, 44100, 1, 8192)
	if err := r.Write(ramp(4800)); err != nil {
		t.Fatalf("write: %v", err)
	}
	dst := make([]int16, 6000)
	n, err := r.Read(dst)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if n != 4410 {
		t.Fatalf("want 4410 samples, got %d", n)
	}
}

func TestUpsampleStereoOutputCount(t *testing.T) {
	r := newTestResampler(t, 22050, 44100, 2, 8192)
	if err := r.Write(ramp(440)); err != nil {
		t.Fatalf("write: %v", err)
	}
	dst := make([]int16, 1000)
	n, err := r.Read(dst)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if n != 880 {
		t.Fatalf("want 880 samples, got %d", n)
	}
}

func TestFlushEmitsZeroOrderHoldTail(t *testing.T) {
	r := newTestResampler(t, 48000, 44100, 1, 8192)
	if err := r.Write(ramp(100)); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := r.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	dst := make([]int16, 200)
	n, err := r.Read(dst)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if n != 92 {
		t.Fatalf("want 92 samples after flush, got %d", n)
	}
}

func TestStatsTotals(t *testing.T) {
	r := newTestResampler(t, 48000, 24000, 1, 4096)
	if err := r.Write(ramp(300)); err != nil {
		t.Fatalf("write: %v", err)
	}
	dst := make([]int16, 400)
	n, err := r.Read(dst)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if n != 150 {
		t.Fatalf("want 150 samples, got %d", n)
	}
	st := r.Stats()
	if st.InSamples != 300 {
		t.Fatalf("want 300 input samples, got %d", st.InSamples)
	}
	if st.OutSamples != 150 {
		t.Fatalf("want 150 output samples, got %d", st.OutSamples)
	}
}

func TestResetClearsCounters(t *testing.T) {
	r := newTestResampler(t, 48000, 24000, 1, 4096)
	if err := r.Write(ramp(300)); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := r.Read(make([]int16, 200)); err != nil {
		t.Fatalf("read: %v", err)
	}
	if err := r.Reset(); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if got := r.PendingInput(); got != 0 {
		t.Fatalf("want empty queue after reset, got %d", got)
	}
	st := r.Stats()
	if st.InSamples != 0 || st.OutSamples != 0 {
		t.Fatalf("want zeroed stats, got in=%d out=%d", st.InSamples, st.OutSamples)
	}
}

func TestConfigureSwitchesRatio(t *testing.T) {
	r := newTestResampler(t, 48000, 48000, 1, 8192)
	if err := r.Configure(44100, 48000, 1); err != nil {
		t.Fatalf("configure: %v", err)
	}
	if err := r.Write(ramp(441)); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := r.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	dst := make([]int16, 600)
	n, err := r.Read(dst)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if n != 480 {
		t.Fatalf("want 480 samples, got %d", n)
	}
}

func TestConfigureRejectsZeroOutRate(t *testing.T) {
	r := newTestResampler(t, 48000, 48000, 1, 1024)
	if err := r.Configure(48000, 0, 1); !errors.Is(err, impl.ErrInvalidRate) {
		t.Fatalf("want ErrInvalidRate, got %v", err)
	}
}

func TestSetQueueLimitRejectsZero(t *testing.T) {
	r := newTestResampler(t, 48000, 48000, 1, 1024)
	if err := r.SetQueueLimit(0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("want ErrInvalidConfig, got %v", err)
	}
	if err := r.SetQueueLimit(64); err != nil {
		t.Fatalf("valid limit rejected: %v", err)
	}
}

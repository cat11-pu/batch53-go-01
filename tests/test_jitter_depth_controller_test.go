package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch53-go-game-c-04"
)

func newTestJitterBuffer(t *testing.T, maxFrames, maxBytes, depthMs int) *impl.JitterBuffer {
	t.Helper()
	b, err := impl.NewJitterBuffer(impl.JitterConfig{MaxFrames: maxFrames, MaxBytes: maxBytes, TargetDepthMs: depthMs})
	if err != nil {
		t.Fatalf("new jitter buffer: %v", err)
	}
	return b
}

func mustPush(t *testing.T, b *impl.JitterBuffer, seq uint16) {
	t.Helper()
	if err := b.Push(seq, uint32(seq)*100, []byte{byte(seq)}); err != nil {
		t.Fatalf("push seq %d: %v", seq, err)
	}
}

func TestNewJitterBufferRejectsZeroLimits(t *testing.T) {
	_, err := impl.NewJitterBuffer(impl.JitterConfig{MaxFrames: 0, MaxBytes: 1024, TargetDepthMs: 60})
	if !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("want ErrInvalidConfig, got %v", err)
	}
}

func TestPushRejectsPayloadOverByteLimit(t *testing.T) {
	b := newTestJitterBuffer(t, 8, 8, 60)
	if err := b.Push(1, 100, make([]byte, 9)); !errors.Is(err, impl.ErrFrameLimit) {
		t.Fatalf("want ErrFrameLimit, got %v", err)
	}
}

func TestPushDuplicateRejected(t *testing.T) {
	b := newTestJitterBuffer(t, 8, 1024, 60)
	mustPush(t, b, 7)
	if err := b.Push(7, 700, []byte{7}); !errors.Is(err, impl.ErrDuplicate) {
		t.Fatalf("want ErrDuplicate, got %v", err)
	}
	if got := b.Metrics().Received; got != 1 {
		t.Fatalf("want 1 received frame, got %d", got)
	}
}

func TestPopReturnsFramesInSeqOrder(t *testing.T) {
	b := newTestJitterBuffer(t, 8, 4096, 20)
	for _, seq := range []uint16{10, 11, 12} {
		mustPush(t, b, seq)
	}
	now := time.Now().Add(time.Second)
	want := []uint16{10, 11, 12}
	for i, w := range want {
		f, ok := b.Pop(now)
		if !ok {
			t.Fatalf("pop %d returned no frame", i)
		}
		if f.Seq != w {
			t.Fatalf("pop %d: want seq %d, got %d", i, w, f.Seq)
		}
		if len(f.Payload) != 1 || f.Payload[0] != byte(w) {
			t.Fatalf("pop %d: payload mismatch %v", i, f.Payload)
		}
	}
}

func TestPopWaitsForTargetDepth(t *testing.T) {
	b := newTestJitterBuffer(t, 8, 1024, 200)
	mustPush(t, b, 1)
	if f, ok := b.Pop(time.Now().Add(5 * time.Millisecond)); ok {
		t.Fatalf("frame released too early: %+v", f)
	}
	f, ok := b.Pop(time.Now().Add(time.Second))
	if !ok {
		t.Fatalf("frame not released after target depth")
	}
	if f.Seq != 1 {
		t.Fatalf("want seq 1, got %d", f.Seq)
	}
}

func TestPopEmptyCountsUnderrun(t *testing.T) {
	b := newTestJitterBuffer(t, 8, 1024, 20)
	if _, ok := b.Pop(time.Now().Add(time.Second)); ok {
		t.Fatalf("empty buffer must not release a frame")
	}
	if got := b.Metrics().Underruns; got != 1 {
		t.Fatalf("want 1 underrun, got %d", got)
	}
}

func TestSeqWrapAroundOrder(t *testing.T) {
	b := newTestJitterBuffer(t, 16, 8192, 20)
	for _, seq := range []uint16{65534, 65535, 0, 1} {
		mustPush(t, b, seq)
	}
	now := time.Now().Add(time.Second)
	for _, w := range []uint16{65534, 65535, 0, 1} {
		f, ok := b.Pop(now)
		if !ok {
			t.Fatalf("pop of seq %d returned no frame", w)
		}
		if f.Seq != w {
			t.Fatalf("want seq %d, got %d", w, f.Seq)
		}
	}
}

func TestStalePacketDropped(t *testing.T) {
	b := newTestJitterBuffer(t, 8, 1024, 20)
	mustPush(t, b, 5)
	if _, ok := b.Pop(time.Now().Add(time.Second)); !ok {
		t.Fatalf("setup pop failed")
	}
	if err := b.Push(4, 400, []byte{4}); !errors.Is(err, impl.ErrStalePacket) {
		t.Fatalf("want ErrStalePacket, got %v", err)
	}
	if got := b.Metrics().LateDrops; got != 1 {
		t.Fatalf("want 1 late drop, got %d", got)
	}
}

func TestMaxFramesDropsOldest(t *testing.T) {
	b := newTestJitterBuffer(t, 3, 4096, 20)
	for _, seq := range []uint16{1, 2, 3, 4} {
		if err := b.Push(seq, uint32(seq)*100, []byte{byte(seq)}); err != nil {
			t.Fatalf("push seq %d: %v", seq, err)
		}
	}
	if got := b.Pending(); got != 3 {
		t.Fatalf("want 3 pending frames, got %d", got)
	}
	if got := b.Metrics().Overflows; got != 1 {
		t.Fatalf("want 1 overflow, got %d", got)
	}
	f, ok := b.Pop(time.Now().Add(time.Second))
	if !ok {
		t.Fatalf("pop returned no frame")
	}
	if f.Seq != 2 {
		t.Fatalf("want oldest surviving seq 2, got %d", f.Seq)
	}
}

func TestRebaseResetsBaseline(t *testing.T) {
	b := newTestJitterBuffer(t, 8, 4096, 20)
	for _, seq := range []uint16{100, 101, 102} {
		mustPush(t, b, seq)
	}
	if err := b.Rebase(200); err != nil {
		t.Fatalf("rebase: %v", err)
	}
	mustPush(t, b, 200)
	f, ok := b.Pop(time.Now().Add(time.Second))
	if !ok {
		t.Fatalf("pop after rebase returned no frame")
	}
	if f.Seq != 200 {
		t.Fatalf("want seq 200 after rebase, got %d", f.Seq)
	}
	if got := b.Metrics().Rebases; got != 1 {
		t.Fatalf("want 1 rebase, got %d", got)
	}
}

func TestSnapshotRestoreKeepsQueue(t *testing.T) {
	src := newTestJitterBuffer(t, 8, 4096, 20)
	mustPush(t, src, 20)
	mustPush(t, src, 21)
	snap := src.Snapshot()
	if len(snap.Frames) != 2 {
		t.Fatalf("want 2 frames in snapshot, got %d", len(snap.Frames))
	}
	dst := newTestJitterBuffer(t, 8, 4096, 20)
	if err := dst.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := dst.Pending(); got != 2 {
		t.Fatalf("want 2 pending frames after restore, got %d", got)
	}
	now := time.Now().Add(time.Second)
	for _, w := range []uint16{20, 21} {
		f, ok := dst.Pop(now)
		if !ok || f.Seq != w {
			t.Fatalf("want seq %d after restore, got %+v ok=%v", w, f, ok)
		}
	}
}

func TestRestoreRejectsOverLimitSnapshot(t *testing.T) {
	b := newTestJitterBuffer(t, 3, 4096, 20)
	snap := impl.JitterSnapshot{NextSeq: 1, TargetDepthMs: 20}
	for i := uint16(1); i <= 5; i++ {
		snap.Frames = append(snap.Frames, impl.AudioFrame{Seq: i, Ts: uint32(i) * 100, Payload: []byte{byte(i)}})
	}
	if err := b.Restore(snap); !errors.Is(err, impl.ErrFrameLimit) {
		t.Fatalf("want ErrFrameLimit, got %v", err)
	}
}

func TestSetTargetDepthValidation(t *testing.T) {
	b := newTestJitterBuffer(t, 8, 1024, 60)
	if err := b.SetTargetDepth(600); !errors.Is(err, impl.ErrInvalidDepth) {
		t.Fatalf("want ErrInvalidDepth, got %v", err)
	}
	if err := b.SetTargetDepth(40); err != nil {
		t.Fatalf("set target depth: %v", err)
	}
	if got := b.TargetDepth(); got != 40 {
		t.Fatalf("want target depth 40, got %d", got)
	}
}

func TestMetricsAfterMixedTraffic(t *testing.T) {
	b := newTestJitterBuffer(t, 4, 4096, 20)
	for seq := uint16(1); seq <= 5; seq++ {
		if err := b.Push(seq, uint32(seq)*100, []byte{byte(seq)}); err != nil {
			t.Fatalf("push seq %d: %v", seq, err)
		}
	}
	if err := b.Push(5, 500, []byte{5}); !errors.Is(err, impl.ErrDuplicate) {
		t.Fatalf("want ErrDuplicate, got %v", err)
	}
	if _, ok := b.Pop(time.Now().Add(time.Second)); !ok {
		t.Fatalf("pop returned no frame")
	}
	if err := b.Push(1, 100, []byte{1}); !errors.Is(err, impl.ErrStalePacket) {
		t.Fatalf("want ErrStalePacket, got %v", err)
	}
	m := b.Metrics()
	if m.Received != 5 {
		t.Fatalf("want 5 received, got %d", m.Received)
	}
	if m.Overflows != 1 {
		t.Fatalf("want 1 overflow, got %d", m.Overflows)
	}
	if m.LateDrops != 1 {
		t.Fatalf("want 1 late drop, got %d", m.LateDrops)
	}
}

func TestSetLimitsValidation(t *testing.T) {
	b := newTestJitterBuffer(t, 8, 1024, 60)
	if err := b.SetLimits(0, 1024); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("want ErrInvalidConfig, got %v", err)
	}
	if err := b.SetLimits(16, 2048); err != nil {
		t.Fatalf("valid limits rejected: %v", err)
	}
}

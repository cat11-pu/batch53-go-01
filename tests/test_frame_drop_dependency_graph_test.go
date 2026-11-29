package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-c-15"
)

func chainConfig() impl.QueueConfig {
	return impl.QueueConfig{
		MaxBytes:     1000,
		MaxGopFrames: 8,
		MaxInFlight:  4,
	}
}

func frame(id uint64, gop uint32, refs []uint64, idr bool, bytes int) impl.VideoFrame {
	return impl.VideoFrame{ID: id, GopID: gop, RefIDs: refs, IDR: idr, Bytes: bytes}
}

func enqueueAll(t *testing.T, g *impl.GopChain, frames ...impl.VideoFrame) {
	t.Helper()
	for _, f := range frames {
		if err := g.Enqueue(f); err != nil {
			t.Fatalf("enqueue frame %d: %v", f.ID, err)
		}
	}
}

func TestEnqueueRejectsInvalidFrame(t *testing.T) {
	g := impl.NewGopChain(chainConfig())
	if err := g.Enqueue(frame(0, 1, nil, true, 100)); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("zero id: want ErrInvalidFrame, got %v", err)
	}
	if err := g.Enqueue(frame(1, 0, nil, true, 100)); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("zero gop: want ErrInvalidFrame, got %v", err)
	}
	if err := g.Enqueue(frame(2, 1, nil, true, 0)); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("zero bytes: want ErrInvalidFrame, got %v", err)
	}
}

func TestEnqueueRejectsDuplicateID(t *testing.T) {
	g := impl.NewGopChain(chainConfig())
	enqueueAll(t, g, frame(1, 1, nil, true, 100))
	if err := g.Enqueue(frame(1, 1, nil, true, 100)); !errors.Is(err, impl.ErrDuplicateFrame) {
		t.Fatalf("want ErrDuplicateFrame, got %v", err)
	}
}

func TestEnqueueRejectsOversizedFrame(t *testing.T) {
	g := impl.NewGopChain(chainConfig())
	if err := g.Enqueue(frame(1, 1, nil, true, 2000)); !errors.Is(err, impl.ErrFrameTooLarge) {
		t.Fatalf("want ErrFrameTooLarge, got %v", err)
	}
}

func TestEnqueueRejectsMissingReference(t *testing.T) {
	g := impl.NewGopChain(chainConfig())
	if err := g.Enqueue(frame(2, 1, []uint64{99}, false, 100)); !errors.Is(err, impl.ErrMissingReference) {
		t.Fatalf("want ErrMissingReference, got %v", err)
	}
}

func TestEnqueueRejectsGopFrameLimit(t *testing.T) {
	cfg := chainConfig()
	cfg.MaxGopFrames = 2
	g := impl.NewGopChain(cfg)
	enqueueAll(t, g,
		frame(1, 1, nil, true, 100),
		frame(2, 1, []uint64{1}, false, 100),
	)
	if err := g.Enqueue(frame(3, 1, []uint64{2}, false, 100)); !errors.Is(err, impl.ErrGopTooLarge) {
		t.Fatalf("want ErrGopTooLarge, got %v", err)
	}
}

func TestEnqueueRejectsOverQueueBytes(t *testing.T) {
	cfg := chainConfig()
	cfg.MaxBytes = 250
	g := impl.NewGopChain(cfg)
	enqueueAll(t, g,
		frame(1, 1, nil, true, 100),
		frame(2, 1, []uint64{1}, false, 100),
	)
	if err := g.Enqueue(frame(3, 1, []uint64{2}, false, 100)); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("want ErrQueueFull, got %v", err)
	}
}

func TestDropToFitDropsOldestGopWholeChain(t *testing.T) {
	g := impl.NewGopChain(chainConfig())
	enqueueAll(t, g,
		frame(1, 1, nil, true, 100),
		frame(2, 1, []uint64{1}, false, 100),
		frame(3, 2, nil, true, 100),
		frame(4, 2, []uint64{3}, false, 100),
	)
	if dropped := g.DropToFit(250); dropped != 2 {
		t.Fatalf("want 2 dropped frames, got %d", dropped)
	}
	if n := g.Len(); n != 2 {
		t.Fatalf("want 2 remaining frames, got %d", n)
	}
	if got := g.QueueBytes(); got != 200 {
		t.Fatalf("want 200 queue bytes, got %d", got)
	}
}

func TestDropToFitCascadesToDependentFrames(t *testing.T) {
	g := impl.NewGopChain(chainConfig())
	enqueueAll(t, g,
		frame(1, 1, nil, true, 100),
		frame(2, 1, []uint64{1}, false, 100),
		frame(3, 2, []uint64{2}, false, 100),
	)
	if dropped := g.DropToFit(0); dropped != 3 {
		t.Fatalf("want 3 dropped frames including the dependent frame, got %d", dropped)
	}
	if n := g.Len(); n != 0 {
		t.Fatalf("queue must be empty, got %d frames", n)
	}
	if got := g.FreedBytes(); got != 300 {
		t.Fatalf("want 300 freed bytes, got %d", got)
	}
}

func TestDropToFitSkipsPinnedGop(t *testing.T) {
	g := impl.NewGopChain(chainConfig())
	enqueueAll(t, g,
		frame(1, 1, nil, true, 100),
		frame(2, 1, []uint64{1}, false, 100),
		frame(3, 2, nil, true, 100),
	)
	if err := g.Pin(1); err != nil {
		t.Fatalf("pin: %v", err)
	}
	if dropped := g.DropToFit(0); dropped != 1 {
		t.Fatalf("want only the unpinned gop dropped, got %d", dropped)
	}
	if n := g.Len(); n != 2 {
		t.Fatalf("pinned gop must survive, got %d frames", n)
	}
	if got := g.QueueBytes(); got != 200 {
		t.Fatalf("want 200 queue bytes, got %d", got)
	}
}

func TestPinRejectsUnknownGop(t *testing.T) {
	g := impl.NewGopChain(chainConfig())
	enqueueAll(t, g, frame(1, 1, nil, true, 100))
	if err := g.Pin(9); !errors.Is(err, impl.ErrUnknownGop) {
		t.Fatalf("want ErrUnknownGop, got %v", err)
	}
}

func TestUnpinAllowsDrop(t *testing.T) {
	g := impl.NewGopChain(chainConfig())
	enqueueAll(t, g,
		frame(1, 1, nil, true, 100),
		frame(2, 1, []uint64{1}, false, 100),
		frame(3, 2, nil, true, 100),
	)
	if err := g.Pin(1); err != nil {
		t.Fatalf("pin: %v", err)
	}
	if dropped := g.DropToFit(0); dropped != 1 {
		t.Fatalf("want 1 dropped frame, got %d", dropped)
	}
	if err := g.Unpin(1); err != nil {
		t.Fatalf("unpin: %v", err)
	}
	if dropped := g.DropToFit(0); dropped != 2 {
		t.Fatalf("want 2 dropped frames after unpin, got %d", dropped)
	}
	if n := g.Len(); n != 0 {
		t.Fatalf("queue must be empty, got %d frames", n)
	}
}

func TestSetQueueCapRejectsNonPositive(t *testing.T) {
	g := impl.NewGopChain(chainConfig())
	if err := g.SetQueueCap(0); !errors.Is(err, impl.ErrInvalidCapacity) {
		t.Fatalf("want ErrInvalidCapacity, got %v", err)
	}
	if err := g.SetQueueCap(-64); !errors.Is(err, impl.ErrInvalidCapacity) {
		t.Fatalf("want ErrInvalidCapacity for negative cap, got %v", err)
	}
}

func TestRetransmitEnforcesInFlightLimit(t *testing.T) {
	cfg := chainConfig()
	cfg.MaxInFlight = 2
	g := impl.NewGopChain(cfg)
	enqueueAll(t, g,
		frame(1, 1, nil, true, 100),
		frame(2, 1, []uint64{1}, false, 100),
		frame(3, 1, []uint64{2}, false, 100),
	)
	if err := g.Retransmit(1); err != nil {
		t.Fatalf("first retransmit: %v", err)
	}
	if err := g.Retransmit(2); err != nil {
		t.Fatalf("second retransmit: %v", err)
	}
	if err := g.Retransmit(3); !errors.Is(err, impl.ErrInFlightLimit) {
		t.Fatalf("want ErrInFlightLimit, got %v", err)
	}
	if err := g.Retransmit(1); err != nil {
		t.Fatalf("repeated retransmit must be idempotent: %v", err)
	}
}

func TestDroppedLedgerAccumulates(t *testing.T) {
	g := impl.NewGopChain(chainConfig())
	enqueueAll(t, g,
		frame(1, 1, nil, true, 100),
		frame(2, 1, []uint64{1}, false, 100),
		frame(3, 2, nil, true, 100),
		frame(4, 2, []uint64{3}, false, 100),
	)
	if dropped := g.DropToFit(250); dropped != 2 {
		t.Fatalf("want 2 dropped frames, got %d", dropped)
	}
	if n := g.Dropped(); n != 2 {
		t.Fatalf("want dropped counter 2, got %d", n)
	}
	if freed := g.FreedBytes(); freed != 200 {
		t.Fatalf("want 200 freed bytes, got %d", freed)
	}
}

func TestSnapshotRestoreKeepsQueue(t *testing.T) {
	src := impl.NewGopChain(chainConfig())
	enqueueAll(t, src,
		frame(1, 1, nil, true, 100),
		frame(2, 1, []uint64{1}, false, 100),
		frame(3, 2, nil, true, 100),
	)
	if err := src.Pin(2); err != nil {
		t.Fatalf("pin: %v", err)
	}
	snap := src.Snapshot()
	dst := impl.NewGopChain(chainConfig())
	if err := dst.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if n := dst.Len(); n != 3 {
		t.Fatalf("want 3 frames after restore, got %d", n)
	}
	if got := dst.QueueBytes(); got != 300 {
		t.Fatalf("want 300 queue bytes after restore, got %d", got)
	}
	pinned := false
	for _, id := range dst.Snapshot().Pinned {
		if id == 2 {
			pinned = true
		}
	}
	if !pinned {
		t.Fatalf("pinned gop lost after restore")
	}
	if err := dst.Unpin(2); err != nil {
		t.Fatalf("unpin after restore: %v", err)
	}
	if dropped := dst.DropToFit(0); dropped != 3 {
		t.Fatalf("want 3 dropped frames, got %d", dropped)
	}
}

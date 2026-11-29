package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-b-20"
)

func newWindow() *impl.Window {
	return impl.NewWindow(impl.QueryCaps{MaxInFlight: 16, PerObject: 4, MaxSubmitsPerFrame: 32, Hysteresis: 2})
}

func sphere() impl.Bounds {
	return impl.Bounds{CenterX: 1, CenterY: 2, CenterZ: 3, Radius: 0.5}
}

func mustSubmit(t *testing.T, w *impl.Window, objID uint32) impl.QueryTicket {
	t.Helper()
	ticket, err := w.Submit(objID, sphere())
	if err != nil {
		t.Fatalf("submit object %d: %v", objID, err)
	}
	return ticket
}

func TestSubmitReturnsTicket(t *testing.T) {
	w := newWindow()
	ticket := mustSubmit(t, w, 1)
	if ticket.ObjID != 1 || ticket.Gen != 1 || ticket.Frame != 0 {
		t.Fatalf("ticket = %+v, want object 1 generation 1 frame 0", ticket)
	}
	if got := w.Pending(); got != 1 {
		t.Fatalf("pending = %d, want 1", got)
	}
	if got := w.InFlight(1); got != 1 {
		t.Fatalf("in flight = %d, want 1", got)
	}
	if !w.Visible(1) {
		t.Fatalf("a fresh object must start visible")
	}
	if got := w.Stats().Submitted; got != 1 {
		t.Fatalf("submitted = %d, want 1", got)
	}
}

func TestSubmitEnforcesPerObjectWindow(t *testing.T) {
	w := impl.NewWindow(impl.QueryCaps{MaxInFlight: 16, PerObject: 2, MaxSubmitsPerFrame: 32, Hysteresis: 2})
	mustSubmit(t, w, 1)
	mustSubmit(t, w, 1)
	if _, err := w.Submit(1, sphere()); !errors.Is(err, impl.ErrWindowFull) {
		t.Fatalf("third query: want ErrWindowFull, got %v", err)
	}
	if got := w.Pending(); got != 2 {
		t.Fatalf("pending = %d, want 2", got)
	}
}

func TestSubmitEnforcesGlobalPool(t *testing.T) {
	w := impl.NewWindow(impl.QueryCaps{MaxInFlight: 2, PerObject: 2, MaxSubmitsPerFrame: 32, Hysteresis: 2})
	mustSubmit(t, w, 1)
	mustSubmit(t, w, 2)
	if _, err := w.Submit(3, sphere()); !errors.Is(err, impl.ErrPoolExhausted) {
		t.Fatalf("third object: want ErrPoolExhausted, got %v", err)
	}
	if got := w.Pending(); got != 2 {
		t.Fatalf("pending = %d, want 2", got)
	}
}

func TestSubmitEnforcesFrameQuota(t *testing.T) {
	w := impl.NewWindow(impl.QueryCaps{MaxInFlight: 16, PerObject: 4, MaxSubmitsPerFrame: 2, Hysteresis: 2})
	mustSubmit(t, w, 1)
	mustSubmit(t, w, 1)
	if _, err := w.Submit(1, sphere()); !errors.Is(err, impl.ErrFrameQuotaExceeded) {
		t.Fatalf("third submit: want ErrFrameQuotaExceeded, got %v", err)
	}
	w.BeginFrame(1)
	next := mustSubmit(t, w, 1)
	if next.Frame != 1 || next.Gen != 3 {
		t.Fatalf("ticket after new frame = %+v, want frame 1 generation 3", next)
	}
}

func TestSubmitRejectsInvalidBounds(t *testing.T) {
	w := newWindow()
	bad := []impl.Bounds{
		{CenterX: 1, Radius: 0},
		{CenterX: 1, Radius: -2},
		{CenterX: 1, Radius: math.NaN()},
		{CenterX: math.Inf(1), Radius: 1},
	}
	for i, bounds := range bad {
		if _, err := w.Submit(1, bounds); !errors.Is(err, impl.ErrInvalidBounds) {
			t.Fatalf("bounds %d: want ErrInvalidBounds, got %v", i, err)
		}
	}
	if got := w.Pending(); got != 0 {
		t.Fatalf("pending = %d after rejects, want 0", got)
	}
}

func TestResolveUnknownTicketIsStale(t *testing.T) {
	w := newWindow()
	if err := w.Resolve(impl.QueryTicket{ObjID: 1, Gen: 1, Frame: 0}, true); !errors.Is(err, impl.ErrStaleTicket) {
		t.Fatalf("unknown ticket: want ErrStaleTicket, got %v", err)
	}
	if got := w.Stats().Stale; got != 1 {
		t.Fatalf("stale = %d, want 1", got)
	}
}

func TestResolveDropsStaleTicket(t *testing.T) {
	w := newWindow()
	first := mustSubmit(t, w, 1)
	second := mustSubmit(t, w, 1)
	if err := w.Resolve(first, false); err != nil {
		t.Fatalf("resolve first: %v", err)
	}
	if err := w.Resolve(second, false); err != nil {
		t.Fatalf("resolve second: %v", err)
	}
	if w.Visible(1) {
		t.Fatalf("two hidden results must make the object invisible")
	}
	mustSubmit(t, w, 1)
	w.BeginFrame(1)
	if err := w.Resolve(first, true); !errors.Is(err, impl.ErrStaleTicket) {
		t.Fatalf("ticket from an older frame: want ErrStaleTicket, got %v", err)
	}
	if w.Visible(1) {
		t.Fatalf("stale result must not overwrite the visibility bit")
	}
}

func TestResolveIdempotent(t *testing.T) {
	w := newWindow()
	ticket := mustSubmit(t, w, 1)
	if err := w.Resolve(ticket, true); err != nil {
		t.Fatalf("first resolve: %v", err)
	}
	if err := w.Resolve(ticket, true); err != nil {
		t.Fatalf("repeated resolve must be idempotent: %v", err)
	}
	stats := w.Stats()
	if stats.Resolved != 1 || stats.Stale != 0 {
		t.Fatalf("stats = %+v, want 1 resolved and 0 stale", stats)
	}
	if got := w.Pending(); got != 0 {
		t.Fatalf("pending = %d, want 0", got)
	}
}

func TestHysteresisNeedsTwoOpposite(t *testing.T) {
	w := newWindow()
	first := mustSubmit(t, w, 1)
	second := mustSubmit(t, w, 1)
	if err := w.Resolve(first, false); err != nil {
		t.Fatalf("resolve first: %v", err)
	}
	if !w.Visible(1) {
		t.Fatalf("a single hidden result must not flip the visible bit")
	}
	if err := w.Resolve(second, false); err != nil {
		t.Fatalf("resolve second: %v", err)
	}
	if w.Visible(1) {
		t.Fatalf("two hidden results must flip the visible bit")
	}
}

func TestHysteresisRearmsOnSameResult(t *testing.T) {
	w := impl.NewWindow(impl.QueryCaps{MaxInFlight: 16, PerObject: 8, MaxSubmitsPerFrame: 32, Hysteresis: 2})
	first := mustSubmit(t, w, 1)
	second := mustSubmit(t, w, 1)
	third := mustSubmit(t, w, 1)
	if err := w.Resolve(first, false); err != nil {
		t.Fatalf("resolve first: %v", err)
	}
	if err := w.Resolve(second, true); err != nil {
		t.Fatalf("resolve second: %v", err)
	}
	if err := w.Resolve(third, false); err != nil {
		t.Fatalf("resolve third: %v", err)
	}
	if !w.Visible(1) {
		t.Fatalf("a matching result must reset the streak, visible bit must stay true")
	}
}

func TestPendingTracksInFlight(t *testing.T) {
	w := newWindow()
	first := mustSubmit(t, w, 1)
	second := mustSubmit(t, w, 2)
	if got := w.Pending(); got != 2 {
		t.Fatalf("pending = %d, want 2", got)
	}
	if err := w.Resolve(first, true); err != nil {
		t.Fatalf("resolve first: %v", err)
	}
	if err := w.Resolve(second, true); err != nil {
		t.Fatalf("resolve second: %v", err)
	}
	if got := w.Pending(); got != 0 {
		t.Fatalf("pending = %d, want 0", got)
	}
	if got := w.InFlight(1) + w.InFlight(2); got != 0 {
		t.Fatalf("per object in flight = %d, want 0", got)
	}
	if _, ok := w.Ticket(1); ok {
		t.Fatalf("resolved object must not report a pending ticket")
	}
}

func TestRetireUnknownObject(t *testing.T) {
	w := newWindow()
	if err := w.Retire(99); err != nil {
		t.Fatalf("retire unknown: %v", err)
	}
	if err := w.Retire(99); err != nil {
		t.Fatalf("repeated retire: %v", err)
	}
	if got := w.Stats().Objects; got != 0 {
		t.Fatalf("objects = %d, want 0", got)
	}
	if w.Visible(99) {
		t.Fatalf("unknown object must not report visible")
	}
	if err := w.Retire(1); err != nil {
		t.Fatalf("retire never seen object: %v", err)
	}
}

func TestSnapshotRestorePendingWindow(t *testing.T) {
	w := newWindow()
	first := mustSubmit(t, w, 1)
	second := mustSubmit(t, w, 1)
	mustSubmit(t, w, 2)
	if err := w.Resolve(first, false); err != nil {
		t.Fatalf("resolve first: %v", err)
	}
	snap := w.Snapshot()
	if len(snap.Objects) != 2 || len(snap.Pending) != 2 {
		t.Fatalf("snapshot = %+v, want 2 objects and 2 pending tickets", snap)
	}
	if err := w.Retire(1); err != nil {
		t.Fatalf("retire 1: %v", err)
	}
	if err := w.Retire(2); err != nil {
		t.Fatalf("retire 2: %v", err)
	}
	if got := w.Pending(); got != 0 {
		t.Fatalf("pending after retire = %d, want 0", got)
	}
	if err := w.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := w.Pending(); got != 2 {
		t.Fatalf("pending after restore = %d, want 2", got)
	}
	if got := w.InFlight(1); got != 1 {
		t.Fatalf("object 1 in flight after restore = %d, want 1", got)
	}
	if !w.Visible(1) {
		t.Fatalf("object 1 must stay visible after restore")
	}
	if err := w.Resolve(second, false); err != nil {
		t.Fatalf("resolve restored ticket: %v", err)
	}
	if w.Visible(1) {
		t.Fatalf("restored hysteresis streak must make one more hidden result flip the bit")
	}
}

func TestRestoreRejectsInconsistentSnapshot(t *testing.T) {
	w := newWindow()
	mustSubmit(t, w, 1)
	mustSubmit(t, w, 2)
	before := w.Stats()
	snap := w.Snapshot()
	if len(snap.Objects) != 2 {
		t.Fatalf("snapshot objects = %d, want 2", len(snap.Objects))
	}
	snap.Objects[0].InFlight = 5
	if err := w.Restore(snap); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("inconsistent in flight: want ErrBadSnapshot, got %v", err)
	}
	if after := w.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
	if got := w.Pending(); got != 2 {
		t.Fatalf("pending after rejected restore = %d, want 2", got)
	}
}

func TestConcurrentSubmitRespectsPool(t *testing.T) {
	w := impl.NewWindow(impl.QueryCaps{MaxInFlight: 4, PerObject: 1, MaxSubmitsPerFrame: 64, Hysteresis: 2})
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = w.Submit(uint32(i+1), sphere())
		}(i)
	}
	wg.Wait()
	granted := 0
	exhausted := 0
	for i := 0; i < workers; i++ {
		switch {
		case errs[i] == nil:
			granted++
		case errors.Is(errs[i], impl.ErrPoolExhausted):
			exhausted++
		}
	}
	if granted != 4 || exhausted != 4 {
		t.Fatalf("granted = %d exhausted = %d, want 4 and 4", granted, exhausted)
	}
	if got := w.Pending(); got != 4 {
		t.Fatalf("pending = %d, want 4", got)
	}
	if got := w.Stats().Submitted; got != 4 {
		t.Fatalf("submitted = %d, want 4", got)
	}
}

package task

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch53-go-game-b-12"
)

func TestAcquireAssignsMonotonicHandles(t *testing.T) {
	p := impl.NewPool(impl.PoolCaps{MaxTotalBytes: 4096, RetireFrames: 1})
	h1, err := p.Acquire(impl.KindBuffer, 64)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	h2, err := p.Acquire(impl.KindTexture, 128)
	if err != nil {
		t.Fatalf("second acquire: %v", err)
	}
	if h1.ID == 0 || h2.ID == 0 {
		t.Fatalf("handle id must be non-zero: %+v %+v", h1, h2)
	}
	if h2.ID <= h1.ID {
		t.Fatalf("handle ids must increase: %d then %d", h1.ID, h2.ID)
	}
	if h1.Gen != 1 || h2.Gen != 1 {
		t.Fatalf("first generation must be 1: %+v %+v", h1, h2)
	}
	e, ok := p.Lookup(h2)
	if !ok {
		t.Fatalf("lookup %+v: not found", h2)
	}
	if e.Kind != impl.KindTexture || e.Size != 128 || e.Refs != 1 || e.Pending {
		t.Fatalf("unexpected entry: %+v", e)
	}
}

func TestAcquireRejectsInvalidSizeAndKind(t *testing.T) {
	p := impl.NewPool(impl.PoolCaps{MaxTotalBytes: 1024})
	if _, err := p.Acquire(impl.KindBuffer, 0); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("zero size: want ErrInvalidSize, got %v", err)
	}
	if _, err := p.Acquire(impl.KindBuffer, -16); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("negative size: want ErrInvalidSize, got %v", err)
	}
	if _, err := p.Acquire(impl.ResourceKind(0), 8); !errors.Is(err, impl.ErrInvalidKind) {
		t.Fatalf("unknown kind: want ErrInvalidKind, got %v", err)
	}
	if got := p.Stats().Live; got != 0 {
		t.Fatalf("rejected acquires must not register entries, live=%d", got)
	}
}

func TestAcquireEnforcesTotalBytes(t *testing.T) {
	p := impl.NewPool(impl.PoolCaps{MaxTotalBytes: 100})
	if _, err := p.Acquire(impl.KindBuffer, 60); err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if _, err := p.Acquire(impl.KindBuffer, 60); !errors.Is(err, impl.ErrPoolFull) {
		t.Fatalf("want ErrPoolFull, got %v", err)
	}
	if got := p.Stats().TotalBytes; got != 60 {
		t.Fatalf("total bytes = %d, want 60", got)
	}
}

func TestAcquireEnforcesKindQuota(t *testing.T) {
	p := impl.NewPool(impl.PoolCaps{
		MaxTotalBytes: 4096,
		KindQuota:     map[impl.ResourceKind]int{impl.KindTexture: 50},
	})
	if _, err := p.Acquire(impl.KindTexture, 60); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("want ErrQuotaExceeded, got %v", err)
	}
	if _, err := p.Acquire(impl.KindBuffer, 200); err != nil {
		t.Fatalf("unquotaed kind must be bounded by total only: %v", err)
	}
	if got := p.Stats().TotalBytes; got != 200 {
		t.Fatalf("total bytes = %d, want 200", got)
	}
}

func TestRetainKeepsEntryLive(t *testing.T) {
	p := impl.NewPool(impl.PoolCaps{MaxTotalBytes: 4096, RetireFrames: 2})
	h, err := p.Acquire(impl.KindBuffer, 32)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := p.Retain(h); err != nil {
		t.Fatalf("retain: %v", err)
	}
	if err := p.Release(h); err != nil {
		t.Fatalf("first release: %v", err)
	}
	e, ok := p.Lookup(h)
	if !ok {
		t.Fatalf("lookup after release: not found")
	}
	if e.Refs != 1 || e.Pending {
		t.Fatalf("entry must stay live with one reference: %+v", e)
	}
	if got := p.Stats().Live; got != 1 {
		t.Fatalf("live = %d, want 1", got)
	}
	if err := p.Release(h); err != nil {
		t.Fatalf("second release: %v", err)
	}
	e, ok = p.Lookup(h)
	if !ok {
		t.Fatalf("lookup after final release: not found")
	}
	if e.Refs != 0 || !e.Pending {
		t.Fatalf("entry must move to the retire queue: %+v", e)
	}
}

func TestCollectWaitsForRetireWindow(t *testing.T) {
	p := impl.NewPool(impl.PoolCaps{MaxTotalBytes: 4096, RetireFrames: 3})
	p.SetFrame(10)
	h, err := p.Acquire(impl.KindBuffer, 32)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := p.Release(h); err != nil {
		t.Fatalf("release: %v", err)
	}
	freed, err := p.Collect(12)
	if err != nil {
		t.Fatalf("collect before window: %v", err)
	}
	if len(freed) != 0 {
		t.Fatalf("collect before window freed %d entries", len(freed))
	}
	if got := p.Stats().Pending; got != 1 {
		t.Fatalf("pending = %d, want 1", got)
	}
	freed, err = p.Collect(13)
	if err != nil {
		t.Fatalf("collect at window: %v", err)
	}
	if len(freed) != 1 || freed[0].Handle != h {
		t.Fatalf("want the retired entry back, got %+v", freed)
	}
	st := p.Stats()
	if st.Pending != 0 || st.Reclaimed != 1 {
		t.Fatalf("stats after collect: %+v", st)
	}
}

func TestCollectReturnsAscendingHandleOrder(t *testing.T) {
	p := impl.NewPool(impl.PoolCaps{MaxTotalBytes: 4096})
	hs := make([]impl.Handle, 0, 3)
	for i := 0; i < 3; i++ {
		h, err := p.Acquire(impl.KindBuffer, 8)
		if err != nil {
			t.Fatalf("acquire %d: %v", i, err)
		}
		hs = append(hs, h)
	}
	for _, h := range hs {
		if err := p.Release(h); err != nil {
			t.Fatalf("release %+v: %v", h, err)
		}
	}
	freed, err := p.Collect(0)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(freed) != 3 {
		t.Fatalf("freed %d entries, want 3", len(freed))
	}
	for i := 1; i < len(freed); i++ {
		if freed[i-1].Handle.ID >= freed[i].Handle.ID {
			t.Fatalf("collect must be ascending by handle id: %+v", freed)
		}
	}
}

func TestUnknownHandlesRejected(t *testing.T) {
	p := impl.NewPool(impl.PoolCaps{MaxTotalBytes: 1024})
	ghost := impl.Handle{ID: 999, Gen: 1}
	if err := p.Retain(ghost); !errors.Is(err, impl.ErrUnknownHandle) {
		t.Fatalf("retain ghost: want ErrUnknownHandle, got %v", err)
	}
	if err := p.Release(ghost); !errors.Is(err, impl.ErrUnknownHandle) {
		t.Fatalf("release ghost: want ErrUnknownHandle, got %v", err)
	}
	if err := p.Pin(ghost); !errors.Is(err, impl.ErrUnknownHandle) {
		t.Fatalf("pin ghost: want ErrUnknownHandle, got %v", err)
	}
	if _, ok := p.Lookup(ghost); ok {
		t.Fatalf("lookup ghost must miss")
	}
}

func TestStaleHandleIgnoredAfterReclaim(t *testing.T) {
	p := impl.NewPool(impl.PoolCaps{MaxTotalBytes: 4096})
	h, err := p.Acquire(impl.KindTexture, 64)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := p.Release(h); err != nil {
		t.Fatalf("release: %v", err)
	}
	freed, err := p.Collect(0)
	if err != nil || len(freed) != 1 {
		t.Fatalf("collect: freed=%d err=%v", len(freed), err)
	}
	nh, err := p.Acquire(impl.KindTexture, 64)
	if err != nil {
		t.Fatalf("re-acquire: %v", err)
	}
	if err := p.Release(h); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("release reclaimed handle: want ErrStaleHandle, got %v", err)
	}
	e, ok := p.Lookup(nh)
	if !ok {
		t.Fatalf("lookup new handle: not found")
	}
	if e.Refs != 1 || e.Pending {
		t.Fatalf("stale release must not touch the new entry: %+v", e)
	}
}

func TestDoubleReleaseIsIdempotent(t *testing.T) {
	p := impl.NewPool(impl.PoolCaps{MaxTotalBytes: 4096, RetireFrames: 5})
	h, err := p.Acquire(impl.KindBuffer, 16)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := p.Release(h); err != nil {
		t.Fatalf("release: %v", err)
	}
	if err := p.Release(h); err != nil {
		t.Fatalf("repeated release must be a no-op, got %v", err)
	}
	st := p.Stats()
	if st.Pending != 1 || st.Live != 0 {
		t.Fatalf("stats after repeated release: %+v", st)
	}
}

func TestPinnedEntrySkipsCollection(t *testing.T) {
	p := impl.NewPool(impl.PoolCaps{MaxTotalBytes: 4096})
	h, err := p.Acquire(impl.KindBuffer, 16)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := p.Pin(h); err != nil {
		t.Fatalf("pin: %v", err)
	}
	if err := p.Release(h); err != nil {
		t.Fatalf("release: %v", err)
	}
	freed, err := p.Collect(100)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(freed) != 0 {
		t.Fatalf("pinned entry was reclaimed: %+v", freed)
	}
	e, ok := p.Lookup(h)
	if !ok {
		t.Fatalf("pinned entry disappeared")
	}
	if !e.Pending || e.Refs != 0 || !e.Pinned {
		t.Fatalf("unexpected pinned entry: %+v", e)
	}
	if err := p.Unpin(h); err != nil {
		t.Fatalf("unpin: %v", err)
	}
	freed, err = p.Collect(100)
	if err != nil {
		t.Fatalf("collect after unpin: %v", err)
	}
	if len(freed) != 1 || freed[0].Handle != h {
		t.Fatalf("after unpin want one entry, got %+v", freed)
	}
}

func TestLeakReportDoesNotReclaim(t *testing.T) {
	p := impl.NewPool(impl.PoolCaps{MaxTotalBytes: 4096, LeakFrames: 5})
	h, err := p.Acquire(impl.KindBuffer, 24)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := p.Release(h); err != nil {
		t.Fatalf("release: %v", err)
	}
	if got := len(p.Leaked(4)); got != 0 {
		t.Fatalf("leak report too early: %d entries", got)
	}
	leaks := p.Leaked(10)
	if len(leaks) != 1 || leaks[0].Handle != h {
		t.Fatalf("want one leaked entry, got %+v", leaks)
	}
	st := p.Stats()
	if st.Pending != 1 || st.Live != 0 || st.Reclaimed != 0 {
		t.Fatalf("leak report must not free anything: %+v", st)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	p := impl.NewPool(impl.PoolCaps{MaxTotalBytes: 4096, RetireFrames: 4})
	p.SetFrame(7)
	a, err := p.Acquire(impl.KindBuffer, 10)
	if err != nil {
		t.Fatalf("acquire a: %v", err)
	}
	b, err := p.Acquire(impl.KindTexture, 20)
	if err != nil {
		t.Fatalf("acquire b: %v", err)
	}
	if err := p.Release(b); err != nil {
		t.Fatalf("release b: %v", err)
	}
	snap := p.Snapshot()
	if _, err := p.Acquire(impl.KindSampler, 30); err != nil {
		t.Fatalf("acquire after snapshot: %v", err)
	}
	if err := p.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	st := p.Stats()
	if st.Live != 1 || st.Pending != 1 || st.TotalBytes != 30 || st.Frame != 7 {
		t.Fatalf("stats after restore: %+v", st)
	}
	if e, ok := p.Lookup(a); !ok || e.Refs != 1 || e.Pending {
		t.Fatalf("live entry after restore: %+v ok=%v", e, ok)
	}
	if e, ok := p.Lookup(b); !ok || !e.Pending {
		t.Fatalf("pending entry after restore: %+v ok=%v", e, ok)
	}
	freed, err := p.Collect(11)
	if err != nil {
		t.Fatalf("collect after restore: %v", err)
	}
	if len(freed) != 1 || freed[0].Handle != b {
		t.Fatalf("retire deadline must survive restore, got %+v", freed)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	p := impl.NewPool(impl.PoolCaps{MaxTotalBytes: 4096})
	if _, err := p.Acquire(impl.KindBuffer, 12); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	before := p.Stats()
	bad := impl.PoolSnapshot{
		NextID: 3,
		Entries: []impl.PoolEntry{{
			Handle: impl.Handle{ID: 1, Gen: 1},
			Kind:   impl.KindBuffer,
			Size:   -4,
			Refs:   1,
		}},
	}
	if err := p.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("want ErrBadSnapshot, got %v", err)
	}
	after := p.Stats()
	if after != before {
		t.Fatalf("corrupt restore changed state: %+v -> %+v", before, after)
	}
}

func TestConcurrentAcquireRespectsTotalBytes(t *testing.T) {
	p := impl.NewPool(impl.PoolCaps{MaxTotalBytes: 100})
	var ok int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := p.Acquire(impl.KindBuffer, 30); err == nil {
				atomic.AddInt32(&ok, 1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if got := atomic.LoadInt32(&ok); got != 3 {
		t.Fatalf("successful acquires = %d, want 3", got)
	}
	if got := p.Stats().TotalBytes; got != 90 {
		t.Fatalf("total bytes = %d, want 90", got)
	}
}

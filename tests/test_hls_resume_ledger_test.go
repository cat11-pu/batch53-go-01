package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-c-14"
)

const segLength = int64(5000)

func ledgerConfig() impl.LedgerConfig {
	return impl.LedgerConfig{
		MaxInFlight:  4,
		MaxDiskBytes: 1 << 20,
		RetainWindow: 3,
	}
}

func testPlaylist(version int, seq uint32, uris ...string) impl.Playlist {
	segs := make([]impl.SegmentRef, len(uris))
	for i, u := range uris {
		segs[i] = impl.SegmentRef{
			URI:   u,
			Range: impl.ByteRange{Offset: int64(i) * segLength, Length: segLength},
		}
	}
	return impl.Playlist{Version: version, MediaSeq: seq, Segments: segs}
}

func planAll(t *testing.T, l *impl.SegmentFetch, pl impl.Playlist, seq uint32) []impl.SegmentState {
	t.Helper()
	states, err := l.Plan(pl, seq)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(states) != len(pl.Segments) {
		t.Fatalf("plan returned %d states for %d segments", len(states), len(pl.Segments))
	}
	return states
}

func TestPlanRejectsEmptyPlaylist(t *testing.T) {
	l := impl.NewSegmentFetch(ledgerConfig())
	if _, err := l.Plan(impl.Playlist{Version: 1, MediaSeq: 5}, 5); !errors.Is(err, impl.ErrInvalidPlaylist) {
		t.Fatalf("want ErrInvalidPlaylist, got %v", err)
	}
}

func TestPlanRejectsEmptyURI(t *testing.T) {
	l := impl.NewSegmentFetch(ledgerConfig())
	pl := testPlaylist(1, 5, "a.ts", "")
	if _, err := l.Plan(pl, 5); !errors.Is(err, impl.ErrInvalidPlaylist) {
		t.Fatalf("want ErrInvalidPlaylist, got %v", err)
	}
}

func TestPlanRejectsMediaSeqMismatch(t *testing.T) {
	l := impl.NewSegmentFetch(ledgerConfig())
	pl := testPlaylist(1, 5, "a.ts")
	if _, err := l.Plan(pl, 6); !errors.Is(err, impl.ErrInvalidPlaylist) {
		t.Fatalf("want ErrInvalidPlaylist, got %v", err)
	}
}

func TestPlanReturnsSegmentsInOrder(t *testing.T) {
	l := impl.NewSegmentFetch(ledgerConfig())
	pl := testPlaylist(1, 5, "a.ts", "b.ts", "c.ts")
	states := planAll(t, l, pl, 5)
	for i, want := range []string{"a.ts", "b.ts", "c.ts"} {
		if states[i].URI != want {
			t.Fatalf("state %d: want uri %q, got %q", i, want, states[i].URI)
		}
		if states[i].Length != segLength {
			t.Fatalf("state %d: want length %d, got %d", i, segLength, states[i].Length)
		}
		if states[i].Done || states[i].Received != 0 {
			t.Fatalf("state %d must start pending", i)
		}
	}
}

func TestPlanDedupesCompletedSegments(t *testing.T) {
	l := impl.NewSegmentFetch(ledgerConfig())
	pl := testPlaylist(1, 5, "a.ts", "b.ts")
	states := planAll(t, l, pl, 5)
	if err := l.OnComplete(states[0], "digest-a"); err != nil {
		t.Fatalf("complete: %v", err)
	}
	again := planAll(t, l, pl, 5)
	if !again[0].Done {
		t.Fatalf("repeated plan must keep completed state")
	}
	if n := l.Completed(5); n != 1 {
		t.Fatalf("want 1 completed segment, got %d", n)
	}
}

func TestOnPartialRejectsNonPositiveDelta(t *testing.T) {
	l := impl.NewSegmentFetch(ledgerConfig())
	states := planAll(t, l, testPlaylist(1, 5, "a.ts"), 5)
	if err := l.OnPartial(states[0], 0); !errors.Is(err, impl.ErrBadOffset) {
		t.Fatalf("want ErrBadOffset, got %v", err)
	}
	if err := l.OnPartial(states[0], -5); !errors.Is(err, impl.ErrBadOffset) {
		t.Fatalf("want ErrBadOffset, got %v", err)
	}
}

func TestOnPartialRejectsUnknownSegment(t *testing.T) {
	l := impl.NewSegmentFetch(ledgerConfig())
	stranger := impl.SegmentState{
		Version:  9,
		MediaSeq: 9,
		URI:      "stranger.ts",
		Range:    impl.ByteRange{Offset: 0, Length: segLength},
	}
	if err := l.OnPartial(stranger, 100); !errors.Is(err, impl.ErrUnknownSegment) {
		t.Fatalf("want ErrUnknownSegment, got %v", err)
	}
}

func TestOnPartialRejectsBeyondLength(t *testing.T) {
	l := impl.NewSegmentFetch(ledgerConfig())
	states := planAll(t, l, testPlaylist(1, 5, "a.ts"), 5)
	if err := l.OnPartial(states[0], 4000); err != nil {
		t.Fatalf("first partial: %v", err)
	}
	if err := l.OnPartial(states[0], 2000); !errors.Is(err, impl.ErrBadOffset) {
		t.Fatalf("want ErrBadOffset, got %v", err)
	}
	if got := l.DiskBytes(); got != 4000 {
		t.Fatalf("rejected partial changed disk bytes: want 4000, got %d", got)
	}
}

func TestOnPartialEnforcesInFlightQuota(t *testing.T) {
	cfg := ledgerConfig()
	cfg.MaxInFlight = 2
	l := impl.NewSegmentFetch(cfg)
	states := planAll(t, l, testPlaylist(1, 5, "a.ts", "b.ts", "c.ts"), 5)
	if err := l.OnPartial(states[0], 100); err != nil {
		t.Fatalf("first partial: %v", err)
	}
	if err := l.OnPartial(states[1], 100); err != nil {
		t.Fatalf("second partial: %v", err)
	}
	if err := l.OnPartial(states[2], 100); !errors.Is(err, impl.ErrQuota) {
		t.Fatalf("want ErrQuota, got %v", err)
	}
	if n := l.InFlight(); n != 2 {
		t.Fatalf("want 2 in-flight segments, got %d", n)
	}
}

func TestOnPartialEnforcesDiskQuota(t *testing.T) {
	cfg := ledgerConfig()
	cfg.MaxDiskBytes = 1000
	l := impl.NewSegmentFetch(cfg)
	states := planAll(t, l, testPlaylist(1, 5, "a.ts"), 5)
	if err := l.OnPartial(states[0], 900); err != nil {
		t.Fatalf("first partial: %v", err)
	}
	if err := l.OnPartial(states[0], 200); !errors.Is(err, impl.ErrQuota) {
		t.Fatalf("want ErrQuota, got %v", err)
	}
	if got := l.DiskBytes(); got != 900 {
		t.Fatalf("want disk bytes 900, got %d", got)
	}
}

func TestResumeReturnsRecordedOffset(t *testing.T) {
	l := impl.NewSegmentFetch(ledgerConfig())
	states := planAll(t, l, testPlaylist(1, 5, "a.ts"), 5)
	if err := l.OnPartial(states[0], 100); err != nil {
		t.Fatalf("partial: %v", err)
	}
	offset, ok := l.Resume(states[0])
	if !ok {
		t.Fatalf("resume must succeed for a tracked pending segment")
	}
	if offset != 100 {
		t.Fatalf("want offset 100, got %d", offset)
	}
}

func TestResumeRejectsVersionChange(t *testing.T) {
	l := impl.NewSegmentFetch(ledgerConfig())
	states := planAll(t, l, testPlaylist(1, 5, "a.ts"), 5)
	if err := l.OnPartial(states[0], 100); err != nil {
		t.Fatalf("partial: %v", err)
	}
	stale := states[0]
	stale.Version = 2
	offset, ok := l.Resume(stale)
	if ok || offset != 0 {
		t.Fatalf("stale playlist version must force a full refetch, got offset=%d ok=%v", offset, ok)
	}
}

func TestInvalidateClearsResumePoints(t *testing.T) {
	l := impl.NewSegmentFetch(ledgerConfig())
	states := planAll(t, l, testPlaylist(1, 5, "a.ts", "b.ts"), 5)
	for _, st := range states {
		if err := l.OnPartial(st, 100); err != nil {
			t.Fatalf("partial %s: %v", st.URI, err)
		}
	}
	if n := l.Invalidate("playlist rotated"); n != 2 {
		t.Fatalf("want 2 cleared entries, got %d", n)
	}
	for _, st := range states {
		if offset, ok := l.Resume(st); ok || offset != 0 {
			t.Fatalf("%s must not resume after invalidation", st.URI)
		}
	}
	if n := l.Invalidations(); n != 1 {
		t.Fatalf("want 1 invalidation, got %d", n)
	}
}

func TestOnCompleteRecordsDigestAndFrees(t *testing.T) {
	l := impl.NewSegmentFetch(ledgerConfig())
	states := planAll(t, l, testPlaylist(1, 5, "a.ts", "b.ts"), 5)
	if err := l.OnComplete(states[0], ""); !errors.Is(err, impl.ErrBadDigest) {
		t.Fatalf("want ErrBadDigest, got %v", err)
	}
	if err := l.OnPartial(states[0], 100); err != nil {
		t.Fatalf("partial: %v", err)
	}
	if err := l.OnComplete(states[0], "sha256:aa"); err != nil {
		t.Fatalf("complete: %v", err)
	}
	snap := l.Snapshot()
	var found bool
	for _, e := range snap.Entries {
		if e.URI == "a.ts" {
			found = true
			if !e.Done || e.Digest != "sha256:aa" {
				t.Fatalf("completed entry lost its state: %+v", e)
			}
			if e.Received != segLength {
				t.Fatalf("want received %d, got %d", segLength, e.Received)
			}
		}
	}
	if !found {
		t.Fatalf("completed entry missing from snapshot")
	}
	if n := l.InFlight(); n != 0 {
		t.Fatalf("completed segment must release its in-flight slot, got %d", n)
	}
	if n := l.Completed(5); n != 1 {
		t.Fatalf("want 1 completed segment, got %d", n)
	}
}

func TestSnapshotRestoreKeepsLedger(t *testing.T) {
	src := impl.NewSegmentFetch(ledgerConfig())
	states := planAll(t, src, testPlaylist(1, 5, "a.ts", "b.ts"), 5)
	if err := src.OnPartial(states[0], 100); err != nil {
		t.Fatalf("partial: %v", err)
	}
	if err := src.OnComplete(states[1], "sha256:bb"); err != nil {
		t.Fatalf("complete: %v", err)
	}
	snap := src.Snapshot()
	dst := impl.NewSegmentFetch(ledgerConfig())
	if err := dst.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	offset, ok := dst.Resume(states[0])
	if !ok || offset != 100 {
		t.Fatalf("restored resume point: want offset 100 ok true, got %d %v", offset, ok)
	}
	if got, want := dst.DiskBytes(), src.DiskBytes(); got != want {
		t.Fatalf("disk bytes after restore: want %d, got %d", want, got)
	}
	if n := dst.Completed(5); n != 1 {
		t.Fatalf("want 1 completed segment after restore, got %d", n)
	}
}

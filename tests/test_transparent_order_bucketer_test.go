package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch53-go-game-b-11"
)

func newBucketer() *impl.Bucketer {
	return impl.NewBucketer(4, impl.SortLimits{MaxObjects: 8, MaxPerBucket: 4})
}

func beginView(t *testing.T, b *impl.Bucketer, frameID uint64) {
	t.Helper()
	if err := b.BeginFrame(impl.ViewDesc{FrameID: frameID, Near: 0, Far: 100}); err != nil {
		t.Fatalf("begin frame %d: %v", frameID, err)
	}
}

func TestBeginFrameRejectsInvalidView(t *testing.T) {
	b := newBucketer()
	err := b.BeginFrame(impl.ViewDesc{FrameID: 1, Near: 10, Far: 10})
	if !errors.Is(err, impl.ErrInvalidView) {
		t.Fatalf("want ErrInvalidView, got %v", err)
	}
}

func TestInsertBeforeBeginFrame(t *testing.T) {
	b := newBucketer()
	_, err := b.Insert(1, 10, 0)
	if !errors.Is(err, impl.ErrFrameNotStarted) {
		t.Fatalf("want ErrFrameNotStarted, got %v", err)
	}
}

func TestInsertQuantizesDepth(t *testing.T) {
	b := newBucketer()
	beginView(t, b, 1)
	cases := []struct {
		id    uint32
		depth float32
		want  int
	}{
		{id: 1, depth: 10, want: 0},
		{id: 2, depth: 30, want: 1},
		{id: 3, depth: 55, want: 2},
		{id: 4, depth: 90, want: 3},
	}
	for _, c := range cases {
		bucket, err := b.Insert(c.id, c.depth, 0)
		if err != nil {
			t.Fatalf("insert %d: %v", c.id, err)
		}
		if bucket.Index != c.want {
			t.Fatalf("object %d bucket = %d, want %d", c.id, bucket.Index, c.want)
		}
	}
}

func TestSortEmitsFarToNear(t *testing.T) {
	b := newBucketer()
	beginView(t, b, 1)
	for _, in := range []struct {
		id    uint32
		depth float32
	}{
		{id: 1, depth: 10},
		{id: 2, depth: 60},
		{id: 3, depth: 90},
		{id: 4, depth: 40},
	} {
		if _, err := b.Insert(in.id, in.depth, 0); err != nil {
			t.Fatalf("insert %d: %v", in.id, err)
		}
	}
	order, err := b.Sort()
	if err != nil {
		t.Fatalf("sort: %v", err)
	}
	if !reflect.DeepEqual(order, []uint32{3, 2, 4, 1}) {
		t.Fatalf("order = %v, want [3 2 4 1]", order)
	}
}

func TestSortOrdersWithinBucketByLayerThenID(t *testing.T) {
	b := newBucketer()
	beginView(t, b, 1)
	inputs := []struct {
		id    uint32
		depth float32
		layer int
	}{
		{id: 9, depth: 30, layer: 0},
		{id: 2, depth: 30, layer: 1},
		{id: 3, depth: 31, layer: 0},
	}
	for _, in := range inputs {
		if _, err := b.Insert(in.id, in.depth, in.layer); err != nil {
			t.Fatalf("insert %d: %v", in.id, err)
		}
	}
	order, err := b.Sort()
	if err != nil {
		t.Fatalf("sort: %v", err)
	}
	if !reflect.DeepEqual(order, []uint32{3, 9, 2}) {
		t.Fatalf("order = %v, want [3 9 2]", order)
	}
}

func TestInsertRejectsObjectLimit(t *testing.T) {
	b := impl.NewBucketer(4, impl.SortLimits{MaxObjects: 2, MaxPerBucket: 4})
	beginView(t, b, 1)
	if _, err := b.Insert(1, 10, 0); err != nil {
		t.Fatalf("insert first: %v", err)
	}
	if _, err := b.Insert(2, 40, 0); err != nil {
		t.Fatalf("insert second: %v", err)
	}
	if _, err := b.Insert(3, 70, 0); !errors.Is(err, impl.ErrObjectLimit) {
		t.Fatalf("want ErrObjectLimit, got %v", err)
	}
}

func TestBucketOverflowFlag(t *testing.T) {
	b := impl.NewBucketer(4, impl.SortLimits{MaxObjects: 8, MaxPerBucket: 1})
	beginView(t, b, 1)
	first, err := b.Insert(10, 30, 0)
	if err != nil {
		t.Fatalf("insert first: %v", err)
	}
	if first.Overflow {
		t.Fatalf("first insert reported overflow")
	}
	second, err := b.Insert(11, 31, 0)
	if err != nil {
		t.Fatalf("insert second: %v", err)
	}
	if !second.Overflow {
		t.Fatalf("second insert should land in overflow bucket")
	}
	if n := b.OverflowCount(); n != 1 {
		t.Fatalf("overflow count = %d, want 1", n)
	}
	order, err := b.Sort()
	if err != nil {
		t.Fatalf("sort: %v", err)
	}
	if len(order) != 2 {
		t.Fatalf("order length = %d, want 2", len(order))
	}
	seen := map[uint32]bool{}
	for _, id := range order {
		seen[id] = true
	}
	if !seen[10] || !seen[11] {
		t.Fatalf("order %v lost an object", order)
	}
}

func TestSetHysteresisRejectsNegative(t *testing.T) {
	b := newBucketer()
	if err := b.SetHysteresis(-1); !errors.Is(err, impl.ErrInvalidBand) {
		t.Fatalf("want ErrInvalidBand, got %v", err)
	}
	if err := b.SetHysteresis(2.5); err != nil {
		t.Fatalf("set hysteresis: %v", err)
	}
	if got := b.Stats().Hysteresis; got != 2.5 {
		t.Fatalf("hysteresis = %v, want 2.5", got)
	}
}

func TestHysteresisKeepsBucketAcrossFrames(t *testing.T) {
	b := newBucketer()
	if err := b.SetHysteresis(5); err != nil {
		t.Fatalf("set hysteresis: %v", err)
	}
	beginView(t, b, 1)
	if bucket, err := b.Insert(5, 24.9, 0); err != nil || bucket.Index != 0 {
		t.Fatalf("frame 1 insert bucket=%d err=%v, want 0", bucket.Index, err)
	}
	beginView(t, b, 2)
	if _, err := b.Insert(5, 25.4, 0); err != nil {
		t.Fatalf("frame 2 insert: %v", err)
	}
	if bucket, ok := b.BucketOf(5); !ok || bucket.Index != 0 {
		t.Fatalf("frame 2 bucket = %d ok=%v, want 0", bucket.Index, ok)
	}
	beginView(t, b, 3)
	if _, err := b.Insert(5, 40, 0); err != nil {
		t.Fatalf("frame 3 insert: %v", err)
	}
	if bucket, ok := b.BucketOf(5); !ok || bucket.Index != 1 {
		t.Fatalf("frame 3 bucket = %d ok=%v, want 1", bucket.Index, ok)
	}
}

func TestSnapshotRestorePreservesOrder(t *testing.T) {
	b := newBucketer()
	beginView(t, b, 7)
	for _, in := range []struct {
		id    uint32
		depth float32
	}{
		{id: 1, depth: 10},
		{id: 2, depth: 55},
		{id: 3, depth: 30},
	} {
		if _, err := b.Insert(in.id, in.depth, 0); err != nil {
			t.Fatalf("insert %d: %v", in.id, err)
		}
	}
	want, err := b.Sort()
	if err != nil {
		t.Fatalf("sort: %v", err)
	}
	snap := b.Snapshot()
	other := newBucketer()
	if err := other.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	got, err := other.Sort()
	if err != nil {
		t.Fatalf("sort after restore: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order after restore = %v, want %v", got, want)
	}
	if stats := other.Stats(); stats.Objects != 3 {
		t.Fatalf("restored object count = %d, want 3", stats.Objects)
	}
}

func TestBucketOfTracksKnownObjects(t *testing.T) {
	b := newBucketer()
	beginView(t, b, 1)
	if _, err := b.Insert(8, 30, 0); err != nil {
		t.Fatalf("insert: %v", err)
	}
	bucket, ok := b.BucketOf(8)
	if !ok {
		t.Fatalf("object 8 not tracked")
	}
	if bucket.Index != 1 {
		t.Fatalf("object 8 bucket = %d, want 1", bucket.Index)
	}
	if _, ok := b.BucketOf(99); ok {
		t.Fatalf("object 99 should not be tracked")
	}
}

func TestStatsReportsFrameAndObjects(t *testing.T) {
	b := newBucketer()
	beginView(t, b, 7)
	for _, in := range []struct {
		id    uint32
		depth float32
	}{
		{id: 1, depth: 10},
		{id: 2, depth: 30},
		{id: 3, depth: 90},
	} {
		if _, err := b.Insert(in.id, in.depth, 0); err != nil {
			t.Fatalf("insert %d: %v", in.id, err)
		}
	}
	stats := b.Stats()
	if stats.FrameID != 7 {
		t.Fatalf("stats.FrameID = %d, want 7", stats.FrameID)
	}
	if stats.Objects != 3 {
		t.Fatalf("stats.Objects = %d, want 3", stats.Objects)
	}
	if stats.Overflow != 0 {
		t.Fatalf("stats.Overflow = %d, want 0", stats.Overflow)
	}
}

func TestSortBeforeBeginFrame(t *testing.T) {
	b := newBucketer()
	_, err := b.Sort()
	if !errors.Is(err, impl.ErrFrameNotStarted) {
		t.Fatalf("want ErrFrameNotStarted, got %v", err)
	}
}

func TestResetClearsFrame(t *testing.T) {
	b := newBucketer()
	beginView(t, b, 1)
	if _, err := b.Insert(1, 10, 0); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := b.Reset(); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if _, err := b.Sort(); !errors.Is(err, impl.ErrFrameNotStarted) {
		t.Fatalf("want ErrFrameNotStarted after reset, got %v", err)
	}
	if _, ok := b.BucketOf(1); ok {
		t.Fatalf("object 1 still tracked after reset")
	}
}

func TestInsertRejectsOutOfRangeDepth(t *testing.T) {
	b := newBucketer()
	beginView(t, b, 1)
	if _, err := b.Insert(1, -1, 0); !errors.Is(err, impl.ErrInvalidDepth) {
		t.Fatalf("want ErrInvalidDepth for negative depth, got %v", err)
	}
	if _, err := b.Insert(1, 101, 0); !errors.Is(err, impl.ErrInvalidDepth) {
		t.Fatalf("want ErrInvalidDepth for far depth, got %v", err)
	}
}

package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch53-go-game-a-10"
)

func segmentRef() impl.SegmentRef {
	return impl.SegmentRef{ID: "seg-1", Version: 1, From: 0, To: 1000, MaxShard: 8, MaxBytes: 4096}
}

func replayEvent(entity, kind string, tick impl.Tick, seq int, body string) impl.ReplayEvent {
	return impl.ReplayEvent{
		Entity: impl.EntityID(entity),
		Kind:   impl.EventKind(kind),
		Tick:   tick,
		Seq:    seq,
		Body:   []byte(body),
	}
}

func sampleEvents() []impl.ReplayEvent {
	return []impl.ReplayEvent{
		replayEvent("e1", "hit", 10, 1, "aaa"),
		replayEvent("e2", "hit", 15, 2, "cc"),
		replayEvent("e1", "kill", 20, 3, "bbbbb"),
		replayEvent("e1", "hit", 30, 4, "d"),
	}
}

func ticksOf(refs []impl.EventRef) []impl.Tick {
	out := make([]impl.Tick, len(refs))
	for i, ref := range refs {
		out[i] = ref.Tick
	}
	return out
}

func mustBuild(t *testing.T, idx *impl.ReplayIndex, events []impl.ReplayEvent) {
	t.Helper()
	if err := idx.Build(events); err != nil {
		t.Fatalf("build: %v", err)
	}
}

func TestBuildIndexesEventsAndStats(t *testing.T) {
	idx := impl.NewReplayIndex(segmentRef())
	mustBuild(t, idx, sampleEvents())
	stats := idx.Stats()
	if stats.Events != 4 || stats.Entities != 2 || stats.Kinds != 2 {
		t.Fatalf("stats = %+v", stats)
	}
	if stats.Bytes != 11 || stats.Version != 1 || stats.Degraded {
		t.Fatalf("stats = %+v", stats)
	}
	if got := idx.Len(); got != 4 {
		t.Fatalf("len = %d, want 4", got)
	}
	if idx.Stale() {
		t.Fatal("fresh index must not be stale")
	}
}

func TestBuildRejectsEmptyEvents(t *testing.T) {
	idx := impl.NewReplayIndex(segmentRef())
	if err := idx.Build(nil); !errors.Is(err, impl.ErrEmptyEvents) {
		t.Fatalf("want ErrEmptyEvents, got %v", err)
	}
}

func TestBuildIsIdempotent(t *testing.T) {
	idx := impl.NewReplayIndex(segmentRef())
	mustBuild(t, idx, sampleEvents())
	first := idx.Stats()
	mustBuild(t, idx, sampleEvents())
	second := idx.Stats()
	if first != second {
		t.Fatalf("stats changed on rebuild: %+v vs %+v", first, second)
	}
	if got := idx.Len(); got != 4 {
		t.Fatalf("len = %d, want 4", got)
	}
}

func TestByEntityReturnsRefsInRange(t *testing.T) {
	idx := impl.NewReplayIndex(segmentRef())
	mustBuild(t, idx, sampleEvents())
	refs := idx.ByEntity("e1", 15, 30)
	if got := ticksOf(refs); !reflect.DeepEqual(got, []impl.Tick{20, 30}) {
		t.Fatalf("ticks = %v, want [20 30]", got)
	}
	for _, ref := range refs {
		if ref.Entity != "e1" {
			t.Fatalf("ref entity = %q, want e1", ref.Entity)
		}
	}
}

func TestByKindReturnsRefsInRange(t *testing.T) {
	idx := impl.NewReplayIndex(segmentRef())
	mustBuild(t, idx, sampleEvents())
	refs := idx.ByKind("hit", 0, 25)
	if got := ticksOf(refs); !reflect.DeepEqual(got, []impl.Tick{10, 15}) {
		t.Fatalf("ticks = %v, want [10 15]", got)
	}
}

func TestWindowReturnsAllRefsInRange(t *testing.T) {
	idx := impl.NewReplayIndex(segmentRef())
	mustBuild(t, idx, sampleEvents())
	if got := ticksOf(idx.Window(15, 30)); !reflect.DeepEqual(got, []impl.Tick{15, 20, 30}) {
		t.Fatalf("ticks = %v, want [15 20 30]", got)
	}
}

func TestEventRefOffsetsMatchBodyStream(t *testing.T) {
	idx := impl.NewReplayIndex(segmentRef())
	mustBuild(t, idx, sampleEvents())
	refs := idx.Window(0, 100)
	offs := make([]int64, len(refs))
	lens := make([]int, len(refs))
	for i, ref := range refs {
		offs[i] = ref.Off
		lens[i] = ref.Len
	}
	if !reflect.DeepEqual(offs, []int64{0, 3, 5, 10}) {
		t.Fatalf("offsets = %v, want [0 3 5 10]", offs)
	}
	if !reflect.DeepEqual(lens, []int{3, 2, 5, 1}) {
		t.Fatalf("lengths = %v, want [3 2 5 1]", lens)
	}
}

func TestQueryUnknownEntityOrKindEmpty(t *testing.T) {
	idx := impl.NewReplayIndex(segmentRef())
	mustBuild(t, idx, sampleEvents())
	if got := idx.ByEntity("nobody", 0, 1000); len(got) != 0 {
		t.Fatalf("unknown entity refs = %d, want 0", len(got))
	}
	if got := idx.ByKind("hit", 0, 1000); len(got) != 3 {
		t.Fatalf("known kind refs = %d, want 3", len(got))
	}
}

func TestWindowEmptyWhenFromAfterTo(t *testing.T) {
	idx := impl.NewReplayIndex(segmentRef())
	mustBuild(t, idx, sampleEvents())
	if got := idx.Window(30, 10); len(got) != 0 {
		t.Fatalf("reversed window refs = %d, want 0", len(got))
	}
	if got := idx.Window(10, 30); len(got) != 4 {
		t.Fatalf("normal window refs = %d, want 4", len(got))
	}
}

func TestRebuildInvalidatesOldIndex(t *testing.T) {
	idx := impl.NewReplayIndex(segmentRef())
	mustBuild(t, idx, sampleEvents())
	next := impl.SegmentRef{ID: "seg-2", Version: 2, From: 0, To: 2000, MaxShard: 8, MaxBytes: 4096}
	if err := idx.Rebuild(next); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if !idx.Stale() {
		t.Fatal("index must be stale after segment change")
	}
	if got := idx.Len(); got != 0 {
		t.Fatalf("len after rebuild = %d, want 0", got)
	}
	if got := idx.Stats().Version; got != 2 {
		t.Fatalf("stats version = %d, want 2", got)
	}
	if got := idx.ByEntity("e1", 0, 2000); len(got) != 0 {
		t.Fatalf("stale query refs = %d, want 0", len(got))
	}
	rebuilt := []impl.ReplayEvent{
		replayEvent("e1", "hit", 1100, 1, "aa"),
		replayEvent("e1", "hit", 1200, 2, "bb"),
	}
	mustBuild(t, idx, rebuilt)
	if idx.Stale() {
		t.Fatal("index must be fresh after successful build")
	}
	if got := idx.Len(); got != 2 {
		t.Fatalf("len = %d, want 2", got)
	}
	if got := idx.Stats().Version; got != 2 {
		t.Fatalf("stats version = %d, want 2", got)
	}
}

func TestDegradedWhenByteBudgetExceeded(t *testing.T) {
	seg := segmentRef()
	seg.MaxBytes = 10
	idx := impl.NewReplayIndex(seg)
	events := []impl.ReplayEvent{
		replayEvent("e1", "hit", 10, 1, "12345678"),
		replayEvent("e1", "hit", 20, 2, "abcdefgh"),
	}
	mustBuild(t, idx, events)
	stats := idx.Stats()
	if !stats.Degraded {
		t.Fatalf("stats = %+v, want degraded", stats)
	}
	if stats.Events != 2 || stats.Bytes != 16 {
		t.Fatalf("stats = %+v", stats)
	}
	refs := idx.ByEntity("e1", 0, 1000)
	if len(refs) != 2 {
		t.Fatalf("degraded query refs = %d, want 2", len(refs))
	}
	if refs[0].Off != 0 || refs[0].Len != 8 || refs[1].Off != 8 {
		t.Fatalf("degraded refs = %+v", refs)
	}
}

func TestShardingWhenEntityExceedsMaxShard(t *testing.T) {
	seg := segmentRef()
	seg.MaxShard = 2
	idx := impl.NewReplayIndex(seg)
	var events []impl.ReplayEvent
	for i := 0; i < 5; i++ {
		events = append(events, replayEvent("e1", "hit", impl.Tick(10*(i+1)), i+1, "x"))
	}
	mustBuild(t, idx, events)
	if got := idx.Stats().Shards; got <= 1 {
		t.Fatalf("shards = %d, want more than 1", got)
	}
	refs := idx.ByEntity("e1", 0, 1000)
	if got := ticksOf(refs); !reflect.DeepEqual(got, []impl.Tick{10, 20, 30, 40, 50}) {
		t.Fatalf("ticks = %v", got)
	}
}

func TestEntitiesAndKindsSorted(t *testing.T) {
	idx := impl.NewReplayIndex(segmentRef())
	events := []impl.ReplayEvent{
		replayEvent("z", "kill", 10, 1, "a"),
		replayEvent("a", "hit", 20, 2, "b"),
		replayEvent("m", "kill", 30, 3, "c"),
	}
	mustBuild(t, idx, events)
	if got := idx.Entities(); !reflect.DeepEqual(got, []impl.EntityID{"a", "m", "z"}) {
		t.Fatalf("entities = %v, want [a m z]", got)
	}
	if got := idx.Kinds(); !reflect.DeepEqual(got, []impl.EventKind{"hit", "kill"}) {
		t.Fatalf("kinds = %v, want [hit kill]", got)
	}
}

func TestBuildValidatesTickRange(t *testing.T) {
	idx := impl.NewReplayIndex(segmentRef())
	events := []impl.ReplayEvent{replayEvent("e1", "hit", 5000, 1, "a")}
	if err := idx.Build(events); !errors.Is(err, impl.ErrOutOfRange) {
		t.Fatalf("want ErrOutOfRange, got %v", err)
	}
}

func TestWindowSortsOutOfOrderInput(t *testing.T) {
	idx := impl.NewReplayIndex(segmentRef())
	events := []impl.ReplayEvent{
		replayEvent("e4", "hit", 40, 1, "d"),
		replayEvent("e1", "hit", 10, 2, "a"),
		replayEvent("e3", "hit", 30, 3, "c"),
		replayEvent("e2", "hit", 20, 4, "b"),
	}
	mustBuild(t, idx, events)
	if got := ticksOf(idx.Window(0, 100)); !reflect.DeepEqual(got, []impl.Tick{10, 20, 30, 40}) {
		t.Fatalf("ticks = %v, want ascending order", got)
	}
}

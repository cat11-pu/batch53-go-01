package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-b-17"
)

func fineEdges() [4][]uint32 {
	return [4][]uint32{
		{10, 11, 12, 13, 14},
		{14, 24, 34, 44, 54},
		{54, 53, 52, 51, 50},
		{50, 40, 30, 20, 10},
	}
}

func coarseEdges() [4][]uint32 {
	return [4][]uint32{
		{60, 61, 62},
		{62, 72, 14},
		{14, 12, 10},
		{10, 70, 60},
	}
}

func newStitcher() *impl.Stitcher {
	return impl.NewStitcher(impl.StitchLimits{MaxTiles: 16, MaxVerts: 16, MaxLOD: 4})
}

func registerPair(t *testing.T, s *impl.Stitcher, fine, coarse impl.TileKey) {
	t.Helper()
	if err := s.SetTile(fine, 0, fineEdges()); err != nil {
		t.Fatalf("register fine tile: %v", err)
	}
	if err := s.SetTile(coarse, 1, coarseEdges()); err != nil {
		t.Fatalf("register coarse tile: %v", err)
	}
}

func TestSetTileRejectsMalformedEdges(t *testing.T) {
	tight := impl.NewStitcher(impl.StitchLimits{MaxTiles: 4, MaxVerts: 4, MaxLOD: 4})
	if err := tight.SetTile(impl.TileKey{X: 1, Y: 1}, 0, fineEdges()); !errors.Is(err, impl.ErrInvalidEdge) {
		t.Fatalf("oversized edge: want ErrInvalidEdge, got %v", err)
	}
	if got := tight.Stats().Tiles; got != 0 {
		t.Fatalf("tiles = %d after oversized reject, want 0", got)
	}
	loose := newStitcher()
	broken := fineEdges()
	broken[1] = []uint32{20, 24, 34, 44, 54}
	if err := loose.SetTile(impl.TileKey{X: 1, Y: 1}, 0, broken); !errors.Is(err, impl.ErrRingBroken) {
		t.Fatalf("broken ring: want ErrRingBroken, got %v", err)
	}
	if got := loose.Stats().Tiles; got != 0 {
		t.Fatalf("tiles = %d after broken reject, want 0", got)
	}
}

func TestSetTileRejectsInvalidLOD(t *testing.T) {
	s := newStitcher()
	if err := s.SetTile(impl.TileKey{X: 2, Y: 2}, 5, fineEdges()); !errors.Is(err, impl.ErrInvalidLOD) {
		t.Fatalf("lod 5: want ErrInvalidLOD, got %v", err)
	}
	if err := s.SetTile(impl.TileKey{X: 2, Y: 2}, -1, fineEdges()); !errors.Is(err, impl.ErrInvalidLOD) {
		t.Fatalf("lod -1: want ErrInvalidLOD, got %v", err)
	}
	relaxed := impl.NewStitcher(impl.StitchLimits{MaxTiles: 4, MaxVerts: 16})
	if err := relaxed.SetTile(impl.TileKey{X: 3, Y: 3}, 8, fineEdges()); err != nil {
		t.Fatalf("lod 8 with default max lod: %v", err)
	}
	if err := relaxed.SetTile(impl.TileKey{X: 3, Y: 3}, 9, fineEdges()); !errors.Is(err, impl.ErrInvalidLOD) {
		t.Fatalf("lod 9: want ErrInvalidLOD, got %v", err)
	}
}

func TestSetTileRejectsTooManyTiles(t *testing.T) {
	s := impl.NewStitcher(impl.StitchLimits{MaxTiles: 1, MaxVerts: 16, MaxLOD: 4})
	if err := s.SetTile(impl.TileKey{X: 1, Y: 1}, 0, fineEdges()); err != nil {
		t.Fatalf("first tile: %v", err)
	}
	if err := s.SetTile(impl.TileKey{X: 2, Y: 1}, 0, fineEdges()); !errors.Is(err, impl.ErrTooManyTiles) {
		t.Fatalf("second tile: want ErrTooManyTiles, got %v", err)
	}
	if err := s.SetTile(impl.TileKey{X: 1, Y: 1}, 0, fineEdges()); err != nil {
		t.Fatalf("re-register same tile: %v", err)
	}
	if got := s.Stats().Tiles; got != 1 {
		t.Fatalf("tiles = %d, want 1", got)
	}
}

func TestBuildCreatesFineSidePatch(t *testing.T) {
	s := newStitcher()
	fine := impl.TileKey{X: 1, Y: 1}
	coarse := impl.TileKey{X: 1, Y: 0}
	registerPair(t, s, fine, coarse)
	patches, err := s.Build(fine)
	if err != nil {
		t.Fatalf("build fine tile: %v", err)
	}
	if len(patches) != 1 {
		t.Fatalf("patches = %d, want 1", len(patches))
	}
	p := patches[0]
	if p.Tile != fine || p.Edge != 0 || p.LOD != 0 {
		t.Fatalf("patch header = %+v, want fine north edge at lod 0", p)
	}
	if p.Tris != 2 {
		t.Fatalf("tris = %d, want 2", p.Tris)
	}
	want := []uint32{10, 11, 12, 13, 14}
	if !reflect.DeepEqual(p.Ring, want) {
		t.Fatalf("ring = %v, want %v", p.Ring, want)
	}
	got, ok := s.Patch(fine, 0)
	if !ok || !reflect.DeepEqual(got.Ring, want) || got.Tris != 2 {
		t.Fatalf("stored patch = %+v ok = %v, want ring %v tris 2", got, ok, want)
	}
	if got := s.Stats().Triangles; got != 2 {
		t.Fatalf("stats triangles = %d, want 2", got)
	}
}

func TestBuildCoarseSidePatchReversedRing(t *testing.T) {
	s := newStitcher()
	fine := impl.TileKey{X: 1, Y: 1}
	coarse := impl.TileKey{X: 1, Y: 0}
	registerPair(t, s, fine, coarse)
	patches, err := s.Build(coarse)
	if err != nil {
		t.Fatalf("build coarse tile: %v", err)
	}
	if len(patches) != 1 {
		t.Fatalf("patches = %d, want 1", len(patches))
	}
	p := patches[0]
	if p.Edge != 2 || p.LOD != 1 {
		t.Fatalf("patch header = %+v, want south edge at lod 1", p)
	}
	if p.Tris != 2 {
		t.Fatalf("tris = %d, want 2", p.Tris)
	}
	want := []uint32{14, 13, 12, 11, 10}
	if !reflect.DeepEqual(p.Ring, want) {
		t.Fatalf("ring = %v, want %v", p.Ring, want)
	}
}

func TestBuildSkipsEqualLODNeighbor(t *testing.T) {
	s := newStitcher()
	upper := impl.TileKey{X: 1, Y: 1}
	lower := impl.TileKey{X: 1, Y: 0}
	if err := s.SetTile(upper, 1, fineEdges()); err != nil {
		t.Fatalf("register upper: %v", err)
	}
	if err := s.SetTile(lower, 1, coarseEdges()); err != nil {
		t.Fatalf("register lower: %v", err)
	}
	patches, err := s.Build(upper)
	if err != nil {
		t.Fatalf("build equal lod: %v", err)
	}
	if len(patches) != 0 {
		t.Fatalf("patches = %d, want 0 for equal lod", len(patches))
	}
	if _, ok := s.Patch(upper, 0); ok {
		t.Fatalf("equal lod edge must not keep a patch")
	}
}

func TestPatchRejectsOutOfRangeEdge(t *testing.T) {
	s := newStitcher()
	fine := impl.TileKey{X: 1, Y: 1}
	coarse := impl.TileKey{X: 1, Y: 0}
	registerPair(t, s, fine, coarse)
	if _, err := s.Build(fine); err != nil {
		t.Fatalf("build: %v", err)
	}
	if _, ok := s.Patch(fine, 4); ok {
		t.Fatalf("edge 4 must not resolve a patch")
	}
	if _, ok := s.Patch(fine, -1); ok {
		t.Fatalf("edge -1 must not resolve a patch")
	}
	if _, ok := s.Patch(fine, 0); !ok {
		t.Fatalf("edge 0 must resolve the built patch")
	}
}

func TestBuildMissingTile(t *testing.T) {
	s := newStitcher()
	if _, err := s.Build(impl.TileKey{X: 9, Y: 9}); !errors.Is(err, impl.ErrTileMissing) {
		t.Fatalf("build missing tile: want ErrTileMissing, got %v", err)
	}
	if _, ok := s.Patch(impl.TileKey{X: 9, Y: 9}, 0); ok {
		t.Fatalf("missing tile must not keep a patch")
	}
}

func TestBuildIsFreeWhenRepeatedInFrame(t *testing.T) {
	s := newStitcher()
	if err := s.Budget(2); err != nil {
		t.Fatalf("budget: %v", err)
	}
	fine := impl.TileKey{X: 1, Y: 1}
	coarse := impl.TileKey{X: 1, Y: 0}
	registerPair(t, s, fine, coarse)
	first, err := s.Build(fine)
	if err != nil {
		t.Fatalf("first build: %v", err)
	}
	second, err := s.Build(fine)
	if err != nil {
		t.Fatalf("repeated build in same frame: %v", err)
	}
	if len(first) != 1 || len(second) != 1 || !reflect.DeepEqual(first[0].Ring, second[0].Ring) {
		t.Fatalf("repeated build changed the patches: first=%v second=%v", first, second)
	}
	otherFine := impl.TileKey{X: 5, Y: 5}
	otherCoarse := impl.TileKey{X: 5, Y: 4}
	registerPair(t, s, otherFine, otherCoarse)
	if _, err := s.Build(otherFine); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("second tile: want ErrBudgetExceeded, got %v", err)
	}
	if got := s.Stats().Triangles; got != 2 {
		t.Fatalf("stats triangles = %d, want 2", got)
	}
}

func TestBudgetExceededKeepsPreviousPatch(t *testing.T) {
	s := newStitcher()
	if err := s.Budget(0); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("budget 0: want ErrInvalidBudget, got %v", err)
	}
	if err := s.Budget(-3); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("budget -3: want ErrInvalidBudget, got %v", err)
	}
	if err := s.Budget(4); err != nil {
		t.Fatalf("budget 4: %v", err)
	}
	fine := impl.TileKey{X: 1, Y: 1}
	coarse := impl.TileKey{X: 1, Y: 0}
	registerPair(t, s, fine, coarse)
	if _, err := s.Build(fine); err != nil {
		t.Fatalf("build in first frame: %v", err)
	}
	if err := s.BeginFrame(1); err != nil {
		t.Fatalf("begin frame 1: %v", err)
	}
	if err := s.Budget(1); err != nil {
		t.Fatalf("shrink budget: %v", err)
	}
	if _, err := s.Build(fine); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("rebuild under tight budget: want ErrBudgetExceeded, got %v", err)
	}
	got, ok := s.Patch(fine, 0)
	if !ok || len(got.Ring) != 5 || got.Ring[0] != 10 {
		t.Fatalf("previous patch lost: %+v ok = %v", got, ok)
	}
	pending := s.Pending()
	if len(pending) != 1 || pending[0] != fine {
		t.Fatalf("pending = %v, want [%v]", pending, fine)
	}
	if got := s.Stats().Triangles; got != 2 {
		t.Fatalf("stats triangles = %d, want 2", got)
	}
}

func TestBeginFrameRequiresAdvance(t *testing.T) {
	s := newStitcher()
	if err := s.BeginFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("frame 0: want ErrFrameOrder, got %v", err)
	}
	if err := s.BeginFrame(1); err != nil {
		t.Fatalf("frame 1: %v", err)
	}
	if err := s.BeginFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame 1: want ErrFrameOrder, got %v", err)
	}
	if err := s.BeginFrame(3); err != nil {
		t.Fatalf("frame 3: %v", err)
	}
	if got := s.Frame(); got != 3 {
		t.Fatalf("frame = %d, want 3", got)
	}
}

func TestInvalidateIsIdempotent(t *testing.T) {
	s := newStitcher()
	fine := impl.TileKey{X: 1, Y: 1}
	coarse := impl.TileKey{X: 1, Y: 0}
	registerPair(t, s, fine, coarse)
	if _, err := s.Build(fine); err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := s.Invalidate(fine); err != nil {
		t.Fatalf("first invalidate: %v", err)
	}
	if err := s.Invalidate(fine); err != nil {
		t.Fatalf("second invalidate: %v", err)
	}
	if _, ok := s.Patch(fine, 0); ok {
		t.Fatalf("invalidated tile must not keep a patch")
	}
	if got := s.Stats().Patches; got != 0 {
		t.Fatalf("patches = %d after invalidate, want 0", got)
	}
}

func TestSnapshotIsDeepCopy(t *testing.T) {
	s := newStitcher()
	fine := impl.TileKey{X: 1, Y: 1}
	coarse := impl.TileKey{X: 1, Y: 0}
	registerPair(t, s, fine, coarse)
	if _, err := s.Build(fine); err != nil {
		t.Fatalf("build: %v", err)
	}
	snap := s.Snapshot()
	if snap.Frame != 0 || snap.Used != 2 {
		t.Fatalf("snapshot header = frame %d used %d, want frame 0 used 2", snap.Frame, snap.Used)
	}
	edge := snap.Patches[fine][0]
	if len(edge.Ring) != 5 || edge.Ring[0] != 10 {
		t.Fatalf("snapshot patch = %+v, want ring starting at 10", edge)
	}
	edge.Ring[0] = 777
	got, ok := s.Patch(fine, 0)
	if !ok || got.Ring[0] != 10 {
		t.Fatalf("mutating the snapshot changed the stitcher: %+v ok = %v", got, ok)
	}
	tile := snap.Tiles[fine]
	if tile.LOD != 0 || len(tile.EdgeVerts[0]) != 5 {
		t.Fatalf("snapshot tile = %+v, want lod 0 with 5 north vertices", tile)
	}
}

func TestRestoreRejectsInvalidSnapshot(t *testing.T) {
	s := newStitcher()
	fine := impl.TileKey{X: 1, Y: 1}
	coarse := impl.TileKey{X: 1, Y: 0}
	registerPair(t, s, fine, coarse)
	if _, err := s.Build(fine); err != nil {
		t.Fatalf("build: %v", err)
	}
	before := s.Stats()
	snap := s.Snapshot()
	snap.Tiles[fine] = impl.TileState{Tile: fine, LOD: -1, EdgeVerts: fineEdges()}
	if err := s.Restore(snap); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("restore corrupt snapshot: want ErrBadSnapshot, got %v", err)
	}
	if after := s.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
	if _, ok := s.Patch(fine, 0); !ok {
		t.Fatalf("rejected restore must keep the live patch")
	}
}

func TestConcurrentBuildRespectsBudget(t *testing.T) {
	s := impl.NewStitcher(impl.StitchLimits{MaxTiles: 64, MaxVerts: 16, MaxLOD: 4})
	if err := s.Budget(15); err != nil {
		t.Fatalf("budget: %v", err)
	}
	for i := 0; i < 10; i++ {
		fine := impl.TileKey{X: int32(10 + 2*i), Y: 10}
		coarse := impl.TileKey{X: fine.X, Y: 9}
		if err := s.SetTile(fine, 0, fineEdges()); err != nil {
			t.Fatalf("register fine %d: %v", i, err)
		}
		if err := s.SetTile(coarse, 1, coarseEdges()); err != nil {
			t.Fatalf("register coarse %d: %v", i, err)
		}
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	built := 0
	starved := 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := s.Build(impl.TileKey{X: int32(10 + 2*i), Y: 10})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				built++
			case errors.Is(err, impl.ErrBudgetExceeded):
				starved++
			}
		}(i)
	}
	wg.Wait()
	if built != 7 || starved != 3 {
		t.Fatalf("built = %d starved = %d, want 7 and 3", built, starved)
	}
	if got := s.Stats().Triangles; got != 14 {
		t.Fatalf("stats triangles = %d, want 14", got)
	}
}

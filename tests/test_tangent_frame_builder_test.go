package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-b-07"
)

type meshData struct {
	pos []impl.Vec3
	uv  []impl.Vec2
	idx []uint32
}

func quadMesh() meshData {
	return meshData{
		pos: []impl.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 1, Y: 0, Z: 0},
			{X: 1, Y: 1, Z: 0},
			{X: 0, Y: 1, Z: 0},
		},
		uv: []impl.Vec2{
			{U: 0, V: 0},
			{U: 1, V: 0},
			{U: 1, V: 1},
			{U: 0, V: 1},
		},
		idx: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func defaultLimits() impl.BuildLimits {
	return impl.BuildLimits{MaxVertices: 64, MaxBlocks: 8, BlockVertices: 4}
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func closeVec(a, b impl.Vec3) bool {
	const eps = 1e-3
	return abs32(a.X-b.X) < eps && abs32(a.Y-b.Y) < eps && abs32(a.Z-b.Z) < eps
}

func TestAddMeshRejectsUVCountMismatch(t *testing.T) {
	b := impl.NewBuilder(defaultLimits())
	m := quadMesh()
	err := b.AddMesh(1, m.pos, m.uv[:3], m.idx)
	if !errors.Is(err, impl.ErrInvalidLayout) {
		t.Fatalf("want ErrInvalidLayout, got %v", err)
	}
	if err := b.AddMesh(2, m.pos, m.uv, []uint32{0, 1, 2, 3}); !errors.Is(err, impl.ErrInvalidLayout) {
		t.Fatalf("want ErrInvalidLayout for non-triple index length, got %v", err)
	}
}

func TestAddMeshRejectsIndexOutOfRange(t *testing.T) {
	b := impl.NewBuilder(defaultLimits())
	m := quadMesh()
	err := b.AddMesh(1, m.pos, m.uv, []uint32{0, 1, 4})
	if !errors.Is(err, impl.ErrIndexRange) {
		t.Fatalf("want ErrIndexRange, got %v", err)
	}
}

func TestAddMeshRejectsVertexBudget(t *testing.T) {
	b := impl.NewBuilder(impl.BuildLimits{MaxVertices: 4, MaxBlocks: 8, BlockVertices: 2})
	pos := []impl.Vec3{
		{X: 0, Y: 0, Z: 0},
		{X: 1, Y: 0, Z: 0},
		{X: 0, Y: 1, Z: 0},
		{X: 1, Y: 1, Z: 0},
		{X: 2, Y: 0, Z: 0},
	}
	uv := []impl.Vec2{
		{U: 0, V: 0},
		{U: 1, V: 0},
		{U: 0, V: 1},
		{U: 1, V: 1},
		{U: 2, V: 0},
	}
	err := b.AddMesh(1, pos, uv, []uint32{0, 1, 2})
	if !errors.Is(err, impl.ErrBuildBudget) {
		t.Fatalf("want ErrBuildBudget, got %v", err)
	}
}

func TestAddMeshReplacesExistingMesh(t *testing.T) {
	b := impl.NewBuilder(defaultLimits())
	m := quadMesh()
	if err := b.AddMesh(1, m.pos, m.uv, m.idx); err != nil {
		t.Fatalf("first add: %v", err)
	}
	tri := meshData{
		pos: []impl.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 2, Y: 0, Z: 0},
			{X: 0, Y: 2, Z: 0},
		},
		uv: []impl.Vec2{
			{U: 0, V: 0},
			{U: 1, V: 0},
			{U: 0, V: 1},
		},
		idx: []uint32{0, 1, 2},
	}
	if err := b.AddMesh(1, tri.pos, tri.uv, tri.idx); err != nil {
		t.Fatalf("second add: %v", err)
	}
	n, err := b.VertexCount(1)
	if err != nil {
		t.Fatalf("vertex count: %v", err)
	}
	if n != 3 {
		t.Fatalf("vertex count after replace = %d, want 3", n)
	}
}

func TestBuildMissingMesh(t *testing.T) {
	b := impl.NewBuilder(defaultLimits())
	_, err := b.Build(99)
	if !errors.Is(err, impl.ErrMeshNotFound) {
		t.Fatalf("want ErrMeshNotFound, got %v", err)
	}
}

func TestBuildProducesUnitTangentFrames(t *testing.T) {
	b := impl.NewBuilder(defaultLimits())
	m := quadMesh()
	if err := b.AddMesh(1, m.pos, m.uv, m.idx); err != nil {
		t.Fatalf("add mesh: %v", err)
	}
	frames, err := b.Build(1)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(frames) != 4 {
		t.Fatalf("frame count = %d, want 4", len(frames))
	}
	for _, v := range []int{0, 2} {
		if !closeVec(frames[v].Tangent, impl.Vec3{X: 1, Y: 0, Z: 0}) {
			t.Fatalf("vertex %d tangent = %+v, want (1,0,0)", v, frames[v].Tangent)
		}
		if !closeVec(frames[v].Normal, impl.Vec3{X: 0, Y: 0, Z: 1}) {
			t.Fatalf("vertex %d normal = %+v, want (0,0,1)", v, frames[v].Normal)
		}
		if abs32(frames[v].Handedness-1) > 1e-3 {
			t.Fatalf("vertex %d handedness = %v, want 1", v, frames[v].Handedness)
		}
	}
}

func TestBuildSkipsDegenerateTriangle(t *testing.T) {
	b := impl.NewBuilder(defaultLimits())
	pos := []impl.Vec3{
		{X: 0, Y: 0, Z: 0},
		{X: 1, Y: 0, Z: 0},
		{X: 0, Y: 1, Z: 0},
		{X: 1, Y: 1, Z: 0},
	}
	uv := []impl.Vec2{
		{U: 0, V: 0},
		{U: 1, V: 0},
		{U: 0, V: 1},
		{U: 0, V: 0},
	}
	idx := []uint32{0, 1, 2, 0, 2, 3}
	if err := b.AddMesh(3, pos, uv, idx); err != nil {
		t.Fatalf("add mesh: %v", err)
	}
	frames, err := b.Build(3)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(frames) != 4 {
		t.Fatalf("frame count = %d, want 4", len(frames))
	}
	n, err := b.DegenerateCount(3)
	if err != nil {
		t.Fatalf("degenerate count: %v", err)
	}
	if n != 1 {
		t.Fatalf("degenerate count = %d, want 1", n)
	}
	vc, err := b.VertexCount(3)
	if err != nil {
		t.Fatalf("vertex count: %v", err)
	}
	if vc != 4 {
		t.Fatalf("vertex count = %d, want 4", vc)
	}
}

func TestBuildRejectsBlockBudget(t *testing.T) {
	b := impl.NewBuilder(impl.BuildLimits{MaxVertices: 16, MaxBlocks: 1, BlockVertices: 2})
	pos := []impl.Vec3{
		{X: 0, Y: 0, Z: 0},
		{X: 1, Y: 0, Z: 0},
		{X: 0, Y: 1, Z: 0},
		{X: 1, Y: 1, Z: 0},
		{X: 2, Y: 0, Z: 0},
		{X: 2, Y: 1, Z: 0},
	}
	uv := []impl.Vec2{
		{U: 0, V: 0},
		{U: 1, V: 0},
		{U: 0, V: 1},
		{U: 1, V: 1},
		{U: 2, V: 0},
		{U: 2, V: 1},
	}
	idx := []uint32{0, 1, 2, 3, 4, 5}
	if err := b.AddMesh(1, pos, uv, idx); err != nil {
		t.Fatalf("add mesh: %v", err)
	}
	if _, err := b.Build(1); !errors.Is(err, impl.ErrBuildBudget) {
		t.Fatalf("want ErrBuildBudget, got %v", err)
	}
}

func TestFrameLookupAfterBuild(t *testing.T) {
	b := impl.NewBuilder(defaultLimits())
	m := quadMesh()
	if err := b.AddMesh(1, m.pos, m.uv, m.idx); err != nil {
		t.Fatalf("add mesh: %v", err)
	}
	if _, err := b.Build(1); err != nil {
		t.Fatalf("build: %v", err)
	}
	f, ok := b.Frame(1, 0)
	if !ok {
		t.Fatalf("frame 0 not found after build")
	}
	if !closeVec(f.Tangent, impl.Vec3{X: 1, Y: 0, Z: 0}) {
		t.Fatalf("frame 0 tangent = %+v, want (1,0,0)", f.Tangent)
	}
	if _, ok := b.Frame(1, 42); ok {
		t.Fatalf("frame 42 should not exist")
	}
}

func TestInvalidateAllowsRebuild(t *testing.T) {
	b := impl.NewBuilder(defaultLimits())
	m := quadMesh()
	if err := b.AddMesh(1, m.pos, m.uv, m.idx); err != nil {
		t.Fatalf("add mesh: %v", err)
	}
	if _, err := b.Build(1); err != nil {
		t.Fatalf("first build: %v", err)
	}
	if err := b.Invalidate(1); err != nil {
		t.Fatalf("invalidate: %v", err)
	}
	frames, err := b.Build(1)
	if err != nil {
		t.Fatalf("rebuild after invalidate: %v", err)
	}
	if len(frames) != 4 {
		t.Fatalf("rebuilt frame count = %d, want 4", len(frames))
	}
}

func TestBuildConcurrentMatchesSerial(t *testing.T) {
	m := quadMesh()
	b := impl.NewBuilder(defaultLimits())
	if err := b.AddMesh(1, m.pos, m.uv, m.idx); err != nil {
		t.Fatalf("add mesh 1: %v", err)
	}
	if err := b.AddMesh(2, m.pos, m.uv, m.idx); err != nil {
		t.Fatalf("add mesh 2: %v", err)
	}
	type outcome struct {
		meshID uint32
		frames []impl.TangentFrame
		err    error
	}
	ch := make(chan outcome, 2)
	for _, id := range []uint32{1, 2} {
		go func(meshID uint32) {
			frames, err := b.Build(meshID)
			ch <- outcome{meshID: meshID, frames: frames, err: err}
		}(id)
	}
	got := make(map[uint32][]impl.TangentFrame, 2)
	for i := 0; i < 2; i++ {
		out := <-ch
		if out.err != nil {
			t.Fatalf("concurrent build %d: %v", out.meshID, out.err)
		}
		got[out.meshID] = out.frames
	}
	serial := impl.NewBuilder(defaultLimits())
	if err := serial.AddMesh(1, m.pos, m.uv, m.idx); err != nil {
		t.Fatalf("serial add: %v", err)
	}
	want, err := serial.Build(1)
	if err != nil {
		t.Fatalf("serial build: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("collected %d builds, want 2", len(got))
	}
	for id, frames := range got {
		if len(frames) != len(want) {
			t.Fatalf("mesh %d frame count = %d, want %d", id, len(frames), len(want))
		}
		for i := range want {
			if !closeVec(frames[i].Normal, want[i].Normal) || !closeVec(frames[i].Tangent, want[i].Tangent) {
				t.Fatalf("mesh %d vertex %d differs from serial build", id, i)
			}
		}
	}
}

func TestBuildAllReturnsEveryMesh(t *testing.T) {
	b := impl.NewBuilder(defaultLimits())
	m := quadMesh()
	if err := b.AddMesh(1, m.pos, m.uv, m.idx); err != nil {
		t.Fatalf("add mesh 1: %v", err)
	}
	if err := b.AddMesh(2, m.pos, m.uv, m.idx); err != nil {
		t.Fatalf("add mesh 2: %v", err)
	}
	all, err := b.BuildAll()
	if err != nil {
		t.Fatalf("build all: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("build all returned %d meshes, want 2", len(all))
	}
	for _, id := range []uint32{1, 2} {
		frames, ok := all[id]
		if !ok {
			t.Fatalf("mesh %d missing from build all", id)
		}
		if len(frames) != 4 {
			t.Fatalf("mesh %d frame count = %d, want 4", id, len(frames))
		}
	}
}

func TestSnapshotRestorePreservesFrames(t *testing.T) {
	b := impl.NewBuilder(defaultLimits())
	m := quadMesh()
	if err := b.AddMesh(1, m.pos, m.uv, m.idx); err != nil {
		t.Fatalf("add mesh: %v", err)
	}
	if _, err := b.Build(1); err != nil {
		t.Fatalf("build: %v", err)
	}
	snap := b.Snapshot()
	other := impl.NewBuilder(defaultLimits())
	if err := other.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	f, ok := other.Frame(1, 1)
	if !ok {
		t.Fatalf("frame 1 not found after restore")
	}
	if !closeVec(f.Tangent, impl.Vec3{X: 1, Y: 0, Z: 0}) {
		t.Fatalf("restored tangent = %+v, want (1,0,0)", f.Tangent)
	}
	if abs32(f.Handedness-1) > 1e-3 {
		t.Fatalf("restored handedness = %v, want 1", f.Handedness)
	}
}

func TestRestoreRejectsUnknownMeshSnapshot(t *testing.T) {
	b := impl.NewBuilder(defaultLimits())
	snap := impl.BuildSnapshot{
		Order:  []uint32{9},
		Frames: map[uint32][]impl.TangentFrame{},
		Built:  map[uint32]bool{},
	}
	err := b.Restore(snap)
	if !errors.Is(err, impl.ErrMeshNotFound) {
		t.Fatalf("want ErrMeshNotFound, got %v", err)
	}
}

func TestStatsReportsMeshesAndBuilt(t *testing.T) {
	b := impl.NewBuilder(defaultLimits())
	m := quadMesh()
	if err := b.AddMesh(1, m.pos, m.uv, m.idx); err != nil {
		t.Fatalf("add mesh 1: %v", err)
	}
	if err := b.AddMesh(2, m.pos, m.uv, m.idx); err != nil {
		t.Fatalf("add mesh 2: %v", err)
	}
	if _, err := b.Build(1); err != nil {
		t.Fatalf("build: %v", err)
	}
	stats := b.Stats()
	if stats.Meshes != 2 {
		t.Fatalf("stats.Meshes = %d, want 2", stats.Meshes)
	}
	if stats.Built != 1 {
		t.Fatalf("stats.Built = %d, want 1", stats.Built)
	}
	if stats.Vertices != 4 {
		t.Fatalf("stats.Vertices = %d, want 4", stats.Vertices)
	}
}

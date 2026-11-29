package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch53-go-game-b-16"
)

func shAll(v float32) [9]float32 {
	var sh [9]float32
	for i := range sh {
		sh[i] = v
	}
	return sh
}

func newInterp(maxCells int) *impl.TetraInterpolator {
	return impl.NewInterpolator(
		impl.ProbeGrid{Spacing: 1, Cells: [3]int{2, 2, 2}},
		impl.ProbeLimits{MaxProbes: 32, MaxCells: maxCells},
	)
}

func addCube(t *testing.T, it *impl.TetraInterpolator, sh [9]float32) []uint32 {
	t.Helper()
	ids := make([]uint32, 0, 8)
	id := uint32(1)
	for x := 0; x < 2; x++ {
		for y := 0; y < 2; y++ {
			for z := 0; z < 2; z++ {
				pos := impl.Vec3{X: float32(x), Y: float32(y), Z: float32(z)}
				if err := it.AddProbe(id, pos, sh); err != nil {
					t.Fatalf("add probe %d at %+v: %v", id, pos, err)
				}
				ids = append(ids, id)
				id++
			}
		}
	}
	return ids
}

func TestAddProbeRejectsInvalidID(t *testing.T) {
	it := newInterp(8)
	if err := it.AddProbe(0, impl.Vec3{}, shAll(1)); !errors.Is(err, impl.ErrInvalidProbe) {
		t.Fatalf("zero id: want ErrInvalidProbe, got %v", err)
	}
	nan := impl.Vec3{X: float32(math.NaN())}
	if err := it.AddProbe(7, nan, shAll(1)); !errors.Is(err, impl.ErrInvalidProbe) {
		t.Fatalf("nan position: want ErrInvalidProbe, got %v", err)
	}
	if got := it.Stats().Probes; got != 0 {
		t.Fatalf("rejected probes registered %d entries", got)
	}
}

func TestAddProbeRejectsDuplicateID(t *testing.T) {
	it := newInterp(8)
	if err := it.AddProbe(1, impl.Vec3{}, shAll(1)); err != nil {
		t.Fatalf("first add: %v", err)
	}
	if err := it.AddProbe(1, impl.Vec3{X: 1}, shAll(2)); !errors.Is(err, impl.ErrDuplicateProbe) {
		t.Fatalf("want ErrDuplicateProbe, got %v", err)
	}
	if got := it.Stats().Probes; got != 1 {
		t.Fatalf("probes = %d, want 1", got)
	}
}

func TestAddProbeRejectsOffGrid(t *testing.T) {
	it := newInterp(8)
	if err := it.AddProbe(2, impl.Vec3{X: 2.6}, shAll(1)); !errors.Is(err, impl.ErrOffGrid) {
		t.Fatalf("want ErrOffGrid, got %v", err)
	}
	if err := it.AddProbe(3, impl.Vec3{X: 1.9, Y: 0.1}, shAll(1)); err != nil {
		t.Fatalf("snapped probe must be accepted: %v", err)
	}
}

func TestAddProbeEnforcesLimit(t *testing.T) {
	it := impl.NewInterpolator(
		impl.ProbeGrid{Spacing: 1, Cells: [3]int{2, 2, 2}},
		impl.ProbeLimits{MaxProbes: 2, MaxCells: 8},
	)
	if err := it.AddProbe(1, impl.Vec3{}, shAll(1)); err != nil {
		t.Fatalf("add 1: %v", err)
	}
	if err := it.AddProbe(2, impl.Vec3{X: 1}, shAll(1)); err != nil {
		t.Fatalf("add 2: %v", err)
	}
	if err := it.AddProbe(3, impl.Vec3{X: 2}, shAll(1)); !errors.Is(err, impl.ErrProbeLimit) {
		t.Fatalf("want ErrProbeLimit, got %v", err)
	}
}

func TestProbeLookupAndUpdateRejectsUnknown(t *testing.T) {
	it := newInterp(8)
	want := shAll(0.25)
	if err := it.AddProbe(4, impl.Vec3{X: 1, Y: 1}, want); err != nil {
		t.Fatalf("add: %v", err)
	}
	pos, sh, ok := it.Probe(4)
	if !ok {
		t.Fatalf("probe 4 not found")
	}
	if pos != (impl.Vec3{X: 1, Y: 1}) {
		t.Fatalf("probe position = %+v", pos)
	}
	if sh != want {
		t.Fatalf("probe sh = %+v, want %+v", sh, want)
	}
	if _, _, ok := it.Probe(99); ok {
		t.Fatalf("unknown probe must miss")
	}
	if err := it.UpdateProbe(99, shAll(1)); !errors.Is(err, impl.ErrUnknownProbe) {
		t.Fatalf("update unknown: want ErrUnknownProbe, got %v", err)
	}
}

func TestLocateReturnsFourUniqueIDs(t *testing.T) {
	it := newInterp(8)
	ids := addCube(t, it, shAll(0.5))
	cell, err := it.Locate(impl.Vec3{X: 0.3, Y: 0.2, Z: 0.1})
	if err != nil {
		t.Fatalf("locate: %v", err)
	}
	seen := make(map[uint32]bool, 4)
	for _, id := range cell.IDs {
		if id == 0 {
			t.Fatalf("cell has an empty vertex: %+v", cell)
		}
		if seen[id] {
			t.Fatalf("cell repeats probe %d: %+v", id, cell)
		}
		seen[id] = true
		known := false
		for _, want := range ids {
			if want == id {
				known = true
				break
			}
		}
		if !known {
			t.Fatalf("cell references unknown probe %d", id)
		}
	}
	if len(seen) != 4 {
		t.Fatalf("cell vertices = %d, want 4", len(seen))
	}
	if cell.Index < 0 || cell.Index > 5 {
		t.Fatalf("cell index = %d, want 0..5", cell.Index)
	}
}

func TestLocateOutsideGrid(t *testing.T) {
	it := newInterp(8)
	addCube(t, it, shAll(0.5))
	if _, err := it.Locate(impl.Vec3{X: 5, Y: 5, Z: 5}); !errors.Is(err, impl.ErrOutOfGrid) {
		t.Fatalf("want ErrOutOfGrid, got %v", err)
	}
}

func TestLocateIncompleteCell(t *testing.T) {
	it := newInterp(8)
	corners := []impl.Vec3{
		{X: 0, Y: 0, Z: 0},
		{X: 1, Y: 0, Z: 0},
		{X: 1, Y: 1, Z: 0},
		{X: 1, Y: 1, Z: 1},
	}
	for i, pos := range corners {
		if err := it.AddProbe(uint32(i+1), pos, shAll(0.5)); err != nil {
			t.Fatalf("add corner %+v: %v", pos, err)
		}
	}
	if _, err := it.Locate(impl.Vec3{X: 0.2, Y: 0.15, Z: 0.1}); !errors.Is(err, impl.ErrIncompleteCell) {
		t.Fatalf("want ErrIncompleteCell, got %v", err)
	}
}

func TestWeightsSumToOne(t *testing.T) {
	it := newInterp(8)
	addCube(t, it, shAll(0.5))
	pos := impl.Vec3{X: 0.3, Y: 0.2, Z: 0.1}
	cell, err := it.Locate(pos)
	if err != nil {
		t.Fatalf("locate: %v", err)
	}
	w, err := it.Weights(cell, pos)
	if err != nil {
		t.Fatalf("weights: %v", err)
	}
	sum := float32(0)
	for _, v := range w {
		if v < -1e-6 {
			t.Fatalf("negative weight in %+v", w)
		}
		sum += v
	}
	if math.Abs(float64(sum)-1) > 1e-4 {
		t.Fatalf("weight sum = %v, want 1", sum)
	}
}

func TestWeightsOutsideCell(t *testing.T) {
	it := newInterp(8)
	addCube(t, it, shAll(0.5))
	cell, err := it.Locate(impl.Vec3{X: 0.3, Y: 0.2, Z: 0.1})
	if err != nil {
		t.Fatalf("locate: %v", err)
	}
	if _, err := it.Weights(cell, impl.Vec3{X: 0.05, Y: 0.9, Z: 0.1}); !errors.Is(err, impl.ErrOutsideCell) {
		t.Fatalf("want ErrOutsideCell, got %v", err)
	}
}

func TestSampleBlendsUniformProbes(t *testing.T) {
	it := newInterp(8)
	addCube(t, it, shAll(0.5))
	got, err := it.Sample(impl.Vec3{X: 0.3, Y: 0.2, Z: 0.1})
	if err != nil {
		t.Fatalf("sample: %v", err)
	}
	for i, v := range got {
		if math.Abs(float64(v)-0.5) > 1e-4 {
			t.Fatalf("sh[%d] = %v, want 0.5 (all %+v)", i, v, got)
		}
	}
	if st := it.Stats(); st.Samples != 1 {
		t.Fatalf("sample count = %d, want 1", st.Samples)
	}
}

func TestUpdateProbeChangesSample(t *testing.T) {
	it := newInterp(8)
	ids := addCube(t, it, shAll(0.5))
	pos := impl.Vec3{X: 0.3, Y: 0.2, Z: 0.1}
	if _, err := it.Sample(pos); err != nil {
		t.Fatalf("sample before update: %v", err)
	}
	for _, id := range ids {
		if err := it.UpdateProbe(id, shAll(2)); err != nil {
			t.Fatalf("update %d: %v", id, err)
		}
	}
	got, err := it.Sample(pos)
	if err != nil {
		t.Fatalf("sample after update: %v", err)
	}
	for i, v := range got {
		if math.Abs(float64(v)-2) > 1e-4 {
			t.Fatalf("stale sh[%d] = %v, want 2", i, v)
		}
	}
}

func TestCellsCacheBounded(t *testing.T) {
	it := impl.NewInterpolator(
		impl.ProbeGrid{Spacing: 1, Cells: [3]int{2, 1, 1}},
		impl.ProbeLimits{MaxProbes: 32, MaxCells: 1},
	)
	id := uint32(1)
	for x := 0; x < 3; x++ {
		for y := 0; y < 2; y++ {
			for z := 0; z < 2; z++ {
				pos := impl.Vec3{X: float32(x), Y: float32(y), Z: float32(z)}
				if err := it.AddProbe(id, pos, shAll(1)); err != nil {
					t.Fatalf("add %+v: %v", pos, err)
				}
				id++
			}
		}
	}
	points := []impl.Vec3{
		{X: 0.2, Y: 0.3, Z: 0.3},
		{X: 1.2, Y: 0.3, Z: 0.3},
		{X: 0.3, Y: 0.7, Z: 0.6},
	}
	for _, p := range points {
		if _, err := it.Sample(p); err != nil {
			t.Fatalf("sample %+v: %v", p, err)
		}
	}
	if got := it.Cells(); got > 1 {
		t.Fatalf("cell cache = %d, want at most 1", got)
	}
}

func TestSnapshotRestoreSameSample(t *testing.T) {
	it := newInterp(8)
	ids := addCube(t, it, shAll(0.5))
	pos := impl.Vec3{X: 0.3, Y: 0.2, Z: 0.1}
	before, err := it.Sample(pos)
	if err != nil {
		t.Fatalf("sample before: %v", err)
	}
	snap := it.Snapshot()
	for _, id := range ids {
		if err := it.UpdateProbe(id, shAll(3)); err != nil {
			t.Fatalf("update %d: %v", id, err)
		}
	}
	if err := it.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	after, err := it.Sample(pos)
	if err != nil {
		t.Fatalf("sample after: %v", err)
	}
	for i := range before {
		if math.Abs(float64(before[i]-after[i])) > 1e-5 {
			t.Fatalf("sh[%d] changed across snapshot: %v -> %v", i, before[i], after[i])
		}
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	it := newInterp(8)
	addCube(t, it, shAll(0.5))
	before, err := it.Sample(impl.Vec3{X: 0.3, Y: 0.2, Z: 0.1})
	if err != nil {
		t.Fatalf("sample before: %v", err)
	}
	badID := impl.ProbeSnapshot{Probes: []impl.ProbeRecord{{ID: 0, SH: shAll(1)}}}
	if err := it.Restore(badID); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("zero probe id: want ErrBadSnapshot, got %v", err)
	}
	dup := impl.ProbeSnapshot{Probes: []impl.ProbeRecord{
		{ID: 1, SH: shAll(1)},
		{ID: 1, Pos: impl.Vec3{X: 1}, SH: shAll(2)},
	}}
	if err := it.Restore(dup); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("duplicate probe id: want ErrBadSnapshot, got %v", err)
	}
	after, err := it.Sample(impl.Vec3{X: 0.3, Y: 0.2, Z: 0.1})
	if err != nil {
		t.Fatalf("sample after rejected restore: %v", err)
	}
	for i := range before {
		if math.Abs(float64(before[i]-after[i])) > 1e-5 {
			t.Fatalf("rejected restore changed sh[%d]: %v -> %v", i, before[i], after[i])
		}
	}
	if _, _, ok := it.Probe(1); !ok {
		t.Fatalf("probe table lost after rejected restore")
	}
}

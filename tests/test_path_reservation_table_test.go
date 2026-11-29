package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-a-12"
)

func newTable() *impl.ReserveTable {
	return impl.NewReserveTable(impl.ReserveConfig{MaxCells: 32, MaxUnits: 4, StayTTL: 500})
}

func wantCells(t *testing.T, got, want []impl.Cell) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("cells = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("cells = %v, want %v", got, want)
		}
	}
}

func wantUnits(t *testing.T, got, want []impl.UnitID) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("units = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("units = %v, want %v", got, want)
		}
	}
}

func TestReserveOccupiesPathCells(t *testing.T) {
	tb := newTable()
	path := []impl.Cell{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 2, Y: 0}}
	rid, err := tb.Reserve(10, path, 5, 1000)
	if err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	if rid == 0 {
		t.Fatalf("reservation id is zero")
	}
	for _, cell := range path {
		unit, ok := tb.Owner(cell)
		if !ok || unit != 10 {
			t.Fatalf("Owner(%v) = %v,%v, want 10,true", cell, unit, ok)
		}
	}
	if got, ok := tb.Held(10); !ok || got != rid {
		t.Fatalf("Held(10) = %v,%v, want %v,true", got, ok, rid)
	}
	if tb.Cells() != 3 || tb.Units() != 1 {
		t.Fatalf("cells/units = %d/%d, want 3/1", tb.Cells(), tb.Units())
	}
}

func TestReserveRejectsOccupiedCellWithoutPartial(t *testing.T) {
	tb := newTable()
	if _, err := tb.Reserve(1, []impl.Cell{{X: 0, Y: 0}, {X: 1, Y: 0}}, 5, 1000); err != nil {
		t.Fatalf("first Reserve: %v", err)
	}
	_, err := tb.Reserve(2, []impl.Cell{{X: 5, Y: 5}, {X: 1, Y: 0}, {X: 6, Y: 6}}, 5, 1001)
	if !errors.Is(err, impl.ErrCellOccupied) {
		t.Fatalf("want ErrCellOccupied, got %v", err)
	}
	for _, cell := range []impl.Cell{{X: 5, Y: 5}, {X: 6, Y: 6}} {
		if _, ok := tb.Owner(cell); ok {
			t.Fatalf("cell %v occupied after failed reserve", cell)
		}
	}
	if _, ok := tb.Held(2); ok {
		t.Fatalf("unit 2 has a reservation after failed reserve")
	}
}

func TestReserveRejectsDuplicateCellInPath(t *testing.T) {
	tb := newTable()
	_, err := tb.Reserve(3, []impl.Cell{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 0}}, 5, 1000)
	if !errors.Is(err, impl.ErrDuplicateCell) {
		t.Fatalf("want ErrDuplicateCell, got %v", err)
	}
	if tb.Cells() != 0 {
		t.Fatalf("cells = %d, want 0", tb.Cells())
	}
}

func TestReserveRejectsEmptyPath(t *testing.T) {
	tb := newTable()
	if _, err := tb.Reserve(4, nil, 5, 1000); !errors.Is(err, impl.ErrPathInvalid) {
		t.Fatalf("want ErrPathInvalid, got %v", err)
	}
}

func TestReleaseReturnsFreedCellCount(t *testing.T) {
	tb := newTable()
	path := []impl.Cell{{X: 0, Y: 0}, {X: 0, Y: 1}, {X: 0, Y: 2}}
	rid, err := tb.Reserve(10, path, 5, 1000)
	if err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	if n := tb.Release(rid); n != 3 {
		t.Fatalf("release = %d, want 3", n)
	}
	for _, cell := range path {
		if _, ok := tb.Owner(cell); ok {
			t.Fatalf("cell %v still owned", cell)
		}
	}
	if n := tb.Release(rid); n != 0 {
		t.Fatalf("second release = %d, want 0", n)
	}
	if tb.Units() != 0 || tb.Cells() != 0 {
		t.Fatalf("units/cells = %d/%d, want 0/0", tb.Units(), tb.Cells())
	}
}

func TestReserveSameUnitReplacesPrevious(t *testing.T) {
	tb := newTable()
	oldPath := []impl.Cell{{X: 0, Y: 0}, {X: 1, Y: 0}}
	newPath := []impl.Cell{{X: 4, Y: 4}, {X: 5, Y: 4}}
	rid1, err := tb.Reserve(7, oldPath, 5, 1000)
	if err != nil {
		t.Fatalf("first Reserve: %v", err)
	}
	rid2, err := tb.Reserve(7, newPath, 5, 1001)
	if err != nil {
		t.Fatalf("second Reserve: %v", err)
	}
	if rid2 <= rid1 {
		t.Fatalf("reservation ids = %d then %d, want increasing", rid1, rid2)
	}
	if n := tb.Release(rid1); n != 0 {
		t.Fatalf("release old reservation = %d, want 0", n)
	}
	for _, cell := range oldPath {
		if _, ok := tb.Owner(cell); ok {
			t.Fatalf("old cell %v still owned", cell)
		}
	}
	for _, cell := range newPath {
		if unit, ok := tb.Owner(cell); !ok || unit != 7 {
			t.Fatalf("Owner(%v) = %v,%v, want 7,true", cell, unit, ok)
		}
	}
}

func TestPreemptRequiresStrictlyHigherPriority(t *testing.T) {
	tb := newTable()
	rid, err := tb.Reserve(1, []impl.Cell{{X: 2, Y: 2}, {X: 2, Y: 3}}, 5, 1000)
	if err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	if tb.Preempt(rid, 5) {
		t.Fatalf("preempt by equal priority should fail")
	}
	if !tb.Preempt(rid, 6) {
		t.Fatalf("preempt by higher priority should succeed")
	}
	if _, ok := tb.Owner(impl.Cell{X: 2, Y: 2}); ok {
		t.Fatalf("cell still owned after preempt")
	}
	wantUnits(t, tb.PendingRecalc(), []impl.UnitID{1})
}

func TestConflictReportsBlockedCellsInPathOrder(t *testing.T) {
	tb := newTable()
	if _, err := tb.Reserve(1, []impl.Cell{{X: 3, Y: 3}, {X: 1, Y: 1}}, 1, 1000); err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	got := tb.Conflict([]impl.Cell{{X: 0, Y: 0}, {X: 1, Y: 1}, {X: 2, Y: 2}, {X: 3, Y: 3}})
	wantCells(t, got, []impl.Cell{{X: 1, Y: 1}, {X: 3, Y: 3}})
}

func TestSweepReleasesOnlyExpiredReservations(t *testing.T) {
	tb := newTable()
	rid, err := tb.Reserve(1, []impl.Cell{{X: 0, Y: 0}}, 5, 1000)
	if err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	if n := tb.Sweep(1499); n != 0 {
		t.Fatalf("sweep before deadline = %d, want 0", n)
	}
	if n := tb.Sweep(1500); n != 1 {
		t.Fatalf("sweep at deadline = %d, want 1", n)
	}
	if _, ok := tb.Owner(impl.Cell{X: 0, Y: 0}); ok {
		t.Fatalf("cell still owned after sweep")
	}
	if _, ok := tb.Deadline(rid); ok {
		t.Fatalf("deadline still reported after sweep")
	}
}

func TestAdvanceReleasesPassedCells(t *testing.T) {
	tb := newTable()
	path := []impl.Cell{{X: 0, Y: 0}, {X: 0, Y: 1}, {X: 0, Y: 2}}
	rid, err := tb.Reserve(3, path, 5, 1000)
	if err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	if err := tb.Advance(rid, 1200); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if _, ok := tb.Owner(path[0]); ok {
		t.Fatalf("passed cell still owned")
	}
	if unit, ok := tb.Owner(path[1]); !ok || unit != 3 {
		t.Fatalf("next cell owner = %v,%v, want 3,true", unit, ok)
	}
	if got, ok := tb.Deadline(rid); !ok || got != 1700 {
		t.Fatalf("deadline = %v,%v, want 1700,true", got, ok)
	}
}

func TestAdvancePastEndReturnsErrPathDone(t *testing.T) {
	tb := newTable()
	rid, err := tb.Reserve(5, []impl.Cell{{X: 9, Y: 9}}, 5, 1000)
	if err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	if err := tb.Advance(rid, 1100); !errors.Is(err, impl.ErrPathDone) {
		t.Fatalf("want ErrPathDone, got %v", err)
	}
}

func TestReserveEnforcesCellCapacity(t *testing.T) {
	tb := impl.NewReserveTable(impl.ReserveConfig{MaxCells: 2, MaxUnits: 4, StayTTL: 500})
	_, err := tb.Reserve(1, []impl.Cell{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 2, Y: 0}}, 5, 1000)
	if !errors.Is(err, impl.ErrTableFull) {
		t.Fatalf("want ErrTableFull, got %v", err)
	}
	if tb.Cells() != 0 {
		t.Fatalf("cells = %d, want 0", tb.Cells())
	}
}

func TestReserveEnforcesUnitCapacity(t *testing.T) {
	tb := impl.NewReserveTable(impl.ReserveConfig{MaxCells: 32, MaxUnits: 1, StayTTL: 500})
	if _, err := tb.Reserve(1, []impl.Cell{{X: 0, Y: 0}}, 5, 1000); err != nil {
		t.Fatalf("first Reserve: %v", err)
	}
	if _, err := tb.Reserve(2, []impl.Cell{{X: 1, Y: 1}}, 5, 1000); !errors.Is(err, impl.ErrUnitLimit) {
		t.Fatalf("want ErrUnitLimit, got %v", err)
	}
	if tb.Cells() != 1 || tb.Units() != 1 {
		t.Fatalf("cells/units = %d/%d, want 1/1", tb.Cells(), tb.Units())
	}
}

func TestReservationDeadlineUsesStayTTL(t *testing.T) {
	tb := newTable()
	rid, err := tb.Reserve(6, []impl.Cell{{X: 7, Y: 7}}, 5, 1000)
	if err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	got, ok := tb.Deadline(rid)
	if !ok || got != 1500 {
		t.Fatalf("deadline = %v,%v, want 1500,true", got, ok)
	}
	if _, ok := tb.Deadline(999); ok {
		t.Fatalf("deadline for unknown reservation reported")
	}
}

func TestReservationIDsIncrease(t *testing.T) {
	tb := newTable()
	rid1, err := tb.Reserve(1, []impl.Cell{{X: 0, Y: 0}}, 5, 1000)
	if err != nil {
		t.Fatalf("first Reserve: %v", err)
	}
	rid2, err := tb.Reserve(2, []impl.Cell{{X: 1, Y: 1}}, 5, 1000)
	if err != nil {
		t.Fatalf("second Reserve: %v", err)
	}
	if rid1 == 0 || rid2 == 0 {
		t.Fatalf("reservation ids = %d,%d, want non-zero", rid1, rid2)
	}
	if rid2 <= rid1 {
		t.Fatalf("reservation ids = %d then %d, want increasing", rid1, rid2)
	}
}

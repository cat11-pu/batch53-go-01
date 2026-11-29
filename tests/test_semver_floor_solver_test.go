package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-safety-b-23"
)

func ver(maj, min, pat int) impl.Version {
	return impl.Version{Major: maj, Minor: min, Patch: pat}
}

func TestParseEqualSpec(t *testing.T) {
	c, err := impl.Parse("=1.2.3")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !c.HasMin || !c.HasMax {
		t.Fatalf("equal spec must set both bounds: %+v", c)
	}
	if c.Min != ver(1, 2, 3) || c.Max != ver(1, 2, 3) {
		t.Fatalf("bounds: want 1.2.3 on both sides, got %v..%v", c.Min, c.Max)
	}
	if c.MinExclusive || c.MaxExclusive {
		t.Fatalf("equal spec must be inclusive")
	}
}

func TestParseRangeSpec(t *testing.T) {
	c, err := impl.Parse(">=1.2.0 <2.0.0")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !c.HasMin || c.Min != ver(1, 2, 0) || c.MinExclusive {
		t.Fatalf("min bound wrong: %+v", c)
	}
	if !c.HasMax || c.Max != ver(2, 0, 0) || !c.MaxExclusive {
		t.Fatalf("max bound wrong: %+v", c)
	}
}

func TestParseRejectsShortVersion(t *testing.T) {
	if _, err := impl.Parse("1.2"); !errors.Is(err, impl.ErrBadSpec) {
		t.Fatalf("want ErrBadSpec, got %v", err)
	}
}

func TestParseKeepsFloor(t *testing.T) {
	c, err := impl.Parse(">=1.0.0 floor 1.4.2")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !c.HasFloor {
		t.Fatalf("floor must be recorded")
	}
	if c.Floor != ver(1, 4, 2) {
		t.Fatalf("floor: want 1.4.2, got %v", c.Floor)
	}
}

func TestIntersectTightensBounds(t *testing.T) {
	first, err := impl.Parse("alpha@>=1.0.0 <2.0.0")
	if err != nil {
		t.Fatalf("Parse first: %v", err)
	}
	second, err := impl.Parse("alpha@>=1.4.0 <1.9.0")
	if err != nil {
		t.Fatalf("Parse second: %v", err)
	}
	out, err := impl.Intersect([]impl.VersionConstraint{first, second})
	if err != nil {
		t.Fatalf("Intersect: %v", err)
	}
	if out.Name != "alpha" {
		t.Fatalf("name: want alpha, got %q", out.Name)
	}
	if out.Min != ver(1, 4, 0) || out.MinExclusive {
		t.Fatalf("min: want inclusive 1.4.0, got %v exclusive=%v", out.Min, out.MinExclusive)
	}
	if out.Max != ver(1, 9, 0) || !out.MaxExclusive {
		t.Fatalf("max: want exclusive 1.9.0, got %v exclusive=%v", out.Max, out.MaxExclusive)
	}
}

func TestIntersectRejectsNameMismatch(t *testing.T) {
	first, err := impl.Parse("alpha@>=1.0.0")
	if err != nil {
		t.Fatalf("Parse first: %v", err)
	}
	second, err := impl.Parse("beta@>=1.0.0")
	if err != nil {
		t.Fatalf("Parse second: %v", err)
	}
	if _, err := impl.Intersect([]impl.VersionConstraint{first, second}); !errors.Is(err, impl.ErrNameMismatch) {
		t.Fatalf("want ErrNameMismatch, got %v", err)
	}
}

func TestSolvePicksHighestAboveFloor(t *testing.T) {
	s := impl.NewSolver(impl.SolverConfig{})
	c, err := impl.Parse(">=1.2.0 <1.5.0 floor 1.4.0")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cands := []impl.Version{ver(1, 0, 0), ver(1, 5, 0), ver(1, 4, 0), ver(1, 2, 0)}
	sol, err := s.Solve([]impl.VersionConstraint{c}, cands)
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if sol.Version != ver(1, 4, 0) {
		t.Fatalf("version: want 1.4.0, got %v", sol.Version)
	}
	if sol.Steps != 2 {
		t.Fatalf("steps: want 2 (1.5.0 then 1.4.0), got %d", sol.Steps)
	}
	if sol.FromCache {
		t.Fatalf("fresh solve must not report a cache hit")
	}
}

func TestSolveRejectsBelowFloor(t *testing.T) {
	s := impl.NewSolver(impl.SolverConfig{})
	c, err := impl.Parse(">=1.0.0 floor 2.0.0")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := s.Solve([]impl.VersionConstraint{c}, []impl.Version{ver(1, 9, 0)}); !errors.Is(err, impl.ErrNoCandidate) {
		t.Fatalf("want ErrNoCandidate, got %v", err)
	}
}

func TestSolveRespectsExclusiveMax(t *testing.T) {
	s := impl.NewSolver(impl.SolverConfig{})
	c, err := impl.Parse("<1.5.0")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	sol, err := s.Solve([]impl.VersionConstraint{c}, []impl.Version{ver(1, 5, 0), ver(1, 4, 9)})
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if sol.Version != ver(1, 4, 9) {
		t.Fatalf("version: want 1.4.9, got %v", sol.Version)
	}
}

func TestSolveStopsAtBacktrackBudget(t *testing.T) {
	s := impl.NewSolver(impl.SolverConfig{}, impl.WithBacktrackBudget(1))
	c, err := impl.Parse(">=1.0.0 <2.0.0")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cands := []impl.Version{ver(3, 0, 0), ver(2, 5, 0), ver(1, 9, 0)}
	if _, err := s.Solve([]impl.VersionConstraint{c}, cands); !errors.Is(err, impl.ErrBacktrackBudget) {
		t.Fatalf("want ErrBacktrackBudget, got %v", err)
	}
}

func TestSolveExplainsConflictSet(t *testing.T) {
	s := impl.NewSolver(impl.SolverConfig{})
	floor, err := impl.Parse(">=2.0.0 floor 2.0.0")
	if err != nil {
		t.Fatalf("Parse floor: %v", err)
	}
	ceiling, err := impl.Parse("<1.0.0")
	if err != nil {
		t.Fatalf("Parse ceiling: %v", err)
	}
	_, err = s.Solve([]impl.VersionConstraint{floor, ceiling}, []impl.Version{ver(1, 5, 0)})
	if !errors.Is(err, impl.ErrConflict) {
		t.Fatalf("want ErrConflict, got %v", err)
	}
	set, err := impl.Explain(err)
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if len(set) != 2 {
		t.Fatalf("conflict set: want 2, got %d", len(set))
	}
	if !set[0].HasMax || set[0].HasMin {
		t.Fatalf("first entry must be the ceiling constraint: %+v", set[0])
	}
	if !set[1].HasFloor {
		t.Fatalf("second entry must carry the floor: %+v", set[1])
	}
}

func TestPinAppendsLockEntry(t *testing.T) {
	s := impl.NewSolver(impl.SolverConfig{})
	sol := impl.Solution{Name: "alpha", Version: ver(1, 4, 0)}
	lock, err := s.Pin(sol)
	if err != nil {
		t.Fatalf("Pin: %v", err)
	}
	if len(lock.Entries) != 1 {
		t.Fatalf("entries: want 1, got %d", len(lock.Entries))
	}
	if lock.Entries[0].Name != "alpha" || lock.Entries[0].Version != ver(1, 4, 0) {
		t.Fatalf("entry mismatch: %+v", lock.Entries[0])
	}
	if got := s.Locks(); len(got) != 1 {
		t.Fatalf("solver locks: want 1, got %d", len(got))
	}
}

func TestPinRejectsLockOverflow(t *testing.T) {
	s := impl.NewSolver(impl.SolverConfig{}, impl.WithMaxLockEntries(1))
	if _, err := s.Pin(impl.Solution{Name: "alpha", Version: ver(1, 0, 0)}); err != nil {
		t.Fatalf("first pin: %v", err)
	}
	_, err := s.Pin(impl.Solution{Name: "beta", Version: ver(2, 0, 0)})
	if !errors.Is(err, impl.ErrLockOverflow) {
		t.Fatalf("want ErrLockOverflow, got %v", err)
	}
}

func TestSolverCachesSolution(t *testing.T) {
	s := impl.NewSolver(impl.SolverConfig{})
	c, err := impl.Parse(">=1.0.0 <2.0.0")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cands := []impl.Version{ver(1, 2, 0), ver(1, 8, 0)}
	first, err := s.Solve([]impl.VersionConstraint{c}, cands)
	if err != nil {
		t.Fatalf("first solve: %v", err)
	}
	if first.FromCache || first.Steps == 0 {
		t.Fatalf("first solve must do real work: %+v", first)
	}
	second, err := s.Solve([]impl.VersionConstraint{c}, cands)
	if err != nil {
		t.Fatalf("second solve: %v", err)
	}
	if !second.FromCache {
		t.Fatalf("second solve must reuse the cached result")
	}
	if second.Steps != 0 {
		t.Fatalf("cached solve: want 0 steps, got %d", second.Steps)
	}
	if second.Version != first.Version {
		t.Fatalf("cached version mismatch: %v vs %v", second.Version, first.Version)
	}
	if s.Cached() != 1 {
		t.Fatalf("cached: want 1, got %d", s.Cached())
	}
	if s.Jobs() != 2 {
		t.Fatalf("jobs: want 2, got %d", s.Jobs())
	}
}

func TestSolverSnapshotRestoreCounters(t *testing.T) {
	s := impl.NewSolver(impl.SolverConfig{})
	loose, err := impl.Parse(">=1.0.0")
	if err != nil {
		t.Fatalf("Parse loose: %v", err)
	}
	tight, err := impl.Parse(">=1.1.0")
	if err != nil {
		t.Fatalf("Parse tight: %v", err)
	}
	cands := []impl.Version{ver(1, 1, 0), ver(1, 0, 0)}
	if _, err := s.Solve([]impl.VersionConstraint{loose}, cands); err != nil {
		t.Fatalf("solve loose: %v", err)
	}
	if _, err := s.Solve([]impl.VersionConstraint{tight}, cands); err != nil {
		t.Fatalf("solve tight: %v", err)
	}
	st, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if st.Jobs != 2 || st.Cached != 2 || len(st.Keys) != 2 {
		t.Fatalf("unexpected state: %+v", st)
	}
	s2 := impl.NewSolver(impl.SolverConfig{})
	if err := s2.Restore(st); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if s2.Jobs() != 2 {
		t.Fatalf("jobs after restore: want 2, got %d", s2.Jobs())
	}
	if s2.Cached() != 2 {
		t.Fatalf("cached after restore: want 2, got %d", s2.Cached())
	}
}

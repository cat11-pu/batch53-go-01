package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-27"
)

var guardNow = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

func newGuard(clock func() time.Time) *impl.Guard {
	return impl.NewGuard(impl.Config{
		WarnRatio: 0.8,
		DenyRatio: 0.95,
		Window:    8,
		Now:       clock,
	})
}

func frozenGuard() *impl.Guard {
	return newGuard(func() time.Time { return guardNow })
}

func TestBudgetRegistersCapacity(t *testing.T) {
	g := frozenGuard()
	if err := g.Budget("team-a", 1000); err != nil {
		t.Fatalf("budget: want nil error, got %v", err)
	}
	b, err := g.BudgetOf("team-a")
	if err != nil {
		t.Fatalf("budget of: %v", err)
	}
	if b.Cap != 1000 || b.Used != 0 || b.WarnAt != 800 || b.DenyAt != 950 {
		t.Fatalf("unexpected budget snapshot: %+v", b)
	}
	used, capacity := g.Stats("team-a")
	if used != 0 || capacity != 1000 {
		t.Fatalf("want stats (0,1000), got (%d,%d)", used, capacity)
	}
}

func TestChargeAccumulatesAcrossDirs(t *testing.T) {
	g := frozenGuard()
	if err := g.Budget("team-a", 1000); err != nil {
		t.Fatalf("budget: %v", err)
	}
	if err := g.Charge("team-a", "/data/a", 100); err != nil {
		t.Fatalf("charge a: %v", err)
	}
	if err := g.Charge("team-a", "/data/b", 250); err != nil {
		t.Fatalf("charge b: %v", err)
	}
	if used, _ := g.Stats("team-a"); used != 350 {
		t.Fatalf("want used 350, got %d", used)
	}
}

func TestChargeOnUnknownSubtreeRejected(t *testing.T) {
	g := frozenGuard()
	if err := g.Charge("team-missing", "/data/a", 10); !errors.Is(err, impl.ErrUnknownSubtree) {
		t.Fatalf("want ErrUnknownSubtree, got %v", err)
	}
}

func TestVerdictWarnAtRatio(t *testing.T) {
	g := frozenGuard()
	if err := g.Budget("team-a", 1000); err != nil {
		t.Fatalf("budget: %v", err)
	}
	if err := g.Charge("team-a", "/data/a", 800); err != nil {
		t.Fatalf("charge: %v", err)
	}
	level, err := g.Verdict("team-a")
	if err != nil {
		t.Fatalf("verdict: %v", err)
	}
	if level != impl.LevelWarn {
		t.Fatalf("want LevelWarn, got %v", level)
	}
}

func TestChargeRejectedBeyondDenyThreshold(t *testing.T) {
	g := frozenGuard()
	if err := g.Budget("team-a", 1000); err != nil {
		t.Fatalf("budget: %v", err)
	}
	if err := g.Charge("team-a", "/data/a", 900); err != nil {
		t.Fatalf("charge 900: %v", err)
	}
	if err := g.Charge("team-a", "/data/b", 100); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("want ErrQuotaExhausted, got %v", err)
	}
	if used, _ := g.Stats("team-a"); used != 900 {
		t.Fatalf("rejected charge must not move used, got %d", used)
	}
	level, err := g.Verdict("team-a")
	if err != nil {
		t.Fatalf("verdict: %v", err)
	}
	if level != impl.LevelWarn {
		t.Fatalf("want LevelWarn before deny line, got %v", level)
	}
}

func TestChargeZeroRejected(t *testing.T) {
	g := frozenGuard()
	if err := g.Budget("team-a", 1000); err != nil {
		t.Fatalf("budget: %v", err)
	}
	if err := g.Charge("team-a", "/data/a", 0); !errors.Is(err, impl.ErrInvalidCount) {
		t.Fatalf("want ErrInvalidCount, got %v", err)
	}
}

func TestCalibrateCorrectsDrift(t *testing.T) {
	g := frozenGuard()
	if err := g.Budget("team-a", 1000); err != nil {
		t.Fatalf("budget: %v", err)
	}
	if err := g.Charge("team-a", "/data/a", 500); err != nil {
		t.Fatalf("charge: %v", err)
	}
	if err := g.Calibrate("team-a", 100000, 99600); err != nil {
		t.Fatalf("calibrate: %v", err)
	}
	if used, _ := g.Stats("team-a"); used != 400 {
		t.Fatalf("want used 400 after calibration, got %d", used)
	}
}

func TestBudgetZeroRejected(t *testing.T) {
	g := frozenGuard()
	if err := g.Budget("team-a", 0); !errors.Is(err, impl.ErrInvalidCount) {
		t.Fatalf("want ErrInvalidCount, got %v", err)
	}
}

func TestForecastFromCreationRate(t *testing.T) {
	clock := guardNow
	g := newGuard(func() time.Time { return clock })
	if err := g.Budget("team-a", 1000); err != nil {
		t.Fatalf("budget: %v", err)
	}
	if err := g.Charge("team-a", "/data/a", 100); err != nil {
		t.Fatalf("charge 1: %v", err)
	}
	clock = guardNow.Add(10 * time.Second)
	if err := g.Charge("team-a", "/data/b", 100); err != nil {
		t.Fatalf("charge 2: %v", err)
	}
	clock = guardNow.Add(20 * time.Second)
	if err := g.Charge("team-a", "/data/c", 100); err != nil {
		t.Fatalf("charge 3: %v", err)
	}
	remaining, err := g.Forecast("team-a")
	if err != nil {
		t.Fatalf("forecast: %v", err)
	}
	if remaining < 60*time.Second || remaining > 70*time.Second {
		t.Fatalf("want forecast near 65s, got %v", remaining)
	}
}

func TestForecastWithoutSamples(t *testing.T) {
	g := frozenGuard()
	if err := g.Budget("team-a", 1000); err != nil {
		t.Fatalf("budget: %v", err)
	}
	if _, err := g.Forecast("team-a"); !errors.Is(err, impl.ErrNoSamples) {
		t.Fatalf("want ErrNoSamples, got %v", err)
	}
}

func TestReclaimExpiredTempDir(t *testing.T) {
	clock := guardNow
	g := newGuard(func() time.Time { return clock })
	if err := g.Budget("team-a", 1000); err != nil {
		t.Fatalf("budget: %v", err)
	}
	if err := g.RegisterTemp("team-a", "/tmp/t1", time.Minute); err != nil {
		t.Fatalf("register temp: %v", err)
	}
	if err := g.Charge("team-a", "/tmp/t1", 120); err != nil {
		t.Fatalf("charge: %v", err)
	}
	clock = guardNow.Add(2 * time.Minute)
	n, err := g.Reclaim("team-a", 5)
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if n != 1 {
		t.Fatalf("want 1 reclaimed directory, got %d", n)
	}
	if used, _ := g.Stats("team-a"); used != 0 {
		t.Fatalf("want used 0 after reclaim, got %d", used)
	}
}

func TestReclaimBeforeRetentionDenied(t *testing.T) {
	clock := guardNow
	g := newGuard(func() time.Time { return clock })
	if err := g.Budget("team-a", 1000); err != nil {
		t.Fatalf("budget: %v", err)
	}
	if err := g.RegisterTemp("team-a", "/tmp/t1", 10*time.Minute); err != nil {
		t.Fatalf("register temp: %v", err)
	}
	if err := g.Charge("team-a", "/tmp/t1", 120); err != nil {
		t.Fatalf("charge: %v", err)
	}
	clock = guardNow.Add(time.Minute)
	if _, err := g.Reclaim("team-a", 5); !errors.Is(err, impl.ErrNoProgress) {
		t.Fatalf("want ErrNoProgress, got %v", err)
	}
	if used, _ := g.Stats("team-a"); used != 120 {
		t.Fatalf("want used 120 kept, got %d", used)
	}
}

func TestRegisterTempUnknownSubtreeRejected(t *testing.T) {
	g := frozenGuard()
	if err := g.RegisterTemp("team-missing", "/tmp/t1", time.Minute); !errors.Is(err, impl.ErrUnknownSubtree) {
		t.Fatalf("want ErrUnknownSubtree, got %v", err)
	}
}

func TestDirsSortedAndDeregister(t *testing.T) {
	g := frozenGuard()
	if err := g.Budget("team-a", 1000); err != nil {
		t.Fatalf("budget: %v", err)
	}
	if err := g.RegisterTemp("team-a", "/tmp/b", time.Minute); err != nil {
		t.Fatalf("register b: %v", err)
	}
	if err := g.RegisterTemp("team-a", "/tmp/a", time.Minute); err != nil {
		t.Fatalf("register a: %v", err)
	}
	dirs := g.Dirs("team-a")
	if len(dirs) != 2 || dirs[0] != "/tmp/a" || dirs[1] != "/tmp/b" {
		t.Fatalf("want sorted [a b], got %v", dirs)
	}
	if err := g.DeregisterTemp("team-a", "/tmp/a"); err != nil {
		t.Fatalf("deregister: %v", err)
	}
	dirs = g.Dirs("team-a")
	if len(dirs) != 1 || dirs[0] != "/tmp/b" {
		t.Fatalf("want [b], got %v", dirs)
	}
}

func TestVerdictUnknownSubtreeRejected(t *testing.T) {
	g := frozenGuard()
	if _, err := g.Verdict("team-missing"); !errors.Is(err, impl.ErrUnknownSubtree) {
		t.Fatalf("want ErrUnknownSubtree, got %v", err)
	}
}

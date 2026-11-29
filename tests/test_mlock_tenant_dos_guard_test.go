package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-d-r4"
)

func TestReserveRegistersGrant(t *testing.T) {
	g := impl.NewMlockTenantGuard(impl.LockPolicy{DefaultQuota: 0x10000, MaxRanges: 8})
	grant, err := g.Reserve("t1", "o1", 0x1000, 0x1800)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if grant.ID == "" || grant.Tenant != "t1" || grant.Owner != "o1" {
		t.Fatalf("grant = %+v", grant)
	}
	used, err := g.Usage("t1")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if used != 0x800 {
		t.Fatalf("usage = %d, want %d", used, 0x800)
	}
	grants := g.Grants("t1")
	if len(grants) != 1 || grants[0].ID != grant.ID {
		t.Fatalf("grants = %+v", grants)
	}
	if st := g.Stats(); st.Grants != 1 {
		t.Fatalf("grants count = %d, want 1", st.Grants)
	}
}

func TestReserveRejectsEmptyIdentifiers(t *testing.T) {
	g := impl.NewMlockTenantGuard(impl.LockPolicy{DefaultQuota: 0x10000, MaxRanges: 8})
	if _, err := g.Reserve("", "o1", 0x1000, 0x2000); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty tenant err = %v, want ErrInvalidInput", err)
	}
	if _, err := g.Reserve("t1", "", 0x1000, 0x2000); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty owner err = %v, want ErrInvalidInput", err)
	}
}

func TestReserveRejectsInvalidRange(t *testing.T) {
	g := impl.NewMlockTenantGuard(impl.LockPolicy{DefaultQuota: 0x10000, MaxRanges: 8})
	if _, err := g.Reserve("t1", "o1", 0x2000, 0x2000); !errors.Is(err, impl.ErrInvalidRange) {
		t.Fatalf("equal bounds err = %v, want ErrInvalidRange", err)
	}
	if _, err := g.Reserve("t1", "o1", 0x3000, 0x2000); !errors.Is(err, impl.ErrInvalidRange) {
		t.Fatalf("inverted bounds err = %v, want ErrInvalidRange", err)
	}
}

func TestReserveRejectsOverQuota(t *testing.T) {
	g := impl.NewMlockTenantGuard(impl.LockPolicy{DefaultQuota: 0x1000, MaxRanges: 8})
	if _, err := g.Reserve("t1", "o1", 0, 0x1001); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("err = %v, want ErrQuotaExceeded", err)
	}
	if st := g.Stats(); st.Rejects != 1 {
		t.Fatalf("rejects = %d, want 1", st.Rejects)
	}
	used, err := g.Usage("t1")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if used != 0 {
		t.Fatalf("usage = %d, want 0", used)
	}
}

func TestReserveRejectsRangeLimit(t *testing.T) {
	g := impl.NewMlockTenantGuard(impl.LockPolicy{DefaultQuota: 0x10000, MaxRanges: 2})
	if _, err := g.Reserve("t1", "o1", 0x1000, 0x1100); err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := g.Reserve("t1", "o1", 0x2000, 0x2100); err != nil {
		t.Fatalf("second: %v", err)
	}
	if _, err := g.Reserve("t1", "o1", 0x3000, 0x3100); !errors.Is(err, impl.ErrRangeLimit) {
		t.Fatalf("err = %v, want ErrRangeLimit", err)
	}
	if st := g.Stats(); st.Ranges != 2 {
		t.Fatalf("ranges = %d, want 2", st.Ranges)
	}
}

func TestOverlappingGrantsCountOnce(t *testing.T) {
	g := impl.NewMlockTenantGuard(impl.LockPolicy{DefaultQuota: 0x10000, MaxRanges: 8})
	if _, err := g.Reserve("t1", "o1", 0x1000, 0x2000); err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := g.Reserve("t1", "o2", 0x1800, 0x2800); err != nil {
		t.Fatalf("second: %v", err)
	}
	used, err := g.Usage("t1")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if used != 0x1800 {
		t.Fatalf("usage = %d, want %d", used, 0x1800)
	}
	if got := len(g.Grants("t1")); got != 2 {
		t.Fatalf("grants = %d, want 2", got)
	}
}

func TestMergeReturnsRemainingRanges(t *testing.T) {
	g := impl.NewMlockTenantGuard(impl.LockPolicy{DefaultQuota: 0x10000, MaxRanges: 8})
	if _, err := g.Reserve("t1", "o1", 0x1000, 0x1800); err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := g.Reserve("t1", "o1", 0x1600, 0x2000); err != nil {
		t.Fatalf("second: %v", err)
	}
	if _, err := g.Reserve("t1", "o2", 0x3000, 0x3400); err != nil {
		t.Fatalf("third: %v", err)
	}
	remaining, err := g.Merge("t1")
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if remaining != 2 {
		t.Fatalf("remaining ranges = %d, want 2", remaining)
	}
	used, err := g.Usage("t1")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if used != 0x1400 {
		t.Fatalf("usage = %d, want %d", used, 0x1400)
	}
}

func TestSetQuotaRejectsBelowUsage(t *testing.T) {
	g := impl.NewMlockTenantGuard(impl.LockPolicy{DefaultQuota: 0x2000, MaxRanges: 8})
	if _, err := g.Reserve("t1", "o1", 0x1000, 0x2800); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := g.SetQuota("t1", 0x1000); !errors.Is(err, impl.ErrQuotaBelowUsage) {
		t.Fatalf("err = %v, want ErrQuotaBelowUsage", err)
	}
	if _, err := g.Reserve("t1", "o1", 0x2000, 0x2800); err != nil {
		t.Fatalf("old quota not retained: %v", err)
	}
}

func TestReleaseRemovesGrant(t *testing.T) {
	g := impl.NewMlockTenantGuard(impl.LockPolicy{DefaultQuota: 0x10000, MaxRanges: 8})
	grant, err := g.Reserve("t1", "o1", 0x1000, 0x1800)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := g.Release(grant); err != nil {
		t.Fatalf("release: %v", err)
	}
	used, err := g.Usage("t1")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if used != 0 || len(g.Grants("t1")) != 0 {
		t.Fatalf("usage = %d grants = %d, want 0", used, len(g.Grants("t1")))
	}
	if st := g.Stats(); st.Releases != 1 {
		t.Fatalf("releases = %d, want 1", st.Releases)
	}
	if err := g.Release(grant); !errors.Is(err, impl.ErrUnknownGrant) {
		t.Fatalf("second release err = %v, want ErrUnknownGrant", err)
	}
}

func TestReleaseRejectsUnknownGrant(t *testing.T) {
	g := impl.NewMlockTenantGuard(impl.LockPolicy{DefaultQuota: 0x10000, MaxRanges: 8})
	if err := g.Release(impl.LockGrant{ID: "missing", Tenant: "t1"}); !errors.Is(err, impl.ErrUnknownGrant) {
		t.Fatalf("err = %v, want ErrUnknownGrant", err)
	}
}

func TestOnOwnerExitReclaimsAllTenants(t *testing.T) {
	g := impl.NewMlockTenantGuard(impl.LockPolicy{DefaultQuota: 0x10000, MaxRanges: 16})
	if _, err := g.Reserve("t1", "o1", 0x3000, 0x3400); err != nil {
		t.Fatalf("t1 high: %v", err)
	}
	if _, err := g.Reserve("t2", "o1", 0x2000, 0x2400); err != nil {
		t.Fatalf("t2: %v", err)
	}
	if _, err := g.Reserve("t1", "o1", 0x1000, 0x1400); err != nil {
		t.Fatalf("t1 low: %v", err)
	}
	if _, err := g.Reserve("t1", "o2", 0x5000, 0x5400); err != nil {
		t.Fatalf("other owner: %v", err)
	}
	removed := g.OnOwnerExit("o1")
	if len(removed) != 3 {
		t.Fatalf("removed = %+v, want 3 grants", removed)
	}
	want := []struct {
		tenant string
		start  uintptr
	}{{"t1", 0x1000}, {"t1", 0x3000}, {"t2", 0x2000}}
	for i, w := range want {
		if removed[i].Tenant != w.tenant || removed[i].Start != w.start {
			t.Fatalf("removed[%d] = %+v, want tenant %s start %#x", i, removed[i], w.tenant, w.start)
		}
	}
	if used, _ := g.Usage("t1"); used != 0x400 {
		t.Fatalf("t1 usage = %d, want %d", used, 0x400)
	}
	if used, _ := g.Usage("t2"); used != 0 {
		t.Fatalf("t2 usage = %d, want 0", used)
	}
	if got := len(g.Grants("t1")); got != 1 {
		t.Fatalf("t1 grants = %d, want 1", got)
	}
}

func TestOnOwnerExitUnknownOwner(t *testing.T) {
	g := impl.NewMlockTenantGuard(impl.LockPolicy{DefaultQuota: 0x10000, MaxRanges: 8})
	if _, err := g.Reserve("t1", "o1", 0x1000, 0x1400); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	before := g.Stats()
	removed := g.OnOwnerExit("ghost")
	if len(removed) != 0 {
		t.Fatalf("removed = %+v, want none", removed)
	}
	if g.Stats() != before {
		t.Fatalf("stats changed: %+v vs %+v", g.Stats(), before)
	}
}

func TestStatsTrackAccounting(t *testing.T) {
	g := impl.NewMlockTenantGuard(impl.LockPolicy{DefaultQuota: 0x2000, MaxRanges: 8})
	r1, err := g.Reserve("t1", "o1", 0x1000, 0x2000)
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := g.Reserve("t1", "o1", 0x3000, 0x3800); err != nil {
		t.Fatalf("second: %v", err)
	}
	if err := g.Release(r1); err != nil {
		t.Fatalf("release: %v", err)
	}
	if _, err := g.Reserve("t1", "o1", 0x4000, 0x6000); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("err = %v, want ErrQuotaExceeded", err)
	}
	st := g.Stats()
	if st.Grants != 2 || st.Releases != 1 || st.Rejects != 1 {
		t.Fatalf("stats = %+v, want grants 2 releases 1 rejects 1", st)
	}
	if st.Ranges != 1 || st.Owners != 1 || st.Bytes != 0x800 {
		t.Fatalf("stats = %+v, want ranges 1 owners 1 bytes %#x", st, 0x800)
	}
}

func TestSnapshotRestorePreservesRanges(t *testing.T) {
	cfg := impl.LockPolicy{DefaultQuota: 0x8000, MaxRanges: 8}
	g := impl.NewMlockTenantGuard(cfg)
	if _, err := g.Reserve("t1", "o1", 0x1000, 0x1800); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("snapshot is empty")
	}
	before, err := g.Usage("t1")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	g2 := impl.NewMlockTenantGuard(cfg)
	if err := g2.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	after, err := g2.Usage("t1")
	if err != nil {
		t.Fatalf("restored usage: %v", err)
	}
	if before != after {
		t.Fatalf("usage = %d, want %d", after, before)
	}
	if got := len(g2.Grants("t1")); got != 1 {
		t.Fatalf("grants = %d, want 1", got)
	}
	if _, err := g2.Reserve("t1", "o1", 0x10000, 0x17800); err != nil {
		t.Fatalf("remaining quota unusable: %v", err)
	}
	if _, err := g2.Reserve("t1", "o1", 0x20000, 0x20001); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("err = %v, want ErrQuotaExceeded", err)
	}
}

func TestConcurrentReserveRespectsQuota(t *testing.T) {
	g := impl.NewMlockTenantGuard(impl.LockPolicy{DefaultQuota: 0x4000, MaxRanges: 64})
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	var bad []error
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			start := uintptr(i) * 0x1000
			_, err := g.Reserve("t1", fmt.Sprintf("o%d", i), start, start+0x1000)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
				return
			}
			if !errors.Is(err, impl.ErrQuotaExceeded) {
				bad = append(bad, err)
			}
		}(i)
	}
	wg.Wait()
	if len(bad) != 0 {
		t.Fatalf("unexpected errors: %v", bad)
	}
	if ok != 4 {
		t.Fatalf("successful reservations = %d, want 4", ok)
	}
	used, err := g.Usage("t1")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if used != 0x4000 {
		t.Fatalf("usage = %d, want %#x", used, 0x4000)
	}
}

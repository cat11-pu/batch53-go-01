package task

import (
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-10"
)

func testTable() *impl.Table {
	return impl.NewTable(impl.ReputationLimits{
		MaxEntries:   8,
		HalfLife:     time.Hour,
		InitialScore: 0,
		SuspectBelow: 5,
		BlockedBelow: 10,
	})
}

func addr(s string) netip.Addr {
	return netip.MustParseAddr(s)
}

func TestObserveAccumulatesWeights(t *testing.T) {
	tbl := testTable()
	now := time.Unix(1700000000, 0)
	ip := addr("10.0.0.7")
	ent, err := tbl.Observe(ip, impl.Event{Kind: "auth_fail", Weight: 3}, now)
	if err != nil {
		t.Fatalf("first observe: %v", err)
	}
	if ent.Score != 3 {
		t.Fatalf("score = %d, want 3", ent.Score)
	}
	ent, err = tbl.Observe(ip, impl.Event{Kind: "scan", Weight: 2}, now.Add(time.Second))
	if err != nil {
		t.Fatalf("second observe: %v", err)
	}
	if ent.Score != 5 {
		t.Fatalf("score = %d, want 5", ent.Score)
	}
	if ent.Addr != ip {
		t.Fatalf("entry addr = %v, want %v", ent.Addr, ip)
	}
}

func TestObserveRejectsInvalidAddr(t *testing.T) {
	tbl := testTable()
	now := time.Unix(1700000000, 0)
	if _, err := tbl.Observe(netip.Addr{}, impl.Event{Kind: "probe", Weight: 1}, now); !errors.Is(err, impl.ErrInvalidAddr) {
		t.Fatalf("want ErrInvalidAddr, got %v", err)
	}
	if tbl.Size() != 0 {
		t.Fatalf("size = %d, want 0", tbl.Size())
	}
}

func TestObserveRejectsOutOfRangeWeight(t *testing.T) {
	tbl := testTable()
	now := time.Unix(1700000000, 0)
	if _, err := tbl.Observe(addr("10.0.0.9"), impl.Event{Kind: "burst", Weight: 100000}, now); !errors.Is(err, impl.ErrInvalidEvent) {
		t.Fatalf("want ErrInvalidEvent, got %v", err)
	}
	if _, err := tbl.Observe(addr("10.0.0.9"), impl.Event{Kind: "burst", Weight: -100000}, now); !errors.Is(err, impl.ErrInvalidEvent) {
		t.Fatalf("negative weight: want ErrInvalidEvent, got %v", err)
	}
}

func TestObserveTracksHits(t *testing.T) {
	tbl := testTable()
	now := time.Unix(1700000000, 0)
	ip := addr("10.0.0.11")
	if _, err := tbl.Observe(ip, impl.Event{Kind: "probe", Weight: 1}, now); err != nil {
		t.Fatalf("first observe: %v", err)
	}
	ent, err := tbl.Observe(ip, impl.Event{Kind: "probe", Weight: 2}, now.Add(time.Second))
	if err != nil {
		t.Fatalf("second observe: %v", err)
	}
	if ent.Hits != 2 {
		t.Fatalf("hits = %d, want 2", ent.Hits)
	}
	if ent.Score != 3 {
		t.Fatalf("score = %d, want 3", ent.Score)
	}
}

func TestScoreReturnsDecayedValue(t *testing.T) {
	tbl := testTable()
	now := time.Unix(1700000000, 0)
	ip := addr("10.0.0.12")
	if _, err := tbl.Observe(ip, impl.Event{Kind: "attack", Weight: 8}, now); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if got, ok := tbl.Score(ip, now); !ok || got != 8 {
		t.Fatalf("score at issue time = %d/%v, want 8/true", got, ok)
	}
	if got, ok := tbl.Score(ip, now.Add(2*time.Hour)); !ok || got != 2 {
		t.Fatalf("score at +2h = %d/%v, want 2/true", got, ok)
	}
	if got, ok := tbl.Score(addr("10.0.0.13"), now); ok || got != 0 {
		t.Fatalf("unknown ip score = %d/%v, want 0/false", got, ok)
	}
}

func TestDecayHalvesAndDropsZeroEntries(t *testing.T) {
	tbl := testTable()
	now := time.Unix(1700000000, 0)
	ip := addr("10.0.0.14")
	if _, err := tbl.Observe(ip, impl.Event{Kind: "attack", Weight: 8}, now); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if n := tbl.Decay(now.Add(24 * time.Hour)); n != 1 {
		t.Fatalf("dropped = %d, want 1", n)
	}
	if tbl.Size() != 0 {
		t.Fatalf("size = %d, want 0", tbl.Size())
	}
	if _, ok := tbl.Score(ip, now.Add(24*time.Hour)); ok {
		t.Fatalf("dropped ip still present")
	}
}

func TestScoreIndependentOfDecayCalls(t *testing.T) {
	now := time.Unix(1700000000, 0)
	ip := addr("10.0.0.15")

	withDecay := testTable()
	if _, err := withDecay.Observe(ip, impl.Event{Kind: "attack", Weight: 8}, now); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if n := withDecay.Decay(now.Add(time.Hour)); n != 0 {
		t.Fatalf("dropped = %d, want 0", n)
	}

	withoutDecay := testTable()
	if _, err := withoutDecay.Observe(ip, impl.Event{Kind: "attack", Weight: 8}, now); err != nil {
		t.Fatalf("observe: %v", err)
	}

	a, okA := withDecay.Score(ip, now.Add(2*time.Hour))
	b, okB := withoutDecay.Score(ip, now.Add(2*time.Hour))
	if !okA || !okB || a != b {
		t.Fatalf("score with decay = %d/%v, without = %d/%v, want equal", a, okA, b, okB)
	}
	if a != 2 {
		t.Fatalf("score at +2h = %d, want 2", a)
	}
}

func TestClassifyTiers(t *testing.T) {
	tbl := testTable()
	now := time.Unix(1700000000, 0)
	blocked := addr("10.0.0.20")
	suspect := addr("10.0.0.21")
	neutral := addr("10.0.0.22")
	if _, err := tbl.Observe(blocked, impl.Event{Kind: "attack", Weight: 12}, now); err != nil {
		t.Fatalf("observe blocked: %v", err)
	}
	if _, err := tbl.Observe(suspect, impl.Event{Kind: "scan", Weight: 6}, now); err != nil {
		t.Fatalf("observe suspect: %v", err)
	}
	if _, err := tbl.Observe(neutral, impl.Event{Kind: "probe", Weight: 2}, now); err != nil {
		t.Fatalf("observe neutral: %v", err)
	}
	if got := tbl.Classify(blocked, now); got != impl.TierBlocked {
		t.Fatalf("classify 12 = %v, want blocked", got)
	}
	if got := tbl.Classify(suspect, now); got != impl.TierSuspect {
		t.Fatalf("classify 6 = %v, want suspect", got)
	}
	if got := tbl.Classify(neutral, now); got != impl.TierNeutral {
		t.Fatalf("classify 2 = %v, want neutral", got)
	}
}

func TestWhitelistProtectsFromDecay(t *testing.T) {
	tbl := testTable()
	now := time.Unix(1700000000, 0)
	ip := addr("10.0.0.30")
	if err := tbl.Whitelist(ip); err != nil {
		t.Fatalf("whitelist: %v", err)
	}
	if _, err := tbl.Observe(ip, impl.Event{Kind: "attack", Weight: 8}, now); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if n := tbl.Decay(now.Add(24 * time.Hour)); n != 0 {
		t.Fatalf("dropped = %d, want 0", n)
	}
	if got, ok := tbl.Score(ip, now.Add(24*time.Hour)); !ok || got != 8 {
		t.Fatalf("whitelisted score = %d/%v, want 8/true", got, ok)
	}
	if tbl.Size() != 1 {
		t.Fatalf("size = %d, want 1", tbl.Size())
	}
}

func TestCapacityEvictsLowestScore(t *testing.T) {
	tbl := impl.NewTable(impl.ReputationLimits{
		MaxEntries:   2,
		HalfLife:     time.Hour,
		SuspectBelow: 5,
		BlockedBelow: 10,
	})
	now := time.Unix(1700000000, 0)
	low := addr("10.0.0.40")
	high := addr("10.0.0.41")
	fresh := addr("10.0.0.42")
	if _, err := tbl.Observe(low, impl.Event{Kind: "probe", Weight: 3}, now); err != nil {
		t.Fatalf("observe low: %v", err)
	}
	if _, err := tbl.Observe(high, impl.Event{Kind: "attack", Weight: 8}, now); err != nil {
		t.Fatalf("observe high: %v", err)
	}
	if _, err := tbl.Observe(fresh, impl.Event{Kind: "probe", Weight: 1}, now); err != nil {
		t.Fatalf("observe fresh: %v", err)
	}
	if tbl.Size() != 2 {
		t.Fatalf("size = %d, want 2", tbl.Size())
	}
	if _, ok := tbl.Score(low, now); ok {
		t.Fatalf("lowest score entry was not evicted")
	}
	if got, ok := tbl.Score(high, now); !ok || got != 8 {
		t.Fatalf("high score = %d/%v, want 8/true", got, ok)
	}
	if got, ok := tbl.Score(fresh, now); !ok || got != 1 {
		t.Fatalf("fresh score = %d/%v, want 1/true", got, ok)
	}
}

func TestDropRemovesEntry(t *testing.T) {
	tbl := testTable()
	now := time.Unix(1700000000, 0)
	ip := addr("10.0.0.50")
	if _, err := tbl.Observe(ip, impl.Event{Kind: "probe", Weight: 2}, now); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if !tbl.Drop(ip) {
		t.Fatalf("drop = false, want true")
	}
	if tbl.Size() != 0 {
		t.Fatalf("size = %d, want 0", tbl.Size())
	}
	if tbl.Drop(ip) {
		t.Fatalf("second drop = true, want false")
	}
}

func TestConcurrentObservesAccumulate(t *testing.T) {
	tbl := testTable()
	now := time.Unix(1700000000, 0)
	ip := addr("10.0.0.60")
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = tbl.Observe(ip, impl.Event{Kind: "scan", Weight: 2}, now)
		}()
	}
	wg.Wait()
	got, ok := tbl.Score(ip, now)
	if !ok || got != 128 {
		t.Fatalf("score = %d/%v, want 128/true", got, ok)
	}
	snap, err := tbl.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snap) != 1 || snap[0].Hits != 64 {
		t.Fatalf("snapshot = %+v, want one entry with 64 hits", snap)
	}
}

func TestSnapshotSortedByAddress(t *testing.T) {
	tbl := testTable()
	now := time.Unix(1700000000, 0)
	ten := addr("10.0.0.10")
	two := addr("10.0.0.2")
	if _, err := tbl.Observe(ten, impl.Event{Kind: "probe", Weight: 1}, now); err != nil {
		t.Fatalf("observe ten: %v", err)
	}
	if _, err := tbl.Observe(two, impl.Event{Kind: "probe", Weight: 1}, now); err != nil {
		t.Fatalf("observe two: %v", err)
	}
	snap, err := tbl.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snap) != 2 {
		t.Fatalf("snapshot len = %d, want 2", len(snap))
	}
	if snap[0].Addr != two {
		t.Fatalf("first addr = %v, want %v", snap[0].Addr, two)
	}
	if snap[1].Addr != ten {
		t.Fatalf("second addr = %v, want %v", snap[1].Addr, ten)
	}
}

func TestRestoreRoundTrip(t *testing.T) {
	tbl := testTable()
	now := time.Unix(1700000000, 0)
	a := addr("10.0.0.70")
	b := addr("10.0.0.71")
	if _, err := tbl.Observe(a, impl.Event{Kind: "scan", Weight: 3}, now); err != nil {
		t.Fatalf("observe a: %v", err)
	}
	if _, err := tbl.Observe(b, impl.Event{Kind: "attack", Weight: 7}, now); err != nil {
		t.Fatalf("observe b: %v", err)
	}
	snap, err := tbl.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	other := testTable()
	if err := other.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if other.Size() != 2 {
		t.Fatalf("size = %d, want 2", other.Size())
	}
	for _, want := range []struct {
		ip    netip.Addr
		score int
	}{{a, 3}, {b, 7}} {
		if got, ok := other.Score(want.ip, now); !ok || got != want.score {
			t.Fatalf("score %v = %d/%v, want %d/true", want.ip, got, ok, want.score)
		}
	}
}

func TestRestoreRejectsDuplicateEntry(t *testing.T) {
	tbl := testTable()
	ip := addr("10.0.0.80")
	err := tbl.Restore([]impl.ReputationEntry{
		{Addr: ip, Score: 1},
		{Addr: ip, Score: 2},
	})
	if !errors.Is(err, impl.ErrSnapshotCorrupt) {
		t.Fatalf("want ErrSnapshotCorrupt, got %v", err)
	}
	if tbl.Size() != 0 {
		t.Fatalf("size after failed restore = %d, want 0", tbl.Size())
	}
}

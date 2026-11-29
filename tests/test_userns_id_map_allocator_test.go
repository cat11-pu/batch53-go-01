package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-29"
)

var allocNow = time.Date(2026, 3, 3, 10, 0, 0, 0, time.UTC)

func newAllocator(clock func() time.Time, reserved []impl.IDRange) *impl.Allocator {
	return impl.NewAllocator(impl.Config{
		MinID:        100000,
		MaxID:        1000000,
		HostReserved: reserved,
		PerOwnerMax:  300000,
		ReserveTTL:   30 * time.Minute,
		Now:          clock,
	})
}

func frozenAllocator(reserved []impl.IDRange) *impl.Allocator {
	return newAllocator(func() time.Time { return allocNow }, reserved)
}

func TestReserveLowestAlignedGap(t *testing.T) {
	a := frozenAllocator(nil)
	m, err := a.Reserve("alice", 4096)
	if err != nil {
		t.Fatalf("reserve: want nil error, got %v", err)
	}
	if m.HostID != 100000 || m.Length != 4096 || m.ContainerID != 0 {
		t.Fatalf("want 0:100000:4096, got %+v", m)
	}
}

func TestReserveSkipsCommittedRange(t *testing.T) {
	a := frozenAllocator(nil)
	first, err := a.Reserve("alice", 4096)
	if err != nil {
		t.Fatalf("reserve first: %v", err)
	}
	if err := a.Map("alice", first); err != nil {
		t.Fatalf("map first: %v", err)
	}
	second, err := a.Reserve("alice", 4096)
	if err != nil {
		t.Fatalf("reserve second: %v", err)
	}
	if second.HostID != 104096 {
		t.Fatalf("want next aligned start 104096, got %d", second.HostID)
	}
}

func TestReserveRejectsLengthOne(t *testing.T) {
	a := frozenAllocator(nil)
	if _, err := a.Reserve("alice", 1); !errors.Is(err, impl.ErrInvalidLength) {
		t.Fatalf("want ErrInvalidLength, got %v", err)
	}
}

func TestReserveSkipsHostReservedRange(t *testing.T) {
	a := frozenAllocator([]impl.IDRange{{Start: 104096, Length: 4096}})
	first, err := a.Reserve("alice", 4096)
	if err != nil {
		t.Fatalf("reserve first: %v", err)
	}
	if first.HostID != 100000 {
		t.Fatalf("want first start 100000, got %d", first.HostID)
	}
	if err := a.Map("alice", first); err != nil {
		t.Fatalf("map first: %v", err)
	}
	second, err := a.Reserve("alice", 4096)
	if err != nil {
		t.Fatalf("reserve second: %v", err)
	}
	if second.HostID != 108192 {
		t.Fatalf("want start 108192 after skipping reserved range, got %d", second.HostID)
	}
}

func TestCheckRejectsReservedRange(t *testing.T) {
	a := frozenAllocator([]impl.IDRange{{Start: 104096, Length: 4096}})
	if err := a.Check(impl.IdMap{HostID: 104096, Length: 4096}); !errors.Is(err, impl.ErrReservedRange) {
		t.Fatalf("want ErrReservedRange, got %v", err)
	}
}

func TestMapWithoutReservationRejected(t *testing.T) {
	a := frozenAllocator(nil)
	if err := a.Map("alice", impl.IdMap{HostID: 300000, Length: 4096}); !errors.Is(err, impl.ErrNoReservation) {
		t.Fatalf("want ErrNoReservation, got %v", err)
	}
}

func TestMapExpiredReservationRejected(t *testing.T) {
	clock := allocNow
	a := newAllocator(func() time.Time { return clock }, nil)
	m, err := a.Reserve("alice", 4096)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	clock = allocNow.Add(31 * time.Minute)
	if err := a.Map("alice", m); !errors.Is(err, impl.ErrReservationExpired) {
		t.Fatalf("want ErrReservationExpired, got %v", err)
	}
}

func TestCheckRejectsOverlapWithCommitted(t *testing.T) {
	a := frozenAllocator(nil)
	first, err := a.Reserve("alice", 4096)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := a.Map("alice", first); err != nil {
		t.Fatalf("map: %v", err)
	}
	if err := a.Check(impl.IdMap{HostID: 100000, Length: 8192}); !errors.Is(err, impl.ErrOverlap) {
		t.Fatalf("want ErrOverlap, got %v", err)
	}
}

func TestMapRejectsLengthOne(t *testing.T) {
	a := frozenAllocator(nil)
	if err := a.Map("alice", impl.IdMap{HostID: 300000, Length: 1}); !errors.Is(err, impl.ErrInvalidLength) {
		t.Fatalf("want ErrInvalidLength, got %v", err)
	}
}

func TestOverlapsListsCommittedMaps(t *testing.T) {
	a := frozenAllocator(nil)
	first, err := a.Reserve("alice", 4096)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := a.Map("alice", first); err != nil {
		t.Fatalf("map: %v", err)
	}
	hits, err := a.Overlaps(impl.IdMap{HostID: 100000, Length: 8192})
	if err != nil {
		t.Fatalf("overlaps: %v", err)
	}
	if len(hits) != 1 || hits[0].HostID != 100000 || hits[0].Length != 4096 {
		t.Fatalf("want single hit 100000+4096, got %+v", hits)
	}
}

func TestUsedSumsCommittedLengths(t *testing.T) {
	a := frozenAllocator(nil)
	first, err := a.Reserve("alice", 4096)
	if err != nil {
		t.Fatalf("reserve first: %v", err)
	}
	if err := a.Map("alice", first); err != nil {
		t.Fatalf("map first: %v", err)
	}
	second, err := a.Reserve("alice", 4096)
	if err != nil {
		t.Fatalf("reserve second: %v", err)
	}
	if err := a.Map("alice", second); err != nil {
		t.Fatalf("map second: %v", err)
	}
	if used := a.Used("alice"); used != 8192 {
		t.Fatalf("want used 8192, got %d", used)
	}
}

func TestExplainFormatsSubuidLine(t *testing.T) {
	a := frozenAllocator(nil)
	got := a.Explain(impl.IdMap{ContainerID: 0, HostID: 100000, Length: 4096})
	if got != "0:100000:4096" {
		t.Fatalf("want 0:100000:4096, got %q", got)
	}
}

func TestReleaseDropsUsage(t *testing.T) {
	a := frozenAllocator(nil)
	m, err := a.Reserve("alice", 4096)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := a.Map("alice", m); err != nil {
		t.Fatalf("map: %v", err)
	}
	if err := a.Release(m); err != nil {
		t.Fatalf("release: want nil error, got %v", err)
	}
	if used := a.Used("alice"); used != 0 {
		t.Fatalf("want used 0 after release, got %d", used)
	}
	if err := a.Release(m); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestExpireDropsStaleReservations(t *testing.T) {
	clock := allocNow
	a := newAllocator(func() time.Time { return clock }, nil)
	m, err := a.Reserve("alice", 4096)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	clock = allocNow.Add(31 * time.Minute)
	dropped := a.Expire(clock)
	if len(dropped) != 1 || dropped[0].HostID != m.HostID {
		t.Fatalf("want reservation %+v dropped, got %+v", m, dropped)
	}
	if err := a.Map("alice", m); !errors.Is(err, impl.ErrNoReservation) {
		t.Fatalf("want ErrNoReservation after expire, got %v", err)
	}
}

func TestOwnerLimitRejected(t *testing.T) {
	a := impl.NewAllocator(impl.Config{
		MinID:       100000,
		MaxID:       1000000,
		PerOwnerMax: 6000,
		ReserveTTL:  30 * time.Minute,
		Now:         func() time.Time { return allocNow },
	})
	first, err := a.Reserve("alice", 4096)
	if err != nil {
		t.Fatalf("reserve first: %v", err)
	}
	if err := a.Map("alice", first); err != nil {
		t.Fatalf("map first: %v", err)
	}
	if _, err := a.Reserve("alice", 4096); !errors.Is(err, impl.ErrOwnerLimit) {
		t.Fatalf("want ErrOwnerLimit, got %v", err)
	}
}

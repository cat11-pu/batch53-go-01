package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-03"
)

var epoch = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

func budget(credit, minRetransmits, maxConns int, base, max time.Duration) *impl.RetransmitBudget {
	return impl.NewRetransmitBudget(impl.RetransmitLimits{
		Credit:         credit,
		BaseRTO:        base,
		MaxRTO:         max,
		MinRetransmits: minRetransmits,
		MaxConns:       maxConns,
	})
}

func TestOnSegmentRejectsInvalidLimits(t *testing.T) {
	b := impl.NewRetransmitBudget(impl.RetransmitLimits{})
	err := b.OnSegment("c1", 1, epoch)
	if !errors.Is(err, impl.ErrBadLimits) {
		t.Fatalf("want ErrBadLimits, got %v", err)
	}
}

func TestOnSegmentConsumesCredit(t *testing.T) {
	b := budget(5, 3, 8, 100*time.Millisecond, time.Second)
	if err := b.OnSegment("c1", 10, epoch); err != nil {
		t.Fatalf("first segment: %v", err)
	}
	got, ok := b.Conn("c1")
	if !ok {
		t.Fatal("connection must be tracked after OnSegment")
	}
	if got.Credits != 4 || got.Outstanding != 1 {
		t.Fatalf("want credits=4 outstanding=1, got %+v", got)
	}
	if err := b.OnSegment("c1", 10, epoch.Add(time.Millisecond)); !errors.Is(err, impl.ErrDuplicateSeq) {
		t.Fatalf("want ErrDuplicateSeq, got %v", err)
	}
	got, _ = b.Conn("c1")
	if got.Credits != 4 || got.Outstanding != 1 {
		t.Fatalf("duplicate segment must not charge again, got %+v", got)
	}
}

func TestOnSegmentStopsAtZeroCredit(t *testing.T) {
	b := budget(2, 3, 8, 100*time.Millisecond, time.Second)
	if err := b.OnSegment("c1", 1, epoch); err != nil {
		t.Fatalf("segment 1: %v", err)
	}
	if err := b.OnSegment("c1", 2, epoch); err != nil {
		t.Fatalf("segment 2: %v", err)
	}
	if err := b.OnSegment("c1", 3, epoch); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("want ErrBudgetExhausted, got %v", err)
	}
	got, _ := b.Conn("c1")
	if got.Credits != 0 || got.Outstanding != 2 {
		t.Fatalf("want credits=0 outstanding=2, got %+v", got)
	}
}

func TestOnAckReleasesOneSegment(t *testing.T) {
	b := budget(5, 3, 8, 100*time.Millisecond, time.Second)
	if err := b.OnSegment("c1", 10, epoch); err != nil {
		t.Fatalf("segment: %v", err)
	}
	rel, err := b.OnAck("c1", 10, epoch.Add(10*time.Millisecond))
	if err != nil {
		t.Fatalf("ack: %v", err)
	}
	if rel.Segments != 1 || rel.Credits != 1 || rel.Outstanding != 0 {
		t.Fatalf("want one segment released, got %+v", rel)
	}
	got, _ := b.Conn("c1")
	if got.Credits != 5 || got.Outstanding != 0 {
		t.Fatalf("want credits restored to 5, got %+v", got)
	}
}

func TestOnAckDuplicateIsIdempotent(t *testing.T) {
	b := budget(5, 3, 8, 100*time.Millisecond, time.Second)
	if err := b.OnSegment("c1", 10, epoch); err != nil {
		t.Fatalf("segment: %v", err)
	}
	if _, err := b.OnAck("c1", 10, epoch.Add(time.Millisecond)); err != nil {
		t.Fatalf("first ack: %v", err)
	}
	rel, err := b.OnAck("c1", 10, epoch.Add(2*time.Millisecond))
	if err != nil {
		t.Fatalf("second ack: %v", err)
	}
	if rel.Segments != 0 || rel.Credits != 0 {
		t.Fatalf("duplicate ack must release nothing, got %+v", rel)
	}
	got, _ := b.Conn("c1")
	if got.Credits != 5 {
		t.Fatalf("want credits 5, got %+v", got)
	}
}

func TestOnAckUnknownConnection(t *testing.T) {
	b := budget(5, 3, 8, 100*time.Millisecond, time.Second)
	_, err := b.OnAck("ghost", 1, epoch)
	if !errors.Is(err, impl.ErrNoConn) {
		t.Fatalf("want ErrNoConn, got %v", err)
	}
}

func TestOnTimeoutBacksOff(t *testing.T) {
	b := budget(10, 5, 8, 100*time.Millisecond, time.Second)
	if err := b.OnSegment("c1", 1, epoch); err != nil {
		t.Fatalf("segment: %v", err)
	}
	first, err := b.OnTimeout("c1", epoch.Add(100*time.Millisecond))
	if err != nil {
		t.Fatalf("first timeout: %v", err)
	}
	if first.Attempts != 1 || first.RTO != 100*time.Millisecond {
		t.Fatalf("want attempt 1 rto 100ms, got %+v", first)
	}
	second, err := b.OnTimeout("c1", epoch.Add(200*time.Millisecond))
	if err != nil {
		t.Fatalf("second timeout: %v", err)
	}
	if second.Attempts != 2 || second.RTO != 200*time.Millisecond {
		t.Fatalf("want attempt 2 rto 200ms, got %+v", second)
	}
	if second.Credits != 7 {
		t.Fatalf("want two timeout charges, got %+v", second)
	}
}

func TestOnTimeoutCapsRTO(t *testing.T) {
	b := budget(10, 9, 8, 100*time.Millisecond, 300*time.Millisecond)
	if err := b.OnSegment("c1", 1, epoch); err != nil {
		t.Fatalf("segment: %v", err)
	}
	want := []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 300 * time.Millisecond, 300 * time.Millisecond}
	for i, w := range want {
		got, err := b.OnTimeout("c1", epoch.Add(time.Duration(i+1)*time.Second))
		if err != nil {
			t.Fatalf("timeout %d: %v", i+1, err)
		}
		if got.RTO != w {
			t.Fatalf("timeout %d: want rto %v, got %v", i+1, w, got.RTO)
		}
	}
}

func TestOnTimeoutFailsConnection(t *testing.T) {
	b := budget(4, 3, 8, 100*time.Millisecond, time.Second)
	if err := b.OnSegment("c1", 1, epoch); err != nil {
		t.Fatalf("segment 1: %v", err)
	}
	if err := b.OnSegment("c1", 2, epoch); err != nil {
		t.Fatalf("segment 2: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := b.OnTimeout("c1", epoch.Add(time.Duration(i+1)*time.Second)); err != nil {
			t.Fatalf("timeout %d: %v", i+1, err)
		}
	}
	last, err := b.OnTimeout("c1", epoch.Add(3*time.Second))
	if !errors.Is(err, impl.ErrConnFailed) {
		t.Fatalf("want ErrConnFailed, got %v", err)
	}
	if !last.Exhausted || last.Attempts != 3 {
		t.Fatalf("want exhausted attempt 3, got %+v", last)
	}
	if b.Len() != 0 {
		t.Fatalf("failed connection must leave the table, len=%d", b.Len())
	}
}

func TestOnCongestionHalvesCredit(t *testing.T) {
	b := budget(8, 3, 8, 100*time.Millisecond, time.Second)
	for seq := uint32(1); seq <= 4; seq++ {
		if err := b.OnSegment("c1", seq, epoch); err != nil {
			t.Fatalf("segment %d: %v", seq, err)
		}
	}
	if got := b.OnCongestion("c1", impl.Signal{Kind: "loss", Level: 1}); got != 2 {
		t.Fatalf("want 2 credits after loss, got %d", got)
	}
}

func TestRemoveAndLen(t *testing.T) {
	b := budget(5, 3, 8, 100*time.Millisecond, time.Second)
	if err := b.OnSegment("c1", 1, epoch); err != nil {
		t.Fatalf("c1: %v", err)
	}
	if err := b.OnSegment("c2", 1, epoch); err != nil {
		t.Fatalf("c2: %v", err)
	}
	if !b.Remove("c1") {
		t.Fatal("remove must report true for a tracked connection")
	}
	if b.Remove("c1") {
		t.Fatal("second remove must report false")
	}
	if b.Len() != 1 {
		t.Fatalf("want len 1, got %d", b.Len())
	}
}

func TestCapacityEvictsIdleConnection(t *testing.T) {
	b := budget(5, 3, 2, 100*time.Millisecond, time.Second)
	if err := b.OnSegment("a", 1, epoch); err != nil {
		t.Fatalf("a: %v", err)
	}
	if err := b.OnSegment("b", 1, epoch.Add(time.Second)); err != nil {
		t.Fatalf("b: %v", err)
	}
	if err := b.OnSegment("c", 1, epoch.Add(2*time.Second)); err != nil {
		t.Fatalf("c: %v", err)
	}
	if _, ok := b.Conn("a"); ok {
		t.Fatal("least recently active connection must be evicted")
	}
	if _, ok := b.Conn("c"); !ok {
		t.Fatal("new connection must be tracked")
	}
	if b.Len() != 2 {
		t.Fatalf("want len 2, got %d", b.Len())
	}
}

func TestSnapshotOrdersConnections(t *testing.T) {
	b := budget(5, 3, 8, 100*time.Millisecond, time.Second)
	if err := b.OnSegment("zz", 1, epoch); err != nil {
		t.Fatalf("zz: %v", err)
	}
	if err := b.OnSegment("aa", 1, epoch); err != nil {
		t.Fatalf("aa: %v", err)
	}
	snap, err := b.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snap) != 2 || snap[0].Conn != "aa" || snap[1].Conn != "zz" {
		t.Fatalf("want aa then zz, got %+v", snap)
	}
	if snap[0].Credits != 4 || snap[0].Outstanding != 1 {
		t.Fatalf("unexpected snapshot entry %+v", snap[0])
	}
}

func TestRestoreReplacesTable(t *testing.T) {
	b := budget(5, 3, 8, 100*time.Millisecond, time.Second)
	if err := b.Restore([]impl.ConnBudget{{Conn: "x", Credits: 3, Outstanding: 1, Attempts: 2}}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	got, ok := b.Conn("x")
	if !ok || got.Credits != 3 || got.Outstanding != 1 {
		t.Fatalf("restore did not take effect: %+v ok=%v", got, ok)
	}
	bad := []impl.ConnBudget{
		{Conn: "x", Credits: 1},
		{Conn: "x", Credits: 2},
	}
	if err := b.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("want ErrBadSnapshot, got %v", err)
	}
	if b.Len() != 1 {
		t.Fatalf("failed restore must keep previous table, len=%d", b.Len())
	}
}

func TestConcurrentSegmentsAreAtomic(t *testing.T) {
	b := budget(64, 3, 8, 100*time.Millisecond, time.Second)
	var wg sync.WaitGroup
	errs := make([]error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = b.OnSegment("c1", uint32(i+1), epoch.Add(time.Duration(i)*time.Millisecond))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("segment %d: %v", i, err)
		}
	}
	got, ok := b.Conn("c1")
	if !ok {
		t.Fatal("connection missing after concurrent segments")
	}
	if got.Outstanding != 20 || got.Credits != 44 {
		t.Fatalf("want outstanding=20 credits=44, got %+v", got)
	}
}

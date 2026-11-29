package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-r1"
)

var baseTime = time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)

func newGuard() *impl.ResetBudgetGuard {
	return impl.NewResetBudgetGuard(impl.GuardConfig{
		MaxStreamsPerConn: 4,
		ResetBudget:       3,
		Window:            time.Second,
		MaxConns:          8,
		IdleTimeout:       30 * time.Second,
	})
}

func TestOpenStreamReturnsBoundTicket(t *testing.T) {
	g := newGuard()
	g.Tick(baseTime)
	ticket, err := g.OpenStream("conn-a", 1, "10.1.0.7")
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	if ticket.ConnID != "conn-a" || ticket.StreamID != 1 || ticket.Peer != "10.1.0.7" {
		t.Fatalf("ticket not bound to request: %+v", ticket)
	}
	if !ticket.OpenedAt.Equal(baseTime) {
		t.Fatalf("opened at %v, want %v", ticket.OpenedAt, baseTime)
	}
	if got := g.ActiveStreams("conn-a"); got != 1 {
		t.Fatalf("active streams = %d, want 1", got)
	}
	if !g.IsOpen("conn-a", 1) {
		t.Fatalf("stream 1 should be open")
	}
}

func TestOpenStreamRejectsInvalidInput(t *testing.T) {
	g := newGuard()
	g.Tick(baseTime)
	if _, err := g.OpenStream("", 1, "10.1.0.7"); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty connID: want ErrInvalidInput, got %v", err)
	}
	if _, err := g.OpenStream("conn-a", 2, ""); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty peer: want ErrInvalidInput, got %v", err)
	}
	if got := g.Stats().ActiveStreams; got != 0 {
		t.Fatalf("active streams = %d, want 0", got)
	}
	if got := g.Conns(); len(got) != 0 {
		t.Fatalf("conns = %v, want none", got)
	}
}

func TestOpenStreamEnforcesStreamLimit(t *testing.T) {
	g := impl.NewResetBudgetGuard(impl.GuardConfig{
		MaxStreamsPerConn: 2,
		ResetBudget:       5,
		Window:            time.Second,
		MaxConns:          4,
		IdleTimeout:       time.Minute,
	})
	g.Tick(baseTime)
	for i := uint32(1); i <= 2; i++ {
		if _, err := g.OpenStream("conn-a", i, "10.1.0.7"); err != nil {
			t.Fatalf("open stream %d: %v", i, err)
		}
	}
	if _, err := g.OpenStream("conn-a", 3, "10.1.0.7"); !errors.Is(err, impl.ErrStreamLimit) {
		t.Fatalf("third stream: want ErrStreamLimit, got %v", err)
	}
	if got := g.ActiveStreams("conn-a"); got != 2 {
		t.Fatalf("active streams = %d, want 2", got)
	}
	if got := g.Stats().RejectedStreams; got != 1 {
		t.Fatalf("rejected streams = %d, want 1", got)
	}
	if g.IsOpen("conn-a", 3) {
		t.Fatalf("rejected stream 3 must not be open")
	}
}

func TestOpenStreamRejectsDuplicateStreamID(t *testing.T) {
	g := newGuard()
	g.Tick(baseTime)
	if _, err := g.OpenStream("conn-a", 1, "10.1.0.7"); err != nil {
		t.Fatalf("first open: %v", err)
	}
	if _, err := g.OpenStream("conn-a", 1, "10.1.0.7"); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("duplicate stream id: want ErrInvalidInput, got %v", err)
	}
	if got := g.ActiveStreams("conn-a"); got != 1 {
		t.Fatalf("active streams = %d, want 1", got)
	}
}

func TestCloseStreamReportsTicketState(t *testing.T) {
	g := newGuard()
	g.Tick(baseTime)
	ticket, err := g.OpenStream("conn-a", 1, "10.1.0.7")
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	if err := g.CloseStream(impl.StreamTicket{ConnID: "conn-a", StreamID: 9, Peer: "10.1.0.7"}); !errors.Is(err, impl.ErrTicketUnknown) {
		t.Fatalf("unknown ticket: want ErrTicketUnknown, got %v", err)
	}
	if err := g.CloseStream(ticket); err != nil {
		t.Fatalf("close open stream: %v", err)
	}
	if err := g.CloseStream(ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("second close: want ErrTicketClosed, got %v", err)
	}
	if got := g.ActiveStreams("conn-a"); got != 0 {
		t.Fatalf("active streams = %d, want 0", got)
	}
}

func TestResetStreamRejectsUnknownConn(t *testing.T) {
	g := newGuard()
	g.Tick(baseTime)
	if err := g.ResetStream("ghost", 1); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("unknown conn: want ErrConnNotFound, got %v", err)
	}
	if got := g.Stats().ResetsTotal; got != 0 {
		t.Fatalf("resets total = %d, want 0", got)
	}
}

func TestResetStreamExhaustsBudgetAndEvicts(t *testing.T) {
	g := impl.NewResetBudgetGuard(impl.GuardConfig{
		MaxStreamsPerConn: 4,
		ResetBudget:       2,
		Window:            time.Second,
		MaxConns:          4,
		IdleTimeout:       time.Minute,
	})
	g.Tick(baseTime)
	for i := uint32(1); i <= 3; i++ {
		if _, err := g.OpenStream("conn-a", i, "10.1.0.7"); err != nil {
			t.Fatalf("open stream %d: %v", i, err)
		}
	}
	if err := g.ResetStream("conn-a", 1); err != nil {
		t.Fatalf("reset 1: %v", err)
	}
	if err := g.ResetStream("conn-a", 2); err != nil {
		t.Fatalf("reset 2: %v", err)
	}
	if err := g.ResetStream("conn-a", 3); !errors.Is(err, impl.ErrResetBudget) {
		t.Fatalf("reset beyond budget: want ErrResetBudget, got %v", err)
	}
	if got := g.ResetCount("conn-a"); got != 2 {
		t.Fatalf("reset count = %d, want 2", got)
	}
	if got := g.Stats().ResetsTotal; got != 2 {
		t.Fatalf("resets total = %d, want 2", got)
	}
	if g.ActiveStreams("conn-a") != 1 {
		t.Fatalf("rejected reset must not close stream 3")
	}
	evictions := g.Tick(baseTime.Add(10 * time.Millisecond))
	if len(evictions) != 1 {
		t.Fatalf("evictions = %d, want 1", len(evictions))
	}
	if evictions[0].ConnID != "conn-a" || evictions[0].Reason != "reset-budget" || evictions[0].ActiveStreams != 1 {
		t.Fatalf("unexpected eviction: %+v", evictions[0])
	}
	if got := g.ActiveStreams("conn-a"); got != 0 {
		t.Fatalf("active streams after eviction = %d, want 0", got)
	}
	if got := g.Stats().Evictions; got != 1 {
		t.Fatalf("evictions stat = %d, want 1", got)
	}
}

func TestResetStreamClosesStreamAndCounts(t *testing.T) {
	g := newGuard()
	g.Tick(baseTime)
	for i := uint32(1); i <= 2; i++ {
		if _, err := g.OpenStream("conn-a", i, "10.1.0.7"); err != nil {
			t.Fatalf("open stream %d: %v", i, err)
		}
	}
	if err := g.ResetStream("conn-a", 1); err != nil {
		t.Fatalf("reset stream 1: %v", err)
	}
	if g.IsOpen("conn-a", 1) {
		t.Fatalf("reset stream 1 must be closed")
	}
	if !g.IsOpen("conn-a", 2) {
		t.Fatalf("stream 2 must stay open")
	}
	if got := g.ActiveStreams("conn-a"); got != 1 {
		t.Fatalf("active streams = %d, want 1", got)
	}
	if got := g.ResetCount("conn-a"); got != 1 {
		t.Fatalf("reset count = %d, want 1", got)
	}
	if got := g.Stats().ResetsTotal; got != 1 {
		t.Fatalf("resets total = %d, want 1", got)
	}
}

func TestTickEvictsIdleConn(t *testing.T) {
	g := newGuard()
	g.Tick(baseTime)
	if _, err := g.OpenStream("conn-a", 1, "10.1.0.7"); err != nil {
		t.Fatalf("open stream: %v", err)
	}
	if got := g.Tick(baseTime.Add(30 * time.Second)); len(got) != 0 {
		t.Fatalf("exactly on idle timeout must be kept, got %+v", got)
	}
	evictions := g.Tick(baseTime.Add(31 * time.Second))
	if len(evictions) != 1 || evictions[0].Reason != "idle" || evictions[0].ConnID != "conn-a" {
		t.Fatalf("unexpected evictions: %+v", evictions)
	}
	if got := g.ActiveStreams("conn-a"); got != 0 {
		t.Fatalf("active streams = %d, want 0", got)
	}
}

func TestTickSortsEvictionsByConnID(t *testing.T) {
	g := impl.NewResetBudgetGuard(impl.GuardConfig{
		MaxStreamsPerConn: 2,
		ResetBudget:       1,
		Window:            time.Second,
		MaxConns:          8,
		IdleTimeout:       time.Minute,
	})
	g.Tick(baseTime)
	for _, connID := range []string{"conn-b", "conn-a"} {
		for i := uint32(1); i <= 2; i++ {
			if _, err := g.OpenStream(connID, i, "10.1.0.7"); err != nil {
				t.Fatalf("open %s/%d: %v", connID, i, err)
			}
		}
		if err := g.ResetStream(connID, 1); err != nil {
			t.Fatalf("reset %s: %v", connID, err)
		}
		if err := g.ResetStream(connID, 2); !errors.Is(err, impl.ErrResetBudget) {
			t.Fatalf("reset %s beyond budget: want ErrResetBudget, got %v", connID, err)
		}
	}
	evictions := g.Tick(baseTime.Add(10 * time.Millisecond))
	if len(evictions) != 2 {
		t.Fatalf("evictions = %d, want 2", len(evictions))
	}
	if evictions[0].ConnID != "conn-a" || evictions[1].ConnID != "conn-b" {
		t.Fatalf("evictions not sorted: %+v", evictions)
	}
	if evictions[0].ActiveStreams != 1 || evictions[1].ActiveStreams != 1 {
		t.Fatalf("active stream snapshot wrong: %+v", evictions)
	}
}

func TestSnapshotRestoreKeepsResetBudget(t *testing.T) {
	g := newGuard()
	g.Tick(baseTime)
	for i := uint32(1); i <= 2; i++ {
		if _, err := g.OpenStream("conn-a", i, "10.1.0.7"); err != nil {
			t.Fatalf("open stream %d: %v", i, err)
		}
	}
	for i := uint32(1); i <= 2; i++ {
		if err := g.ResetStream("conn-a", i); err != nil {
			t.Fatalf("reset stream %d: %v", i, err)
		}
	}
	data, err := g.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("snapshot: len=%d err=%v", len(data), err)
	}
	restored := impl.NewResetBudgetGuard(impl.GuardConfig{
		MaxStreamsPerConn: 4,
		ResetBudget:       3,
		Window:            time.Second,
		MaxConns:          8,
		IdleTimeout:       30 * time.Second,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := restored.ResetCount("conn-a"); got != 2 {
		t.Fatalf("reset count after restore = %d, want 2", got)
	}
	if got := restored.Conns(); len(got) != 1 || got[0] != "conn-a" {
		t.Fatalf("conns after restore = %v", got)
	}
	if _, err := restored.OpenStream("conn-a", 3, "10.1.0.7"); err != nil {
		t.Fatalf("open after restore: %v", err)
	}
	if err := restored.ResetStream("conn-a", 3); err != nil {
		t.Fatalf("reset within remaining budget: %v", err)
	}
	if got := restored.Stats().ResetsTotal; got != 3 {
		t.Fatalf("resets total after restore = %d, want 3", got)
	}
}

func TestStatsAggregatesConnectionsAndStreams(t *testing.T) {
	g := newGuard()
	g.Tick(baseTime)
	for i := uint32(1); i <= 2; i++ {
		if _, err := g.OpenStream("conn-a", i, "10.1.0.7"); err != nil {
			t.Fatalf("open conn-a/%d: %v", i, err)
		}
	}
	if _, err := g.OpenStream("conn-b", 1, "10.2.0.8"); err != nil {
		t.Fatalf("open conn-b/1: %v", err)
	}
	if err := g.ResetStream("conn-a", 1); err != nil {
		t.Fatalf("reset conn-a/1: %v", err)
	}
	if err := g.EvictConn("conn-b", "operator"); err != nil {
		t.Fatalf("evict conn-b: %v", err)
	}
	stats := g.Stats()
	if stats.Conns != 1 || stats.ActiveStreams != 1 {
		t.Fatalf("stats conns/streams = %d/%d, want 1/1", stats.Conns, stats.ActiveStreams)
	}
	if stats.ResetsTotal != 1 || stats.RejectedStreams != 0 || stats.Evictions != 1 {
		t.Fatalf("stats counters = %+v", stats)
	}
}

func TestConcurrentOpenRespectsStreamLimit(t *testing.T) {
	g := impl.NewResetBudgetGuard(impl.GuardConfig{
		MaxStreamsPerConn: 3,
		ResetBudget:       100,
		Window:            time.Second,
		MaxConns:          1,
		IdleTimeout:       time.Minute,
	})
	g.Tick(baseTime)
	var wg sync.WaitGroup
	var mu sync.Mutex
	opened, limited := 0, 0
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := g.OpenStream("conn-a", uint32(i+1), "10.1.0.7")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				opened++
			case errors.Is(err, impl.ErrStreamLimit):
				limited++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if opened != 3 || limited != 13 {
		t.Fatalf("opened/limited = %d/%d, want 3/13", opened, limited)
	}
	if got := g.ActiveStreams("conn-a"); got != 3 {
		t.Fatalf("active streams = %d, want 3", got)
	}
	if got := g.Stats().RejectedStreams; got != 13 {
		t.Fatalf("rejected streams = %d, want 13", got)
	}
}

func TestEvictConnClosesAllStreams(t *testing.T) {
	g := newGuard()
	g.Tick(baseTime)
	for i := uint32(1); i <= 2; i++ {
		if _, err := g.OpenStream("conn-a", i, "10.1.0.7"); err != nil {
			t.Fatalf("open stream %d: %v", i, err)
		}
	}
	if err := g.EvictConn("conn-a", "operator"); err != nil {
		t.Fatalf("evict conn-a: %v", err)
	}
	if got := g.ActiveStreams("conn-a"); got != 0 {
		t.Fatalf("active streams = %d, want 0", got)
	}
	if got := g.Conns(); len(got) != 0 {
		t.Fatalf("conns = %v, want none", got)
	}
	if got := g.Stats().Evictions; got != 1 {
		t.Fatalf("evictions = %d, want 1", got)
	}
	if err := g.EvictConn("conn-a", "operator"); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("second evict: want ErrConnNotFound, got %v", err)
	}
}

func TestConnsListsSortedActiveConnections(t *testing.T) {
	g := newGuard()
	g.Tick(baseTime)
	if _, err := g.OpenStream("conn-b", 1, "10.2.0.8"); err != nil {
		t.Fatalf("open conn-b: %v", err)
	}
	if _, err := g.OpenStream("conn-a", 1, "10.1.0.7"); err != nil {
		t.Fatalf("open conn-a: %v", err)
	}
	conns := g.Conns()
	if len(conns) != 2 || conns[0] != "conn-a" || conns[1] != "conn-b" {
		t.Fatalf("conns = %v, want [conn-a conn-b]", conns)
	}
	if err := g.EvictConn("conn-a", "operator"); err != nil {
		t.Fatalf("evict conn-a: %v", err)
	}
	conns = g.Conns()
	if len(conns) != 1 || conns[0] != "conn-b" {
		t.Fatalf("conns after evict = %v, want [conn-b]", conns)
	}
}

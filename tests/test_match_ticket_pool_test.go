package task

import (
	"errors"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-a-01"
)

func poolCfg() impl.PoolConfig {
	return impl.PoolConfig{
		MaxTickets:   32,
		MaxPerMode:   16,
		MaxTeamSize:  4,
		TicketTTLMS:  1000,
		BucketStepMS: 100,
	}
}

func players(ids ...string) []impl.PlayerID {
	out := make([]impl.PlayerID, 0, len(ids))
	for _, id := range ids {
		out = append(out, impl.PlayerID(id))
	}
	return out
}

func submitOK(t *testing.T, p *impl.TicketPool, ids []impl.PlayerID, mode impl.Mode, now int64) impl.TicketID {
	t.Helper()
	tid, err := p.Submit(ids, mode, now)
	if err != nil {
		t.Fatalf("submit %v: %v", ids, err)
	}
	if tid == "" {
		t.Fatalf("submit %v returned an empty ticket id", ids)
	}
	return tid
}

func TestSubmitReturnsQueuedTicket(t *testing.T) {
	p := impl.NewTicketPool(poolCfg())
	tid := submitOK(t, p, players("p1", "p2"), impl.ModeRanked, 100)
	tk, ok := p.Lookup(tid)
	if !ok {
		t.Fatalf("lookup %q: not found", tid)
	}
	if tk.ID != tid || tk.State != impl.StateQueued || tk.Mode != impl.ModeRanked || tk.EnqueuedAt != 100 {
		t.Fatalf("ticket = %+v, want queued ranked at 100", tk)
	}
	if len(tk.Team) != 2 || tk.Team[0] != "p1" || tk.Team[1] != "p2" {
		t.Fatalf("team = %v, want [p1 p2]", tk.Team)
	}
	st := p.Stat()
	if st.Queued != 1 || st.Matched != 0 || st.Cancelled != 0 {
		t.Fatalf("stat = %+v, want one queued ticket", st)
	}
	if got := st.PerMode[impl.ModeRanked]; got != 1 {
		t.Fatalf("per mode ranked = %d, want 1", got)
	}
	ev := p.Events()
	if len(ev) != 1 || ev[0].Kind != impl.EventSubmit || ev[0].Ticket != tid || ev[0].At != 100 {
		t.Fatalf("events = %+v, want one submit event for %q", ev, tid)
	}
}

func TestSubmitRejectsEmptyTeam(t *testing.T) {
	p := impl.NewTicketPool(poolCfg())
	if _, err := p.Submit(nil, impl.ModeRanked, 10); !errors.Is(err, impl.ErrEmptyTeam) {
		t.Fatalf("nil team: want ErrEmptyTeam, got %v", err)
	}
	if _, err := p.Submit([]impl.PlayerID{}, impl.ModeRanked, 10); !errors.Is(err, impl.ErrEmptyTeam) {
		t.Fatalf("empty team: want ErrEmptyTeam, got %v", err)
	}
	if st := p.Stat(); st.Queued != 0 || len(p.Events()) != 0 {
		t.Fatalf("rejected submit changed the pool: %+v", st)
	}
}

func TestSubmitRejectsOversizedTeam(t *testing.T) {
	cfg := poolCfg()
	cfg.MaxTeamSize = 2
	p := impl.NewTicketPool(cfg)
	if _, err := p.Submit(players("p1", "p2", "p3"), impl.ModeRanked, 10); !errors.Is(err, impl.ErrTeamTooLarge) {
		t.Fatalf("want ErrTeamTooLarge, got %v", err)
	}
	if st := p.Stat(); st.Queued != 0 {
		t.Fatalf("queued = %d, want 0", st.Queued)
	}
	submitOK(t, p, players("p1", "p2"), impl.ModeRanked, 20)
}

func TestSubmitRejectsDuplicatePlayerInTeam(t *testing.T) {
	p := impl.NewTicketPool(poolCfg())
	if _, err := p.Submit(players("p1", "p2", "p1"), impl.ModeRanked, 10); !errors.Is(err, impl.ErrDuplicatePlayer) {
		t.Fatalf("want ErrDuplicatePlayer, got %v", err)
	}
	if st := p.Stat(); st.Queued != 0 || len(p.Events()) != 0 {
		t.Fatalf("rejected submit changed the pool: %+v", st)
	}
}

func TestSubmitReplaysSameTeam(t *testing.T) {
	p := impl.NewTicketPool(poolCfg())
	first := submitOK(t, p, players("p1", "p2"), impl.ModeRanked, 100)
	second := submitOK(t, p, players("p2", "p1"), impl.ModeRanked, 120)
	if second != first {
		t.Fatalf("replayed team got ticket %q, want the original %q", second, first)
	}
	if st := p.Stat(); st.Queued != 1 {
		t.Fatalf("queued = %d, want 1", st.Queued)
	}
	if got := len(p.Events()); got != 1 {
		t.Fatalf("events = %d, want 1 submit event only", got)
	}
	if q := p.Queued(impl.ModeRanked); len(q) != 1 || q[0] != first {
		t.Fatalf("queued ids = %v, want [%s]", q, first)
	}
}

func TestSubmitRejectsCapacityLimits(t *testing.T) {
	tight := poolCfg()
	tight.MaxTickets = 1
	p := impl.NewTicketPool(tight)
	submitOK(t, p, players("a1"), impl.ModeRanked, 10)
	if _, err := p.Submit(players("a2"), impl.ModeRanked, 20); !errors.Is(err, impl.ErrPoolFull) {
		t.Fatalf("pool full: want ErrPoolFull, got %v", err)
	}

	perMode := poolCfg()
	perMode.MaxTickets = 10
	perMode.MaxPerMode = 1
	q := impl.NewTicketPool(perMode)
	submitOK(t, q, players("b1"), impl.ModeRanked, 10)
	if _, err := q.Submit(players("b2"), impl.ModeRanked, 20); !errors.Is(err, impl.ErrModeFull) {
		t.Fatalf("mode full: want ErrModeFull, got %v", err)
	}
	submitOK(t, q, players("b3"), impl.ModeCasual, 30)
	st := q.Stat()
	if st.Queued != 2 || st.PerMode[impl.ModeCasual] != 1 || st.PerMode[impl.ModeRanked] != 1 {
		t.Fatalf("stat = %+v, want one ranked plus one casual ticket", st)
	}
}

func TestCancelMarksTicketCancelled(t *testing.T) {
	p := impl.NewTicketPool(poolCfg())
	tid := submitOK(t, p, players("p1", "p2"), impl.ModeRanked, 100)
	if err := p.Cancel(tid, "player left the party"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	tk, ok := p.Lookup(tid)
	if !ok || tk.State != impl.StateCancelled {
		t.Fatalf("ticket = %+v ok=%v, want cancelled", tk, ok)
	}
	st := p.Stat()
	if st.Queued != 0 || st.Cancelled != 1 {
		t.Fatalf("stat = %+v, want cancelled 1", st)
	}
	if groups := p.TryMatch(200, 5); len(groups) != 0 {
		t.Fatalf("cancelled ticket was matched: %+v", groups)
	}
	ev := p.Events()
	if len(ev) != 2 || ev[1].Kind != impl.EventCancel || ev[1].Reason != "player left the party" {
		t.Fatalf("events = %+v, want a cancel event with the reason", ev)
	}
}

func TestCancelUnknownAndRepeated(t *testing.T) {
	p := impl.NewTicketPool(poolCfg())
	if err := p.Cancel("no-such-ticket", "cleanup"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("unknown ticket: want ErrUnknownTicket, got %v", err)
	}
	tid := submitOK(t, p, players("p1"), impl.ModeRanked, 10)
	if err := p.Cancel(tid, "first"); err != nil {
		t.Fatalf("first cancel: %v", err)
	}
	if err := p.Cancel(tid, "second"); !errors.Is(err, impl.ErrTicketNotQueued) {
		t.Fatalf("second cancel: want ErrTicketNotQueued, got %v", err)
	}
	if st := p.Stat(); st.Cancelled != 1 || st.Queued != 0 {
		t.Fatalf("stat = %+v, want cancelled 1", st)
	}
}

func TestTryMatchPairsSameModeBucket(t *testing.T) {
	p := impl.NewTicketPool(poolCfg())
	if err := p.ReportLatency("p1", 40); err != nil {
		t.Fatalf("latency p1: %v", err)
	}
	if err := p.ReportLatency("p2", 60); err != nil {
		t.Fatalf("latency p2: %v", err)
	}
	if err := p.ReportLatency("p3", 90); err != nil {
		t.Fatalf("latency p3: %v", err)
	}
	if err := p.ReportLatency("p4", 30); err != nil {
		t.Fatalf("latency p4: %v", err)
	}
	first := submitOK(t, p, players("p1", "p2"), impl.ModeRanked, 100)
	second := submitOK(t, p, players("p3", "p4"), impl.ModeRanked, 110)
	if tk, _ := p.Lookup(first); tk.Bucket != 0 {
		t.Fatalf("bucket = %d, want 0 for a 40ms player", tk.Bucket)
	}
	groups := p.TryMatch(200, 5)
	if len(groups) != 1 {
		t.Fatalf("groups = %+v, want exactly one", groups)
	}
	g := groups[0]
	if g.Mode != impl.ModeRanked || g.Bucket != 0 || len(g.Tickets) != 2 {
		t.Fatalf("group = %+v, want two ranked tickets in bucket 0", g)
	}
	if !(g.Tickets[0] == first && g.Tickets[1] == second) && !(g.Tickets[0] == second && g.Tickets[1] == first) {
		t.Fatalf("group tickets = %v, want %q and %q", g.Tickets, first, second)
	}
	for _, tid := range []impl.TicketID{first, second} {
		if tk, _ := p.Lookup(tid); tk.State != impl.StateMatched {
			t.Fatalf("ticket %q state = %q, want matched", tid, tk.State)
		}
	}
	if st := p.Stat(); st.Queued != 0 || st.Matched != 2 {
		t.Fatalf("stat = %+v, want two matched tickets", st)
	}
}

func TestTryMatchHonoursLimit(t *testing.T) {
	p := impl.NewTicketPool(poolCfg())
	for i := 0; i < 4; i++ {
		submitOK(t, p, players("q"+strconv.Itoa(i)), impl.ModeRanked, int64(100+i))
	}
	groups := p.TryMatch(300, 1)
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(groups))
	}
	if st := p.Stat(); st.Queued != 2 || st.Matched != 2 {
		t.Fatalf("stat = %+v, want two queued and two matched", st)
	}
	if groups := p.TryMatch(300, 0); len(groups) != 0 {
		t.Fatalf("limit zero produced %d groups", len(groups))
	}
	if st := p.Stat(); st.Queued != 2 {
		t.Fatalf("limit zero changed the pool: %+v", st)
	}
	groups = p.TryMatch(300, 5)
	if len(groups) != 1 {
		t.Fatalf("second round groups = %d, want 1", len(groups))
	}
	if st := p.Stat(); st.Queued != 0 || st.Matched != 4 {
		t.Fatalf("stat = %+v, want all four matched", st)
	}
}

func TestBindRoomCompletesGroup(t *testing.T) {
	p := impl.NewTicketPool(poolCfg())
	first := submitOK(t, p, players("p1", "p2"), impl.ModeRanked, 100)
	second := submitOK(t, p, players("p3", "p4"), impl.ModeRanked, 110)
	if groups := p.TryMatch(200, 5); len(groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(groups))
	}
	if err := p.BindRoom(first, "room-7"); err != nil {
		t.Fatalf("bind room: %v", err)
	}
	for _, tid := range []impl.TicketID{first, second} {
		tk, ok := p.Lookup(tid)
		if !ok || tk.Room != "room-7" || tk.State != impl.StateMatched {
			t.Fatalf("ticket %q = %+v ok=%v, want matched in room-7", tid, tk, ok)
		}
	}
	ev := p.Events()
	binds := 0
	for _, e := range ev {
		if e.Kind == impl.EventBind {
			binds++
		}
	}
	if binds != 2 {
		t.Fatalf("bind events = %d, want 2 (one per ticket)", binds)
	}
}

func TestBindRoomRollsBackOnConflict(t *testing.T) {
	p := impl.NewTicketPool(poolCfg())
	for i := 0; i < 4; i++ {
		submitOK(t, p, players("r"+strconv.Itoa(i)), impl.ModeRanked, int64(100+i))
	}
	groups := p.TryMatch(200, 5)
	if len(groups) != 2 {
		t.Fatalf("groups = %d, want 2", len(groups))
	}
	if err := p.BindRoom(groups[0].Tickets[0], "room-1"); err != nil {
		t.Fatalf("bind first group: %v", err)
	}
	if err := p.BindRoom(groups[1].Tickets[0], "room-1"); !errors.Is(err, impl.ErrRoomTaken) {
		t.Fatalf("bind taken room: want ErrRoomTaken, got %v", err)
	}
	for _, tid := range groups[1].Tickets {
		tk, _ := p.Lookup(tid)
		if tk.State != impl.StateQueued || tk.Room != "" {
			t.Fatalf("ticket %q = %+v, want rolled back to queued", tid, tk)
		}
	}
	if st := p.Stat(); st.Queued != 2 || st.Matched != 2 {
		t.Fatalf("stat = %+v, want two queued and two matched", st)
	}
	again := p.TryMatch(300, 5)
	if len(again) != 1 {
		t.Fatalf("re-match groups = %d, want 1", len(again))
	}
	if err := p.BindRoom(again[0].Tickets[0], "room-2"); err != nil {
		t.Fatalf("bind second room: %v", err)
	}
}

func TestSweepExpiredRemovesStaleQueued(t *testing.T) {
	p := impl.NewTicketPool(poolCfg())
	old := submitOK(t, p, players("old1"), impl.ModeRanked, 0)
	fresh := submitOK(t, p, players("fresh1"), impl.ModeRanked, 900)
	if got := p.SweepExpired(1500); got != 1 {
		t.Fatalf("swept = %d, want 1", got)
	}
	if tk, _ := p.Lookup(old); tk.State != impl.StateExpired {
		t.Fatalf("old ticket state = %q, want expired", tk.State)
	}
	if tk, _ := p.Lookup(fresh); tk.State != impl.StateQueued {
		t.Fatalf("fresh ticket state = %q, want queued", tk.State)
	}
	if st := p.Stat(); st.Expired != 1 || st.Queued != 1 {
		t.Fatalf("stat = %+v, want expired 1 queued 1", st)
	}
	if groups := p.TryMatch(1500, 5); len(groups) != 0 {
		t.Fatalf("expired ticket took part in matching: %+v", groups)
	}
}

func TestRestoreRebuildsQueuedSet(t *testing.T) {
	p := impl.NewTicketPool(poolCfg())
	bad := []impl.TicketEvent{{Kind: impl.EventKind("bogus"), Ticket: "t9", At: 1}}
	if err := p.Restore(bad); !errors.Is(err, impl.ErrBadEvent) {
		t.Fatalf("bad log: want ErrBadEvent, got %v", err)
	}
	if st := p.Stat(); st.Queued != 0 || st.Matched != 0 {
		t.Fatalf("pool changed after a rejected log: %+v", st)
	}
	log := []impl.TicketEvent{
		{Kind: impl.EventSubmit, Ticket: "t1", Mode: impl.ModeRanked, Team: players("a1", "a2"), At: 0},
		{Kind: impl.EventSubmit, Ticket: "t2", Mode: impl.ModeRanked, Team: players("b1", "b2"), At: 10},
		{Kind: impl.EventMatch, Ticket: "t2", Mode: impl.ModeRanked, At: 20},
		{Kind: impl.EventBind, Ticket: "t2", Mode: impl.ModeRanked, Room: "room-9", At: 30},
	}
	if err := p.Restore(log); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if tk, ok := p.Lookup("t1"); !ok || tk.State != impl.StateQueued {
		t.Fatalf("t1 = %+v ok=%v, want queued", tk, ok)
	}
	if tk, ok := p.Lookup("t2"); !ok || tk.State != impl.StateMatched || tk.Room != "room-9" {
		t.Fatalf("t2 = %+v ok=%v, want matched in room-9", tk, ok)
	}
	if st := p.Stat(); st.Queued != 1 || st.Matched != 1 {
		t.Fatalf("stat = %+v, want queued 1 matched 1", st)
	}
	if q := p.Queued(impl.ModeRanked); len(q) != 1 || q[0] != "t1" {
		t.Fatalf("queued ids = %v, want [t1]", q)
	}
}

func TestConcurrentSubmitKeepsCounts(t *testing.T) {
	cfg := poolCfg()
	cfg.MaxTickets = 64
	cfg.MaxPerMode = 64
	p := impl.NewTicketPool(cfg)
	const workers = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	seen := make(map[impl.TicketID]bool, workers)
	failures := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tid, err := p.Submit(players("c"+strconv.Itoa(i)), impl.ModeRanked, 500)
			mu.Lock()
			defer mu.Unlock()
			if err != nil || tid == "" {
				failures++
				return
			}
			seen[tid] = true
		}(i)
	}
	wg.Wait()
	if failures != 0 {
		t.Fatalf("failed submits = %d, want 0", failures)
	}
	if len(seen) != workers {
		t.Fatalf("distinct tickets = %d, want %d", len(seen), workers)
	}
	if st := p.Stat(); st.Queued != workers {
		t.Fatalf("queued = %d, want %d", st.Queued, workers)
	}
}

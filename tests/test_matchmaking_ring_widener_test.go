package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-a-22"
)

const base = int64(1700000000000)

func ringConfig() impl.RingConfig {
	return impl.RingConfig{
		MMRSteps:      []int{100, 200, 400},
		LatencySteps:  []int{40, 80, 160},
		StepInterval:  1000,
		MaxLevel:      2,
		MaxCandidates: 2,
	}
}

func ticket(id, region string, mmr, latency int) impl.Ticket {
	return impl.Ticket{
		ID:      impl.TicketID(id),
		MMR:     mmr,
		Region:  region,
		Latency: latency,
	}
}

func newWidener() *impl.PoolRing {
	return impl.NewRingWidener(ringConfig())
}

func TestOfferCreatesBaseRing(t *testing.T) {
	w := newWidener()
	ring, err := w.Offer(ticket("t-1", "ap-east", 1000, 30), base)
	if err != nil {
		t.Fatalf("offer: %v", err)
	}
	want := impl.Ring{Level: 0, MMRWindow: 100, RegionScope: "ap-east", LatencyCap: 40}
	if ring != want {
		t.Fatalf("base ring want %+v got %+v", want, ring)
	}
	if got := w.Waiting("t-1", base); got != 0 {
		t.Fatalf("waiting want 0 got %d", got)
	}
	if st, ok := w.Status("t-1"); !ok || st != impl.StatusPending {
		t.Fatalf("status want pending got %q ok=%v", st, ok)
	}
}

func TestOfferRejectsInvalidTicket(t *testing.T) {
	w := newWidener()
	if _, err := w.Offer(ticket("", "ap-east", 1000, 30), base); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty id want ErrInvalidInput got %v", err)
	}
	if _, err := w.Offer(ticket("t-1", "", 1000, 30), base); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty region want ErrInvalidInput got %v", err)
	}
}

func TestOfferRejectsDuplicate(t *testing.T) {
	w := newWidener()
	if _, err := w.Offer(ticket("t-1", "ap-east", 1000, 30), base); err != nil {
		t.Fatalf("first offer: %v", err)
	}
	if _, err := w.Offer(ticket("t-1", "eu-west", 2000, 90), base+10); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("duplicate want ErrTicketExists got %v", err)
	}
	if ring, ok := w.RingOf("t-1"); !ok || ring.RegionScope != "ap-east" || ring.MMRWindow != 100 {
		t.Fatalf("duplicate must keep original ring, got %+v ok=%v", ring, ok)
	}
}

func TestEscalateByElapsedTime(t *testing.T) {
	w := newWidener()
	if _, err := w.Offer(ticket("t-1", "ap-east", 1000, 30), base); err != nil {
		t.Fatalf("offer: %v", err)
	}
	r0, changed := w.Escalate("t-1", base+999)
	if changed || r0.Level != 0 {
		t.Fatalf("before first step want level 0 unchanged, got %+v changed=%v", r0, changed)
	}
	r1, changed := w.Escalate("t-1", base+1000)
	want1 := impl.Ring{Level: 1, MMRWindow: 200, RegionScope: "*", LatencyCap: 80}
	if !changed || r1 != want1 {
		t.Fatalf("level 1 want %+v changed, got %+v changed=%v", want1, r1, changed)
	}
	r2, changed := w.Escalate("t-1", base+2500)
	want2 := impl.Ring{Level: 2, MMRWindow: 400, RegionScope: "*", LatencyCap: 160}
	if !changed || r2 != want2 {
		t.Fatalf("level 2 want %+v changed, got %+v changed=%v", want2, r2, changed)
	}
	r3, changed := w.Escalate("t-1", base+9000)
	if changed || r3 != want2 {
		t.Fatalf("capped ring want %+v unchanged, got %+v changed=%v", want2, r3, changed)
	}
}

func TestEscalateUnknownTicket(t *testing.T) {
	w := newWidener()
	if _, err := w.Offer(ticket("t-2", "ap-east", 1000, 30), base); err != nil {
		t.Fatalf("offer: %v", err)
	}
	if r, changed := w.Escalate("t-2", base+2000); !changed || r.Level != 2 {
		t.Fatalf("setup escalate want level 2 changed, got %+v changed=%v", r, changed)
	}
	ring, changed := w.Escalate("ghost", base+5000)
	if changed {
		t.Fatal("unknown ticket must not report change")
	}
	if ring != (impl.Ring{}) {
		t.Fatalf("unknown ticket want zero ring got %+v", ring)
	}
}

func TestAcceptsWithinBaseRing(t *testing.T) {
	w := newWidener()
	ring := impl.Ring{Level: 0, MMRWindow: 100, RegionScope: "ap-east", LatencyCap: 40}
	a := ticket("a", "ap-east", 1000, 30)
	if !w.Accepts(a, ticket("b", "ap-east", 1050, 60), ring) {
		t.Fatal("same region within window must be accepted")
	}
	if w.Accepts(a, ticket("c", "ap-east", 1050, 90), ring) {
		t.Fatal("latency delta above cap must be rejected")
	}
	if w.Accepts(a, ticket("d", "eu-west", 1050, 60), ring) {
		t.Fatal("cross region at level 0 must be rejected")
	}
	if w.Accepts(a, ticket("e", "ap-east", 1200, 60), ring) {
		t.Fatal("mmr delta above window must be rejected")
	}
}

func TestAcceptsWidenedRing(t *testing.T) {
	w := newWidener()
	ring := impl.Ring{Level: 1, MMRWindow: 200, RegionScope: "*", LatencyCap: 80}
	a := ticket("a", "ap-east", 1000, 30)
	if !w.Accepts(a, ticket("b", "eu-west", 1150, 60), ring) {
		t.Fatal("widened ring must accept cross region within windows")
	}
	if w.Accepts(a, ticket("c", "eu-west", 1250, 60), ring) {
		t.Fatal("widened ring must still reject mmr delta above window")
	}
	if w.Accepts(a, ticket("d", "eu-west", 1150, 120), ring) {
		t.Fatal("widened ring must still reject latency delta above cap")
	}
}

func TestCandidateSortedAndLimited(t *testing.T) {
	w := newWidener()
	if _, err := w.Offer(ticket("t-0", "ap-east", 1000, 30), base); err != nil {
		t.Fatalf("offer: %v", err)
	}
	pool := []impl.Ticket{
		ticket("t-0", "ap-east", 1000, 30),
		ticket("t-1", "ap-east", 1080, 35),
		ticket("t-2", "ap-east", 1020, 45),
		ticket("t-3", "ap-east", 1200, 35),
		ticket("t-4", "ap-east", 960, 20),
	}
	got := w.Candidate("t-0", pool)
	if len(got) != 2 {
		t.Fatalf("candidate count want 2 got %d", len(got))
	}
	if got[0].ID != "t-2" || got[1].ID != "t-4" {
		t.Fatalf("candidate order want [t-2 t-4] got [%s %s]", got[0].ID, got[1].ID)
	}
}

func TestCandidateEmptyForUnknownOrMatched(t *testing.T) {
	w := newWidener()
	if got := w.Candidate("ghost", nil); len(got) != 0 {
		t.Fatalf("unknown ticket want empty candidates got %d", len(got))
	}
	if _, err := w.Offer(ticket("t-5", "ap-east", 1000, 30), base); err != nil {
		t.Fatalf("offer t-5: %v", err)
	}
	if _, err := w.Offer(ticket("t-6", "ap-east", 1010, 30), base); err != nil {
		t.Fatalf("offer t-6: %v", err)
	}
	if err := w.MarkMatched([]impl.TicketID{"t-5"}); err != nil {
		t.Fatalf("mark matched: %v", err)
	}
	if got := w.Candidate("t-5", []impl.Ticket{ticket("t-6", "ap-east", 1010, 30)}); len(got) != 0 {
		t.Fatalf("matched ticket want empty candidates got %d", len(got))
	}
}

func TestMarkMatchedGroupAtomic(t *testing.T) {
	w := newWidener()
	if _, err := w.Offer(ticket("c", "ap-east", 1000, 30), base); err != nil {
		t.Fatalf("offer c: %v", err)
	}
	if _, err := w.Offer(ticket("d", "ap-east", 1010, 30), base); err != nil {
		t.Fatalf("offer d: %v", err)
	}
	if err := w.MarkMatched([]impl.TicketID{"c", "ghost"}); !errors.Is(err, impl.ErrTicketNotFound) {
		t.Fatalf("unknown member want ErrTicketNotFound got %v", err)
	}
	if st, ok := w.Status("c"); !ok || st != impl.StatusPending {
		t.Fatalf("failed group must leave status pending, got %q ok=%v", st, ok)
	}
	if err := w.MarkMatched(nil); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty group want ErrInvalidInput got %v", err)
	}
	if err := w.MarkMatched([]impl.TicketID{"c", "d"}); err != nil {
		t.Fatalf("valid group: %v", err)
	}
	for _, id := range []impl.TicketID{"c", "d"} {
		if st, ok := w.Status(id); !ok || st != impl.StatusMatched {
			t.Fatalf("ticket %s want matched got %q ok=%v", id, st, ok)
		}
	}
	if err := w.MarkMatched([]impl.TicketID{"c"}); !errors.Is(err, impl.ErrAlreadyMatched) {
		t.Fatalf("already matched want ErrAlreadyMatched got %v", err)
	}
}

func TestResetClearsTicket(t *testing.T) {
	w := newWidener()
	if _, err := w.Offer(ticket("r-1", "ap-east", 1000, 30), base); err != nil {
		t.Fatalf("offer: %v", err)
	}
	if _, changed := w.Escalate("r-1", base+2000); !changed {
		t.Fatal("escalate must reach level 2")
	}
	if err := w.Reset("r-1"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if _, ok := w.RingOf("r-1"); ok {
		t.Fatal("reset must drop ring")
	}
	if _, ok := w.Status("r-1"); ok {
		t.Fatal("reset must drop status")
	}
	if err := w.Reset("r-1"); !errors.Is(err, impl.ErrTicketNotFound) {
		t.Fatalf("second reset want ErrTicketNotFound got %v", err)
	}
}

func TestWaitingAndStatus(t *testing.T) {
	w := newWidener()
	if _, err := w.Offer(ticket("t-9", "ap-east", 1000, 30), base); err != nil {
		t.Fatalf("offer: %v", err)
	}
	if got := w.Waiting("t-9", base+7000); got != 7000 {
		t.Fatalf("waiting want 7000 got %d", got)
	}
	if st, ok := w.Status("t-9"); !ok || st != impl.StatusPending {
		t.Fatalf("status want pending got %q ok=%v", st, ok)
	}
	if got := w.Waiting("ghost", base); got != 0 {
		t.Fatalf("unknown waiting want 0 got %d", got)
	}
}

func TestExpireTimeoutsAtMaxLevel(t *testing.T) {
	w := newWidener()
	if _, err := w.Offer(ticket("x-1", "ap-east", 1000, 30), base); err != nil {
		t.Fatalf("offer x-1: %v", err)
	}
	if _, err := w.Offer(ticket("x-2", "ap-east", 1010, 30), base+500); err != nil {
		t.Fatalf("offer x-2: %v", err)
	}
	if got := w.Expire(base + 1500); len(got) != 0 {
		t.Fatalf("below max level want none got %v", got)
	}
	got := w.Expire(base + 2000)
	if len(got) != 1 || got[0] != "x-1" {
		t.Fatalf("first timeout want [x-1] got %v", got)
	}
	got = w.Expire(base + 2600)
	if len(got) != 1 || got[0] != "x-2" {
		t.Fatalf("second timeout want [x-2] got %v", got)
	}
	if st, ok := w.Status("x-2"); !ok || st != impl.StatusTimedOut {
		t.Fatalf("x-2 want timedout got %q ok=%v", st, ok)
	}
	if err := w.MarkMatched([]impl.TicketID{"x-2"}); !errors.Is(err, impl.ErrTicketTimedOut) {
		t.Fatalf("timed out ticket want ErrTicketTimedOut got %v", err)
	}
}

func TestSnapshotRestoreKeepsRingLevel(t *testing.T) {
	w := newWidener()
	if _, err := w.Offer(ticket("s-1", "ap-east", 1000, 30), base); err != nil {
		t.Fatalf("offer: %v", err)
	}
	if _, changed := w.Escalate("s-1", base+2000); !changed {
		t.Fatal("escalate must reach level 2")
	}
	snap := w.Snapshot()
	restored := newWidener()
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	want := impl.Ring{Level: 2, MMRWindow: 400, RegionScope: "*", LatencyCap: 160}
	ring, ok := restored.RingOf("s-1")
	if !ok || ring != want {
		t.Fatalf("restored ring want %+v got %+v ok=%v", want, ring, ok)
	}
	if got := restored.Waiting("s-1", base+3000); got != 3000 {
		t.Fatalf("restored waiting want 3000 got %d", got)
	}
	if st, ok := restored.Status("s-1"); !ok || st != impl.StatusPending {
		t.Fatalf("restored status want pending got %q ok=%v", st, ok)
	}
}

func TestRestoreRejectsBadState(t *testing.T) {
	w := newWidener()
	if _, err := w.Offer(ticket("keep-1", "ap-east", 1000, 30), base); err != nil {
		t.Fatalf("offer: %v", err)
	}
	bad := impl.RingState{Tickets: []impl.Ticket{{ID: "bad", Region: ""}}}
	if err := w.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("bad snapshot want ErrInvalidSnapshot got %v", err)
	}
	if ring, ok := w.RingOf("keep-1"); !ok || ring.Level != 0 {
		t.Fatalf("failed restore must keep state, got %+v ok=%v", ring, ok)
	}
}

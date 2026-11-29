package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-a-14"
)

func newQueue() *impl.ApplicationQueue {
	return impl.NewApplicationQueue(impl.QueueConfig{Capacity: 3, TTL: 1000, Slots: 2})
}

func mustApply(t *testing.T, q *impl.ApplicationQueue, guild impl.GuildID, player impl.PlayerID, now impl.UnixMilli) impl.AppID {
	t.Helper()
	id, err := q.Apply(guild, player, now)
	if err != nil {
		t.Fatalf("Apply(%d,%d): %v", guild, player, err)
	}
	if id == 0 {
		t.Fatalf("Apply(%d,%d) returned zero id", guild, player)
	}
	return id
}

func TestApplyCreatesPendingApplication(t *testing.T) {
	q := newQueue()
	id := mustApply(t, q, 1, 100, 1000)
	if id != 1 {
		t.Fatalf("id = %d, want 1", id)
	}
	if st, ok := q.State(id); !ok || st != impl.StatePending {
		t.Fatalf("state = %v,%v, want pending,true", st, ok)
	}
	if got, ok := q.Pending(100); !ok || got != id {
		t.Fatalf("Pending(100) = %v,%v, want %v,true", got, ok, id)
	}
	if n := q.PendingCount(1); n != 1 {
		t.Fatalf("pending count = %d, want 1", n)
	}
}

func TestApplyDuplicateReturnsExistingID(t *testing.T) {
	q := newQueue()
	first := mustApply(t, q, 1, 100, 1000)
	again, err := q.Apply(1, 100, 1001)
	if !errors.Is(err, impl.ErrDuplicateApplication) {
		t.Fatalf("want ErrDuplicateApplication, got %v", err)
	}
	if again != first {
		t.Fatalf("returned id = %d, want existing %d", again, first)
	}
	if n := q.PendingCount(1); n != 1 {
		t.Fatalf("pending count = %d, want 1", n)
	}
}

func TestApplyBlockedAcrossGuilds(t *testing.T) {
	q := newQueue()
	first := mustApply(t, q, 1, 100, 1000)
	other, err := q.Apply(2, 100, 1001)
	if !errors.Is(err, impl.ErrDuplicateApplication) {
		t.Fatalf("want ErrDuplicateApplication, got %v", err)
	}
	if other != first {
		t.Fatalf("returned id = %d, want %d", other, first)
	}
	if n := q.PendingCount(2); n != 0 {
		t.Fatalf("guild 2 pending = %d, want 0", n)
	}
}

func TestApplyQueueCapacityRejectsNew(t *testing.T) {
	q := impl.NewApplicationQueue(impl.QueueConfig{Capacity: 1, TTL: 1000, Slots: 2})
	mustApply(t, q, 1, 100, 1000)
	if _, err := q.Apply(1, 101, 1001); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("want ErrQueueFull, got %v", err)
	}
	if n := q.PendingCount(1); n != 1 {
		t.Fatalf("pending count = %d, want 1", n)
	}
}

func TestListIsFIFO(t *testing.T) {
	q := newQueue()
	first := mustApply(t, q, 1, 101, 1000)
	second := mustApply(t, q, 1, 102, 1000)
	third := mustApply(t, q, 1, 103, 1001)
	got := q.List(1)
	if len(got) != 3 {
		t.Fatalf("list = %d, want 3", len(got))
	}
	want := []impl.AppID{first, second, third}
	wantPlayers := []impl.PlayerID{101, 102, 103}
	for i := range want {
		if got[i].ID != want[i] || got[i].Player != wantPlayers[i] {
			t.Fatalf("entry %d = %+v", i, got[i])
		}
	}
}

func TestWithdrawByOwnerSucceeds(t *testing.T) {
	q := newQueue()
	id := mustApply(t, q, 1, 100, 1000)
	if err := q.Withdraw(id, 100); err != nil {
		t.Fatalf("Withdraw: %v", err)
	}
	if st, ok := q.State(id); !ok || st != impl.StateWithdrawn {
		t.Fatalf("state = %v,%v, want withdrawn,true", st, ok)
	}
	if _, ok := q.Pending(100); ok {
		t.Fatalf("player still has a pending application")
	}
}

func TestWithdrawByOtherIsForbidden(t *testing.T) {
	q := newQueue()
	id := mustApply(t, q, 1, 100, 1000)
	if err := q.Withdraw(id, 999); !errors.Is(err, impl.ErrForbidden) {
		t.Fatalf("want ErrForbidden, got %v", err)
	}
	if st, ok := q.State(id); !ok || st != impl.StatePending {
		t.Fatalf("state = %v,%v, want pending,true", st, ok)
	}
}

func TestApproveConsumesSlot(t *testing.T) {
	q := newQueue()
	id := mustApply(t, q, 1, 100, 1000)
	if n := q.SlotsLeft(1); n != 2 {
		t.Fatalf("slots left = %d, want 2", n)
	}
	slot, err := q.Approve(id, 900)
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if slot.Index != 0 || slot.Player != 100 || slot.Guild != 1 || slot.App != id {
		t.Fatalf("slot = %+v", slot)
	}
	if st, ok := q.State(id); !ok || st != impl.StateApproved {
		t.Fatalf("state = %v,%v, want approved,true", st, ok)
	}
	if n := q.SlotsLeft(1); n != 1 {
		t.Fatalf("slots left = %d, want 1", n)
	}
}

func TestApproveWithoutSlotKeepsPending(t *testing.T) {
	q := impl.NewApplicationQueue(impl.QueueConfig{Capacity: 3, TTL: 1000, Slots: 0})
	id := mustApply(t, q, 1, 100, 1000)
	if _, err := q.Approve(id, 900); !errors.Is(err, impl.ErrNoSlot) {
		t.Fatalf("want ErrNoSlot, got %v", err)
	}
	if st, ok := q.State(id); !ok || st != impl.StatePending {
		t.Fatalf("state = %v,%v, want pending,true", st, ok)
	}
	if got, ok := q.Pending(100); !ok || got != id {
		t.Fatalf("Pending(100) = %v,%v, want %v,true", got, ok, id)
	}
}

func TestApproveTwiceReturnsStaleApp(t *testing.T) {
	q := newQueue()
	id := mustApply(t, q, 1, 100, 1000)
	if _, err := q.Approve(id, 900); err != nil {
		t.Fatalf("first Approve: %v", err)
	}
	if _, err := q.Approve(id, 901); !errors.Is(err, impl.ErrStaleApp) {
		t.Fatalf("want ErrStaleApp, got %v", err)
	}
}

func TestRejectRecordsReason(t *testing.T) {
	q := newQueue()
	id := mustApply(t, q, 1, 100, 1000)
	if err := q.Reject(id, "等级不足"); err != nil {
		t.Fatalf("Reject: %v", err)
	}
	if st, ok := q.State(id); !ok || st != impl.StateRejected {
		t.Fatalf("state = %v,%v, want rejected,true", st, ok)
	}
	if reason, ok := q.Reason(id); !ok || reason != "等级不足" {
		t.Fatalf("reason = %q,%v", reason, ok)
	}
	if _, err := q.Approve(id, 900); !errors.Is(err, impl.ErrStaleApp) {
		t.Fatalf("approve after reject: want ErrStaleApp, got %v", err)
	}
}

func TestExpireMarksPendingApplications(t *testing.T) {
	q := newQueue()
	id := mustApply(t, q, 1, 100, 1000)
	if n := q.Expire(1999); n != 0 {
		t.Fatalf("expire before TTL = %d, want 0", n)
	}
	if n := q.Expire(2000); n != 1 {
		t.Fatalf("expire at TTL = %d, want 1", n)
	}
	if st, ok := q.State(id); !ok || st != impl.StateExpired {
		t.Fatalf("state = %v,%v, want expired,true", st, ok)
	}
	if _, ok := q.Pending(100); ok {
		t.Fatalf("expired application still reported as pending")
	}
}

func TestApproveExpiredReturnsErrAppExpired(t *testing.T) {
	q := newQueue()
	id := mustApply(t, q, 1, 100, 1000)
	if n := q.Expire(2000); n != 1 {
		t.Fatalf("expire = %d, want 1", n)
	}
	if _, err := q.Approve(id, 900); !errors.Is(err, impl.ErrAppExpired) {
		t.Fatalf("want ErrAppExpired, got %v", err)
	}
}

func TestListShowsDecisionStates(t *testing.T) {
	q := newQueue()
	first := mustApply(t, q, 1, 100, 1000)
	second := mustApply(t, q, 1, 101, 1001)
	if _, err := q.Approve(first, 900); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	got := q.List(1)
	if len(got) != 2 {
		t.Fatalf("list = %d, want 2", len(got))
	}
	if got[0].ID != first || got[0].State != impl.StateApproved {
		t.Fatalf("entry 0 = %+v", got[0])
	}
	if got[1].ID != second || got[1].State != impl.StatePending {
		t.Fatalf("entry 1 = %+v", got[1])
	}
}

func TestSlotsLeftTracksApprovals(t *testing.T) {
	q := newQueue()
	first := mustApply(t, q, 1, 100, 1000)
	second := mustApply(t, q, 1, 101, 1001)
	if n := q.SlotsLeft(1); n != 2 {
		t.Fatalf("slots left = %d, want 2", n)
	}
	if _, err := q.Approve(first, 900); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if n := q.SlotsLeft(1); n != 1 {
		t.Fatalf("slots left = %d, want 1", n)
	}
	if err := q.Reject(second, "满员"); err != nil {
		t.Fatalf("Reject: %v", err)
	}
	if n := q.SlotsLeft(1); n != 1 {
		t.Fatalf("slots left after reject = %d, want 1", n)
	}
}

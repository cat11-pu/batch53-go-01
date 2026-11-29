package task

import (
	"errors"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-a-18"
)

func killDefs() []impl.AchievementDef {
	return []impl.AchievementDef{
		{ID: "slayer", Metric: "kills", Threshold: 10, Points: 50},
		{ID: "grinder", Metric: "kills", Threshold: 25, Points: 80},
	}
}

func newGate() *impl.UnlockGate {
	return impl.NewUnlockGate(killDefs())
}

func killEvent(player, id string, delta, at int64) impl.ProgressEvent {
	return impl.ProgressEvent{
		ID:     impl.EventID(id),
		Player: impl.PlayerID(player),
		Metric: "kills",
		Delta:  delta,
		At:     impl.UnixMilli(at),
	}
}

func TestObserveAccumulatesProgress(t *testing.T) {
	gate := newGate()
	if got := gate.Observe(killEvent("p1", "ev-1", 4, 1000)); len(got) != 0 {
		t.Fatalf("candidates = %+v, want none", got)
	}
	if got := gate.Observe(killEvent("p1", "ev-2", 5, 2000)); len(got) != 0 {
		t.Fatalf("candidates = %+v, want none", got)
	}
	progress := gate.Progress("p1", "slayer")
	if progress.Current != 9 || progress.Threshold != 10 || progress.Unlocked {
		t.Fatalf("progress = %+v, want current 9 threshold 10 locked", progress)
	}
}

func TestObserveDeduplicatesEventID(t *testing.T) {
	gate := newGate()
	gate.Observe(killEvent("p1", "ev-1", 3, 1000))
	gate.Observe(killEvent("p1", "ev-1", 3, 1000))
	if progress := gate.Progress("p1", "slayer"); progress.Current != 3 {
		t.Fatalf("progress = %d, want 3", progress.Current)
	}
}

func TestObserveUnlocksPastThreshold(t *testing.T) {
	gate := newGate()
	candidates := gate.Observe(killEvent("p1", "ev-1", 11, 1234))
	if len(candidates) != 1 {
		t.Fatalf("candidates = %+v, want 1", candidates)
	}
	if candidates[0].Ach != "slayer" || candidates[0].Player != "p1" || candidates[0].At != 1234 {
		t.Fatalf("candidate = %+v, want slayer p1 at 1234", candidates[0])
	}
	progress := gate.Progress("p1", "slayer")
	if !progress.Unlocked || progress.Current != 11 {
		t.Fatalf("progress = %+v, want unlocked with current 11", progress)
	}
	state := gate.State("p1")
	if len(state) != 1 || !state[0].Unlocked || state[0].Progress != 11 {
		t.Fatalf("state = %+v, want one unlocked entry with progress 11", state)
	}
}

func TestObserveReturnsOnlyNewUnlocks(t *testing.T) {
	gate := newGate()
	if got := gate.Observe(killEvent("p1", "ev-1", 11, 1000)); len(got) != 1 {
		t.Fatalf("first candidates = %+v, want 1", got)
	}
	if got := gate.Observe(killEvent("p1", "ev-2", 2, 2000)); len(got) != 0 {
		t.Fatalf("second candidates = %+v, want none", got)
	}
	if progress := gate.Progress("p1", "slayer"); progress.Current != 13 {
		t.Fatalf("progress = %d, want 13", progress.Current)
	}
}

func TestObserveHonoursRoundCapAndQueuesRest(t *testing.T) {
	gate := impl.NewUnlockGate([]impl.AchievementDef{
		{ID: "grade-1", Metric: "kills", Threshold: 1, Points: 10},
		{ID: "grade-2", Metric: "kills", Threshold: 2, Points: 20},
		{ID: "grade-3", Metric: "kills", Threshold: 3, Points: 30},
	})
	candidates := gate.Observe(killEvent("p1", "ev-1", 5, 1000))
	if len(candidates) != impl.MaxUnlocksPerRound {
		t.Fatalf("candidates = %d, want %d", len(candidates), impl.MaxUnlocksPerRound)
	}
	if candidates[0].Ach != "grade-1" || candidates[1].Ach != "grade-2" {
		t.Fatalf("candidates = %+v, want grade-1 then grade-2", candidates)
	}
	if pending := gate.Pending(); pending != 1 {
		t.Fatalf("pending = %d, want 1", pending)
	}
	rest := gate.Drain()
	if len(rest) != 1 || rest[0].Ach != "grade-3" {
		t.Fatalf("drained = %+v, want grade-3", rest)
	}
	if pending := gate.Pending(); pending != 0 {
		t.Fatalf("pending = %d, want 0", pending)
	}
	if state := gate.State("p1"); len(state) != 3 {
		t.Fatalf("state = %d entries, want 3", len(state))
	}
}

func TestChildStaysLockedWithoutParent(t *testing.T) {
	gate := impl.NewUnlockGate([]impl.AchievementDef{
		{ID: "boss-master", Metric: "boss", Threshold: 2, Points: 40},
		{ID: "runner", Metric: "runs", Threshold: 3, Parent: "boss-master", Points: 20},
	})
	candidates := gate.Observe(impl.ProgressEvent{
		ID:     "ev-1",
		Player: "p1",
		Metric: "runs",
		Delta:  4,
		At:     1000,
	})
	if len(candidates) != 0 {
		t.Fatalf("candidates = %+v, want none while parent is locked", candidates)
	}
	progress := gate.Progress("p1", "runner")
	if progress.Current != 4 || progress.Unlocked {
		t.Fatalf("progress = %+v, want current 4 locked", progress)
	}
}

func TestUnlockRejectsIneligible(t *testing.T) {
	gate := newGate()
	gate.Observe(killEvent("p1", "ev-1", 4, 1000))
	if _, err := gate.Unlock("p1", "slayer", 2000); !errors.Is(err, impl.ErrNotEligible) {
		t.Fatalf("err = %v, want ErrNotEligible", err)
	}
}

func TestUnlockIsIdempotent(t *testing.T) {
	gate := newGate()
	if got := gate.Observe(killEvent("p1", "ev-1", 11, 1000)); len(got) != 1 {
		t.Fatalf("candidates = %+v, want 1", got)
	}
	result, err := gate.Unlock("p1", "slayer", 2000)
	if err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if result.NewlyUnlocked || result.At != 1000 {
		t.Fatalf("result = %+v, want already unlocked at 1000", result)
	}
	result, err = gate.Unlock("p1", "slayer", 3000)
	if err != nil || result.NewlyUnlocked || result.At != 1000 {
		t.Fatalf("second unlock = %+v err = %v, want already unlocked at 1000", result, err)
	}
}

func TestClaimRequiresUnlock(t *testing.T) {
	gate := newGate()
	gate.Observe(killEvent("p1", "ev-1", 4, 1000))
	if _, err := gate.Claim("p1", "slayer"); !errors.Is(err, impl.ErrNotUnlocked) {
		t.Fatalf("err = %v, want ErrNotUnlocked", err)
	}
}

func TestClaimIsIdempotent(t *testing.T) {
	gate := newGate()
	gate.Observe(killEvent("p1", "ev-1", 11, 1000))
	first, err := gate.Claim("p1", "slayer")
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if !first.Granted || first.Points != 50 {
		t.Fatalf("first reward = %+v, want granted with 50 points", first)
	}
	second, err := gate.Claim("p1", "slayer")
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if second.Granted || second.Points != 50 {
		t.Fatalf("second reward = %+v, want not granted with 50 points", second)
	}
}

func TestHiddenAchievementHiddenUntilUnlock(t *testing.T) {
	gate := impl.NewUnlockGate([]impl.AchievementDef{
		{ID: "secret", Metric: "kills", Threshold: 5, Hidden: true, Points: 5},
	})
	if state := gate.State("p1"); len(state) != 0 {
		t.Fatalf("state before unlock = %+v, want empty", state)
	}
	candidates := gate.Observe(killEvent("p1", "ev-1", 7, 1000))
	if len(candidates) != 1 || candidates[0].Ach != "secret" {
		t.Fatalf("candidates = %+v, want secret", candidates)
	}
	state := gate.State("p1")
	if len(state) != 1 || !state[0].Unlocked {
		t.Fatalf("state = %+v, want one unlocked entry", state)
	}
}

func TestRevokeClearsClaim(t *testing.T) {
	gate := newGate()
	gate.Observe(killEvent("p1", "ev-1", 11, 1000))
	if _, err := gate.Claim("p1", "slayer"); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := gate.Revoke("p1", "slayer", "support rollback"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	state := gate.State("p1")
	for _, row := range state {
		if row.Ach == "slayer" && (row.Unlocked || row.Claimed) {
			t.Fatalf("state after revoke = %+v, want slayer locked and unclaimed", row)
		}
	}
	if _, err := gate.Claim("p1", "slayer"); !errors.Is(err, impl.ErrNotUnlocked) {
		t.Fatalf("claim after revoke err = %v, want ErrNotUnlocked", err)
	}
}

func TestUnknownAchievementErrors(t *testing.T) {
	gate := newGate()
	if _, err := gate.Unlock("p1", "ghost", 1000); !errors.Is(err, impl.ErrUnknownAchievement) {
		t.Fatalf("unlock err = %v, want ErrUnknownAchievement", err)
	}
	if _, err := gate.Claim("p1", "ghost"); !errors.Is(err, impl.ErrUnknownAchievement) {
		t.Fatalf("claim err = %v, want ErrUnknownAchievement", err)
	}
	if progress := gate.Progress("p1", "ghost"); progress.Unlocked || progress.Threshold != 0 {
		t.Fatalf("progress = %+v, want zero value", progress)
	}
}

func TestSnapshotRestoreKeepsProgress(t *testing.T) {
	gate := newGate()
	gate.Observe(killEvent("p1", "ev-1", 11, 1000))
	data, err := gate.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("empty snapshot payload")
	}
	restored := newGate()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	progress := restored.Progress("p1", "slayer")
	if progress.Current != 11 || !progress.Unlocked {
		t.Fatalf("progress = %+v, want current 11 unlocked", progress)
	}
	replay := restored.Observe(killEvent("p1", "ev-1", 11, 1000))
	if len(replay) != 0 {
		t.Fatalf("replayed candidates = %+v, want none", replay)
	}
	if progress := restored.Progress("p1", "slayer"); progress.Current != 11 {
		t.Fatalf("progress = %d after replay, want 11", progress.Current)
	}
}

func TestConcurrentObserveCountsEachEventOnce(t *testing.T) {
	gate := impl.NewUnlockGate([]impl.AchievementDef{
		{ID: "grind", Metric: "kills", Threshold: 19, Points: 10},
	})
	const workers = 20
	unlocks := make([]int, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			got := gate.Observe(killEvent("p1", "ev-"+strconv.Itoa(slot), 1, int64(1000+slot)))
			unlocks[slot] = len(got)
		}(i)
	}
	wg.Wait()
	total := 0
	for _, n := range unlocks {
		total += n
	}
	if total != 1 {
		t.Fatalf("unlock events = %d, want 1", total)
	}
	progress := gate.Progress("p1", "grind")
	if progress.Current != 20 || !progress.Unlocked {
		t.Fatalf("progress = %+v, want current 20 unlocked", progress)
	}
}

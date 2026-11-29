package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-a-20"
)

const dayMs = int64(86400000)

// baseNow 落在服务器时区（UTC+8）的正午，远离每天 04:00 的日界。
const baseNow = impl.UnixMilli(1728014400000)

func dayTime(offsetDays int) impl.UnixMilli {
	return impl.UnixMilli(int64(baseNow) + int64(offsetDays)*dayMs)
}

func newSignInCycle() *impl.SignInCycle {
	return impl.NewSignInCycle(impl.SignInConfig{
		CycleDays:         7,
		MakeUpLimit:       2,
		MakeUpBaseCost:    100,
		MakeUpCostStep:    50,
		CutoffMinutes:     240,
		ZoneOffsetMinutes: 480,
	})
}

func TestSignInRecordsFirstDay(t *testing.T) {
	cycle := newSignInCycle()
	result, err := cycle.SignIn("p1", baseNow)
	if err != nil {
		t.Fatalf("sign in: %v", err)
	}
	if result.Player != "p1" || result.Day != cycle.DayOf(baseNow) {
		t.Fatalf("result = %+v, want day %d", result, cycle.DayOf(baseNow))
	}
	if result.Streak != 1 || result.Tier != 1 || result.Reward != 10 || result.AlreadySigned {
		t.Fatalf("result = %+v, want streak 1 tier 1 reward 10", result)
	}
	history := cycle.History("p1")
	if len(history) != 1 || history[0].Day != result.Day || history[0].At != baseNow || history[0].MakeUp {
		t.Fatalf("history = %+v, want one normal record for today", history)
	}
}

func TestSameDaySignInIsIdempotent(t *testing.T) {
	cycle := newSignInCycle()
	if _, err := cycle.SignIn("p1", baseNow); err != nil {
		t.Fatalf("first sign in: %v", err)
	}
	again, err := cycle.SignIn("p1", baseNow+3600000)
	if err != nil {
		t.Fatalf("second sign in: %v", err)
	}
	if !again.AlreadySigned || again.Streak != 1 || again.Reward != 0 {
		t.Fatalf("again = %+v, want already signed streak 1 reward 0", again)
	}
	if history := cycle.History("p1"); len(history) != 1 {
		t.Fatalf("history = %d, want 1", len(history))
	}
}

func TestStreakIncrementsOnConsecutiveDays(t *testing.T) {
	cycle := newSignInCycle()
	want := []int{1, 2, 3}
	for i, streak := range want {
		result, err := cycle.SignIn("p1", dayTime(i))
		if err != nil {
			t.Fatalf("day %d sign in: %v", i, err)
		}
		if result.Streak != streak || result.AlreadySigned {
			t.Fatalf("day %d streak = %d, want %d", i, result.Streak, streak)
		}
	}
}

func TestMissedDayResetsStreakButKeepsTier(t *testing.T) {
	cycle := newSignInCycle()
	if _, err := cycle.SignIn("p1", dayTime(0)); err != nil {
		t.Fatalf("day 0 sign in: %v", err)
	}
	if _, err := cycle.SignIn("p1", dayTime(1)); err != nil {
		t.Fatalf("day 1 sign in: %v", err)
	}
	result, err := cycle.SignIn("p1", dayTime(3))
	if err != nil {
		t.Fatalf("day 3 sign in: %v", err)
	}
	if result.Streak != 1 || result.Tier != 2 || result.Reward != 20 {
		t.Fatalf("result = %+v, want streak 1 tier 2 reward 20", result)
	}
}

func TestHistoryListsSignedDaysInOrder(t *testing.T) {
	cycle := newSignInCycle()
	for i := 0; i < 3; i++ {
		if _, err := cycle.SignIn("p1", dayTime(i)); err != nil {
			t.Fatalf("day %d sign in: %v", i, err)
		}
	}
	history := cycle.History("p1")
	if len(history) != 3 {
		t.Fatalf("history = %d, want 3", len(history))
	}
	for i, record := range history {
		if record.Day != cycle.DayOf(dayTime(i)) || record.At != dayTime(i) || record.MakeUp {
			t.Fatalf("record %d = %+v, want day %d at %d", i, record, cycle.DayOf(dayTime(i)), dayTime(i))
		}
	}
}

func TestMakeUpFillsGapAndKeepsStreak(t *testing.T) {
	cycle := newSignInCycle()
	if _, err := cycle.SignIn("p1", dayTime(0)); err != nil {
		t.Fatalf("day 0 sign in: %v", err)
	}
	if _, err := cycle.SignIn("p1", dayTime(1)); err != nil {
		t.Fatalf("day 1 sign in: %v", err)
	}
	if err := cycle.MakeUp("p1", cycle.DayOf(dayTime(2)), dayTime(3)); err != nil {
		t.Fatalf("make up: %v", err)
	}
	result, err := cycle.SignIn("p1", dayTime(3))
	if err != nil {
		t.Fatalf("day 3 sign in: %v", err)
	}
	if result.Streak != 4 {
		t.Fatalf("streak = %d, want 4", result.Streak)
	}
}

func TestMakeUpLimitEnforced(t *testing.T) {
	cycle := newSignInCycle()
	if _, err := cycle.SignIn("p1", dayTime(0)); err != nil {
		t.Fatalf("day 0 sign in: %v", err)
	}
	if err := cycle.MakeUp("p1", cycle.DayOf(dayTime(1)), dayTime(4)); err != nil {
		t.Fatalf("first make up: %v", err)
	}
	if err := cycle.MakeUp("p1", cycle.DayOf(dayTime(2)), dayTime(4)); err != nil {
		t.Fatalf("second make up: %v", err)
	}
	err := cycle.MakeUp("p1", cycle.DayOf(dayTime(3)), dayTime(4))
	if !errors.Is(err, impl.ErrMakeUpLimit) {
		t.Fatalf("err = %v, want ErrMakeUpLimit", err)
	}
}

func TestMakeUpRejectsOutOfCycleAndFuture(t *testing.T) {
	cycle := newSignInCycle()
	if _, err := cycle.SignIn("p1", dayTime(0)); err != nil {
		t.Fatalf("day 0 sign in: %v", err)
	}
	if err := cycle.MakeUp("p1", cycle.DayOf(dayTime(0))-1, dayTime(4)); !errors.Is(err, impl.ErrMakeUpOutOfCycle) {
		t.Fatalf("out of cycle err = %v, want ErrMakeUpOutOfCycle", err)
	}
	if err := cycle.MakeUp("p1", cycle.DayOf(dayTime(4)), dayTime(4)); !errors.Is(err, impl.ErrInvalidDay) {
		t.Fatalf("current day err = %v, want ErrInvalidDay", err)
	}
	if err := cycle.MakeUp("p1", cycle.DayOf(dayTime(6)), dayTime(4)); !errors.Is(err, impl.ErrInvalidDay) {
		t.Fatalf("future day err = %v, want ErrInvalidDay", err)
	}
}

func TestMakeUpSharesDayKeyWithSignIn(t *testing.T) {
	cycle := newSignInCycle()
	if _, err := cycle.SignIn("p1", dayTime(0)); err != nil {
		t.Fatalf("day 0 sign in: %v", err)
	}
	if err := cycle.MakeUp("p1", cycle.DayOf(dayTime(1)), dayTime(2)); err != nil {
		t.Fatalf("make up: %v", err)
	}
	history := cycle.History("p1")
	if len(history) != 2 {
		t.Fatalf("history = %d, want 2", len(history))
	}
	if history[1].Day != cycle.DayOf(dayTime(1)) || !history[1].MakeUp {
		t.Fatalf("make up record = %+v, want day 1 flagged as make up", history[1])
	}
	if !cycle.Signed("p1", cycle.DayOf(dayTime(1))) {
		t.Fatal("made up day not reported as signed")
	}
	if _, err := cycle.SignIn("p1", dayTime(2)); err != nil {
		t.Fatalf("day 2 sign in: %v", err)
	}
	if history := cycle.History("p1"); len(history) != 3 {
		t.Fatalf("history = %d, want 3", len(history))
	}
}

func TestCycleDayIndexResetsAfterCycleLength(t *testing.T) {
	cycle := newSignInCycle()
	if _, err := cycle.SignIn("p1", dayTime(0)); err != nil {
		t.Fatalf("day 0 sign in: %v", err)
	}
	if _, err := cycle.SignIn("p1", dayTime(1)); err != nil {
		t.Fatalf("day 1 sign in: %v", err)
	}
	view := cycle.Cycle("p1", dayTime(1))
	if view.CycleStart != cycle.DayOf(dayTime(0)) || view.DayOfCycle != 2 {
		t.Fatalf("view = %+v, want cycle start day 0 and day 2 of cycle", view)
	}
	if _, err := cycle.SignIn("p1", dayTime(7)); err != nil {
		t.Fatalf("day 7 sign in: %v", err)
	}
	view = cycle.Cycle("p1", dayTime(7))
	if view.CycleStart != cycle.DayOf(dayTime(7)) || view.DayOfCycle != 1 {
		t.Fatalf("view = %+v, want a new cycle starting on day 7", view)
	}
}

func TestDeadlinePointsAtNextCutoff(t *testing.T) {
	cycle := newSignInCycle()
	if _, err := cycle.SignIn("p1", baseNow); err != nil {
		t.Fatalf("sign in: %v", err)
	}
	day := cycle.DayOf(baseNow)
	want := impl.UnixMilli((int64(day)+1)*dayMs - int64(480-240)*60000)
	if got := cycle.Deadline("p1"); got != want {
		t.Fatalf("deadline = %d, want %d", got, want)
	}
}

func TestResetClearsPlayerState(t *testing.T) {
	cycle := newSignInCycle()
	if _, err := cycle.SignIn("p1", dayTime(0)); err != nil {
		t.Fatalf("day 0 sign in: %v", err)
	}
	if _, err := cycle.SignIn("p1", dayTime(1)); err != nil {
		t.Fatalf("day 1 sign in: %v", err)
	}
	if err := cycle.Reset("p1"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if history := cycle.History("p1"); len(history) != 0 {
		t.Fatalf("history = %d, want 0", len(history))
	}
	result, err := cycle.SignIn("p1", dayTime(2))
	if err != nil {
		t.Fatalf("day 2 sign in: %v", err)
	}
	if result.Streak != 1 || result.Tier != 1 || result.AlreadySigned {
		t.Fatalf("result = %+v, want a fresh streak 1 tier 1", result)
	}
}

func TestConcurrentSignInCountsOnce(t *testing.T) {
	cycle := newSignInCycle()
	const workers = 10
	results := make([]impl.SignInResult, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			results[slot], errs[slot] = cycle.SignIn("p1", baseNow)
		}(i)
	}
	wg.Wait()
	fresh := 0
	already := 0
	for slot, err := range errs {
		if err != nil {
			t.Fatalf("sign in %d: %v", slot, err)
		}
		if results[slot].AlreadySigned {
			already++
		} else {
			fresh++
		}
	}
	if fresh != 1 || already != workers-1 {
		t.Fatalf("fresh = %d already = %d, want 1 and %d", fresh, already, workers-1)
	}
	if history := cycle.History("p1"); len(history) != 1 {
		t.Fatalf("history = %d, want 1", len(history))
	}
}

func TestCycleViewReportsProgress(t *testing.T) {
	cycle := newSignInCycle()
	for i := 0; i < 3; i++ {
		if _, err := cycle.SignIn("p1", dayTime(i)); err != nil {
			t.Fatalf("day %d sign in: %v", i, err)
		}
	}
	view := cycle.Cycle("p1", dayTime(2))
	if view.DayOfCycle != 3 || view.SignedDays != 3 || view.Streak != 3 || view.Tier != 3 {
		t.Fatalf("view = %+v, want day 3 signed 3 streak 3 tier 3", view)
	}
	if view.MakeUpUsed != 0 || view.MakeUpCostNext != 100 {
		t.Fatalf("view = %+v, want no make up and base cost", view)
	}
}

func TestMakeUpCostEscalates(t *testing.T) {
	cycle := newSignInCycle()
	if _, err := cycle.SignIn("p1", dayTime(0)); err != nil {
		t.Fatalf("day 0 sign in: %v", err)
	}
	if err := cycle.MakeUp("p1", cycle.DayOf(dayTime(1)), dayTime(4)); err != nil {
		t.Fatalf("first make up: %v", err)
	}
	view := cycle.Cycle("p1", dayTime(4))
	if view.MakeUpCostNext != 150 {
		t.Fatalf("cost = %d, want 150", view.MakeUpCostNext)
	}
	if err := cycle.MakeUp("p1", cycle.DayOf(dayTime(2)), dayTime(4)); err != nil {
		t.Fatalf("second make up: %v", err)
	}
	view = cycle.Cycle("p1", dayTime(4))
	if view.MakeUpCostNext != 200 || view.MakeUpUsed != 2 {
		t.Fatalf("view = %+v, want cost 200 used 2", view)
	}
}

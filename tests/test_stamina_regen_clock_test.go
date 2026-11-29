package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-a-19"
)

func newPool() *impl.StaminaPool {
	return impl.NewStaminaPool(impl.StaminaConfig{Max: 5, RegenSeconds: 60, MaxCatchUp: 5})
}

func TestNewPlayerStartsFull(t *testing.T) {
	pool := newPool()
	if got := pool.Current("p1", 500000); got != 5 {
		t.Fatalf("current = %d, want 5", got)
	}
	if err := pool.Consume("p1", 3, 1000); err != nil {
		t.Fatalf("consume: %v", err)
	}
	if got := pool.Current("p1", 1000); got != 2 {
		t.Fatalf("current = %d, want 2", got)
	}
	if state := pool.Snapshot("p1"); state.Current != 2 {
		t.Fatalf("snapshot current = %d, want 2", state.Current)
	}
}

func TestConsumeRejectsOverdraft(t *testing.T) {
	pool := newPool()
	if err := pool.Consume("p1", 3, 1000); err != nil {
		t.Fatalf("consume: %v", err)
	}
	if err := pool.Consume("p1", 4, 1000); !errors.Is(err, impl.ErrInsufficientStamina) {
		t.Fatalf("err = %v, want ErrInsufficientStamina", err)
	}
	if got := pool.Current("p1", 1000); got != 2 {
		t.Fatalf("current = %d, want 2", got)
	}
}

func TestConsumeRejectsNonPositiveAmount(t *testing.T) {
	pool := newPool()
	if err := pool.Consume("p1", 0, 1000); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero err = %v, want ErrInvalidAmount", err)
	}
	if err := pool.Consume("p1", -2, 1000); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("negative err = %v, want ErrInvalidAmount", err)
	}
	if got := pool.Current("p1", 1000); got != 5 {
		t.Fatalf("current = %d, want 5", got)
	}
}

func TestAdvanceRegensFixedInterval(t *testing.T) {
	pool := newPool()
	if err := pool.Consume("p1", 5, 0); err != nil {
		t.Fatalf("consume: %v", err)
	}
	events := pool.Advance(3 * 60000)
	if len(events) != 1 {
		t.Fatalf("events = %+v, want 1", events)
	}
	event := events[0]
	if event.Player != "p1" || event.Gained != 3 || event.Current != 3 || event.At != 180000 {
		t.Fatalf("event = %+v, want p1 gained 3 current 3 at 180000", event)
	}
	if got := pool.Current("p1", 180000); got != 3 {
		t.Fatalf("current = %d, want 3", got)
	}
}

func TestAdvanceCapsAtMax(t *testing.T) {
	pool := newPool()
	if err := pool.Consume("p1", 1, 0); err != nil {
		t.Fatalf("consume: %v", err)
	}
	events := pool.Advance(10 * 60000)
	if len(events) != 1 || events[0].Gained != 1 || events[0].Current != 5 {
		t.Fatalf("events = %+v, want one event gained 1 current 5", events)
	}
}

func TestAdvanceHonoursCatchUpBudget(t *testing.T) {
	pool := impl.NewStaminaPool(impl.StaminaConfig{Max: 5, RegenSeconds: 60, MaxCatchUp: 2})
	if err := pool.Consume("p1", 5, 0); err != nil {
		t.Fatalf("consume: %v", err)
	}
	events := pool.Advance(5 * 60000)
	if len(events) != 1 || events[0].Gained != 2 || events[0].Current != 2 {
		t.Fatalf("events = %+v, want one event gained 2 current 2", events)
	}
}

func TestAdvanceOnClockBackwardsWarns(t *testing.T) {
	pool := newPool()
	if err := pool.Consume("p1", 5, 0); err != nil {
		t.Fatalf("consume: %v", err)
	}
	if events := pool.Advance(60000); len(events) != 1 {
		t.Fatalf("events = %+v, want 1", events)
	}
	events := pool.Advance(30000)
	if len(events) != 0 {
		t.Fatalf("events = %+v, want none after a clock rewind", events)
	}
	if warnings := pool.Warnings("p1"); warnings != 1 {
		t.Fatalf("warnings = %d, want 1", warnings)
	}
	if got := pool.Current("p1", 30000); got != 1 {
		t.Fatalf("current = %d, want 1", got)
	}
}

func TestAdvanceSkipsFullPlayers(t *testing.T) {
	pool := newPool()
	if err := pool.Consume("p-a", 2, 0); err != nil {
		t.Fatalf("consume p-a: %v", err)
	}
	if err := pool.Consume("p-b", 5, 0); err != nil {
		t.Fatalf("consume p-b: %v", err)
	}
	if err := pool.Consume("p-mute", 2, 0); err != nil {
		t.Fatalf("consume p-mute: %v", err)
	}
	if _, err := pool.Grant("p-mute", 5); err != nil {
		t.Fatalf("grant p-mute: %v", err)
	}
	events := pool.Advance(60000)
	if len(events) != 2 {
		t.Fatalf("events = %+v, want 2", events)
	}
	for _, event := range events {
		if event.Player == "p-mute" {
			t.Fatalf("full player regenerated: %+v", event)
		}
	}
	if got := pool.Current("p-mute", 120000); got != 5 {
		t.Fatalf("full player current = %d, want 5", got)
	}
}

func TestAdvanceEventOrderByPlayer(t *testing.T) {
	pool := newPool()
	if err := pool.Consume("p-b", 5, 0); err != nil {
		t.Fatalf("consume p-b: %v", err)
	}
	if err := pool.Consume("p-a", 5, 0); err != nil {
		t.Fatalf("consume p-a: %v", err)
	}
	events := pool.Advance(60000)
	if len(events) != 2 {
		t.Fatalf("events = %+v, want 2", events)
	}
	if events[0].Player != "p-a" || events[1].Player != "p-b" {
		t.Fatalf("order = %s,%s want p-a,p-b", events[0].Player, events[1].Player)
	}
}

func TestGrantCapsAtMax(t *testing.T) {
	pool := newPool()
	if err := pool.Consume("p1", 2, 0); err != nil {
		t.Fatalf("consume: %v", err)
	}
	current, err := pool.Grant("p1", 5)
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if current != 5 {
		t.Fatalf("grant returned %d, want 5", current)
	}
	if got := pool.Current("p1", 0); got != 5 {
		t.Fatalf("current = %d, want 5", got)
	}
	if _, err := pool.Grant("p1", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero grant err = %v, want ErrInvalidAmount", err)
	}
}

func TestSetCapRaisesCeiling(t *testing.T) {
	pool := impl.NewStaminaPool(impl.StaminaConfig{Max: 3, RegenSeconds: 60, MaxCatchUp: 5})
	if err := pool.Consume("p1", 1, 0); err != nil {
		t.Fatalf("consume: %v", err)
	}
	if err := pool.SetCap("p1", 6); err != nil {
		t.Fatalf("set cap: %v", err)
	}
	if limit := pool.Cap("p1"); limit != 6 {
		t.Fatalf("cap = %d, want 6", limit)
	}
	if err := pool.SetCap("p1", 0); !errors.Is(err, impl.ErrInvalidCap) {
		t.Fatalf("zero cap err = %v, want ErrInvalidCap", err)
	}
	events := pool.Advance(4 * 60000)
	if len(events) != 1 || events[0].Gained != 4 || events[0].Current != 6 {
		t.Fatalf("events = %+v, want one event gained 4 current 6", events)
	}
}

func TestSnapshotCapturesCurrentAndCap(t *testing.T) {
	pool := newPool()
	if err := pool.Consume("p1", 3, 1000); err != nil {
		t.Fatalf("consume: %v", err)
	}
	if events := pool.Advance(61000); len(events) != 1 {
		t.Fatalf("events = %+v, want 1", events)
	}
	state := pool.Snapshot("p1")
	if state.Player != "p1" || state.Current != 3 || state.Cap != 5 || state.Warnings != 0 {
		t.Fatalf("state = %+v, want p1 current 3 cap 5 warnings 0", state)
	}
}

func TestRestoreResumesFromAnchor(t *testing.T) {
	source := newPool()
	if err := source.Consume("p1", 5, 0); err != nil {
		t.Fatalf("consume: %v", err)
	}
	if events := source.Advance(60000); len(events) != 1 {
		t.Fatalf("events = %+v, want 1", events)
	}
	state := source.Snapshot("p1")
	restored := newPool()
	if err := restored.Restore(state); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := restored.Current("p1", 180000); got != 3 {
		t.Fatalf("current = %d, want 3", got)
	}
}

func TestConcurrentConsumeNeverOverdraws(t *testing.T) {
	pool := newPool()
	const workers = 10
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			errs[slot] = pool.Consume("p1", 1, 0)
		}(i)
	}
	wg.Wait()
	accepted := 0
	rejected := 0
	for _, err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrInsufficientStamina):
			rejected++
		default:
			t.Fatalf("unexpected err: %v", err)
		}
	}
	if accepted != 5 || rejected != 5 {
		t.Fatalf("accepted = %d rejected = %d, want 5 and 5", accepted, rejected)
	}
	if got := pool.Current("p1", 0); got != 0 {
		t.Fatalf("current = %d, want 0", got)
	}
}

func TestConsumeSettlesRegenFirst(t *testing.T) {
	pool := newPool()
	if err := pool.Consume("p1", 5, 0); err != nil {
		t.Fatalf("consume: %v", err)
	}
	if err := pool.Consume("p1", 1, 2*60000); err != nil {
		t.Fatalf("consume after regen: %v", err)
	}
	if got := pool.Current("p1", 2*60000); got != 1 {
		t.Fatalf("current = %d, want 1", got)
	}
}

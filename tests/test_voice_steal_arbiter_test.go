package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-c-01"
)

func newVoice(capacity int) *impl.Voice {
	return impl.NewVoice(impl.PoolCaps{
		Capacity:         capacity,
		MaxStealsPerTick: 4,
		DefaultRampMs:    100,
		MaxPriority:      15,
	})
}

func voiceRequest(priority int) impl.VoiceRequest {
	return impl.VoiceRequest{Priority: priority, AgeMs: 10, RampMs: 0, Volume: 0.8}
}

func mustAcquire(t *testing.T, v *impl.Voice, priority int) impl.VoiceID {
	t.Helper()
	id, err := v.Acquire(voiceRequest(priority))
	if err != nil {
		t.Fatalf("acquire priority %d: %v", priority, err)
	}
	return id
}

func TestAcquireAllocatesSequentialIDs(t *testing.T) {
	v := newVoice(3)
	first := mustAcquire(t, v, 5)
	second := mustAcquire(t, v, 5)
	third := mustAcquire(t, v, 5)
	if first != 1 || second != 2 || third != 3 {
		t.Fatalf("ids = %d,%d,%d, want 1,2,3", first, second, third)
	}
	for _, id := range []impl.VoiceID{first, second, third} {
		state, ok := v.State(id)
		if !ok || state != impl.VoiceActive {
			t.Fatalf("voice %d state = %v ok = %v, want active", id, state, ok)
		}
	}
	info, ok := v.Info(first)
	if !ok || info.Slot != 0 || info.Priority != 5 || info.Volume != 0.8 {
		t.Fatalf("info = %+v ok = %v, want slot 0 priority 5 volume 0.8", info, ok)
	}
	stats := v.Stats()
	if stats.Capacity != 3 || stats.Active != 3 || stats.Free != 0 || stats.Stealing != 0 || stats.Ramping != 0 {
		t.Fatalf("stats = %+v, want 3 active voices in 3 slots", stats)
	}
}

func TestAcquireRejectsInvalidRequest(t *testing.T) {
	v := newVoice(2)
	if _, err := v.Acquire(impl.VoiceRequest{Priority: 16, AgeMs: 1, Volume: 0.5}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("priority 16: want ErrInvalidRequest, got %v", err)
	}
	if _, err := v.Acquire(impl.VoiceRequest{Priority: -1, AgeMs: 1, Volume: 0.5}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("priority -1: want ErrInvalidRequest, got %v", err)
	}
	if _, err := v.Acquire(impl.VoiceRequest{Priority: 1, AgeMs: -5, Volume: 0.5}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative age: want ErrInvalidRequest, got %v", err)
	}
	if _, err := v.Acquire(impl.VoiceRequest{Priority: 1, AgeMs: 1, Volume: 1.5}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("volume 1.5: want ErrInvalidRequest, got %v", err)
	}
	if _, err := v.Acquire(impl.VoiceRequest{Priority: 1, AgeMs: 1, RampMs: 6000, Volume: 0.5}); !errors.Is(err, impl.ErrInvalidRamp) {
		t.Fatalf("ramp 6000: want ErrInvalidRamp, got %v", err)
	}
	if _, err := v.Acquire(impl.VoiceRequest{Priority: 1, AgeMs: 1, RampMs: -1, Volume: 0.5}); !errors.Is(err, impl.ErrInvalidRamp) {
		t.Fatalf("ramp -1: want ErrInvalidRamp, got %v", err)
	}
	if got := v.Stats().Active; got != 0 {
		t.Fatalf("active = %d after rejects, want 0", got)
	}
}

func TestAcquireRejectsWhenNoVictim(t *testing.T) {
	v := newVoice(2)
	mustAcquire(t, v, 5)
	mustAcquire(t, v, 5)
	if _, err := v.Acquire(voiceRequest(5)); !errors.Is(err, impl.ErrNoVictim) {
		t.Fatalf("equal priority: want ErrNoVictim, got %v", err)
	}
	if _, err := v.Acquire(voiceRequest(4)); !errors.Is(err, impl.ErrNoVictim) {
		t.Fatalf("lower priority: want ErrNoVictim, got %v", err)
	}
	if got := v.Stats().Active; got != 2 {
		t.Fatalf("active = %d, want 2", got)
	}
}

func TestAcquireStealsLowerPriority(t *testing.T) {
	v := newVoice(1)
	victim := mustAcquire(t, v, 1)
	successor := mustAcquire(t, v, 9)
	if state, ok := v.State(victim); !ok || state != impl.VoiceStealing {
		t.Fatalf("victim state = %v ok = %v, want stealing", state, ok)
	}
	if state, ok := v.State(successor); !ok || state != impl.VoiceRamping {
		t.Fatalf("successor state = %v ok = %v, want ramping", state, ok)
	}
	info, ok := v.Info(successor)
	if !ok || info.RampEnd != 100 || info.Slot != 0 {
		t.Fatalf("successor info = %+v ok = %v, want ramp end 100 on slot 0", info, ok)
	}
	stats := v.Stats()
	if stats.Active != 0 || stats.Stealing != 1 || stats.Ramping != 1 || stats.Free != 0 || stats.Steals != 1 {
		t.Fatalf("stats = %+v, want one stealing and one ramping voice", stats)
	}
}

func TestAcquireRespectsStealQuota(t *testing.T) {
	v := impl.NewVoice(impl.PoolCaps{Capacity: 2, MaxStealsPerTick: 1, DefaultRampMs: 100, MaxPriority: 15})
	first := mustAcquire(t, v, 1)
	second := mustAcquire(t, v, 2)
	mustAcquire(t, v, 9)
	if _, err := v.Acquire(voiceRequest(9)); !errors.Is(err, impl.ErrStealQuotaExhausted) {
		t.Fatalf("second steal in a tick: want ErrStealQuotaExhausted, got %v", err)
	}
	if state, ok := v.State(first); !ok || state != impl.VoiceStealing {
		t.Fatalf("first victim state = %v ok = %v, want stealing", state, ok)
	}
	if state, ok := v.State(second); !ok || state != impl.VoiceActive {
		t.Fatalf("second voice state = %v ok = %v, want still active", state, ok)
	}
	if got := v.Stats().Steals; got != 1 {
		t.Fatalf("steals = %d, want 1", got)
	}
}

func TestStealManualStartsRamp(t *testing.T) {
	v := newVoice(2)
	id := mustAcquire(t, v, 5)
	if err := v.Steal(id, 40); err != nil {
		t.Fatalf("manual steal: %v", err)
	}
	state, ok := v.State(id)
	if !ok || state != impl.VoiceStealing {
		t.Fatalf("state = %v ok = %v, want stealing", state, ok)
	}
	info, ok := v.Info(id)
	if !ok || info.RampEnd != 40 {
		t.Fatalf("info = %+v ok = %v, want ramp end 40", info, ok)
	}
	if got := v.Stats().Steals; got != 1 {
		t.Fatalf("steals = %d, want 1", got)
	}
}

func TestStealUnknownVoice(t *testing.T) {
	v := newVoice(2)
	if err := v.Steal(99, 10); !errors.Is(err, impl.ErrUnknownVoice) {
		t.Fatalf("steal unknown: want ErrUnknownVoice, got %v", err)
	}
	if err := v.Release(99); !errors.Is(err, impl.ErrUnknownVoice) {
		t.Fatalf("release unknown: want ErrUnknownVoice, got %v", err)
	}
	if err := v.Steal(1, 6000); err != nil {
		// the voice does not exist, so the unknown check wins; either way no panic
		if !errors.Is(err, impl.ErrUnknownVoice) {
			t.Fatalf("steal unknown with long ramp: got %v", err)
		}
	}
}

func TestReleaseFreesSlot(t *testing.T) {
	v := newVoice(1)
	id := mustAcquire(t, v, 3)
	if err := v.Release(id); err != nil {
		t.Fatalf("release: %v", err)
	}
	if _, ok := v.State(id); ok {
		t.Fatalf("released voice must be gone")
	}
	stats := v.Stats()
	if stats.Active != 0 || stats.Free != 1 {
		t.Fatalf("stats = %+v, want an empty pool", stats)
	}
	next := mustAcquire(t, v, 3)
	if next != 2 {
		t.Fatalf("next id = %d, want 2", next)
	}
	if state, ok := v.State(next); !ok || state != impl.VoiceActive {
		t.Fatalf("next state = %v ok = %v, want active", state, ok)
	}
}

func TestReleaseBusyVoice(t *testing.T) {
	v := newVoice(1)
	victim := mustAcquire(t, v, 1)
	successor := mustAcquire(t, v, 9)
	if err := v.Release(successor); !errors.Is(err, impl.ErrVoiceBusy) {
		t.Fatalf("release ramping voice: want ErrVoiceBusy, got %v", err)
	}
	if err := v.Release(victim); !errors.Is(err, impl.ErrVoiceBusy) {
		t.Fatalf("release stealing voice: want ErrVoiceBusy, got %v", err)
	}
	if got := v.Stats().Free; got != 0 {
		t.Fatalf("free = %d, want 0", got)
	}
}

func TestTickCompletesRamp(t *testing.T) {
	v := newVoice(1)
	victim := mustAcquire(t, v, 1)
	successor := mustAcquire(t, v, 9)
	if n := v.Tick(50); n != 0 {
		t.Fatalf("tick 50 completed %d ramps, want 0", n)
	}
	if state, ok := v.State(successor); !ok || state != impl.VoiceRamping {
		t.Fatalf("mid ramp state = %v ok = %v, want ramping", state, ok)
	}
	if n := v.Tick(100); n != 1 {
		t.Fatalf("tick 100 completed %d ramps, want 1", n)
	}
	if _, ok := v.State(victim); ok {
		t.Fatalf("victim must be gone once the ramp finished")
	}
	if state, ok := v.State(successor); !ok || state != impl.VoiceActive {
		t.Fatalf("successor state = %v ok = %v, want active", state, ok)
	}
	stats := v.Stats()
	if stats.Active != 1 || stats.Stealing != 0 || stats.Ramping != 0 || stats.Free != 0 {
		t.Fatalf("stats = %+v, want one active voice", stats)
	}
	if got := v.NowMs(); got != 100 {
		t.Fatalf("now = %d, want 100", got)
	}
	if n := v.Tick(99); n != 0 {
		t.Fatalf("regressed tick completed %d ramps, want 0", n)
	}
	if got := v.NowMs(); got != 100 {
		t.Fatalf("clock moved back to %d", got)
	}
}

func TestTickResetsStealQuota(t *testing.T) {
	v := impl.NewVoice(impl.PoolCaps{Capacity: 2, MaxStealsPerTick: 1, DefaultRampMs: 100, MaxPriority: 15})
	first := mustAcquire(t, v, 1)
	second := mustAcquire(t, v, 2)
	mustAcquire(t, v, 9)
	if _, err := v.Acquire(voiceRequest(9)); !errors.Is(err, impl.ErrStealQuotaExhausted) {
		t.Fatalf("second steal: want ErrStealQuotaExhausted, got %v", err)
	}
	if n := v.Tick(1); n != 0 {
		t.Fatalf("tick completed %d ramps, want 0", n)
	}
	next := mustAcquire(t, v, 9)
	if state, ok := v.State(next); !ok || state != impl.VoiceRamping {
		t.Fatalf("next state = %v ok = %v, want ramping", state, ok)
	}
	if state, ok := v.State(second); !ok || state != impl.VoiceStealing {
		t.Fatalf("second victim state = %v ok = %v, want stealing", state, ok)
	}
	if state, ok := v.State(first); !ok || state != impl.VoiceStealing {
		t.Fatalf("first victim state = %v ok = %v, want stealing", state, ok)
	}
}

func TestSetCapacityShrink(t *testing.T) {
	v := newVoice(4)
	for i := 0; i < 4; i++ {
		mustAcquire(t, v, 1+i)
	}
	if err := v.SetCapacity(2); err != nil {
		t.Fatalf("shrink: %v", err)
	}
	if got := v.Capacity(); got != 2 {
		t.Fatalf("capacity = %d, want 2", got)
	}
	stats := v.Stats()
	if stats.Capacity != 2 || stats.Active != 2 || stats.Free != 0 {
		t.Fatalf("stats = %+v, want two active voices in two slots", stats)
	}
	if state, ok := v.State(1); !ok || state != impl.VoiceActive {
		t.Fatalf("voice 1 state = %v ok = %v, want active", state, ok)
	}
	if _, ok := v.State(3); ok {
		t.Fatalf("voice 3 must be dropped by the shrink")
	}
	if _, ok := v.State(4); ok {
		t.Fatalf("voice 4 must be dropped by the shrink")
	}
	if err := v.SetCapacity(0); !errors.Is(err, impl.ErrInvalidCapacity) {
		t.Fatalf("capacity 0: want ErrInvalidCapacity, got %v", err)
	}
	if err := v.SetCapacity(257); !errors.Is(err, impl.ErrInvalidCapacity) {
		t.Fatalf("capacity 257: want ErrInvalidCapacity, got %v", err)
	}
}

func TestSetCapacityGrow(t *testing.T) {
	v := newVoice(1)
	mustAcquire(t, v, 2)
	if err := v.SetCapacity(3); err != nil {
		t.Fatalf("grow: %v", err)
	}
	stats := v.Stats()
	if stats.Capacity != 3 || stats.Active != 1 || stats.Free != 2 {
		t.Fatalf("stats = %+v, want one active voice and two free slots", stats)
	}
	mustAcquire(t, v, 2)
	mustAcquire(t, v, 2)
	if got := v.Stats().Active; got != 3 {
		t.Fatalf("active = %d, want 3", got)
	}
}

func TestSnapshotRestoreRamp(t *testing.T) {
	v := newVoice(1)
	victim := mustAcquire(t, v, 1)
	successor := mustAcquire(t, v, 9)
	snap := v.Snapshot()
	if len(snap.Slots) != 1 {
		t.Fatalf("snapshot slots = %d, want 1", len(snap.Slots))
	}
	slot := snap.Slots[0]
	if slot.State != impl.VoiceRamping || slot.ID != victim || slot.Pending != successor || slot.RampEnd != 100 {
		t.Fatalf("snapshot slot = %+v, want ramping slot with victim %d and successor %d", slot, victim, successor)
	}
	before := v.Stats()
	restored := newVoice(1)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if state, ok := restored.State(victim); !ok || state != impl.VoiceStealing {
		t.Fatalf("restored victim state = %v ok = %v, want stealing", state, ok)
	}
	if state, ok := restored.State(successor); !ok || state != impl.VoiceRamping {
		t.Fatalf("restored successor state = %v ok = %v, want ramping", state, ok)
	}
	if got := restored.Stats(); got != before {
		t.Fatalf("stats after restore = %+v, want %+v", got, before)
	}
	if n := restored.Tick(100); n != 1 {
		t.Fatalf("restored tick completed %d ramps, want 1", n)
	}
	if state, ok := restored.State(successor); !ok || state != impl.VoiceActive {
		t.Fatalf("restored successor state = %v ok = %v, want active", state, ok)
	}
}

func TestConcurrentAcquireRespectsCapacity(t *testing.T) {
	v := impl.NewVoice(impl.PoolCaps{Capacity: 5, MaxStealsPerTick: 8, DefaultRampMs: 100, MaxPriority: 15})
	const workers = 20
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = v.Acquire(voiceRequest(5))
		}(i)
	}
	wg.Wait()
	granted := 0
	noVictim := 0
	for i := 0; i < workers; i++ {
		switch {
		case errs[i] == nil:
			granted++
		case errors.Is(errs[i], impl.ErrNoVictim):
			noVictim++
		}
	}
	if granted != 5 || noVictim != 15 {
		t.Fatalf("granted = %d no victim = %d, want 5 and 15", granted, noVictim)
	}
	stats := v.Stats()
	if stats.Active != 5 || stats.Free != 0 {
		t.Fatalf("stats = %+v, want five active voices", stats)
	}
}

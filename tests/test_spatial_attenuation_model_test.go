package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-c-11"
)

func newAtten() *impl.Attenuation {
	return impl.NewAttenuation(impl.SpatialConfig{
		MaxSources:       8,
		MaxRecalcPerTick: 8,
		SmoothingDelta:   0,
		FloorGain:        0.05,
	})
}

func linearModel() impl.RolloffModel {
	return impl.RolloffModel{Kind: impl.RolloffLinear, MinDistance: 1, MaxDistance: 5, RolloffFactor: 1}
}

func listenOrigin(t *testing.T, a *impl.Attenuation) {
	t.Helper()
	if err := a.SetListener(impl.Vec3{}, impl.Vec3{Z: -1}); err != nil {
		t.Fatalf("set listener: %v", err)
	}
}

func near(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("%s want %.9f got %.9f", label, want, got)
	}
}

func TestSetListenerRejectsBadForward(t *testing.T) {
	a := newAtten()
	if err := a.SetListener(impl.Vec3{}, impl.Vec3{}); !errors.Is(err, impl.ErrBadListener) {
		t.Fatalf("zero forward want ErrBadListener, got %v", err)
	}
	if err := a.SetListener(impl.Vec3{}, impl.Vec3{X: math.NaN(), Z: -1}); !errors.Is(err, impl.ErrBadListener) {
		t.Fatalf("nan forward want ErrBadListener, got %v", err)
	}
	if err := a.SetListener(impl.Vec3{}, impl.Vec3{Y: 1}); !errors.Is(err, impl.ErrBadListener) {
		t.Fatalf("forward parallel to up want ErrBadListener, got %v", err)
	}
	if err := a.SetListener(impl.Vec3{}, impl.Vec3{Z: -1}); err != nil {
		t.Fatalf("valid listener rejected: %v", err)
	}
	mix, err := a.Mix(0)
	if err != nil {
		t.Fatalf("mix with no sources: %v", err)
	}
	if len(mix) != 0 {
		t.Fatalf("no sources want empty mix, got %d", len(mix))
	}
}

func TestMixRequiresListener(t *testing.T) {
	a := newAtten()
	if err := a.UpsertSource("s", impl.Vec3{Z: -2}, linearModel()); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if _, err := a.Mix(0); !errors.Is(err, impl.ErrNoListener) {
		t.Fatalf("missing listener want ErrNoListener, got %v", err)
	}
}

func TestUpsertRejectsBadSource(t *testing.T) {
	a := newAtten()
	listenOrigin(t, a)
	if err := a.UpsertSource("", impl.Vec3{Z: -2}, linearModel()); !errors.Is(err, impl.ErrBadSource) {
		t.Fatalf("empty id want ErrBadSource, got %v", err)
	}
	if err := a.UpsertSource("nan", impl.Vec3{X: math.Inf(1)}, linearModel()); !errors.Is(err, impl.ErrBadSource) {
		t.Fatalf("infinite pos want ErrBadSource, got %v", err)
	}
	bogus := linearModel()
	bogus.Kind = "exponential"
	if err := a.UpsertSource("kind", impl.Vec3{Z: -2}, bogus); !errors.Is(err, impl.ErrBadModel) {
		t.Fatalf("unknown kind want ErrBadModel, got %v", err)
	}
	zeroMin := linearModel()
	zeroMin.MinDistance = 0
	if err := a.UpsertSource("min", impl.Vec3{Z: -2}, zeroMin); !errors.Is(err, impl.ErrBadModel) {
		t.Fatalf("zero min distance want ErrBadModel, got %v", err)
	}
	badRange := linearModel()
	badRange.MaxDistance = 1
	if err := a.UpsertSource("range", impl.Vec3{Z: -2}, badRange); !errors.Is(err, impl.ErrBadModel) {
		t.Fatalf("max not above min want ErrBadModel, got %v", err)
	}
	badFactor := linearModel()
	badFactor.RolloffFactor = 0
	if err := a.UpsertSource("factor", impl.Vec3{Z: -2}, badFactor); !errors.Is(err, impl.ErrBadModel) {
		t.Fatalf("zero rolloff want ErrBadModel, got %v", err)
	}
	if a.SourceCount() != 0 {
		t.Fatalf("rejected sources must not be stored, got %d", a.SourceCount())
	}
}

func TestUpsertLimitsAndRemove(t *testing.T) {
	a := impl.NewAttenuation(impl.SpatialConfig{
		MaxSources:       2,
		MaxRecalcPerTick: 2,
		FloorGain:        0.05,
	})
	listenOrigin(t, a)
	if err := a.UpsertSource("a", impl.Vec3{Z: -2}, linearModel()); err != nil {
		t.Fatalf("upsert a: %v", err)
	}
	if err := a.UpsertSource("b", impl.Vec3{Z: -2}, linearModel()); err != nil {
		t.Fatalf("upsert b: %v", err)
	}
	if err := a.UpsertSource("c", impl.Vec3{Z: -2}, linearModel()); !errors.Is(err, impl.ErrTooManySources) {
		t.Fatalf("over MaxSources want ErrTooManySources, got %v", err)
	}
	if err := a.UpsertSource("a", impl.Vec3{Z: -3}, linearModel()); err != nil {
		t.Fatalf("replace existing source must be allowed: %v", err)
	}
	if err := a.RemoveSource("b"); err != nil {
		t.Fatalf("remove b: %v", err)
	}
	if a.SourceCount() != 1 {
		t.Fatalf("count want 1 got %d", a.SourceCount())
	}
	if err := a.RemoveSource("b"); err != nil {
		t.Fatalf("repeated remove must be idempotent, got %v", err)
	}
	if a.SourceCount() != 1 {
		t.Fatalf("idempotent remove changed count to %d", a.SourceCount())
	}
}

func TestMixAttenuationLinear(t *testing.T) {
	a := newAtten()
	listenOrigin(t, a)
	if err := a.UpsertSource("s", impl.Vec3{Z: -2}, linearModel()); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	mix, err := a.Mix(0)
	if err != nil {
		t.Fatalf("mix: %v", err)
	}
	if len(mix) != 1 {
		t.Fatalf("mix want 1 got %d", len(mix))
	}
	got := mix[0]
	near(t, "gain", got.Gain, 0.7625)
	near(t, "pan", got.Pan, 0)
	near(t, "left", got.Left, 0.7625*math.Cos(math.Pi/4))
	near(t, "right", got.Right, 0.7625*math.Sin(math.Pi/4))
	if got.Stale {
		t.Fatal("first mix must not be stale")
	}
	if got.ID != "s" {
		t.Fatalf("id want s got %q", got.ID)
	}
}

func TestMixAttenuationInverse(t *testing.T) {
	a := newAtten()
	listenOrigin(t, a)
	model := impl.RolloffModel{Kind: impl.RolloffInverse, MinDistance: 2, MaxDistance: 10, RolloffFactor: 2}
	if err := a.UpsertSource("s", impl.Vec3{Z: -4}, model); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	mix, err := a.Mix(0)
	if err != nil {
		t.Fatalf("mix: %v", err)
	}
	near(t, "inverse gain", mix[0].Gain, 1.0/3.0)
	if math.Abs(mix[0].Left*mix[0].Left+mix[0].Right*mix[0].Right-mix[0].Gain*mix[0].Gain) > 1e-9 {
		t.Fatalf("pan law broke gain power: %+v", mix[0])
	}
}

func TestMixClampsDistanceBands(t *testing.T) {
	a := newAtten()
	listenOrigin(t, a)
	model := impl.RolloffModel{Kind: impl.RolloffLinear, MinDistance: 2, MaxDistance: 10, RolloffFactor: 1}
	if err := a.UpsertSource("s", impl.Vec3{Z: -1}, model); err != nil {
		t.Fatalf("upsert near: %v", err)
	}
	mix, err := a.Mix(0)
	if err != nil {
		t.Fatalf("mix near: %v", err)
	}
	near(t, "inside min distance gain", mix[0].Gain, 1)
	near(t, "inside min distance pan", mix[0].Pan, 0)
	if err := a.UpsertSource("s", impl.Vec3{Z: -20}, model); err != nil {
		t.Fatalf("upsert far: %v", err)
	}
	mix, err = a.Mix(1)
	if err != nil {
		t.Fatalf("mix far: %v", err)
	}
	near(t, "beyond max distance gain", mix[0].Gain, 0.05)
}

func TestMixPanRight(t *testing.T) {
	a := newAtten()
	listenOrigin(t, a)
	model := impl.RolloffModel{Kind: impl.RolloffLinear, MinDistance: 2, MaxDistance: 20, RolloffFactor: 1}
	if err := a.UpsertSource("right", impl.Vec3{X: 10}, model); err != nil {
		t.Fatalf("upsert right: %v", err)
	}
	if err := a.UpsertSource("left", impl.Vec3{X: -10}, model); err != nil {
		t.Fatalf("upsert left: %v", err)
	}
	mix, err := a.Mix(0)
	if err != nil {
		t.Fatalf("mix: %v", err)
	}
	if len(mix) != 2 {
		t.Fatalf("mix want 2 got %d", len(mix))
	}
	byID := map[string]impl.SpatialGain{mix[0].ID: mix[0], mix[1].ID: mix[1]}
	right := byID["right"]
	left := byID["left"]
	near(t, "right pan", right.Pan, 1)
	near(t, "right left gain", right.Left, 0)
	near(t, "right right gain", right.Right, right.Gain)
	near(t, "left pan", left.Pan, -1)
	near(t, "left left gain", left.Left, left.Gain)
	near(t, "left right gain", left.Right, 0)
	near(t, "right gain", right.Gain, 1-0.95*8.0/18.0)
}

func TestMixSortsAndGainLookup(t *testing.T) {
	a := newAtten()
	listenOrigin(t, a)
	if err := a.UpsertSource("b", impl.Vec3{Z: -2}, linearModel()); err != nil {
		t.Fatalf("upsert b: %v", err)
	}
	if err := a.UpsertSource("a", impl.Vec3{Z: -2}, linearModel()); err != nil {
		t.Fatalf("upsert a: %v", err)
	}
	names := a.Sources()
	if len(names) != 2 || names[0] != "a" || names[1] != "b" {
		t.Fatalf("sources must be sorted, got %v", names)
	}
	mix, err := a.Mix(0)
	if err != nil {
		t.Fatalf("mix: %v", err)
	}
	if len(mix) != 2 || mix[0].ID != "a" || mix[1].ID != "b" {
		t.Fatalf("mix must be sorted by id, got %+v", mix)
	}
	cached, ok := a.Gain("a")
	if !ok {
		t.Fatal("gain lookup for a must succeed")
	}
	near(t, "cached gain", cached.Gain, 0.7625)
	if _, ok := a.Gain("missing"); ok {
		t.Fatal("unknown source must not resolve")
	}
}

func TestMixRejectsOutOfOrderTick(t *testing.T) {
	a := newAtten()
	listenOrigin(t, a)
	if err := a.UpsertSource("s", impl.Vec3{Z: -2}, linearModel()); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if _, err := a.Mix(5); err != nil {
		t.Fatalf("mix 5: %v", err)
	}
	if _, err := a.Mix(5); err != nil {
		t.Fatalf("repeating the same tick must be allowed: %v", err)
	}
	if _, err := a.Mix(4); !errors.Is(err, impl.ErrBadTick) {
		t.Fatalf("rewound tick want ErrBadTick, got %v", err)
	}
	if _, err := a.Mix(-1); !errors.Is(err, impl.ErrBadTick) {
		t.Fatalf("negative tick want ErrBadTick, got %v", err)
	}
}

func TestSmoothingStepsTowardTarget(t *testing.T) {
	a := impl.NewAttenuation(impl.SpatialConfig{
		MaxSources:       8,
		MaxRecalcPerTick: 8,
		SmoothingDelta:   0.2,
		FloorGain:        0.05,
	})
	listenOrigin(t, a)
	if err := a.UpsertSource("s", impl.Vec3{Z: -2}, linearModel()); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	mix, err := a.Mix(0)
	if err != nil {
		t.Fatalf("mix 0: %v", err)
	}
	near(t, "initial gain", mix[0].Gain, 0.7625)
	if err := a.SetSmoothing(-0.5); !errors.Is(err, impl.ErrBadSmoothing) {
		t.Fatalf("negative smoothing want ErrBadSmoothing, got %v", err)
	}
	if err := a.UpsertSource("s", impl.Vec3{Z: -100}, linearModel()); err != nil {
		t.Fatalf("upsert far: %v", err)
	}
	mix, err = a.Mix(1)
	if err != nil {
		t.Fatalf("mix 1: %v", err)
	}
	near(t, "first step", mix[0].Gain, 0.5625)
	mix, err = a.Mix(2)
	if err != nil {
		t.Fatalf("mix 2: %v", err)
	}
	near(t, "second step", mix[0].Gain, 0.3625)
	if err := a.SetSmoothing(0); err != nil {
		t.Fatalf("clear smoothing: %v", err)
	}
	if err := a.UpsertSource("s", impl.Vec3{Z: -100}, linearModel()); err != nil {
		t.Fatalf("upsert far again: %v", err)
	}
	mix, err = a.Mix(3)
	if err != nil {
		t.Fatalf("mix 3: %v", err)
	}
	near(t, "unlimited step", mix[0].Gain, 0.05)
}

func TestStaleBudgetAndCachedGain(t *testing.T) {
	a := impl.NewAttenuation(impl.SpatialConfig{
		MaxSources:       8,
		MaxRecalcPerTick: 1,
		FloorGain:        0.05,
	})
	listenOrigin(t, a)
	if err := a.UpsertSource("a", impl.Vec3{Z: -2}, linearModel()); err != nil {
		t.Fatalf("upsert a: %v", err)
	}
	if err := a.UpsertSource("b", impl.Vec3{Z: -3}, linearModel()); err != nil {
		t.Fatalf("upsert b: %v", err)
	}
	mix, err := a.Mix(0)
	if err != nil {
		t.Fatalf("mix 0: %v", err)
	}
	if len(mix) != 2 {
		t.Fatalf("mix want 2 got %d", len(mix))
	}
	if mix[0].ID != "a" || mix[0].Stale {
		t.Fatalf("a must be recomputed first, got %+v", mix[0])
	}
	near(t, "a gain", mix[0].Gain, 0.7625)
	if mix[1].ID != "b" || !mix[1].Stale {
		t.Fatalf("b must be stale under budget 1, got %+v", mix[1])
	}
	near(t, "stale b gain", mix[1].Gain, 0)
	if a.StaleCount() != 1 {
		t.Fatalf("stale count want 1 got %d", a.StaleCount())
	}
	mix, err = a.Mix(1)
	if err != nil {
		t.Fatalf("mix 1: %v", err)
	}
	if mix[0].Stale {
		t.Fatalf("a must be served from cache without stale flag, got %+v", mix[0])
	}
	near(t, "cached a gain", mix[0].Gain, 0.7625)
	if mix[1].Stale {
		t.Fatalf("b must be recomputed on the next tick, got %+v", mix[1])
	}
	near(t, "b gain", mix[1].Gain, 0.525)
	if a.StaleCount() != 1 {
		t.Fatalf("stale count after recompute want 1 got %d", a.StaleCount())
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	a := impl.NewAttenuation(impl.SpatialConfig{
		MaxSources:       8,
		MaxRecalcPerTick: 1,
		SmoothingDelta:   0.3,
		FloorGain:        0.05,
	})
	listenOrigin(t, a)
	if err := a.UpsertSource("a", impl.Vec3{Z: -2}, linearModel()); err != nil {
		t.Fatalf("upsert a: %v", err)
	}
	if err := a.UpsertSource("b", impl.Vec3{Z: -3}, linearModel()); err != nil {
		t.Fatalf("upsert b: %v", err)
	}
	if _, err := a.Mix(0); err != nil {
		t.Fatalf("mix 0: %v", err)
	}
	snap := a.Snapshot()
	if !snap.HasListener || len(snap.Sources) != 2 || snap.Stale != 1 {
		t.Fatalf("snapshot mismatch: %+v", snap)
	}
	near(t, "snapshot smoothing", snap.Smoothing, 0.3)
	g := newAtten()
	if err := g.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if g.SourceCount() != 2 || g.StaleCount() != 1 {
		t.Fatalf("restored counters mismatch: sources=%d stale=%d", g.SourceCount(), g.StaleCount())
	}
	mix, err := g.Mix(1)
	if err != nil {
		t.Fatalf("mix 1: %v", err)
	}
	near(t, "restored a gain", mix[0].Gain, 0.7625)
	near(t, "restored b gain", mix[1].Gain, 0.525)
	if err := g.UpsertSource("a", impl.Vec3{Z: -100}, linearModel()); err != nil {
		t.Fatalf("upsert far: %v", err)
	}
	mix, err = g.Mix(2)
	if err != nil {
		t.Fatalf("mix 2: %v", err)
	}
	near(t, "restored smoothing step", mix[0].Gain, 0.4625)
}

func TestRestoreRejectsInvalidSnapshot(t *testing.T) {
	a := newAtten()
	noListener := impl.SpatialSnapshot{
		Sources: []impl.SourceState{{ID: "s", Pos: impl.Vec3{Z: -2}, Model: linearModel(), Gain: 1, Known: true}},
	}
	if err := a.Restore(noListener); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("missing listener want ErrBadSnapshot, got %v", err)
	}
	badModel := impl.SpatialSnapshot{
		HasListener:     true,
		ListenerForward: impl.Vec3{Z: -1},
		Sources: []impl.SourceState{{
			ID:    "s",
			Pos:   impl.Vec3{Z: -2},
			Model: impl.RolloffModel{Kind: impl.RolloffLinear, MinDistance: 5, MaxDistance: 1},
			Known: true,
		}},
	}
	if err := a.Restore(badModel); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad model want ErrBadSnapshot, got %v", err)
	}
	badStale := impl.SpatialSnapshot{
		HasListener:     true,
		ListenerForward: impl.Vec3{Z: -1},
		Stale:           -1,
	}
	if err := a.Restore(badStale); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("negative stale want ErrBadSnapshot, got %v", err)
	}
	if a.SourceCount() != 0 {
		t.Fatalf("failed restore must not change state, got %d sources", a.SourceCount())
	}
}

func TestConcurrentUpsertKeepsCount(t *testing.T) {
	a := impl.NewAttenuation(impl.SpatialConfig{
		MaxSources:       16,
		MaxRecalcPerTick: 16,
		FloorGain:        0.05,
	})
	listenOrigin(t, a)
	const workers = 8
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := "src-" + string(rune('a'+i))
			pos := impl.Vec3{Z: -float64(i + 2)}
			if err := a.UpsertSource(id, pos, linearModel()); err != nil {
				t.Errorf("upsert %s: %v", id, err)
			}
		}(i)
	}
	wg.Wait()
	if a.SourceCount() != workers {
		t.Fatalf("source count want %d got %d", workers, a.SourceCount())
	}
	names := a.Sources()
	if len(names) != workers {
		t.Fatalf("sources want %d got %d", workers, len(names))
	}
	for i := 1; i < len(names); i++ {
		if names[i-1] >= names[i] {
			t.Fatalf("sources not sorted: %v", names)
		}
	}
	mix, err := a.Mix(0)
	if err != nil {
		t.Fatalf("mix: %v", err)
	}
	if len(mix) != workers {
		t.Fatalf("mix want %d got %d", workers, len(mix))
	}
	for _, g := range mix {
		if g.Stale {
			t.Fatalf("budget allows all sources, got stale %+v", g)
		}
	}
}

package task

import (
	"errors"
	"reflect"
	"testing"
	"time"

	impl "gsb/batch53-go-game-a-06"
)

func defaultBagConfig() impl.BagConfig {
	return impl.BagConfig{
		Slots:        3,
		DefaultCap:   10,
		QualityCaps:  map[impl.Quality]int64{impl.QualityEpic: 4},
		Items:        map[impl.ItemID]impl.ItemSpec{"gem": {Quality: impl.QualityEpic}, "sword": {Quality: impl.QualityRare}},
		OverflowSize: 4,
		OverflowTTL:  time.Minute,
	}
}

func mustAdd(t *testing.T, bag *impl.StackBag, item impl.ItemID, count int64) impl.AddResult {
	t.Helper()
	res, err := bag.Add(item, count)
	if err != nil {
		t.Fatalf("add %s x%d: %v", item, count, err)
	}
	return res
}

func TestAddRejectsNonPositiveCount(t *testing.T) {
	bag := impl.NewStackBag(defaultBagConfig())
	if _, err := bag.Add("potion", 0); !errors.Is(err, impl.ErrInvalidCount) {
		t.Fatalf("zero count: want ErrInvalidCount, got %v", err)
	}
	if _, err := bag.Add("potion", -3); !errors.Is(err, impl.ErrInvalidCount) {
		t.Fatalf("negative count: want ErrInvalidCount, got %v", err)
	}
	if got := bag.Slots("potion"); len(got) != 0 {
		t.Fatalf("rejected adds must not touch slots, got %v", got)
	}
}

func TestAddFillsPartialStackBeforeOpeningNew(t *testing.T) {
	bag := impl.NewStackBag(defaultBagConfig())
	first := mustAdd(t, bag, "potion", 6)
	if first.Placed != 6 || first.NewSlots != 1 {
		t.Fatalf("first add: placed=%d newSlots=%d", first.Placed, first.NewSlots)
	}
	second := mustAdd(t, bag, "potion", 3)
	if second.Placed != 3 || second.NewSlots != 0 {
		t.Fatalf("second add: placed=%d newSlots=%d", second.Placed, second.NewSlots)
	}
	if got := bag.Slots("potion"); !reflect.DeepEqual(got, []int64{9}) {
		t.Fatalf("slots = %v, want [9]", got)
	}
}

func TestAddOpensNewStackWhenStackFull(t *testing.T) {
	bag := impl.NewStackBag(defaultBagConfig())
	mustAdd(t, bag, "potion", 10)
	second := mustAdd(t, bag, "potion", 5)
	if second.Placed != 5 || second.NewSlots != 1 {
		t.Fatalf("second add: placed=%d newSlots=%d", second.Placed, second.NewSlots)
	}
	if got := bag.Slots("potion"); !reflect.DeepEqual(got, []int64{10, 5}) {
		t.Fatalf("slots = %v, want [10 5]", got)
	}
}

func TestAddUsesQualityCapForItem(t *testing.T) {
	bag := impl.NewStackBag(defaultBagConfig())
	res := mustAdd(t, bag, "gem", 6)
	if res.Placed != 6 || res.NewSlots != 2 {
		t.Fatalf("gem add: placed=%d newSlots=%d", res.Placed, res.NewSlots)
	}
	if got := bag.Slots("gem"); !reflect.DeepEqual(got, []int64{4, 2}) {
		t.Fatalf("gem slots = %v, want [4 2]", got)
	}
}

func TestAddSpillsRemainderToOverflow(t *testing.T) {
	bag := impl.NewStackBag(defaultBagConfig())
	mustAdd(t, bag, "potion", 10)
	mustAdd(t, bag, "potion", 10)
	mustAdd(t, bag, "potion", 10)
	res := mustAdd(t, bag, "potion", 4)
	if res.Placed != 0 || res.Overflowed != 4 {
		t.Fatalf("spill add: placed=%d overflowed=%d", res.Placed, res.Overflowed)
	}
	entries := bag.Overflow()
	if len(entries) != 1 {
		t.Fatalf("overflow entries = %d, want 1", len(entries))
	}
	if entries[0].Item != "potion" || entries[0].Count != 4 {
		t.Fatalf("overflow entry = %+v", entries[0])
	}
	if entries[0].Seq <= 0 || entries[0].ExpireAt <= 0 {
		t.Fatalf("overflow entry must carry seq and expiry, got %+v", entries[0])
	}
	if got := bag.Slots("potion"); !reflect.DeepEqual(got, []int64{10, 10, 10}) {
		t.Fatalf("slots = %v, want three full stacks", got)
	}
}

func TestAddRejectsWholeOrderWhenOverflowFull(t *testing.T) {
	cfg := defaultBagConfig()
	cfg.Slots = 1
	bag := impl.NewStackBag(cfg)
	mustAdd(t, bag, "potion", 10)
	for i := 0; i < 4; i++ {
		mustAdd(t, bag, "potion", 1)
	}
	if got := len(bag.Overflow()); got != 4 {
		t.Fatalf("overflow entries = %d, want 4", got)
	}
	if _, err := bag.Add("potion", 1); !errors.Is(err, impl.ErrOverflowFull) {
		t.Fatalf("want ErrOverflowFull, got %v", err)
	}
	if got := bag.Slots("potion"); !reflect.DeepEqual(got, []int64{10}) {
		t.Fatalf("rejected order must not change slots, got %v", got)
	}
	if got := len(bag.Overflow()); got != 4 {
		t.Fatalf("rejected order must not append overflow, got %d entries", got)
	}
}

func TestRemoveConsumesOldestStackFirst(t *testing.T) {
	bag := impl.NewStackBag(defaultBagConfig())
	mustAdd(t, bag, "potion", 10)
	mustAdd(t, bag, "potion", 5)
	got, err := bag.Remove("potion", 7)
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	if got != 7 {
		t.Fatalf("removed = %d, want 7", got)
	}
	if slots := bag.Slots("potion"); !reflect.DeepEqual(slots, []int64{3, 5}) {
		t.Fatalf("slots = %v, want [3 5]", slots)
	}
}

func TestRemoveReportsInsufficientQuantity(t *testing.T) {
	bag := impl.NewStackBag(defaultBagConfig())
	mustAdd(t, bag, "potion", 4)
	got, err := bag.Remove("potion", 10)
	if !errors.Is(err, impl.ErrInsufficient) {
		t.Fatalf("want ErrInsufficient, got %v", err)
	}
	if got != 4 {
		t.Fatalf("consumed = %d, want 4", got)
	}
	if slots := bag.Slots("potion"); len(slots) != 0 {
		t.Fatalf("slots should be empty, got %v", slots)
	}
}

func TestRemoveRecyclesEmptySlot(t *testing.T) {
	cfg := defaultBagConfig()
	cfg.Slots = 2
	bag := impl.NewStackBag(cfg)
	mustAdd(t, bag, "potion", 10)
	mustAdd(t, bag, "potion", 10)
	if _, err := bag.Remove("potion", 10); err != nil {
		t.Fatalf("remove: %v", err)
	}
	res := mustAdd(t, bag, "potion", 3)
	if res.NewSlots != 1 {
		t.Fatalf("newSlots = %d, want 1", res.NewSlots)
	}
	if slots := bag.Slots("potion"); !reflect.DeepEqual(slots, []int64{3, 10}) {
		t.Fatalf("slots = %v, want [3 10]", slots)
	}
}

func TestMergeCompactsPartialStacks(t *testing.T) {
	bag := impl.NewStackBag(defaultBagConfig())
	mustAdd(t, bag, "potion", 6)
	mustAdd(t, bag, "potion", 6)
	if slots := bag.Slots("potion"); !reflect.DeepEqual(slots, []int64{10, 2}) {
		t.Fatalf("setup slots = %v, want [10 2]", slots)
	}
	if _, err := bag.Remove("potion", 2); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if slots := bag.Slots("potion"); !reflect.DeepEqual(slots, []int64{8, 2}) {
		t.Fatalf("slots after remove = %v, want [8 2]", slots)
	}
	if merged := bag.Merge("potion"); merged != 1 {
		t.Fatalf("merged stacks = %d, want 1", merged)
	}
	if slots := bag.Slots("potion"); !reflect.DeepEqual(slots, []int64{10}) {
		t.Fatalf("after merge slots = %v, want [10]", slots)
	}
}

func TestCommitSealsPlanToken(t *testing.T) {
	bag := impl.NewStackBag(defaultBagConfig())
	res := mustAdd(t, bag, "potion", 3)
	if res.Token == "" {
		t.Fatal("add must return a token")
	}
	if err := bag.Commit(res.Token); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := bag.Commit(res.Token); !errors.Is(err, impl.ErrPlanSealed) {
		t.Fatalf("second commit: want ErrPlanSealed, got %v", err)
	}
	if err := bag.Rollback(res.Token); !errors.Is(err, impl.ErrPlanSealed) {
		t.Fatalf("rollback after commit: want ErrPlanSealed, got %v", err)
	}
	if slots := bag.Slots("potion"); !reflect.DeepEqual(slots, []int64{3}) {
		t.Fatalf("sealed order must stay applied, got %v", slots)
	}
}

func TestRollbackRestoresSlotsAndOverflow(t *testing.T) {
	cfg := defaultBagConfig()
	cfg.Slots = 1
	bag := impl.NewStackBag(cfg)
	mustAdd(t, bag, "potion", 10)
	res := mustAdd(t, bag, "potion", 2)
	if slots := bag.Slots("potion"); !reflect.DeepEqual(slots, []int64{10}) {
		t.Fatalf("setup slots = %v, want [10]", slots)
	}
	if len(bag.Overflow()) != 1 {
		t.Fatalf("setup overflow = %d, want 1", len(bag.Overflow()))
	}
	if err := bag.Rollback(res.Token); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if slots := bag.Slots("potion"); !reflect.DeepEqual(slots, []int64{10}) {
		t.Fatalf("slots after rollback = %v, want [10]", slots)
	}
	if got := len(bag.Overflow()); got != 0 {
		t.Fatalf("overflow after rollback = %d, want 0", got)
	}
}

func TestPlanTokenUnknownRejected(t *testing.T) {
	bag := impl.NewStackBag(defaultBagConfig())
	if _, err := bag.Add("potion", 2); err != nil {
		t.Fatalf("add: %v", err)
	}
	if err := bag.Rollback("missing-token"); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("rollback unknown: want ErrUnknownPlan, got %v", err)
	}
	if err := bag.Commit("missing-token"); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("commit unknown: want ErrUnknownPlan, got %v", err)
	}
}

func TestReplayRebuildsSnapshotIdempotently(t *testing.T) {
	bag := impl.NewStackBag(defaultBagConfig())
	mustAdd(t, bag, "potion", 12)
	mustAdd(t, bag, "potion", 5)
	if _, err := bag.Remove("potion", 4); err != nil {
		t.Fatalf("remove: %v", err)
	}
	snap := bag.Snapshot()
	if len(snap.Slots) != 2 {
		t.Fatalf("snapshot slots = %d, want 2", len(snap.Slots))
	}
	log := bag.Log()
	if len(log) == 0 {
		t.Fatal("log must record applied operations")
	}
	fresh := impl.NewStackBag(defaultBagConfig())
	if err := fresh.Replay(log); err != nil {
		t.Fatalf("replay: %v", err)
	}
	restored := fresh.Snapshot()
	if len(restored.Slots) != len(snap.Slots) {
		t.Fatalf("restored slots = %d, want %d", len(restored.Slots), len(snap.Slots))
	}
	for i := range snap.Slots {
		if restored.Slots[i] != snap.Slots[i] {
			t.Fatalf("slot %d = %+v, want %+v", i, restored.Slots[i], snap.Slots[i])
		}
	}
	if err := fresh.Replay(log); err != nil {
		t.Fatalf("second replay: %v", err)
	}
	again := fresh.Snapshot()
	if !reflect.DeepEqual(again.Slots, restored.Slots) {
		t.Fatalf("replay must be idempotent: %+v vs %+v", again.Slots, restored.Slots)
	}
}

func TestLoweredQualityCapBlocksFurtherMerge(t *testing.T) {
	bag := impl.NewStackBag(defaultBagConfig())
	mustAdd(t, bag, "gem", 7)
	if slots := bag.Slots("gem"); !reflect.DeepEqual(slots, []int64{4, 3}) {
		t.Fatalf("setup slots = %v, want [4 3]", slots)
	}
	if err := bag.SetQualityCap(impl.QualityEpic, 2); err != nil {
		t.Fatalf("set cap: %v", err)
	}
	if merged := bag.Merge("gem"); merged != 0 {
		t.Fatalf("merged = %d, want 0 when over cap", merged)
	}
	if slots := bag.Slots("gem"); !reflect.DeepEqual(slots, []int64{4, 3}) {
		t.Fatalf("slots = %v, want [4 3]", slots)
	}
}

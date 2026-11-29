package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-b-01"
)

var identity = [16]float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}

func mergeConfig() impl.MergeConfig {
	return impl.MergeConfig{
		BatchCapacity: 4,
		MaxBatches:    8,
		MaxInstances:  32,
	}
}

func newMerger() *impl.BatchMerger {
	return impl.NewBatchMerger(mergeConfig())
}

func TestBeginFrameRequiresIncreasing(t *testing.T) {
	m := newMerger()
	if err := m.BeginFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("frame zero want ErrFrameOrder got %v", err)
	}
	if err := m.BeginFrame(2); err != nil {
		t.Fatalf("begin frame 2: %v", err)
	}
	if m.FrameID() != 2 {
		t.Fatalf("frame id want 2 got %d", m.FrameID())
	}
	if err := m.BeginFrame(2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("same frame want ErrFrameOrder got %v", err)
	}
	if err := m.BeginFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backward frame want ErrFrameOrder got %v", err)
	}
	if m.FrameID() != 2 || m.InstanceCount() != 0 {
		t.Fatalf("state must stay at frame 2, got frame %d instances %d", m.FrameID(), m.InstanceCount())
	}
}

func TestAddInstanceGroupsSameMeshMaterial(t *testing.T) {
	m := newMerger()
	if err := m.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	b1, s1, err := m.AddInstance(1, 10, identity)
	if err != nil {
		t.Fatalf("first add: %v", err)
	}
	b2, s2, err := m.AddInstance(1, 10, identity)
	if err != nil {
		t.Fatalf("second add: %v", err)
	}
	if b1 != 1 || s1 != 0 || b2 != b1 || s2 != 1 {
		t.Fatalf("want batch 1 slots 0,1 got batch %d slot %d / batch %d slot %d", b1, s1, b2, s2)
	}
	bs := m.Batches()
	if len(bs) != 1 {
		t.Fatalf("batches want 1 got %d", len(bs))
	}
	if bs[0].MeshID != 1 || bs[0].MaterialID != 10 || bs[0].Sealed {
		t.Fatalf("unexpected batch %+v", bs[0])
	}
	if len(bs[0].Slots) != 2 || bs[0].Slots[0] != 0 || bs[0].Slots[1] != 1 {
		t.Fatalf("slots want [0 1] got %v", bs[0].Slots)
	}
	if m.InstanceCount() != 2 || m.SlotCount() != 2 {
		t.Fatalf("counts want 2/2 got %d/%d", m.InstanceCount(), m.SlotCount())
	}
}

func TestAddInstanceSplitsOnMaterial(t *testing.T) {
	m := newMerger()
	if err := m.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	b1, s1, err := m.AddInstance(1, 10, identity)
	if err != nil {
		t.Fatalf("first add: %v", err)
	}
	b2, s2, err := m.AddInstance(1, 11, identity)
	if err != nil {
		t.Fatalf("second add: %v", err)
	}
	if b1 != 1 || s1 != 0 || b2 != 2 || s2 != 1 {
		t.Fatalf("want batch 1 slot 0 then batch 2 slot 1, got %d/%d then %d/%d", b1, s1, b2, s2)
	}
	bs := m.Batches()
	if len(bs) != 2 || bs[0].MaterialID != 10 || bs[1].MaterialID != 11 {
		t.Fatalf("unexpected batches %+v", bs)
	}
}

func TestAddInstanceSplitsOnCapacity(t *testing.T) {
	cfg := mergeConfig()
	cfg.BatchCapacity = 2
	m := impl.NewBatchMerger(cfg)
	if err := m.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, _, err := m.AddInstance(1, 10, identity); err != nil {
			t.Fatalf("add %d: %v", i, err)
		}
	}
	b3, s3, err := m.AddInstance(1, 10, identity)
	if err != nil {
		t.Fatalf("third add: %v", err)
	}
	if b3 != 2 || s3 != 2 {
		t.Fatalf("overflow want batch 2 slot 2 got %d/%d", b3, s3)
	}
	bs := m.Batches()
	if len(bs) != 2 || len(bs[0].Slots) != 2 || len(bs[1].Slots) != 1 {
		t.Fatalf("unexpected batch split %+v", bs)
	}
}

func TestSlotsMonotonicAcrossBatches(t *testing.T) {
	cfg := mergeConfig()
	cfg.BatchCapacity = 2
	m := impl.NewBatchMerger(cfg)
	if err := m.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	steps := []struct {
		mesh, mat uint32
		batch     impl.BatchID
		slot      impl.SlotID
	}{
		{1, 10, 1, 0},
		{1, 10, 1, 1},
		{2, 20, 2, 2},
		{1, 10, 3, 3},
	}
	for i, step := range steps {
		b, s, err := m.AddInstance(step.mesh, step.mat, identity)
		if err != nil {
			t.Fatalf("add %d: %v", i, err)
		}
		if b != step.batch || s != step.slot {
			t.Fatalf("add %d want batch %d slot %d got batch %d slot %d", i, step.batch, step.slot, b, s)
		}
	}
	bs := m.Batches()
	if len(bs) != 3 {
		t.Fatalf("batches want 3 got %d", len(bs))
	}
	wantSlots := [][]impl.SlotID{{0, 1}, {2}, {3}}
	for i, want := range wantSlots {
		if !reflect.DeepEqual(bs[i].Slots, want) {
			t.Fatalf("batch %d slots want %v got %v", i, want, bs[i].Slots)
		}
	}
}

func TestSealBatchFreezesBatch(t *testing.T) {
	m := newMerger()
	if err := m.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	b1, _, err := m.AddInstance(1, 10, identity)
	if err != nil {
		t.Fatalf("first add: %v", err)
	}
	if err := m.SealBatch(b1); err != nil {
		t.Fatalf("seal: %v", err)
	}
	b2, s2, err := m.AddInstance(1, 10, identity)
	if err != nil {
		t.Fatalf("add after seal: %v", err)
	}
	if b2 == b1 || s2 != 1 {
		t.Fatalf("sealed batch must not accept instances, got batch %d slot %d", b2, s2)
	}
	bs := m.Batches()
	if !bs[0].Sealed || len(bs) != 2 {
		t.Fatalf("sealed batch want flag set, got %+v", bs)
	}
}

func TestSealBatchErrors(t *testing.T) {
	m := newMerger()
	if err := m.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	b1, _, err := m.AddInstance(1, 10, identity)
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if err := m.SealBatch(99); !errors.Is(err, impl.ErrBatchNotFound) {
		t.Fatalf("unknown batch want ErrBatchNotFound got %v", err)
	}
	if err := m.SealBatch(b1); err != nil {
		t.Fatalf("seal: %v", err)
	}
	if err := m.SealBatch(b1); !errors.Is(err, impl.ErrBatchSealed) {
		t.Fatalf("second seal want ErrBatchSealed got %v", err)
	}
}

func TestReleaseSlot(t *testing.T) {
	m := newMerger()
	if err := m.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, _, err := m.AddInstance(1, 10, identity); err != nil {
			t.Fatalf("add %d: %v", i, err)
		}
	}
	if err := m.ReleaseSlot(1); err != nil {
		t.Fatalf("release: %v", err)
	}
	if m.InstanceCount() != 2 || m.SlotCount() != 3 {
		t.Fatalf("counts want 2/3 got %d/%d", m.InstanceCount(), m.SlotCount())
	}
	got := m.Instances()
	if len(got) != 2 || got[0].Slot != 0 || got[1].Slot != 2 {
		t.Fatalf("remaining slots want [0 2] got %+v", got)
	}
	if err := m.ReleaseSlot(1); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("double release want ErrSlotNotFound got %v", err)
	}
	if err := m.ReleaseSlot(99); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("unknown slot want ErrSlotNotFound got %v", err)
	}
}

func TestBatchBudget(t *testing.T) {
	m := impl.NewBatchMerger(impl.MergeConfig{BatchCapacity: 1, MaxBatches: 1, MaxInstances: 8})
	if err := m.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if _, _, err := m.AddInstance(1, 10, identity); err != nil {
		t.Fatalf("first add: %v", err)
	}
	if _, _, err := m.AddInstance(2, 20, identity); !errors.Is(err, impl.ErrBatchBudget) {
		t.Fatalf("second batch want ErrBatchBudget got %v", err)
	}
	if len(m.Batches()) != 1 || m.InstanceCount() != 1 || m.SlotCount() != 1 {
		t.Fatalf("over budget must not change state, got batches %d instances %d slots %d", len(m.Batches()), m.InstanceCount(), m.SlotCount())
	}
}

func TestInstanceBudget(t *testing.T) {
	cfg := mergeConfig()
	cfg.MaxInstances = 2
	m := impl.NewBatchMerger(cfg)
	if err := m.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, _, err := m.AddInstance(1, 10, identity); err != nil {
			t.Fatalf("add %d: %v", i, err)
		}
	}
	if _, _, err := m.AddInstance(1, 10, identity); !errors.Is(err, impl.ErrBatchBudget) {
		t.Fatalf("third instance want ErrBatchBudget got %v", err)
	}
	if m.InstanceCount() != 2 || m.SlotCount() != 2 {
		t.Fatalf("over budget must not allocate, got %d instances %d slots", m.InstanceCount(), m.SlotCount())
	}
}

func TestNoFrameRejectsAdd(t *testing.T) {
	m := newMerger()
	if _, _, err := m.AddInstance(1, 10, identity); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("add before frame want ErrNoFrame got %v", err)
	}
	if m.InstanceCount() != 0 || len(m.Batches()) != 0 {
		t.Fatalf("rejected add must not create state, got %d instances %d batches", m.InstanceCount(), len(m.Batches()))
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	m := newMerger()
	if err := m.BeginFrame(3); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	for _, step := range []struct{ mesh, mat uint32 }{{1, 10}, {1, 10}, {1, 11}, {2, 20}} {
		if _, _, err := m.AddInstance(step.mesh, step.mat, identity); err != nil {
			t.Fatalf("add: %v", err)
		}
	}
	if err := m.SealBatch(2); err != nil {
		t.Fatalf("seal: %v", err)
	}
	snap := m.Snapshot()
	restored := newMerger()
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if restored.FrameID() != 3 || restored.InstanceCount() != 4 || restored.SlotCount() != 4 {
		t.Fatalf("restored counters want 3/4/4 got %d/%d/%d", restored.FrameID(), restored.InstanceCount(), restored.SlotCount())
	}
	bs := restored.Batches()
	if len(bs) != 3 || !bs[1].Sealed || bs[2].MaterialID != 20 {
		t.Fatalf("unexpected restored batches %+v", bs)
	}
	b, s, err := restored.AddInstance(1, 10, identity)
	if err != nil {
		t.Fatalf("add after restore: %v", err)
	}
	if b != 1 || s != 4 {
		t.Fatalf("add after restore want batch 1 slot 4 got %d/%d", b, s)
	}
	if restored.InstanceCount() != 5 {
		t.Fatalf("instance count want 5 got %d", restored.InstanceCount())
	}
}

func TestRestoreRejectsBadSnapshot(t *testing.T) {
	m := newMerger()
	bad := impl.FrameSnapshot{FrameID: 1, Instances: []impl.Instance{{Slot: 5}}, NextSlot: 0}
	if err := m.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("slot beyond next want ErrInvalidSnapshot got %v", err)
	}
	if m.FrameID() != 0 || m.InstanceCount() != 0 {
		t.Fatalf("failed restore must keep state, got frame %d instances %d", m.FrameID(), m.InstanceCount())
	}
}

func TestBatchesReturnsCopy(t *testing.T) {
	m := newMerger()
	if err := m.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	if _, _, err := m.AddInstance(1, 10, identity); err != nil {
		t.Fatalf("add: %v", err)
	}
	first := m.Batches()
	if len(first) != 1 || len(first[0].Slots) != 1 {
		t.Fatalf("unexpected batches %+v", first)
	}
	first[0].Slots[0] = 42
	first[0].Sealed = true
	_ = append(first, impl.DrawBatch{})
	second := m.Batches()
	if len(second) != 1 || second[0].Slots[0] != 0 || second[0].Sealed {
		t.Fatalf("internal batches must not be affected, got %+v", second)
	}
}

func TestConcurrentAddInstanceUniqueSlots(t *testing.T) {
	m := newMerger()
	if err := m.BeginFrame(1); err != nil {
		t.Fatalf("begin frame: %v", err)
	}
	const workers = 16
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make([]impl.SlotID, 0, workers)
	errs := make([]error, 0, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, slot, err := m.AddInstance(1, 10, identity)
			mu.Lock()
			defer mu.Unlock()
			slots = append(slots, slot)
			errs = append(errs, err)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("concurrent add: %v", err)
		}
	}
	seen := make(map[impl.SlotID]bool, workers)
	for _, slot := range slots {
		if seen[slot] {
			t.Fatalf("duplicate slot %d", slot)
		}
		seen[slot] = true
	}
	if m.InstanceCount() != workers || m.SlotCount() != workers {
		t.Fatalf("counts want %d got %d/%d", workers, m.InstanceCount(), m.SlotCount())
	}
	if len(m.Batches()) != 4 {
		t.Fatalf("batches want 4 got %d", len(m.Batches()))
	}
}

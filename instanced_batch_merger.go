package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	ErrInvalidInput    = errors.New("invalid input")
	ErrFrameOrder      = errors.New("frame id out of order")
	ErrNoFrame         = errors.New("no active frame")
	ErrBatchBudget     = errors.New("batch budget exceeded")
	ErrBatchNotFound   = errors.New("batch not found")
	ErrBatchSealed     = errors.New("batch already sealed")
	ErrSlotNotFound    = errors.New("slot not found")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
)

// BatchID 是帧内批次的编号。
type BatchID uint32

// SlotID 是帧内实例槽位的编号。
type SlotID uint32

// DrawBatch 是一批共享网格与材质的实例。
type DrawBatch struct {
	ID         BatchID
	MeshID     uint32
	MaterialID uint32
	Slots      []SlotID
	Sealed     bool
}

// Instance 是一个待绘制的实例。
type Instance struct {
	Slot       SlotID
	MeshID     uint32
	MaterialID uint32
	Transform  [16]float32
}

// FrameSnapshot 是一帧的完整状态快照。
type FrameSnapshot struct {
	FrameID   uint64
	Batches   []DrawBatch
	Instances []Instance
	NextSlot  uint32
}

// MergeConfig 给出合批与容量上限。
type MergeConfig struct {
	BatchCapacity int
	MaxBatches    int
	MaxInstances  int
}

// BatchMerger 负责把逐物体请求折叠成实例化批次。
type BatchMerger struct {
	cfg MergeConfig
	mu  sync.Mutex

	frameID   uint64
	hasFrame  bool
	batches   []*batchState
	batchByID map[BatchID]*batchState
	openByKey map[batchKey]*batchState
	instances map[SlotID]Instance
	slotBatch map[SlotID]BatchID
	nextSlot  uint32
	nextBatch BatchID
}

type batchKey struct {
	meshID     uint32
	materialID uint32
}

type batchState struct {
	batch    DrawBatch
	assigned int
}

// NewBatchMerger 用给定配置构造合批器。
func NewBatchMerger(cfg MergeConfig) *BatchMerger {
	if cfg.BatchCapacity <= 0 {
		cfg.BatchCapacity = 1
	}
	return &BatchMerger{cfg: cfg}
}

// BeginFrame 开启新一帧并清空上一帧状态。
func (m *BatchMerger) BeginFrame(frameID uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if frameID == 0 || frameID <= m.frameID {
		return ErrFrameOrder
	}
	m.resetLocked(frameID)
	return nil
}

func (m *BatchMerger) resetLocked(frameID uint64) {
	m.frameID = frameID
	m.hasFrame = true
	m.batches = nil
	m.batchByID = make(map[BatchID]*batchState)
	m.openByKey = make(map[batchKey]*batchState)
	m.instances = make(map[SlotID]Instance)
	m.slotBatch = make(map[SlotID]BatchID)
	m.nextSlot = 0
	m.nextBatch = 1
}

// AddInstance 把一个实例加入当前帧，返回批次与槽位。
func (m *BatchMerger) AddInstance(meshID, materialID uint32, transform [16]float32) (BatchID, SlotID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.hasFrame {
		return 0, 0, ErrNoFrame
	}
	if m.cfg.MaxInstances > 0 && len(m.instances) >= m.cfg.MaxInstances {
		return 0, 0, ErrBatchBudget
	}
	key := batchKey{meshID: meshID, materialID: materialID}
	bs := m.openByKey[key]
	if bs != nil && (bs.batch.Sealed || bs.assigned >= m.cfg.BatchCapacity) {
		delete(m.openByKey, key)
		bs = nil
	}
	if bs == nil {
		if m.cfg.MaxBatches > 0 && len(m.batches) >= m.cfg.MaxBatches {
			return 0, 0, ErrBatchBudget
		}
		bs = &batchState{batch: DrawBatch{
			ID:         m.nextBatch,
			MeshID:     meshID,
			MaterialID: materialID,
		}}
		m.nextBatch++
		m.batches = append(m.batches, bs)
		m.batchByID[bs.batch.ID] = bs
		m.openByKey[key] = bs
	}
	slot := SlotID(m.nextSlot)
	m.nextSlot++
	bs.batch.Slots = append(bs.batch.Slots, slot)
	bs.assigned++
	m.instances[slot] = Instance{
		Slot:       slot,
		MeshID:     meshID,
		MaterialID: materialID,
		Transform:  transform,
	}
	m.slotBatch[slot] = bs.batch.ID
	return bs.batch.ID, slot, nil
}

// SealBatch 封存批次，之后不再接受新实例。
func (m *BatchMerger) SealBatch(id BatchID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	bs, ok := m.batchByID[id]
	if !ok {
		return ErrBatchNotFound
	}
	if bs.batch.Sealed {
		return ErrBatchSealed
	}
	bs.batch.Sealed = true
	key := batchKey{meshID: bs.batch.MeshID, materialID: bs.batch.MaterialID}
	if m.openByKey[key] == bs {
		delete(m.openByKey, key)
	}
	return nil
}

// Batches 返回当前帧的批次表。
func (m *BatchMerger) Batches() []DrawBatch {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]DrawBatch, 0, len(m.batches))
	for _, bs := range m.batches {
		cp := bs.batch
		cp.Slots = append([]SlotID(nil), bs.batch.Slots...)
		out = append(out, cp)
	}
	return out
}

// Instances 返回当前帧的实例表。
func (m *BatchMerger) Instances() []Instance {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sortedInstancesLocked()
}

func (m *BatchMerger) sortedInstancesLocked() []Instance {
	out := make([]Instance, 0, len(m.instances))
	for _, inst := range m.instances {
		out = append(out, inst)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slot < out[j].Slot })
	return out
}

// ReleaseSlot 释放一个已占用的槽位。
func (m *BatchMerger) ReleaseSlot(slot SlotID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.instances[slot]; !ok {
		return ErrSlotNotFound
	}
	delete(m.instances, slot)
	if bs, ok := m.batchByID[m.slotBatch[slot]]; ok {
		for i, s := range bs.batch.Slots {
			if s == slot {
				bs.batch.Slots = append(bs.batch.Slots[:i], bs.batch.Slots[i+1:]...)
				break
			}
		}
	}
	delete(m.slotBatch, slot)
	return nil
}

// Snapshot 导出当前帧状态快照。
func (m *BatchMerger) Snapshot() FrameSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	snap := FrameSnapshot{
		FrameID:   m.frameID,
		Batches:   make([]DrawBatch, 0, len(m.batches)),
		Instances: m.sortedInstancesLocked(),
		NextSlot:  m.nextSlot,
	}
	for _, bs := range m.batches {
		cp := bs.batch
		cp.Slots = append([]SlotID(nil), bs.batch.Slots...)
		snap.Batches = append(snap.Batches, cp)
	}
	return snap
}

// Restore 用快照整体替换当前帧状态。
func (m *BatchMerger) Restore(s FrameSnapshot) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.MaxBatches > 0 && len(s.Batches) > m.cfg.MaxBatches {
		return ErrInvalidSnapshot
	}
	if m.cfg.MaxInstances > 0 && len(s.Instances) > m.cfg.MaxInstances {
		return ErrInvalidSnapshot
	}
	seenBatch := make(map[BatchID]bool, len(s.Batches))
	for _, b := range s.Batches {
		if seenBatch[b.ID] {
			return ErrInvalidSnapshot
		}
		seenBatch[b.ID] = true
		for _, slot := range b.Slots {
			if uint32(slot) >= s.NextSlot {
				return ErrInvalidSnapshot
			}
		}
	}
	for _, inst := range s.Instances {
		if uint32(inst.Slot) >= s.NextSlot {
			return ErrInvalidSnapshot
		}
	}

	m.resetLocked(s.FrameID)
	m.hasFrame = s.FrameID > 0
	m.nextSlot = s.NextSlot
	var maxBatchID BatchID
	for i := range s.Batches {
		b := s.Batches[i]
		bs := &batchState{batch: DrawBatch{
			ID:         b.ID,
			MeshID:     b.MeshID,
			MaterialID: b.MaterialID,
			Slots:      append([]SlotID(nil), b.Slots...),
			Sealed:     b.Sealed,
		}, assigned: len(b.Slots)}
		m.batches = append(m.batches, bs)
		m.batchByID[b.ID] = bs
		if !b.Sealed {
			m.openByKey[batchKey{meshID: b.MeshID, materialID: b.MaterialID}] = bs
		}
		if b.ID > maxBatchID {
			maxBatchID = b.ID
		}
		for _, slot := range b.Slots {
			m.slotBatch[slot] = b.ID
		}
	}
	m.nextBatch = maxBatchID + 1
	for _, inst := range s.Instances {
		m.instances[inst.Slot] = inst
	}
	return nil
}

// FrameID 返回当前帧号。
func (m *BatchMerger) FrameID() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.frameID
}

// InstanceCount 返回当前帧实例总数。
func (m *BatchMerger) InstanceCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.instances)
}

// SlotCount 返回当前帧已分配的槽位总数。
func (m *BatchMerger) SlotCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return int(m.nextSlot)
}

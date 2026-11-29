package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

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
}

// NewBatchMerger 用给定配置构造合批器。
func NewBatchMerger(cfg MergeConfig) *BatchMerger {
	return &BatchMerger{cfg: cfg}
}

// BeginFrame 开启新一帧并清空上一帧状态。
func (m *BatchMerger) BeginFrame(frameID uint64) error {
	return errNotImplemented
}

// AddInstance 把一个实例加入当前帧，返回批次与槽位。
func (m *BatchMerger) AddInstance(meshID, materialID uint32, transform [16]float32) (BatchID, SlotID, error) {
	return 0, 0, errNotImplemented
}

// SealBatch 封存批次，之后不再接受新实例。
func (m *BatchMerger) SealBatch(id BatchID) error {
	return errNotImplemented
}

// Batches 返回当前帧的批次表。
func (m *BatchMerger) Batches() []DrawBatch {
	return nil
}

// Instances 返回当前帧的实例表。
func (m *BatchMerger) Instances() []Instance {
	return nil
}

// ReleaseSlot 释放一个已占用的槽位。
func (m *BatchMerger) ReleaseSlot(slot SlotID) error {
	return errNotImplemented
}

// Snapshot 导出当前帧状态快照。
func (m *BatchMerger) Snapshot() FrameSnapshot {
	return FrameSnapshot{}
}

// Restore 用快照整体替换当前帧状态。
func (m *BatchMerger) Restore(s FrameSnapshot) error {
	return errNotImplemented
}

// FrameID 返回当前帧号。
func (m *BatchMerger) FrameID() uint64 {
	return 0
}

// InstanceCount 返回当前帧实例总数。
func (m *BatchMerger) InstanceCount() int {
	return 0
}

// SlotCount 返回当前帧已分配的槽位总数。
func (m *BatchMerger) SlotCount() int {
	return 0
}

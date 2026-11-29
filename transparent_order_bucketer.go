package task

import "errors"

// 调用方按错误码判断分桶排序失败的原因。
var (
	errNotImplemented = errors.New("not implemented")

	ErrFrameNotStarted = errors.New("frame not started")
	ErrInvalidView     = errors.New("invalid view")
	ErrInvalidDepth    = errors.New("depth out of range")
	ErrObjectLimit     = errors.New("object limit reached")
	ErrInvalidBand     = errors.New("invalid hysteresis band")
)

// ViewDesc 描述一帧的相机深度范围。
type ViewDesc struct {
	FrameID uint64
	Near    float32
	Far     float32
}

// SortLimits 是分桶器的容量上限。
type SortLimits struct {
	MaxObjects   int
	MaxPerBucket int
}

// DepthBucket 是一个深度桶的当前状态。
type DepthBucket struct {
	Index    int
	Count    int
	Overflow bool
}

// BucketStats 汇总一帧的排序规模。
type BucketStats struct {
	FrameID    uint64
	Objects    int
	Overflow   int
	Hysteresis float32
}

// SortedObject 是一条参与排序的透明绘制记录。
type SortedObject struct {
	ID     uint32
	Bucket DepthBucket
	Layer  int
	Depth  float32
}

// SortSnapshot 是分桶器的可恢复状态。
type SortSnapshot struct {
	Active  bool
	View    ViewDesc
	Band    float32
	Objects []SortedObject
}

// Bucketer 把透明绘制按深度分桶并输出从远到近的顺序。
type Bucketer struct {
	bucketCount int
	limits      SortLimits
}

// NewBucketer 按桶数与容量上限创建分桶器。
func NewBucketer(bucketCount int, limits SortLimits) *Bucketer {
	return &Bucketer{bucketCount: bucketCount, limits: limits}
}

// BeginFrame 以给定视图开始新的一帧。
func (b *Bucketer) BeginFrame(view ViewDesc) error {
	return errNotImplemented
}

// Insert 把一条透明绘制放进对应的深度桶。
func (b *Bucketer) Insert(objID uint32, depth float32, layer int) (DepthBucket, error) {
	return DepthBucket{}, errNotImplemented
}

// Sort 返回从远到近的绘制顺序。
func (b *Bucketer) Sort() ([]uint32, error) {
	return nil, errNotImplemented
}

// SetHysteresis 设置跨帧换桶的滞回带宽度。
func (b *Bucketer) SetHysteresis(band float32) error {
	return errNotImplemented
}

// Snapshot 导出分桶器状态。
func (b *Bucketer) Snapshot() SortSnapshot {
	return SortSnapshot{}
}

// Restore 用快照整份替换分桶器状态。
func (b *Bucketer) Restore(snap SortSnapshot) error {
	return errNotImplemented
}

// Stats 返回当前帧的排序统计。
func (b *Bucketer) Stats() BucketStats {
	return BucketStats{}
}

// BucketOf 返回某个物体当前所在的桶。
func (b *Bucketer) BucketOf(objID uint32) (DepthBucket, bool) {
	return DepthBucket{}, false
}

// OverflowCount 返回本帧进入溢出桶的物体数量。
func (b *Bucketer) OverflowCount() int {
	return 0
}

// BucketCapacity 返回指定桶的容量上限。
func (b *Bucketer) BucketCapacity(index int) int {
	return 0
}

// Reset 清空当前帧的全部记录。
func (b *Bucketer) Reset() error {
	return errNotImplemented
}

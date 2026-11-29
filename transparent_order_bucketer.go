package task

import (
	"errors"
	"math"
	"sort"
)

// 调用方按错误码判断分桶排序失败的原因。
var (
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

	active   bool
	view     ViewDesc
	band     float32
	objects  map[uint32]SortedObject
	buckets  [][]uint32
	overflow []uint32
	previous map[uint32]SortedObject
}

// NewBucketer 按桶数与容量上限创建分桶器。
func NewBucketer(bucketCount int, limits SortLimits) *Bucketer {
	if bucketCount < 1 {
		bucketCount = 1
	}
	b := &Bucketer{
		bucketCount: bucketCount,
		limits:      limits,
		objects:     make(map[uint32]SortedObject),
		buckets:     make([][]uint32, bucketCount),
		previous:    make(map[uint32]SortedObject),
	}
	return b
}

// BeginFrame 以给定视图开始新的一帧。
func (b *Bucketer) BeginFrame(view ViewDesc) error {
	if !validView(view) {
		return ErrInvalidView
	}

	b.previous = b.objects
	b.objects = make(map[uint32]SortedObject)
	b.buckets = make([][]uint32, b.bucketCount)
	b.overflow = nil
	b.view = view
	b.active = true
	return nil
}

// Insert 把一条透明绘制放进对应的深度桶。
func (b *Bucketer) Insert(objID uint32, depth float32, layer int) (DepthBucket, error) {
	if !b.active {
		return DepthBucket{}, ErrFrameNotStarted
	}
	index, err := b.quantize(depth)
	if err != nil {
		return DepthBucket{}, err
	}

	existing, exists := b.objects[objID]
	if !exists && len(b.objects) >= b.limits.MaxObjects {
		return DepthBucket{}, ErrObjectLimit
	}

	if b.band > 0 {
		if old, ok := b.previous[objID]; ok {
			if math.Abs(float64(depth)-float64(old.Depth)) <= float64(b.band) {
				if old.Bucket.Index >= 0 && old.Bucket.Index < b.bucketCount {
					index = old.Bucket.Index
				}
			}
		}
	}

	if exists {
		b.removeObject(existing)
	}

	bucket := DepthBucket{Index: index}
	if len(b.buckets[index]) < b.bucketCapacity() {
		b.buckets[index] = append(b.buckets[index], objID)
	} else {
		bucket.Overflow = true
		b.overflow = append(b.overflow, objID)
	}
	bucket.Count = len(b.buckets[index])

	b.objects[objID] = SortedObject{
		ID:     objID,
		Bucket: bucket,
		Layer:  layer,
		Depth:  depth,
	}
	return bucket, nil
}

// Sort 返回从远到近的绘制顺序。
func (b *Bucketer) Sort() ([]uint32, error) {
	if !b.active {
		return nil, ErrFrameNotStarted
	}

	order := make([]uint32, 0, len(b.objects))
	for index := b.bucketCount - 1; index >= 0; index-- {
		ids := append([]uint32(nil), b.buckets[index]...)
		b.sortIDs(ids)
		order = append(order, ids...)
	}

	overflow := append([]uint32(nil), b.overflow...)
	b.sortIDs(overflow)
	order = append(order, overflow...)
	return order, nil
}

// SetHysteresis 设置跨帧换桶的滞回带宽度。
func (b *Bucketer) SetHysteresis(band float32) error {
	if band < 0 || math.IsNaN(float64(band)) {
		return ErrInvalidBand
	}
	b.band = band
	return nil
}

// Snapshot 导出分桶器状态。
func (b *Bucketer) Snapshot() SortSnapshot {
	ids := make([]uint32, 0, len(b.objects))
	for id := range b.objects {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	var objects []SortedObject
	if len(ids) > 0 {
		objects = make([]SortedObject, 0, len(ids))
	}
	for _, id := range ids {
		obj := b.objects[id]
		obj.Bucket.Count = len(b.buckets[obj.Bucket.Index])
		objects = append(objects, obj)
	}
	return SortSnapshot{
		Active:  b.active,
		View:    b.view,
		Band:    b.band,
		Objects: objects,
	}
}

// Restore 用快照整份替换分桶器状态。
func (b *Bucketer) Restore(snap SortSnapshot) error {
	if !validView(snap.View) && snap.Active {
		return ErrInvalidView
	}
	if snap.Band < 0 || math.IsNaN(float64(snap.Band)) {
		return ErrInvalidBand
	}

	restoredObjects := make(map[uint32]SortedObject, len(snap.Objects))
	for _, obj := range snap.Objects {
		if obj.Bucket.Index < 0 || obj.Bucket.Index >= b.bucketCount {
			return ErrInvalidDepth
		}
		if snap.Active {
			if _, err := quantizeDepth(snap.View, b.bucketCount, obj.Depth); err != nil {
				return ErrInvalidDepth
			}
		}
		obj.Bucket.Count = 0
		restoredObjects[obj.ID] = obj
	}

	if len(restoredObjects) > b.limits.MaxObjects {
		return ErrObjectLimit
	}

	restoredBuckets := make([][]uint32, b.bucketCount)
	restoredOverflow := make([]uint32, 0)
	if snap.Active {
		for id, obj := range restoredObjects {
			if obj.Bucket.Overflow {
				restoredOverflow = append(restoredOverflow, id)
				continue
			}
			restoredBuckets[obj.Bucket.Index] = append(restoredBuckets[obj.Bucket.Index], id)
			if len(restoredBuckets[obj.Bucket.Index]) > b.bucketCapacity() {
				return ErrObjectLimit
			}
		}
	}

	b.active = snap.Active
	b.view = snap.View
	b.band = snap.Band
	b.objects = restoredObjects
	if snap.Active {
		b.buckets = restoredBuckets
		b.overflow = restoredOverflow
	} else {
		b.objects = make(map[uint32]SortedObject)
		b.buckets = make([][]uint32, b.bucketCount)
		b.overflow = nil
	}
	b.previous = make(map[uint32]SortedObject)
	return nil
}

// Stats 返回当前帧的排序统计。
func (b *Bucketer) Stats() BucketStats {
	return BucketStats{
		FrameID:    b.view.FrameID,
		Objects:    len(b.objects),
		Overflow:   len(b.overflow),
		Hysteresis: b.band,
	}
}

// BucketOf 返回某个物体当前所在的桶。
func (b *Bucketer) BucketOf(objID uint32) (DepthBucket, bool) {
	obj, ok := b.objects[objID]
	if !ok {
		return DepthBucket{}, false
	}
	obj.Bucket.Count = len(b.buckets[obj.Bucket.Index])
	return obj.Bucket, true
}

// OverflowCount 返回本帧进入溢出桶的物体数量。
func (b *Bucketer) OverflowCount() int {
	return len(b.overflow)
}

// BucketCapacity 返回指定桶的容量上限。
func (b *Bucketer) BucketCapacity(index int) int {
	if index < 0 || index >= b.bucketCount {
		return 0
	}
	return b.bucketCapacity()
}

// Reset 清空当前帧的全部记录。
func (b *Bucketer) Reset() error {
	b.active = false
	b.view = ViewDesc{}
	b.objects = make(map[uint32]SortedObject)
	b.buckets = make([][]uint32, b.bucketCount)
	b.overflow = nil
	b.previous = make(map[uint32]SortedObject)
	return nil
}

func validView(view ViewDesc) bool {
	near := float64(view.Near)
	far := float64(view.Far)
	return !math.IsNaN(near) && !math.IsNaN(far) &&
		!math.IsInf(near, 0) && !math.IsInf(far, 0) &&
		view.Near < view.Far
}

func (b *Bucketer) quantize(depth float32) (int, error) {
	return quantizeDepth(b.view, b.bucketCount, depth)
}

func quantizeDepth(view ViewDesc, bucketCount int, depth float32) (int, error) {
	if math.IsNaN(float64(depth)) || math.IsInf(float64(depth), 0) ||
		depth < view.Near || depth > view.Far {
		return 0, ErrInvalidDepth
	}

	rel := float64(depth) - float64(view.Near)
	span := float64(view.Far) - float64(view.Near)
	index := int(math.Floor(rel / span * float64(bucketCount)))
	if index < 0 {
		index = 0
	}
	if index >= bucketCount {
		index = bucketCount - 1
	}
	return index, nil
}

func (b *Bucketer) bucketCapacity() int {
	if b.limits.MaxPerBucket < 0 {
		return 0
	}
	return b.limits.MaxPerBucket
}

func (b *Bucketer) removeObject(obj SortedObject) {
	if obj.Bucket.Overflow {
		b.overflow = removeID(b.overflow, obj.ID)
		return
	}
	b.buckets[obj.Bucket.Index] = removeID(b.buckets[obj.Bucket.Index], obj.ID)
}

func removeID(ids []uint32, id uint32) []uint32 {
	for i, current := range ids {
		if current == id {
			return append(ids[:i], ids[i+1:]...)
		}
	}
	return ids
}

func (b *Bucketer) sortIDs(ids []uint32) {
	sort.SliceStable(ids, func(i, j int) bool {
		left := b.objects[ids[i]]
		right := b.objects[ids[j]]
		if left.Layer != right.Layer {
			return left.Layer < right.Layer
		}
		return left.ID < right.ID
	})
}

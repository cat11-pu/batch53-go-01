package task

import "errors"

// 调用方按错误码判断调色板操作失败的原因。
var (
	errNotImplemented = errors.New("not implemented")

	ErrPaletteFull     = errors.New("palette slots exhausted")
	ErrInvalidBones    = errors.New("invalid bone set")
	ErrBlockNotFound   = errors.New("palette block not found")
	ErrBoneOutOfRange  = errors.New("bone index out of range")
	ErrDrawMissing     = errors.New("draw not found")
	ErrDuplicateDraw   = errors.New("draw already acquired")
	ErrBoneSetMismatch = errors.New("bone set mismatch")
)

// BoneRef 引用一根参与蒙皮的骨骼。
type BoneRef struct {
	BoneID uint32
	Weight float32
}

// Matrix4 是列主序的骨骼变换矩阵。
type Matrix4 [16]float32

// PaletteCaps 是调色板的容量上限。
type PaletteCaps struct {
	MaxSlots         int
	MaxBonesPerBlock int
	MaxBlocks        int
}

// PaletteBlock 描述一块已经分配的骨骼矩阵槽位。
type PaletteBlock struct {
	BlockID  uint32
	BaseSlot int
	Bones    int
}

// UploadRange 是一次提交里的一段连续脏骨区间。
type UploadRange struct {
	BlockID uint32
	Start   int
	Count   int
}

// PaletteStats 汇总调色板的规模信息。
type PaletteStats struct {
	Blocks     int
	Draws      int
	Uploads    int
	DirtyBones int
}

// PaletteDraw 记录一次绘制的块绑定。
type PaletteDraw struct {
	DrawID uint64
	Block  PaletteBlock
}

// PaletteBlockState 是一块调色板的内容与脏标记。
type PaletteBlockState struct {
	Block    PaletteBlock
	Bones    []BoneRef
	Matrices []Matrix4
	Dirty    []UploadRange
}

// PaletteSnapshot 是上传器的可恢复状态。
type PaletteSnapshot struct {
	Draws  []PaletteDraw
	Blocks []PaletteBlockState
}

// Uploader 管理骨骼矩阵调色板的分配与增量上传。
type Uploader struct {
	caps PaletteCaps
}

// NewUploader 按给定上限创建上传器。
func NewUploader(caps PaletteCaps) *Uploader {
	return &Uploader{caps: caps}
}

// Acquire 为一次绘制分配调色板块。
func (u *Uploader) Acquire(drawID uint64, bones []BoneRef) (PaletteBlock, error) {
	return PaletteBlock{}, errNotImplemented
}

// UpdateBone 写入一根骨骼的变换矩阵并标记脏。
func (u *Uploader) UpdateBone(block PaletteBlock, boneIdx int, m Matrix4) error {
	return errNotImplemented
}

// Flush 把累积的脏骨区间合并成上传区间。
func (u *Uploader) Flush() ([]UploadRange, error) {
	return nil, errNotImplemented
}

// Release 归还一次绘制占用的块。
func (u *Uploader) Release(drawID uint64) error {
	return errNotImplemented
}

// Snapshot 导出上传器状态。
func (u *Uploader) Snapshot() PaletteSnapshot {
	return PaletteSnapshot{}
}

// Restore 用快照整份替换上传器状态。
func (u *Uploader) Restore(snap PaletteSnapshot) error {
	return errNotImplemented
}

// Stats 返回调色板的规模统计。
func (u *Uploader) Stats() PaletteStats {
	return PaletteStats{}
}

// Lookup 返回一次绘制当前绑定的块。
func (u *Uploader) Lookup(drawID uint64) (PaletteBlock, bool) {
	return PaletteBlock{}, false
}

// Matrix 取出块内某根骨骼的矩阵。
func (u *Uploader) Matrix(block PaletteBlock, boneIdx int) (Matrix4, bool) {
	return Matrix4{}, false
}

// DirtyCount 返回块内未上传的骨骼数量。
func (u *Uploader) DirtyCount(block PaletteBlock) int {
	return 0
}

// SlotsUsed 返回已经占用的调色板槽位数。
func (u *Uploader) SlotsUsed() int {
	return 0
}

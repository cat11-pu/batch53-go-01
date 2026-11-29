package task

import (
	"encoding/binary"
	"errors"
	"sort"
	"sync"
)

// 调用方按错误码判断调色板操作失败的原因。
var (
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
	mu       sync.Mutex
	caps     PaletteCaps
	blocks   map[uint32]*blockState
	draws    map[uint64]uint32
	released map[uint64]bool
	byBones  map[string]uint32
	free     []slotRange
	uploads  int
}

// blockState 记录一块调色板的运行时状态。
type blockState struct {
	block    PaletteBlock
	bones    []BoneRef
	matrices []Matrix4
	dirty    []bool
	refs     int
}

// slotRange 是空闲槽位的一段连续区间。
type slotRange struct {
	start int
	count int
}

// NewUploader 按给定上限创建上传器。
func NewUploader(caps PaletteCaps) *Uploader {
	u := &Uploader{
		caps:     caps,
		blocks:   make(map[uint32]*blockState),
		draws:    make(map[uint64]uint32),
		released: make(map[uint64]bool),
		byBones:  make(map[string]uint32),
	}
	if caps.MaxSlots > 0 {
		u.free = []slotRange{{start: 0, count: caps.MaxSlots}}
	}
	return u
}

// boneKey 按骨骼 ID 序列生成查重键，顺序不同键也不同。
func boneKey(bones []BoneRef) string {
	buf := make([]byte, 4*len(bones))
	for i, b := range bones {
		binary.LittleEndian.PutUint32(buf[i*4:], b.BoneID)
	}
	return string(buf)
}

// allocSlots 从空闲池里找一段长度为 n 的连续槽位。
func (u *Uploader) allocSlots(n int) (int, bool) {
	for i, r := range u.free {
		if r.count < n {
			continue
		}
		base := r.start
		if r.count == n {
			u.free = append(u.free[:i], u.free[i+1:]...)
		} else {
			u.free[i] = slotRange{start: r.start + n, count: r.count - n}
		}
		return base, true
	}
	return 0, false
}

// freeSlots 把一段槽位归还空闲池并合并相邻区间。
func (u *Uploader) freeSlots(start, count int) {
	u.free = append(u.free, slotRange{start: start, count: count})
	sort.Slice(u.free, func(i, j int) bool { return u.free[i].start < u.free[j].start })
	merged := u.free[:0]
	for _, r := range u.free {
		if len(merged) > 0 {
			last := &merged[len(merged)-1]
			if last.start+last.count == r.start {
				last.count += r.count
				continue
			}
		}
		merged = append(merged, r)
	}
	u.free = merged
}

// nextBlockID 返回当前最小可用的块 ID。
func (u *Uploader) nextBlockID() uint32 {
	var id uint32
	for {
		if _, ok := u.blocks[id]; !ok {
			return id
		}
		id++
	}
}

// Acquire 为一次绘制分配调色板块。
func (u *Uploader) Acquire(drawID uint64, bones []BoneRef) (PaletteBlock, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	if _, ok := u.draws[drawID]; ok {
		return PaletteBlock{}, ErrDuplicateDraw
	}
	if len(bones) == 0 {
		return PaletteBlock{}, ErrInvalidBones
	}
	if u.caps.MaxBonesPerBlock > 0 && len(bones) > u.caps.MaxBonesPerBlock {
		return PaletteBlock{}, ErrPaletteFull
	}

	key := boneKey(bones)
	if id, ok := u.byBones[key]; ok {
		bs := u.blocks[id]
		bs.refs++
		u.draws[drawID] = id
		delete(u.released, drawID)
		return bs.block, nil
	}

	if u.caps.MaxBlocks > 0 && len(u.blocks) >= u.caps.MaxBlocks {
		return PaletteBlock{}, ErrPaletteFull
	}
	base, ok := u.allocSlots(len(bones))
	if !ok {
		return PaletteBlock{}, ErrPaletteFull
	}

	id := u.nextBlockID()
	bs := &blockState{
		block: PaletteBlock{
			BlockID:  id,
			BaseSlot: base,
			Bones:    len(bones),
		},
		bones:    append([]BoneRef(nil), bones...),
		matrices: make([]Matrix4, len(bones)),
		dirty:    make([]bool, len(bones)),
		refs:     1,
	}
	u.blocks[id] = bs
	u.byBones[key] = id
	u.draws[drawID] = id
	delete(u.released, drawID)
	return bs.block, nil
}

// UpdateBone 写入一根骨骼的变换矩阵并标记脏。
func (u *Uploader) UpdateBone(block PaletteBlock, boneIdx int, m Matrix4) error {
	u.mu.Lock()
	defer u.mu.Unlock()

	bs, ok := u.blocks[block.BlockID]
	if !ok {
		return ErrBlockNotFound
	}
	if boneIdx < 0 || boneIdx >= bs.block.Bones {
		return ErrBoneOutOfRange
	}
	bs.matrices[boneIdx] = m
	bs.dirty[boneIdx] = true
	return nil
}

// Flush 把累积的脏骨区间合并成上传区间。
func (u *Uploader) Flush() ([]UploadRange, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	var ranges []UploadRange
	for id, bs := range u.blocks {
		start := -1
		for i := 0; i <= len(bs.dirty); i++ {
			d := i < len(bs.dirty) && bs.dirty[i]
			switch {
			case d && start < 0:
				start = i
			case !d && start >= 0:
				ranges = append(ranges, UploadRange{BlockID: id, Start: start, Count: i - start})
				start = -1
			}
			if i < len(bs.dirty) {
				bs.dirty[i] = false
			}
		}
	}
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].Start != ranges[j].Start {
			return ranges[i].Start < ranges[j].Start
		}
		return ranges[i].BlockID < ranges[j].BlockID
	})
	u.uploads += len(ranges)
	return ranges, nil
}

// Release 归还一次绘制占用的块。
func (u *Uploader) Release(drawID uint64) error {
	u.mu.Lock()
	defer u.mu.Unlock()

	id, ok := u.draws[drawID]
	if !ok {
		if u.released[drawID] {
			return nil
		}
		return ErrDrawMissing
	}
	delete(u.draws, drawID)
	u.released[drawID] = true

	bs := u.blocks[id]
	bs.refs--
	if bs.refs <= 0 {
		delete(u.blocks, id)
		delete(u.byBones, boneKey(bs.bones))
		u.freeSlots(bs.block.BaseSlot, bs.block.Bones)
	}
	return nil
}

// Snapshot 导出上传器状态。
func (u *Uploader) Snapshot() PaletteSnapshot {
	u.mu.Lock()
	defer u.mu.Unlock()

	snap := PaletteSnapshot{
		Draws:  make([]PaletteDraw, 0, len(u.draws)),
		Blocks: make([]PaletteBlockState, 0, len(u.blocks)),
	}
	for drawID, id := range u.draws {
		snap.Draws = append(snap.Draws, PaletteDraw{DrawID: drawID, Block: u.blocks[id].block})
	}
	sort.Slice(snap.Draws, func(i, j int) bool { return snap.Draws[i].DrawID < snap.Draws[j].DrawID })

	ids := make([]uint32, 0, len(u.blocks))
	for id := range u.blocks {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		bs := u.blocks[id]
		state := PaletteBlockState{
			Block:    bs.block,
			Bones:    append([]BoneRef(nil), bs.bones...),
			Matrices: append([]Matrix4(nil), bs.matrices...),
		}
		start := -1
		for i := 0; i <= len(bs.dirty); i++ {
			d := i < len(bs.dirty) && bs.dirty[i]
			switch {
			case d && start < 0:
				start = i
			case !d && start >= 0:
				state.Dirty = append(state.Dirty, UploadRange{BlockID: id, Start: start, Count: i - start})
				start = -1
			}
		}
		snap.Blocks = append(snap.Blocks, state)
	}
	return snap
}

// Restore 用快照整份替换上传器状态。
func (u *Uploader) Restore(snap PaletteSnapshot) error {
	u.mu.Lock()
	defer u.mu.Unlock()

	known := make(map[uint32]bool, len(snap.Blocks))
	for _, b := range snap.Blocks {
		known[b.Block.BlockID] = true
	}
	for _, d := range snap.Draws {
		if !known[d.Block.BlockID] {
			return ErrBlockNotFound
		}
	}

	u.blocks = make(map[uint32]*blockState, len(snap.Blocks))
	u.draws = make(map[uint64]uint32, len(snap.Draws))
	u.released = make(map[uint64]bool)
	u.byBones = make(map[string]uint32, len(snap.Blocks))
	u.free = nil
	if u.caps.MaxSlots > 0 {
		u.free = []slotRange{{start: 0, count: u.caps.MaxSlots}}
	}

	for _, b := range snap.Blocks {
		n := b.Block.Bones
		bs := &blockState{
			block:    b.Block,
			bones:    append([]BoneRef(nil), b.Bones...),
			matrices: make([]Matrix4, n),
			dirty:    make([]bool, n),
		}
		copy(bs.matrices, b.Matrices)
		for _, r := range b.Dirty {
			for i := r.Start; i < r.Start+r.Count && i < n; i++ {
				if i >= 0 {
					bs.dirty[i] = true
				}
			}
		}
		u.blocks[b.Block.BlockID] = bs
		u.byBones[boneKey(bs.bones)] = b.Block.BlockID
	}

	// 按快照中的块占用重算空闲槽位。
	u.free = nil
	if u.caps.MaxSlots > 0 {
		u.free = []slotRange{{start: 0, count: u.caps.MaxSlots}}
	}
	ids := make([]uint32, 0, len(u.blocks))
	for id := range u.blocks {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		bs := u.blocks[id]
		u.carveSlots(bs.block.BaseSlot, bs.block.Bones)
	}

	for _, d := range snap.Draws {
		u.draws[d.DrawID] = d.Block.BlockID
		u.blocks[d.Block.BlockID].refs++
	}
	return nil
}

// carveSlots 从空闲池中挖掉一段已占用的槽位。
func (u *Uploader) carveSlots(start, count int) {
	out := u.free[:0]
	for _, r := range u.free {
		if start >= r.start+r.count || start+count <= r.start {
			out = append(out, r)
			continue
		}
		if start > r.start {
			out = append(out, slotRange{start: r.start, count: start - r.start})
		}
		if start+count < r.start+r.count {
			out = append(out, slotRange{start: start + count, count: r.start + r.count - start - count})
		}
	}
	u.free = out
}

// Stats 返回调色板的规模统计。
func (u *Uploader) Stats() PaletteStats {
	u.mu.Lock()
	defer u.mu.Unlock()

	stats := PaletteStats{
		Blocks:  len(u.blocks),
		Draws:   len(u.draws),
		Uploads: u.uploads,
	}
	for _, bs := range u.blocks {
		for _, d := range bs.dirty {
			if d {
				stats.DirtyBones++
			}
		}
	}
	return stats
}

// Lookup 返回一次绘制当前绑定的块。
func (u *Uploader) Lookup(drawID uint64) (PaletteBlock, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()

	id, ok := u.draws[drawID]
	if !ok {
		return PaletteBlock{}, false
	}
	return u.blocks[id].block, true
}

// Matrix 取出块内某根骨骼的矩阵。
func (u *Uploader) Matrix(block PaletteBlock, boneIdx int) (Matrix4, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()

	bs, ok := u.blocks[block.BlockID]
	if !ok || boneIdx < 0 || boneIdx >= bs.block.Bones {
		return Matrix4{}, false
	}
	return bs.matrices[boneIdx], true
}

// DirtyCount 返回块内未上传的骨骼数量。
func (u *Uploader) DirtyCount(block PaletteBlock) int {
	u.mu.Lock()
	defer u.mu.Unlock()

	bs, ok := u.blocks[block.BlockID]
	if !ok {
		return 0
	}
	n := 0
	for _, d := range bs.dirty {
		if d {
			n++
		}
	}
	return n
}

// SlotsUsed 返回已经占用的调色板槽位数。
func (u *Uploader) SlotsUsed() int {
	u.mu.Lock()
	defer u.mu.Unlock()

	used := 0
	for _, bs := range u.blocks {
		used += bs.block.Bones
	}
	return used
}

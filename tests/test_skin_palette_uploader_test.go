package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-b-08"
)

func caps32() impl.PaletteCaps {
	return impl.PaletteCaps{MaxSlots: 32, MaxBonesPerBlock: 8, MaxBlocks: 4}
}

func boneSet(ids ...uint32) []impl.BoneRef {
	out := make([]impl.BoneRef, 0, len(ids))
	for _, id := range ids {
		out = append(out, impl.BoneRef{BoneID: id, Weight: 1})
	}
	return out
}

func identityMatrix() impl.Matrix4 {
	var m impl.Matrix4
	m[0] = 1
	m[5] = 1
	m[10] = 1
	m[15] = 1
	return m
}

func TestAcquireAllocatesBlock(t *testing.T) {
	u := impl.NewUploader(caps32())
	block, err := u.Acquire(100, boneSet(1, 2, 3))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if block.BlockID != 0 {
		t.Fatalf("block id = %d, want 0", block.BlockID)
	}
	if block.BaseSlot != 0 {
		t.Fatalf("base slot = %d, want 0", block.BaseSlot)
	}
	if block.Bones != 3 {
		t.Fatalf("bone count = %d, want 3", block.Bones)
	}
}

func TestAcquireSharesBlockForSameBones(t *testing.T) {
	u := impl.NewUploader(caps32())
	first, err := u.Acquire(100, boneSet(1, 2, 3))
	if err != nil {
		t.Fatalf("acquire first: %v", err)
	}
	second, err := u.Acquire(101, boneSet(1, 2, 3))
	if err != nil {
		t.Fatalf("acquire second: %v", err)
	}
	if second.BlockID != first.BlockID || second.BaseSlot != first.BaseSlot {
		t.Fatalf("second block = %+v, want same as %+v", second, first)
	}
}

func TestAcquireRejectsDuplicateDraw(t *testing.T) {
	u := impl.NewUploader(caps32())
	if _, err := u.Acquire(7, boneSet(1, 2)); err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	_, err := u.Acquire(7, boneSet(1, 2))
	if !errors.Is(err, impl.ErrDuplicateDraw) {
		t.Fatalf("want ErrDuplicateDraw, got %v", err)
	}
}

func TestAcquireRejectsEmptyBones(t *testing.T) {
	u := impl.NewUploader(caps32())
	_, err := u.Acquire(1, nil)
	if !errors.Is(err, impl.ErrInvalidBones) {
		t.Fatalf("want ErrInvalidBones, got %v", err)
	}
}

func TestAcquireRejectsTooManyBones(t *testing.T) {
	u := impl.NewUploader(impl.PaletteCaps{MaxSlots: 32, MaxBonesPerBlock: 4, MaxBlocks: 4})
	_, err := u.Acquire(1, boneSet(1, 2, 3, 4, 5))
	if !errors.Is(err, impl.ErrPaletteFull) {
		t.Fatalf("want ErrPaletteFull, got %v", err)
	}
}

func TestAcquireRejectsSlotExhaustion(t *testing.T) {
	u := impl.NewUploader(impl.PaletteCaps{MaxSlots: 8, MaxBonesPerBlock: 4, MaxBlocks: 4})
	if _, err := u.Acquire(1, boneSet(1, 2, 3, 4)); err != nil {
		t.Fatalf("acquire first: %v", err)
	}
	if _, err := u.Acquire(2, boneSet(5, 6, 7, 8)); err != nil {
		t.Fatalf("acquire second: %v", err)
	}
	if got := u.SlotsUsed(); got != 8 {
		t.Fatalf("slots used = %d, want 8", got)
	}
	_, err := u.Acquire(3, boneSet(9, 10))
	if !errors.Is(err, impl.ErrPaletteFull) {
		t.Fatalf("want ErrPaletteFull, got %v", err)
	}
}

func TestUpdateBoneOutOfRange(t *testing.T) {
	u := impl.NewUploader(caps32())
	block, err := u.Acquire(1, boneSet(1, 2, 3))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := u.UpdateBone(block, 3, identityMatrix()); !errors.Is(err, impl.ErrBoneOutOfRange) {
		t.Fatalf("want ErrBoneOutOfRange, got %v", err)
	}
	if err := u.UpdateBone(block, -1, identityMatrix()); !errors.Is(err, impl.ErrBoneOutOfRange) {
		t.Fatalf("want ErrBoneOutOfRange for negative index, got %v", err)
	}
}

func TestUpdateBoneUnknownBlock(t *testing.T) {
	u := impl.NewUploader(caps32())
	fake := impl.PaletteBlock{BlockID: 99, BaseSlot: 0, Bones: 3}
	err := u.UpdateBone(fake, 0, identityMatrix())
	if !errors.Is(err, impl.ErrBlockNotFound) {
		t.Fatalf("want ErrBlockNotFound, got %v", err)
	}
}

func TestMatrixLastWriteWins(t *testing.T) {
	u := impl.NewUploader(caps32())
	block, err := u.Acquire(1, boneSet(1, 2))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	first := impl.Matrix4{}
	first[0] = 1
	second := impl.Matrix4{}
	second[0] = 2
	second[15] = 2
	if err := u.UpdateBone(block, 0, first); err != nil {
		t.Fatalf("update first: %v", err)
	}
	if err := u.UpdateBone(block, 0, second); err != nil {
		t.Fatalf("update second: %v", err)
	}
	got, ok := u.Matrix(block, 0)
	if !ok {
		t.Fatalf("matrix not found")
	}
	if got != second {
		t.Fatalf("matrix = %v, want last write %v", got, second)
	}
}

func TestFlushMergesContiguousDirty(t *testing.T) {
	u := impl.NewUploader(caps32())
	block, err := u.Acquire(1, boneSet(1, 2, 3, 4, 5, 6))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	for _, idx := range []int{0, 1, 2, 5} {
		if err := u.UpdateBone(block, idx, identityMatrix()); err != nil {
			t.Fatalf("update bone %d: %v", idx, err)
		}
	}
	ranges, err := u.Flush()
	if err != nil {
		t.Fatalf("flush: %v", err)
	}
	if len(ranges) != 2 {
		t.Fatalf("range count = %d, want 2 (%+v)", len(ranges), ranges)
	}
	if ranges[0] != (impl.UploadRange{BlockID: 0, Start: 0, Count: 3}) {
		t.Fatalf("first range = %+v, want {0 0 3}", ranges[0])
	}
	if ranges[1] != (impl.UploadRange{BlockID: 0, Start: 5, Count: 1}) {
		t.Fatalf("second range = %+v, want {0 5 1}", ranges[1])
	}
}

func TestFlushClearsDirty(t *testing.T) {
	u := impl.NewUploader(caps32())
	block, err := u.Acquire(1, boneSet(1, 2))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := u.UpdateBone(block, 1, identityMatrix()); err != nil {
		t.Fatalf("update: %v", err)
	}
	first, err := u.Flush()
	if err != nil || len(first) != 1 {
		t.Fatalf("first flush = %+v err=%v, want one range", first, err)
	}
	second, err := u.Flush()
	if err != nil {
		t.Fatalf("second flush: %v", err)
	}
	if len(second) != 0 {
		t.Fatalf("second flush returned %+v, want empty", second)
	}
}

func TestReleaseUnknownDraw(t *testing.T) {
	u := impl.NewUploader(caps32())
	err := u.Release(404)
	if !errors.Is(err, impl.ErrDrawMissing) {
		t.Fatalf("want ErrDrawMissing, got %v", err)
	}
}

func TestReleaseTwiceIsIdempotent(t *testing.T) {
	u := impl.NewUploader(caps32())
	if _, err := u.Acquire(5, boneSet(1, 2)); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := u.Release(5); err != nil {
		t.Fatalf("first release: %v", err)
	}
	if err := u.Release(5); err != nil {
		t.Fatalf("second release should be idempotent, got %v", err)
	}
	if _, ok := u.Lookup(5); ok {
		t.Fatalf("draw 5 still bound after release")
	}
}

func TestSnapshotRestorePreservesMatrices(t *testing.T) {
	u := impl.NewUploader(caps32())
	block, err := u.Acquire(5, boneSet(1, 2, 3))
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	want := identityMatrix()
	want[12] = 4
	if err := u.UpdateBone(block, 1, want); err != nil {
		t.Fatalf("update: %v", err)
	}
	snap := u.Snapshot()
	other := impl.NewUploader(caps32())
	if err := other.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	restored, ok := other.Lookup(5)
	if !ok {
		t.Fatalf("draw 5 missing after restore")
	}
	if restored != block {
		t.Fatalf("restored block = %+v, want %+v", restored, block)
	}
	got, ok := other.Matrix(restored, 1)
	if !ok {
		t.Fatalf("matrix missing after restore")
	}
	if got != want {
		t.Fatalf("restored matrix = %v, want %v", got, want)
	}
	if n := other.DirtyCount(restored); n != 1 {
		t.Fatalf("dirty count after restore = %d, want 1", n)
	}
}

func TestStatsReportsDrawsAndDirty(t *testing.T) {
	u := impl.NewUploader(caps32())
	block, err := u.Acquire(100, boneSet(1, 2))
	if err != nil {
		t.Fatalf("acquire first: %v", err)
	}
	if _, err := u.Acquire(101, boneSet(1, 2)); err != nil {
		t.Fatalf("acquire second: %v", err)
	}
	if err := u.UpdateBone(block, 0, identityMatrix()); err != nil {
		t.Fatalf("update 0: %v", err)
	}
	if err := u.UpdateBone(block, 1, identityMatrix()); err != nil {
		t.Fatalf("update 1: %v", err)
	}
	stats := u.Stats()
	if stats.Blocks != 1 {
		t.Fatalf("stats.Blocks = %d, want 1", stats.Blocks)
	}
	if stats.Draws != 2 {
		t.Fatalf("stats.Draws = %d, want 2", stats.Draws)
	}
	if stats.DirtyBones != 2 {
		t.Fatalf("stats.DirtyBones = %d, want 2", stats.DirtyBones)
	}
}

package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-b-02"
)

func TestRegisterMaterialStoresVariants(t *testing.T) {
	v := impl.NewVariantMask(impl.VariantConfig{MaxCached: 8, ScanBudget: 8, MaxPasses: 2})
	if err := v.RegisterMaterial(7, []uint32{1, 3}); err != nil {
		t.Fatalf("register material: %v", err)
	}
	snap := v.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("snapshot entries = %d, want 1", len(snap))
	}
	if got := snap[7]; got != 0x0a {
		t.Fatalf("material 7 mask = %#x, want 0x0a", got)
	}
}

func TestRegisterMaterialRejectsBadInput(t *testing.T) {
	cases := []struct {
		id       uint32
		variants []uint32
	}{
		{0, []uint32{0}},
		{4, nil},
		{5, []uint32{64}},
	}
	for _, c := range cases {
		v := impl.NewVariantMask(impl.VariantConfig{MaxCached: 8, ScanBudget: 8, MaxPasses: 2})
		if err := v.RegisterMaterial(c.id, c.variants); !errors.Is(err, impl.ErrInvalidInput) {
			t.Fatalf("register(%d, %v) err = %v, want ErrInvalidInput", c.id, c.variants, err)
		}
	}
}

func TestRegisterMaterialRejectsDuplicate(t *testing.T) {
	v := impl.NewVariantMask(impl.VariantConfig{MaxCached: 8, ScanBudget: 8, MaxPasses: 2})
	if err := v.RegisterMaterial(5, []uint32{0}); err != nil {
		t.Fatalf("first register: %v", err)
	}
	if err := v.RegisterMaterial(5, []uint32{0}); !errors.Is(err, impl.ErrDuplicateMaterial) {
		t.Fatalf("second register err = %v, want ErrDuplicateMaterial", err)
	}
}

func TestRegisterMaterialRejectsCapacity(t *testing.T) {
	v := impl.NewVariantMask(impl.VariantConfig{MaxCached: 2, ScanBudget: 4, MaxPasses: 2})
	if err := v.RegisterMaterial(9, []uint32{0, 1}); err != nil {
		t.Fatalf("register within capacity: %v", err)
	}
	if err := v.RegisterMaterial(10, []uint32{0}); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("register beyond capacity err = %v, want ErrCapacity", err)
	}
	if got := v.Stats().Cached; got != 2 {
		t.Fatalf("cached variants = %d, want 2", got)
	}
}

func TestSetPassMaskRetainsVariants(t *testing.T) {
	v := impl.NewVariantMask(impl.VariantConfig{MaxCached: 8, ScanBudget: 8, MaxPasses: 2})
	if err := v.RegisterMaterial(3, []uint32{0, 1}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := v.SetPassMask(0, 1<<0); err != nil {
		t.Fatalf("set pass mask: %v", err)
	}
	refs, err := v.Cull()
	if err != nil {
		t.Fatalf("cull: %v", err)
	}
	if len(refs) != 1 {
		t.Fatalf("culled refs = %d, want 1", len(refs))
	}
	if refs[0].Key != (impl.VariantKey{Material: 3, Variant: 1}) {
		t.Fatalf("culled key = %+v, want material 3 variant 1", refs[0].Key)
	}
}

func TestSetPassMaskRejectsUnknownPass(t *testing.T) {
	v := impl.NewVariantMask(impl.VariantConfig{MaxCached: 8, ScanBudget: 8, MaxPasses: 2})
	if err := v.SetPassMask(2, 1); !errors.Is(err, impl.ErrUnknownPass) {
		t.Fatalf("pass 2 err = %v, want ErrUnknownPass", err)
	}
	if err := v.RegisterMaterial(6, []uint32{0}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := v.SetPassMask(0, 1<<5); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("mask with unregistered bit err = %v, want ErrInvalidInput", err)
	}
}

func TestAcquireVariantIsIdempotent(t *testing.T) {
	v := impl.NewVariantMask(impl.VariantConfig{MaxCached: 8, ScanBudget: 8, MaxPasses: 2})
	if err := v.RegisterMaterial(4, []uint32{0, 1}); err != nil {
		t.Fatalf("register: %v", err)
	}
	key := impl.VariantKey{Material: 4, Variant: 1}
	first, err := v.AcquireVariant(key)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	second, err := v.AcquireVariant(key)
	if err != nil {
		t.Fatalf("second acquire: %v", err)
	}
	if first != 1 || second != 1 {
		t.Fatalf("acquired indexes = %d,%d, want 1,1", first, second)
	}
	if got := v.RefCount(key); got != 2 {
		t.Fatalf("refcount = %d, want 2", got)
	}
	if err := v.ReleaseVariant(key); err != nil {
		t.Fatalf("release: %v", err)
	}
	if err := v.ReleaseVariant(key); err != nil {
		t.Fatalf("second release: %v", err)
	}
	if got := v.RefCount(key); got != 0 {
		t.Fatalf("refcount after release = %d, want 0", got)
	}
}

func TestAcquireVariantRejectsUnknownKey(t *testing.T) {
	v := impl.NewVariantMask(impl.VariantConfig{MaxCached: 8, ScanBudget: 8, MaxPasses: 2})
	if err := v.RegisterMaterial(4, []uint32{0}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := v.AcquireVariant(impl.VariantKey{Material: 4, Variant: 5}); !errors.Is(err, impl.ErrUnknownVariant) {
		t.Fatalf("unknown variant of known material err = %v, want ErrUnknownVariant", err)
	}
	if _, err := v.AcquireVariant(impl.VariantKey{Material: 90, Variant: 0}); !errors.Is(err, impl.ErrUnknownVariant) {
		t.Fatalf("unknown material err = %v, want ErrUnknownVariant", err)
	}
}

func TestReleaseVariantRejectsUnderflow(t *testing.T) {
	v := impl.NewVariantMask(impl.VariantConfig{MaxCached: 8, ScanBudget: 8, MaxPasses: 2})
	if err := v.RegisterMaterial(4, []uint32{0}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := v.ReleaseVariant(impl.VariantKey{Material: 4, Variant: 0}); !errors.Is(err, impl.ErrRefUnderflow) {
		t.Fatalf("release without acquire err = %v, want ErrRefUnderflow", err)
	}
	if err := v.ReleaseVariant(impl.VariantKey{Material: 4, Variant: 9}); !errors.Is(err, impl.ErrUnknownVariant) {
		t.Fatalf("release unknown variant err = %v, want ErrUnknownVariant", err)
	}
}

func TestCullRespectsScanBudget(t *testing.T) {
	v := impl.NewVariantMask(impl.VariantConfig{MaxCached: 8, ScanBudget: 2, MaxPasses: 2})
	if err := v.RegisterMaterial(7, []uint32{0, 1, 2}); err != nil {
		t.Fatalf("register: %v", err)
	}
	refs, err := v.Cull()
	if !errors.Is(err, impl.ErrScanBudget) {
		t.Fatalf("cull err = %v, want ErrScanBudget", err)
	}
	if len(refs) != 2 {
		t.Fatalf("culled refs = %d, want 2", len(refs))
	}
	if refs[0].Key != (impl.VariantKey{Material: 7, Variant: 0}) || refs[1].Key != (impl.VariantKey{Material: 7, Variant: 1}) {
		t.Fatalf("culled keys = %+v, want (7,0) then (7,1)", refs)
	}
}

func TestCullIsStableOrdered(t *testing.T) {
	v := impl.NewVariantMask(impl.VariantConfig{MaxCached: 16, ScanBudget: 16, MaxPasses: 2})
	if err := v.RegisterMaterial(5, []uint32{0, 1}); err != nil {
		t.Fatalf("register 5: %v", err)
	}
	if err := v.RegisterMaterial(2, []uint32{0}); err != nil {
		t.Fatalf("register 2: %v", err)
	}
	refs, err := v.Cull()
	if err != nil {
		t.Fatalf("cull: %v", err)
	}
	want := []impl.VariantKey{
		{Material: 2, Variant: 0},
		{Material: 5, Variant: 0},
		{Material: 5, Variant: 1},
	}
	if len(refs) != len(want) {
		t.Fatalf("culled refs = %d, want %d", len(refs), len(want))
	}
	for i := range want {
		if refs[i].Key != want[i] {
			t.Fatalf("refs[%d] = %+v, want %+v", i, refs[i].Key, want[i])
		}
	}
}

func TestInvalidateMarksRecompile(t *testing.T) {
	v := impl.NewVariantMask(impl.VariantConfig{MaxCached: 8, ScanBudget: 8, MaxPasses: 2})
	if err := v.RegisterMaterial(6, []uint32{0, 1}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := v.Invalidate(6); err != nil {
		t.Fatalf("invalidate: %v", err)
	}
	if got := v.PendingRecompiles(); len(got) != 1 || got[0] != 6 {
		t.Fatalf("pending recompiles = %v, want [6]", got)
	}
	if got := v.Stats().Recompiles; got != 1 {
		t.Fatalf("recompile counter = %d, want 1", got)
	}
	if got := v.Snapshot()[6]; got != 0x03 {
		t.Fatalf("material 6 mask after invalidate = %#x, want 0x03", got)
	}
	refs, err := v.Cull()
	if err != nil {
		t.Fatalf("cull after invalidate: %v", err)
	}
	if len(refs) != 2 {
		t.Fatalf("culled refs after invalidate = %d, want 2", len(refs))
	}
}

func TestInvalidateRejectsUnknownMaterial(t *testing.T) {
	v := impl.NewVariantMask(impl.VariantConfig{MaxCached: 8, ScanBudget: 8, MaxPasses: 2})
	if err := v.Invalidate(99); !errors.Is(err, impl.ErrUnknownMaterial) {
		t.Fatalf("invalidate unknown err = %v, want ErrUnknownMaterial", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	src := impl.NewVariantMask(impl.VariantConfig{MaxCached: 8, ScanBudget: 8, MaxPasses: 2})
	if err := src.RegisterMaterial(2, []uint32{0, 1}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := src.AcquireVariant(impl.VariantKey{Material: 2, Variant: 0}); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	snap := src.Snapshot()

	dst := impl.NewVariantMask(impl.VariantConfig{MaxCached: 8, ScanBudget: 8, MaxPasses: 2})
	if err := dst.RegisterMaterial(2, []uint32{0, 1}); err != nil {
		t.Fatalf("register on dst: %v", err)
	}
	if err := dst.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	got := dst.Snapshot()
	if len(got) != 1 || got[2] != 0x03 {
		t.Fatalf("restored snapshot = %v, want map[2:0x03]", got)
	}
	if n := dst.RefCount(impl.VariantKey{Material: 2, Variant: 0}); n != 0 {
		t.Fatalf("restored refcount = %d, want 0", n)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	v := impl.NewVariantMask(impl.VariantConfig{MaxCached: 8, ScanBudget: 8, MaxPasses: 2})
	if err := v.RegisterMaterial(1, []uint32{0}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := v.Restore(map[uint32]uint64{8: 1}); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("unknown material in snapshot err = %v, want ErrInvalidSnapshot", err)
	}
	if err := v.Restore(map[uint32]uint64{1: 1 << 5}); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("bit outside material variants err = %v, want ErrInvalidSnapshot", err)
	}
}

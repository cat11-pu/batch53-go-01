package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-b-06"
)

func newContainer(maxLayers, capacity, alignment int) *impl.TextureArrayContainer {
	return impl.NewContainer(impl.ContainerCaps{
		MaxLayers:     maxLayers,
		LayerCapacity: capacity,
		Alignment:     alignment,
	})
}

func TestInsertPlacesTextureInFirstLayer(t *testing.T) {
	c := newContainer(2, 100, 1)
	first, err := c.Insert(impl.TextureDesc{Name: "albedo", Width: 10, Height: 10, Mips: 1})
	if err != nil {
		t.Fatalf("insert first: %v", err)
	}
	if first.Layer != 0 || first.Offset != 0 || first.Span != 100 || first.Handle != 1 {
		t.Fatalf("first layer = %+v, want layer 0 offset 0 span 100 handle 1", first)
	}
	second, err := c.Insert(impl.TextureDesc{Name: "normal", Width: 2, Height: 2, Mips: 1})
	if err != nil {
		t.Fatalf("insert second: %v", err)
	}
	if second.Layer != 1 || second.Offset != 0 || second.Span != 4 {
		t.Fatalf("second layer = %+v, want layer 1 offset 0 span 4", second)
	}
}

func TestInsertComputesMipChainTexels(t *testing.T) {
	c := newContainer(1, 100, 1)
	slot, err := c.Insert(impl.TextureDesc{Name: "mipchain", Width: 4, Height: 4, Mips: 3})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if slot.Span != 21 {
		t.Fatalf("span = %d, want 21", slot.Span)
	}
}

func TestInsertAlignsOffset(t *testing.T) {
	c := newContainer(1, 100, 8)
	first, err := c.Insert(impl.TextureDesc{Name: "a", Width: 3, Height: 1, Mips: 1})
	if err != nil {
		t.Fatalf("insert a: %v", err)
	}
	if first.Offset != 0 || first.Span != 3 {
		t.Fatalf("first slot = %+v, want offset 0 span 3", first)
	}
	second, err := c.Insert(impl.TextureDesc{Name: "b", Width: 2, Height: 1, Mips: 1})
	if err != nil {
		t.Fatalf("insert b: %v", err)
	}
	if second.Offset != 8 || second.Span != 2 {
		t.Fatalf("second slot = %+v, want offset 8 span 2", second)
	}
}

func TestInsertRejectsBadTexture(t *testing.T) {
	c := newContainer(1, 100, 1)
	cases := []impl.TextureDesc{
		{Name: "zero-width", Width: 0, Height: 4, Mips: 1},
		{Name: "zero-mips", Width: 4, Height: 4, Mips: 0},
		{Name: "too-many-mips", Width: 8, Height: 8, Mips: 5},
		{Name: "", Width: 4, Height: 4, Mips: 1},
	}
	for _, tex := range cases {
		if _, err := c.Insert(tex); !errors.Is(err, impl.ErrInvalidTexture) {
			t.Fatalf("insert %+v err = %v, want ErrInvalidTexture", tex, err)
		}
	}
}

func TestInsertRejectsDuplicateName(t *testing.T) {
	c := newContainer(2, 100, 1)
	if _, err := c.Insert(impl.TextureDesc{Name: "dup", Width: 2, Height: 2, Mips: 1}); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if _, err := c.Insert(impl.TextureDesc{Name: "dup", Width: 2, Height: 2, Mips: 1}); !errors.Is(err, impl.ErrDuplicateTexture) {
		t.Fatalf("duplicate name err = %v, want ErrDuplicateTexture", err)
	}
}

func TestInsertReturnsNoLayerWhenFull(t *testing.T) {
	c := newContainer(1, 10, 1)
	if _, err := c.Insert(impl.TextureDesc{Name: "a", Width: 3, Height: 2, Mips: 1}); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if _, err := c.Insert(impl.TextureDesc{Name: "b", Width: 3, Height: 2, Mips: 1}); !errors.Is(err, impl.ErrNoLayer) {
		t.Fatalf("second insert err = %v, want ErrNoLayer", err)
	}
}

func TestRemoveMakesSpaceReusable(t *testing.T) {
	c := newContainer(1, 100, 1)
	first, err := c.Insert(impl.TextureDesc{Name: "a", Width: 10, Height: 5, Mips: 1})
	if err != nil {
		t.Fatalf("insert a: %v", err)
	}
	if _, err := c.Insert(impl.TextureDesc{Name: "b", Width: 10, Height: 5, Mips: 1}); err != nil {
		t.Fatalf("insert b: %v", err)
	}
	if err := c.Remove(first); err != nil {
		t.Fatalf("remove a: %v", err)
	}
	again, err := c.Insert(impl.TextureDesc{Name: "c", Width: 10, Height: 5, Mips: 1})
	if err != nil {
		t.Fatalf("insert c: %v", err)
	}
	if again.Layer != 0 || again.Offset != 0 {
		t.Fatalf("reused slot = %+v, want layer 0 offset 0", again)
	}
}

func TestRemoveIsIdempotent(t *testing.T) {
	c := newContainer(1, 100, 1)
	slot, err := c.Insert(impl.TextureDesc{Name: "a", Width: 4, Height: 4, Mips: 1})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := c.Remove(slot); err != nil {
		t.Fatalf("first remove: %v", err)
	}
	if err := c.Remove(slot); err != nil {
		t.Fatalf("second remove = %v, want nil", err)
	}
	if err := c.Remove(impl.ArrayLayer{Handle: 77}); !errors.Is(err, impl.ErrUnknownHandle) {
		t.Fatalf("unknown handle err = %v, want ErrUnknownHandle", err)
	}
}

func TestReserveEnforcesLayerCapacity(t *testing.T) {
	c := newContainer(1, 100, 1)
	if _, err := c.Insert(impl.TextureDesc{Name: "a", Width: 5, Height: 10, Mips: 1}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := c.Reserve(0, 60); !errors.Is(err, impl.ErrLayerFull) {
		t.Fatalf("over reserve err = %v, want ErrLayerFull", err)
	}
	if err := c.Reserve(5, 1); !errors.Is(err, impl.ErrInvalidLayer) {
		t.Fatalf("reserve on out of range layer err = %v, want ErrInvalidLayer", err)
	}
	if err := c.Reserve(0, 20); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	info, err := c.Usage(0)
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if info.Used != 70 || info.Capacity != 100 || info.Slots != 1 {
		t.Fatalf("usage = %+v, want used 70 capacity 100 slots 1", info)
	}
}

func TestLayersReportsUsage(t *testing.T) {
	c := newContainer(2, 100, 1)
	if _, err := c.Insert(impl.TextureDesc{Name: "a", Width: 10, Height: 6, Mips: 1}); err != nil {
		t.Fatalf("insert a: %v", err)
	}
	if _, err := c.Insert(impl.TextureDesc{Name: "b", Width: 8, Height: 5, Mips: 1}); err != nil {
		t.Fatalf("insert b: %v", err)
	}
	if _, err := c.Insert(impl.TextureDesc{Name: "c", Width: 4, Height: 5, Mips: 1}); err != nil {
		t.Fatalf("insert c: %v", err)
	}
	layers := c.Layers()
	if len(layers) != 2 {
		t.Fatalf("layers = %+v, want 2 entries", layers)
	}
	if layers[0].Layer != 0 || layers[0].Used != 100 || layers[0].Slots != 2 {
		t.Fatalf("layer 0 = %+v, want used 100 slots 2", layers[0])
	}
	if layers[1].Layer != 1 || layers[1].Used != 20 || layers[1].Slots != 1 {
		t.Fatalf("layer 1 = %+v, want used 20 slots 1", layers[1])
	}
}

func TestCompactMovesSlotsDown(t *testing.T) {
	c := newContainer(3, 100, 1)
	if _, err := c.Insert(impl.TextureDesc{Name: "a", Width: 10, Height: 6, Mips: 1}); err != nil {
		t.Fatalf("insert a: %v", err)
	}
	second, err := c.Insert(impl.TextureDesc{Name: "b", Width: 8, Height: 5, Mips: 1})
	if err != nil {
		t.Fatalf("insert b: %v", err)
	}
	third, err := c.Insert(impl.TextureDesc{Name: "c", Width: 4, Height: 5, Mips: 1})
	if err != nil {
		t.Fatalf("insert c: %v", err)
	}
	if err := c.Remove(second); err != nil {
		t.Fatalf("remove b: %v", err)
	}
	moves, err := c.Compact()
	if err != nil {
		t.Fatalf("compact: %v", err)
	}
	if len(moves) != 1 {
		t.Fatalf("moves = %+v, want 1 move", moves)
	}
	if moves[0].Handle != third.Handle || moves[0].From != 1 || moves[0].To != 0 || moves[0].Offset != 60 {
		t.Fatalf("move = %+v, want handle %d from 1 to 0 offset 60", moves[0], third.Handle)
	}
	found, ok := c.Find(third.Handle)
	if !ok || found.Layer != 0 || found.Offset != 60 {
		t.Fatalf("find after compact = %+v ok=%v, want layer 0 offset 60", found, ok)
	}
}

func TestCompactReturnsNothingToCompact(t *testing.T) {
	c := newContainer(2, 100, 1)
	if _, err := c.Insert(impl.TextureDesc{Name: "a", Width: 4, Height: 4, Mips: 1}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := c.Compact(); !errors.Is(err, impl.ErrNothingToCompact) {
		t.Fatalf("compact err = %v, want ErrNothingToCompact", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	src := newContainer(2, 100, 1)
	first, err := src.Insert(impl.TextureDesc{Name: "a", Width: 10, Height: 4, Mips: 1})
	if err != nil {
		t.Fatalf("insert a: %v", err)
	}
	if _, err := src.Insert(impl.TextureDesc{Name: "b", Width: 6, Height: 5, Mips: 1}); err != nil {
		t.Fatalf("insert b: %v", err)
	}
	snap := src.Snapshot()

	dst := newContainer(2, 100, 1)
	if err := dst.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	dstLayers := dst.Layers()
	srcLayers := src.Layers()
	if len(dstLayers) != len(srcLayers) {
		t.Fatalf("restored layers = %+v, want %+v", dstLayers, srcLayers)
	}
	for i := range srcLayers {
		if dstLayers[i] != srcLayers[i] {
			t.Fatalf("layer %d = %+v, want %+v", i, dstLayers[i], srcLayers[i])
		}
	}
	found, ok := dst.Find(first.Handle)
	if !ok || found.Layer != first.Layer || found.Offset != first.Offset {
		t.Fatalf("restored find = %+v ok=%v, want layer %d offset %d", found, ok, first.Layer, first.Offset)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	c := newContainer(2, 100, 1)
	overlap := impl.ContainerSnapshot{
		Slots: []impl.SlotRecord{
			{Handle: 1, Name: "a", Layer: 0, Offset: 0, Span: 20, Mips: 1},
			{Handle: 2, Name: "b", Layer: 0, Offset: 10, Span: 20, Mips: 1},
		},
	}
	if err := c.Restore(overlap); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("overlapping slots err = %v, want ErrInvalidSnapshot", err)
	}
	outOfRange := impl.ContainerSnapshot{
		Slots: []impl.SlotRecord{
			{Handle: 1, Name: "a", Layer: 3, Offset: 0, Span: 8, Mips: 1},
		},
	}
	if err := c.Restore(outOfRange); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("layer out of range err = %v, want ErrInvalidSnapshot", err)
	}
}

func TestInsertHandlesAreMonotonic(t *testing.T) {
	c := newContainer(2, 100, 1)
	first, err := c.Insert(impl.TextureDesc{Name: "a", Width: 4, Height: 4, Mips: 1})
	if err != nil {
		t.Fatalf("insert a: %v", err)
	}
	if err := c.Remove(first); err != nil {
		t.Fatalf("remove a: %v", err)
	}
	second, err := c.Insert(impl.TextureDesc{Name: "b", Width: 4, Height: 4, Mips: 1})
	if err != nil {
		t.Fatalf("insert b: %v", err)
	}
	if second.Handle <= first.Handle {
		t.Fatalf("handle after remove = %d, want greater than %d", second.Handle, first.Handle)
	}
	if _, ok := c.Find(first.Handle); ok {
		t.Fatalf("removed handle %d still found", first.Handle)
	}
}

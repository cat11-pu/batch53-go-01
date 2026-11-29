package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-b-18"
)

func newCache() *impl.AtlasCache {
	return impl.NewCache(impl.GlyphCaps{PageSize: 16, MaxPages: 2, MaxGlyphs: 64})
}

func mustGet(t *testing.T, c *impl.AtlasCache, font, glyph uint32, size int) impl.GlyphEntry {
	t.Helper()
	entry, err := c.Get(font, glyph, size)
	if err != nil {
		t.Fatalf("get glyph %d/%d at %d: %v", font, glyph, size, err)
	}
	return entry
}

func TestGetPlacesAndPacksFirstRow(t *testing.T) {
	c := newCache()
	a := mustGet(t, c, 1, 1, 8)
	if a.Page != 0 || a.X != 0 || a.Y != 0 || a.W != 8 || a.H != 8 {
		t.Fatalf("first glyph = %+v, want page 0 at 0,0 with 8x8", a)
	}
	if a.Refs != 1 || a.Frame != 0 || a.Pending {
		t.Fatalf("first glyph refs = %d frame = %d pending = %v, want 1/0/false", a.Refs, a.Frame, a.Pending)
	}
	b := mustGet(t, c, 1, 2, 8)
	if b.Page != 0 || b.X != 8 || b.Y != 0 {
		t.Fatalf("second glyph = %+v, want page 0 at 8,0", b)
	}
	stats := c.Stats()
	if stats.Entries != 2 || stats.Pages != 1 || stats.Live != 2 || stats.Candidates != 0 || stats.Texels != 128 {
		t.Fatalf("stats = %+v, want 2 entries, 1 page, 2 live, 128 texels", stats)
	}
}

func TestGetWrapsToNextRow(t *testing.T) {
	c := newCache()
	mustGet(t, c, 1, 1, 8)
	mustGet(t, c, 1, 2, 8)
	c3 := mustGet(t, c, 1, 3, 8)
	if c3.Page != 0 || c3.X != 0 || c3.Y != 8 {
		t.Fatalf("third glyph = %+v, want page 0 at 0,8", c3)
	}
	c4 := mustGet(t, c, 1, 4, 8)
	if c4.Page != 0 || c4.X != 8 || c4.Y != 8 {
		t.Fatalf("fourth glyph = %+v, want page 0 at 8,8", c4)
	}
}

func TestGetOpensSecondPage(t *testing.T) {
	c := newCache()
	for i := uint32(1); i <= 4; i++ {
		mustGet(t, c, 1, i, 8)
	}
	tall := mustGet(t, c, 1, 5, 9)
	if tall.Page != 1 || tall.X != 0 || tall.Y != 0 {
		t.Fatalf("size 9 glyph = %+v, want page 1 at 0,0", tall)
	}
	if got := c.PageCount(); got != 2 {
		t.Fatalf("pages = %d, want 2", got)
	}
}

func TestGetHitsSameEntry(t *testing.T) {
	c := newCache()
	first := mustGet(t, c, 3, 7, 8)
	second := mustGet(t, c, 3, 7, 8)
	if second.Page != first.Page || second.X != first.X || second.Y != first.Y {
		t.Fatalf("second get moved the glyph: first=%+v second=%+v", first, second)
	}
	if second.Refs != 2 {
		t.Fatalf("refs = %d, want 2", second.Refs)
	}
	if got := c.Stats().Entries; got != 1 {
		t.Fatalf("entries = %d, want 1", got)
	}
}

func TestGetRejectsInvalidSize(t *testing.T) {
	c := newCache()
	if _, err := c.Get(1, 1, 0); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("size 0: want ErrInvalidSize, got %v", err)
	}
	if _, err := c.Get(1, 1, -4); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("size -4: want ErrInvalidSize, got %v", err)
	}
	if got := c.Stats().Entries; got != 0 {
		t.Fatalf("entries = %d after rejects, want 0", got)
	}
}

func TestGetAtMaxPagesReturnsAtlasFull(t *testing.T) {
	c := impl.NewCache(impl.GlyphCaps{PageSize: 16, MaxPages: 1, MaxGlyphs: 64})
	for i := uint32(1); i <= 4; i++ {
		mustGet(t, c, 1, i, 8)
	}
	if _, err := c.Get(1, 5, 9); !errors.Is(err, impl.ErrAtlasFull) {
		t.Fatalf("ninth row glyph: want ErrAtlasFull, got %v", err)
	}
	if got := c.Stats().Entries; got != 4 {
		t.Fatalf("entries = %d, want 4", got)
	}
}

func TestEndFrameMarksCandidates(t *testing.T) {
	c := newCache()
	mustGet(t, c, 2, 5, 8)
	mustGet(t, c, 1, 9, 8)
	mustGet(t, c, 1, 3, 8)
	cands, err := c.EndFrame(1)
	if err != nil {
		t.Fatalf("end frame: %v", err)
	}
	if len(cands) != 3 {
		t.Fatalf("candidates = %d, want 3", len(cands))
	}
	want := []impl.GlyphKey{
		{FontID: 1, GlyphID: 3, Size: 8},
		{FontID: 1, GlyphID: 9, Size: 8},
		{FontID: 2, GlyphID: 5, Size: 8},
	}
	for i, key := range want {
		if cands[i].Key != key {
			t.Fatalf("candidate %d = %+v, want key %+v", i, cands[i], key)
		}
		if !cands[i].Pending {
			t.Fatalf("candidate %d is not marked pending", i)
		}
	}
	stats := c.Stats()
	if stats.Candidates != 3 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want 3 candidates and 0 live", stats)
	}
}

func TestEndFrameKeepsTouchedLive(t *testing.T) {
	c := newCache()
	mustGet(t, c, 1, 1, 8)
	mustGet(t, c, 1, 2, 8)
	if _, err := c.EndFrame(1); err != nil {
		t.Fatalf("end frame 1: %v", err)
	}
	mustGet(t, c, 1, 1, 8)
	cands, err := c.EndFrame(2)
	if err != nil {
		t.Fatalf("end frame 2: %v", err)
	}
	if len(cands) != 1 || cands[0].Key != (impl.GlyphKey{FontID: 1, GlyphID: 2, Size: 8}) {
		t.Fatalf("candidates = %+v, want only glyph 1/2", cands)
	}
	live, ok := c.Lookup(1, 1, 8)
	if !ok || live.Pending {
		t.Fatalf("touched glyph = %+v ok = %v, want live entry", live, ok)
	}
}

func TestEndFrameRejectsNonAdvancingFrame(t *testing.T) {
	c := newCache()
	if _, err := c.EndFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("frame 0: want ErrFrameOrder, got %v", err)
	}
	if _, err := c.EndFrame(1); err != nil {
		t.Fatalf("frame 1: %v", err)
	}
	if _, err := c.EndFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame 1: want ErrFrameOrder, got %v", err)
	}
	if _, err := c.EndFrame(2); err != nil {
		t.Fatalf("frame 2: %v", err)
	}
	if got := c.Frame(); got != 2 {
		t.Fatalf("frame = %d, want 2", got)
	}
}

func TestGetEvictsCandidatesUnderPressure(t *testing.T) {
	c := impl.NewCache(impl.GlyphCaps{PageSize: 16, MaxPages: 1, MaxGlyphs: 64})
	for i := uint32(1); i <= 4; i++ {
		mustGet(t, c, 1, i, 8)
	}
	if _, err := c.EndFrame(1); err != nil {
		t.Fatalf("end frame: %v", err)
	}
	fresh := mustGet(t, c, 1, 9, 8)
	if fresh.Page != 0 || fresh.X != 0 || fresh.Y != 0 {
		t.Fatalf("fresh glyph = %+v, want page 0 at 0,0 after eviction", fresh)
	}
	stats := c.Stats()
	if stats.Entries != 1 || stats.Candidates != 0 || stats.Live != 1 {
		t.Fatalf("stats = %+v, want 1 live entry and no candidates", stats)
	}
	if _, ok := c.Lookup(1, 1, 8); ok {
		t.Fatalf("evicted glyph must not stay resident")
	}
}

func TestPackIsIdempotent(t *testing.T) {
	c := newCache()
	first, err := c.Pack(impl.GlyphEntry{Key: impl.GlyphKey{FontID: 1, GlyphID: 1, Size: 8}})
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	if first.Page != 0 || first.X != 0 || first.Y != 0 || first.W != 8 || first.H != 8 {
		t.Fatalf("packed entry = %+v, want page 0 at 0,0 with 8x8", first)
	}
	second, err := c.Pack(first)
	if err != nil {
		t.Fatalf("pack repeated: %v", err)
	}
	if second.Page != first.Page || second.X != first.X || second.Y != first.Y {
		t.Fatalf("repeated pack moved the glyph: first=%+v second=%+v", first, second)
	}
	if got := c.Stats().Entries; got != 1 {
		t.Fatalf("entries = %d, want 1", got)
	}
	if _, err := c.Pack(impl.GlyphEntry{Key: impl.GlyphKey{FontID: 1, GlyphID: 2, Size: 0}}); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("pack size 0: want ErrInvalidSize, got %v", err)
	}
}

func TestInvalidateFontRemovesEntriesAndRepacks(t *testing.T) {
	c := newCache()
	for i := uint32(1); i <= 4; i++ {
		mustGet(t, c, 1, i, 8)
	}
	other := mustGet(t, c, 2, 1, 8)
	if other.Page != 1 {
		t.Fatalf("font 2 glyph page = %d, want 1", other.Page)
	}
	if err := c.InvalidateFont(1); err != nil {
		t.Fatalf("invalidate font 1: %v", err)
	}
	got, ok := c.Lookup(2, 1, 8)
	if !ok || got.Page != 0 || got.X != 0 || got.Y != 0 {
		t.Fatalf("surviving glyph = %+v ok = %v, want repacked to page 0 at 0,0", got, ok)
	}
	stats := c.Stats()
	if stats.Entries != 1 || stats.Pages != 1 {
		t.Fatalf("stats = %+v, want 1 entry on 1 page", stats)
	}
	if err := c.InvalidateFont(1); err != nil {
		t.Fatalf("repeated invalidate: %v", err)
	}
	if err := c.InvalidateFont(99); err != nil {
		t.Fatalf("unknown font invalidate: %v", err)
	}
}

func TestSnapshotRestoreKeepsPositions(t *testing.T) {
	c := newCache()
	first, err := c.Pack(impl.GlyphEntry{Key: impl.GlyphKey{FontID: 1, GlyphID: 1, Size: 8}})
	if err != nil {
		t.Fatalf("pack first: %v", err)
	}
	second, err := c.Pack(impl.GlyphEntry{Key: impl.GlyphKey{FontID: 1, GlyphID: 2, Size: 8}})
	if err != nil {
		t.Fatalf("pack second: %v", err)
	}
	if first.X != 0 || second.X != 8 {
		t.Fatalf("packed x = %d and %d, want 0 and 8", first.X, second.X)
	}
	if _, err := c.EndFrame(1); err != nil {
		t.Fatalf("end frame 1: %v", err)
	}
	before := c.Snapshot()
	beforeStats := c.Stats()
	if beforeStats.Candidates != 2 || beforeStats.Live != 0 {
		t.Fatalf("stats before snapshot = %+v, want two candidates", beforeStats)
	}
	if err := c.InvalidateFont(1); err != nil {
		t.Fatalf("invalidate font: %v", err)
	}
	if err := c.Restore(before); err != nil {
		t.Fatalf("restore: %v", err)
	}
	a, ok := c.Lookup(1, 1, 8)
	if !ok || a.Page != 0 || a.X != 0 || a.Y != 0 || a.Refs != 0 || !a.Pending {
		t.Fatalf("restored glyph a = %+v ok = %v, want page 0 at 0,0 refs 0 pending", a, ok)
	}
	b, ok := c.Lookup(1, 2, 8)
	if !ok || b.X != 8 || b.Y != 0 || b.Refs != 0 || !b.Pending {
		t.Fatalf("restored glyph b = %+v ok = %v, want 8,0 refs 0 pending", b, ok)
	}
	if got := c.Stats(); got != beforeStats {
		t.Fatalf("stats after restore = %+v, want %+v", got, beforeStats)
	}
	if got := c.Frame(); got != 1 {
		t.Fatalf("frame after restore = %d, want 1", got)
	}
	cands, err := c.EndFrame(2)
	if err != nil {
		t.Fatalf("end frame 2: %v", err)
	}
	if len(cands) != 2 {
		t.Fatalf("candidates after restore = %d, want 2", len(cands))
	}
	if cands[0].Key != (impl.GlyphKey{FontID: 1, GlyphID: 1, Size: 8}) || cands[1].Key != (impl.GlyphKey{FontID: 1, GlyphID: 2, Size: 8}) {
		t.Fatalf("candidates after restore = %+v, want glyph 1/1 then 1/2", cands)
	}
}

func TestRestoreRejectsOverlappingEntries(t *testing.T) {
	c := newCache()
	mustGet(t, c, 1, 1, 8)
	mustGet(t, c, 1, 2, 8)
	before := c.Stats()
	snap := c.Snapshot()
	if len(snap.Entries) != 2 {
		t.Fatalf("snapshot entries = %d, want 2", len(snap.Entries))
	}
	snap.Entries[1].X = 0
	snap.Entries[1].Y = 0
	if err := c.Restore(snap); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("overlapping entries: want ErrBadSnapshot, got %v", err)
	}
	if after := c.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
	if _, ok := c.Lookup(1, 1, 8); !ok {
		t.Fatalf("rejected restore dropped a live glyph")
	}
}

func TestConcurrentGetSingleFlight(t *testing.T) {
	c := newCache()
	const workers = 8
	var wg sync.WaitGroup
	entries := make([]impl.GlyphEntry, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			entries[i], errs[i] = c.Get(7, 7, 8)
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d: %v", i, errs[i])
		}
		if entries[i].Page != 0 || entries[i].X != 0 || entries[i].Y != 0 {
			t.Fatalf("worker %d entry = %+v, want page 0 at 0,0", i, entries[i])
		}
	}
	stats := c.Stats()
	if stats.Entries != 1 || stats.Texels != 64 {
		t.Fatalf("stats = %+v, want a single 64 texel entry", stats)
	}
}

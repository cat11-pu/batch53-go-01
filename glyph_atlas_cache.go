// Package task caches rendered font glyphs inside a paged atlas, packing each
// glyph into a shelf row and evicting entries that no frame referenced.
package task

import (
	"errors"
	"sort"
	"sync"
)

// Errors reported by the atlas cache.
var (
	ErrInvalidSize   = errors.New("glyph size is invalid")
	ErrGlyphTooLarge = errors.New("glyph does not fit a page")
	ErrAtlasFull     = errors.New("glyph atlas is full")
	ErrUnknownGlyph  = errors.New("glyph is not resident")
	ErrFrameOrder    = errors.New("frame id does not advance")
	ErrBadSnapshot   = errors.New("atlas snapshot is invalid")
)

// GlyphKey identifies one glyph at one pixel size.
type GlyphKey struct {
	FontID  uint32
	GlyphID uint32
	Size    int
}

// GlyphEntry is one glyph resident in the atlas.
type GlyphEntry struct {
	Key     GlyphKey
	Page    int
	X       int
	Y       int
	W       int
	H       int
	Refs    int
	Frame   uint64
	Pending bool
}

// GlyphCaps bounds one atlas cache.
type GlyphCaps struct {
	PageSize  int
	MaxPages  int
	MaxGlyphs int
}

// PageCursor is the shelf packing cursor of one atlas page.
type PageCursor struct {
	X    int
	Y    int
	RowH int
}

// GlyphSnapshot is an independent copy of the atlas state.
type GlyphSnapshot struct {
	Frame   uint64
	Entries []GlyphEntry
	Pages   []PageCursor
}

// GlyphStats reports atlas occupancy.
type GlyphStats struct {
	Entries    int
	Pages      int
	Live       int
	Candidates int
	Texels     int
}

// AtlasCache keeps glyph bitmaps resident for the text renderer.
type AtlasCache struct {
	mu      sync.RWMutex
	caps    GlyphCaps
	frame   uint64
	entries map[GlyphKey]GlyphEntry
	pages   []PageCursor
}

// NewCache returns a cache bounded by caps.
func NewCache(caps GlyphCaps) *AtlasCache {
	if caps.PageSize <= 0 {
		caps.PageSize = 256
	}
	if caps.MaxPages <= 0 {
		caps.MaxPages = 4
	}
	if caps.MaxGlyphs <= 0 {
		caps.MaxGlyphs = 4096
	}
	return &AtlasCache{
		caps:    caps,
		entries: make(map[GlyphKey]GlyphEntry),
	}
}

// Get returns the entry of one glyph, allocating atlas space on a miss.
func (c *AtlasCache) Get(fontID uint32, glyphID uint32, size int) (GlyphEntry, error) {
	if size <= 0 {
		return GlyphEntry{}, ErrInvalidSize
	}
	if size > c.caps.PageSize {
		return GlyphEntry{}, ErrGlyphTooLarge
	}

	key := GlyphKey{FontID: fontID, GlyphID: glyphID, Size: size}
	c.mu.Lock()
	defer c.mu.Unlock()

	if entry, ok := c.entries[key]; ok {
		if entry.Pending {
			entry.Refs = 1
		} else {
			entry.Refs++
		}
		entry.Frame = c.frame
		entry.Pending = false
		c.entries[key] = entry
		return entry, nil
	}

	entry := GlyphEntry{
		Key:   key,
		W:     size,
		H:     size,
		Refs:  1,
		Frame: c.frame,
	}
	return c.allocateLocked(entry)
}

// Touch marks an existing entry as used in the current frame.
func (c *AtlasCache) Touch(entry GlyphEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()

	resident, ok := c.entries[entry.Key]
	if !ok {
		return
	}
	if resident.Pending || resident.Refs == 0 {
		resident.Refs = 1
	} else {
		resident.Refs++
	}
	resident.Frame = c.frame
	resident.Pending = false
	c.entries[entry.Key] = resident
}

// EndFrame closes the current frame and returns the eviction candidates.
func (c *AtlasCache) EndFrame(frameID uint64) ([]GlyphEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if frameID <= c.frame {
		return nil, ErrFrameOrder
	}

	bootstrapFrame := c.frame == 0
	c.frame = frameID
	candidates := make([]GlyphEntry, 0)
	for key, entry := range c.entries {
		if bootstrapFrame || entry.Refs == 0 {
			entry.Pending = true
			entry.Refs = 0
			candidates = append(candidates, entry)
		} else {
			entry.Pending = false
			entry.Refs = 0
		}
		c.entries[key] = entry
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Frame != candidates[j].Frame {
			return candidates[i].Frame < candidates[j].Frame
		}
		return glyphKeyLess(candidates[i].Key, candidates[j].Key)
	})
	return candidates, nil
}

// Pack places one glyph without referencing it.
func (c *AtlasCache) Pack(entry GlyphEntry) (GlyphEntry, error) {
	if entry.Key.Size <= 0 {
		return GlyphEntry{}, ErrInvalidSize
	}
	if entry.Key.Size > c.caps.PageSize {
		return GlyphEntry{}, ErrGlyphTooLarge
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if resident, ok := c.entries[entry.Key]; ok {
		return resident, nil
	}
	entry = GlyphEntry{
		Key:   entry.Key,
		W:     entry.Key.Size,
		H:     entry.Key.Size,
		Refs:  0,
		Frame: c.frame,
	}
	return c.allocateLocked(entry)
}

// InvalidateFont drops every glyph of one font.
func (c *AtlasCache) InvalidateFont(fontID uint32) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	survivors := make([]GlyphEntry, 0, len(c.entries))
	found := false
	for _, entry := range c.entries {
		if entry.Key.FontID == fontID {
			found = true
			continue
		}
		survivors = append(survivors, entry)
	}
	if !found {
		return nil
	}

	sortEntriesSpatially(survivors)
	return c.repackLocked(survivors)
}

// Release drops one resident glyph.
func (c *AtlasCache) Release(entry GlyphEntry) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.entries[entry.Key]; !ok {
		return ErrUnknownGlyph
	}
	delete(c.entries, entry.Key)
	if len(c.entries) == 0 {
		c.pages = nil
	}
	return nil
}

// Lookup reports whether one glyph is resident without touching it.
func (c *AtlasCache) Lookup(fontID uint32, glyphID uint32, size int) (GlyphEntry, bool) {
	key := GlyphKey{FontID: fontID, GlyphID: glyphID, Size: size}
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.entries[key]
	return entry, ok
}

// Frame reports the current frame id.
func (c *AtlasCache) Frame() uint64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.frame
}

// PageCount reports the number of allocated pages.
func (c *AtlasCache) PageCount() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.pages)
}

// Snapshot returns a deep copy of the atlas state.
func (c *AtlasCache) Snapshot() GlyphSnapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()

	keys := make([]GlyphKey, 0, len(c.entries))
	for key := range c.entries {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		return glyphKeyLess(keys[i], keys[j])
	})

	snapshot := GlyphSnapshot{
		Frame:   c.frame,
		Entries: make([]GlyphEntry, 0, len(keys)),
		Pages:   append([]PageCursor(nil), c.pages...),
	}
	for _, key := range keys {
		snapshot.Entries = append(snapshot.Entries, c.entries[key])
	}
	return snapshot
}

// Restore replaces the atlas state with a snapshot.
func (c *AtlasCache) Restore(snap GlyphSnapshot) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(snap.Pages) > c.caps.MaxPages || len(snap.Entries) > c.caps.MaxGlyphs {
		return ErrBadSnapshot
	}

	pages := append([]PageCursor(nil), snap.Pages...)
	for _, cursor := range pages {
		if cursor.X < 0 || cursor.X > c.caps.PageSize ||
			cursor.Y < 0 || cursor.Y > c.caps.PageSize ||
			cursor.RowH < 0 || cursor.RowH > c.caps.PageSize {
			return ErrBadSnapshot
		}
		if cursor.RowH > 0 && cursor.RowH > c.caps.PageSize-cursor.Y {
			return ErrBadSnapshot
		}
	}

	entries := make(map[GlyphKey]GlyphEntry, len(snap.Entries))
	byPage := make([][]GlyphEntry, len(pages))
	for _, entry := range snap.Entries {
		size := entry.Key.Size
		if size <= 0 || size > c.caps.PageSize ||
			entry.W != size || entry.H != size || entry.Refs < 0 {
			return ErrBadSnapshot
		}
		if entry.Page < 0 || entry.Page >= len(pages) {
			return ErrBadSnapshot
		}
		if entry.X < 0 || entry.Y < 0 ||
			entry.X > c.caps.PageSize-entry.W ||
			entry.Y > c.caps.PageSize-entry.H {
			return ErrBadSnapshot
		}
		if _, exists := entries[entry.Key]; exists {
			return ErrBadSnapshot
		}
		for _, other := range byPage[entry.Page] {
			if rectanglesOverlap(entry, other) {
				return ErrBadSnapshot
			}
		}
		entries[entry.Key] = entry
		byPage[entry.Page] = append(byPage[entry.Page], entry)
	}

	c.frame = snap.Frame
	c.entries = entries
	c.pages = pages
	return nil
}

// Stats reports atlas occupancy.
func (c *AtlasCache) Stats() GlyphStats {
	c.mu.RLock()
	defer c.mu.RUnlock()

	stats := GlyphStats{
		Entries: len(c.entries),
		Pages:   len(c.pages),
	}
	for _, entry := range c.entries {
		if entry.Pending {
			stats.Candidates++
		} else {
			stats.Live++
		}
		stats.Texels += entry.W * entry.H
	}
	return stats
}

func (c *AtlasCache) allocateLocked(entry GlyphEntry) (GlyphEntry, error) {
	if len(c.entries) >= c.caps.MaxGlyphs {
		if err := c.evictCandidatesAndRepackLocked(); err != nil {
			return GlyphEntry{}, err
		}
		if len(c.entries) >= c.caps.MaxGlyphs {
			return GlyphEntry{}, ErrAtlasFull
		}
	}

	placed, ok, err := c.placeLocked(entry, c.entries, &c.pages)
	if err != nil {
		return GlyphEntry{}, err
	}
	if ok {
		c.entries[placed.Key] = placed
		return placed, nil
	}

	if err := c.evictCandidatesAndRepackLocked(); err != nil {
		return GlyphEntry{}, err
	}
	if len(c.entries) >= c.caps.MaxGlyphs {
		return GlyphEntry{}, ErrAtlasFull
	}

	placed, ok, err = c.placeLocked(entry, c.entries, &c.pages)
	if err != nil {
		return GlyphEntry{}, err
	}
	if ok {
		c.entries[placed.Key] = placed
		return placed, nil
	}

	survivors := make([]GlyphEntry, 0, len(c.entries)+1)
	for _, resident := range c.entries {
		survivors = append(survivors, resident)
	}
	sortEntriesSpatially(survivors)
	survivors = append(survivors, entry)
	if err := c.repackLocked(survivors); err != nil {
		return GlyphEntry{}, ErrAtlasFull
	}
	return c.entries[entry.Key], nil
}

func (c *AtlasCache) evictCandidatesAndRepackLocked() error {
	survivors := make([]GlyphEntry, 0, len(c.entries))
	for _, entry := range c.entries {
		if !entry.Pending {
			survivors = append(survivors, entry)
		}
	}
	sortEntriesSpatially(survivors)
	return c.repackLocked(survivors)
}

func (c *AtlasCache) repackLocked(entries []GlyphEntry) error {
	pages := make([]PageCursor, 0, len(c.pages))
	packed := make(map[GlyphKey]GlyphEntry, len(entries))
	for _, entry := range entries {
		placed, ok, err := c.placeLocked(entry, packed, &pages)
		if err != nil {
			return err
		}
		if !ok {
			return ErrAtlasFull
		}
		packed[placed.Key] = placed
	}
	c.entries = packed
	c.pages = pages
	return nil
}

func (c *AtlasCache) placeLocked(
	entry GlyphEntry,
	occupancy map[GlyphKey]GlyphEntry,
	pages *[]PageCursor,
) (GlyphEntry, bool, error) {
	size := entry.Key.Size
	if size <= 0 {
		return GlyphEntry{}, false, ErrInvalidSize
	}
	if size > c.caps.PageSize {
		return GlyphEntry{}, false, ErrGlyphTooLarge
	}
	entry.W = size
	entry.H = size

	if len(*pages) > 0 {
		pageIndex := len(*pages) - 1
		cursor := (*pages)[pageIndex]
		x := cursor.X
		y := cursor.Y
		rowH := cursor.RowH
		if size > c.caps.PageSize-x {
			x = 0
			y = cursor.Y + cursor.RowH
			rowH = size
		}
		if size <= c.caps.PageSize-x && size <= c.caps.PageSize-y &&
			!collidesWithPage(occupancy, pageIndex, x, y, size) {
			entry.Page = pageIndex
			entry.X = x
			entry.Y = y
			cursor.X = x + size
			cursor.Y = y
			if size > rowH {
				rowH = size
			}
			cursor.RowH = rowH
			(*pages)[pageIndex] = cursor
			return entry, true, nil
		}
	}

	if len(*pages) >= c.caps.MaxPages {
		return GlyphEntry{}, false, nil
	}

	entry.Page = len(*pages)
	entry.X = 0
	entry.Y = 0
	*pages = append(*pages, PageCursor{X: size, Y: 0, RowH: size})
	return entry, true, nil
}

func collidesWithPage(occupancy map[GlyphKey]GlyphEntry, page, x, y, size int) bool {
	probe := GlyphEntry{Page: page, X: x, Y: y, W: size, H: size}
	for _, entry := range occupancy {
		if entry.Page == page && rectanglesOverlap(probe, entry) {
			return true
		}
	}
	return false
}

func rectanglesOverlap(a, b GlyphEntry) bool {
	return a.X < b.X+b.W &&
		a.X+a.W > b.X &&
		a.Y < b.Y+b.H &&
		a.Y+a.H > b.Y
}

func glyphKeyLess(a, b GlyphKey) bool {
	if a.FontID != b.FontID {
		return a.FontID < b.FontID
	}
	if a.GlyphID != b.GlyphID {
		return a.GlyphID < b.GlyphID
	}
	return a.Size < b.Size
}

func sortEntriesSpatially(entries []GlyphEntry) {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Page != entries[j].Page {
			return entries[i].Page < entries[j].Page
		}
		if entries[i].Y != entries[j].Y {
			return entries[i].Y < entries[j].Y
		}
		if entries[i].X != entries[j].X {
			return entries[i].X < entries[j].X
		}
		return glyphKeyLess(entries[i].Key, entries[j].Key)
	})
}

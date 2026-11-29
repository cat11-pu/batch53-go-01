package task

import (
	"errors"
	"sort"
	"sync"
)

// 对外错误码，测试与题面引用同一批名字。
var (
	ErrInvalidCaps      = errors.New("invalid caps")
	ErrInvalidTexture   = errors.New("invalid texture")
	ErrInvalidInput     = errors.New("invalid input")
	ErrDuplicateTexture = errors.New("duplicate texture")
	ErrNoLayer          = errors.New("no layer available")
	ErrLayerFull        = errors.New("layer capacity exceeded")
	ErrInvalidLayer     = errors.New("invalid layer")
	ErrUnknownHandle    = errors.New("unknown handle")
	ErrNothingToCompact = errors.New("nothing to compact")
	ErrInvalidSnapshot  = errors.New("invalid snapshot")
)

// TextureDesc 是一张待装入数组层的纹理描述。
type TextureDesc struct {
	Name   string
	Width  int
	Height int
	Mips   int
}

// ContainerCaps 是层数、单层容量与对齐的配置。
type ContainerCaps struct {
	MaxLayers     int
	LayerCapacity int
	Alignment     int
}

// ArrayLayer 是装入结果，也是之后释放与查询用的句柄。
type ArrayLayer struct {
	Handle uint64
	Layer  int
	Offset int
	Span   int
}

// LayerInfo 是单层的使用情况。
type LayerInfo struct {
	Layer    int
	Used     int
	Capacity int
	Slots    int
}

// Move 是整理过程中的一次迁移。
type Move struct {
	Handle uint64
	From   int
	To     int
	Offset int
}

// SlotRecord 是快照里的单个槽位记录。
type SlotRecord struct {
	Handle uint64
	Name   string
	Layer  int
	Offset int
	Span   int
	Mips   int
}

// ContainerSnapshot 是整份可恢复的容器状态。
type ContainerSnapshot struct {
	Slots []SlotRecord
}

// ContainerStats 汇总容器操作计数。
type ContainerStats struct {
	Inserts     int
	Removes     int
	Compactions int
	Moves       int
	Failed      int
}

type slot struct {
	handle uint64
	name   string
	layer  int
	offset int
	span   int
	mips   int
}

// padBlock is an alignment gap shared by the slots on its two sides.
// It remains occupied while at least one adjacent slot still references it.
type padBlock struct {
	start int
	end   int
	refs  map[uint64]struct{}
}

type layerState struct {
	number   int
	slots    map[uint64]*slot
	pads     []padBlock
	reserved int
}

type interval struct {
	start int
	end   int
}

// TextureArrayContainer 把纹理按尺寸分级装入纹理数组容器。
type TextureArrayContainer struct {
	caps   ContainerCaps
	capsOK bool

	mu         sync.RWMutex
	layers     map[int]*layerState
	slots      map[uint64]*slot
	names      map[string]uint64
	removed    map[uint64]struct{}
	nextHandle uint64
	stats      ContainerStats
}

// NewContainer 用给定容量建立容器。
func NewContainer(caps ContainerCaps) *TextureArrayContainer {
	return &TextureArrayContainer{
		caps:       caps,
		capsOK:     validCaps(caps),
		layers:     make(map[int]*layerState),
		slots:      make(map[uint64]*slot),
		names:      make(map[string]uint64),
		removed:    make(map[uint64]struct{}),
		nextHandle: 1,
	}
}

func validCaps(caps ContainerCaps) bool {
	if caps.MaxLayers <= 0 || caps.LayerCapacity <= 0 || caps.Alignment <= 0 {
		return false
	}
	return caps.Alignment&(caps.Alignment-1) == 0
}

func newLayerState(number int) *layerState {
	return &layerState{
		number: number,
		slots:  make(map[uint64]*slot),
	}
}

func alignUp(v, alignment int) int {
	if v <= 0 {
		return 0
	}
	rem := v % alignment
	if rem == 0 {
		return v
	}
	return v + alignment - rem
}

func maxMipLevels(width, height int) int {
	dim := width
	if height > dim {
		dim = height
	}
	levels := 1
	for dim > 1 {
		dim >>= 1
		levels++
	}
	return levels
}

// textureSpan returns the sum of all mip levels in texels. It saturates
// instead of overflowing when the texture is larger than the layer limit.
func textureSpan(width, height, mips, limit int) (int, bool) {
	total := 0
	for level := 0; level < mips; level++ {
		w := width >> level
		h := height >> level
		if w < 1 {
			w = 1
		}
		if h < 1 {
			h = 1
		}
		if total > limit || w > limit || h > limit {
			return 0, false
		}
		remaining := limit - total
		if h == 0 || w > remaining/h {
			return 0, false
		}
		total += w * h
	}
	return total, true
}

func (l *layerState) occupied() []interval {
	out := make([]interval, 0, len(l.slots)+len(l.pads))
	for _, s := range l.slots {
		if s.span > 0 {
			out = append(out, interval{start: s.offset, end: s.offset + s.span})
		}
	}
	for _, p := range l.pads {
		if len(p.refs) > 0 && p.end > p.start {
			out = append(out, interval{start: p.start, end: p.end})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].start != out[j].start {
			return out[i].start < out[j].start
		}
		return out[i].end < out[j].end
	})
	return out
}

func (l *layerState) freeIntervals(limit int) []interval {
	if limit <= 0 {
		return nil
	}
	occ := l.occupied()
	free := make([]interval, 0, len(occ)+1)
	cursor := 0
	for _, block := range occ {
		if block.start > cursor {
			end := block.start
			if end > limit {
				end = limit
			}
			if end > cursor {
				free = append(free, interval{start: cursor, end: end})
			}
		}
		if block.end > cursor {
			cursor = block.end
		}
		if cursor >= limit {
			break
		}
	}
	if cursor < limit {
		free = append(free, interval{start: cursor, end: limit})
	}
	return free
}

func (l *layerState) findPlacement(span, alignment, limit int) (int, int, bool) {
	if span <= 0 || limit <= 0 {
		return 0, 0, false
	}
	for _, free := range l.freeIntervals(limit) {
		offset := alignUp(free.start, alignment)
		if offset >= free.start && offset <= free.end && span <= free.end-offset {
			return free.start, offset, true
		}
	}
	return 0, 0, false
}

func (l *layerState) nearestSlotLeft(pos int) *slot {
	var best *slot
	for _, s := range l.slots {
		end := s.offset + s.span
		if end > pos {
			continue
		}
		if best == nil || end > best.offset+best.span ||
			(end == best.offset+best.span && s.offset > best.offset) {
			best = s
		}
	}
	return best
}

func (l *layerState) addLeadingPad(start, end int, newHandle uint64) {
	if end <= start {
		return
	}
	refs := make(map[uint64]struct{}, 2)
	refs[newHandle] = struct{}{}
	if left := l.nearestSlotLeft(start); left != nil {
		refs[left.handle] = struct{}{}
	}
	l.pads = append(l.pads, padBlock{start: start, end: end, refs: refs})
}

func (l *layerState) placeSlot(s *slot, freeStart, offset int) {
	l.addLeadingPad(freeStart, offset, s.handle)
	s.offset = offset
	l.slots[s.handle] = s
}

func (l *layerState) removeSlot(handle uint64) {
	delete(l.slots, handle)
	kept := l.pads[:0]
	for _, p := range l.pads {
		delete(p.refs, handle)
		if len(p.refs) > 0 {
			kept = append(kept, p)
		}
	}
	l.pads = kept
}

func (l *layerState) highWater() int {
	high := 0
	for _, s := range l.slots {
		if end := s.offset + s.span; end > high {
			high = end
		}
	}
	for _, p := range l.pads {
		if len(p.refs) > 0 && p.end > high {
			high = p.end
		}
	}
	return high
}

func (l *layerState) used() int {
	used := l.reserved
	for _, s := range l.slots {
		used += s.span
	}
	return used
}

func (l *layerState) info(capacity int) LayerInfo {
	return LayerInfo{
		Layer:    l.number,
		Used:     l.used(),
		Capacity: capacity,
		Slots:    len(l.slots),
	}
}

func (c *TextureArrayContainer) sortedLayerNumbers() []int {
	numbers := make([]int, 0, len(c.layers))
	for number := range c.layers {
		numbers = append(numbers, number)
	}
	sort.Ints(numbers)
	return numbers
}

func (c *TextureArrayContainer) smallestFreeLayerNumber() (int, bool) {
	for number := 0; number < c.caps.MaxLayers; number++ {
		if _, ok := c.layers[number]; !ok {
			return number, true
		}
	}
	return 0, false
}

func pruneTrailingEmptyLayers(layers map[int]*layerState) {
	highest := -1
	for number, layer := range layers {
		if len(layer.slots) > 0 || layer.reserved > 0 {
			if number > highest {
				highest = number
			}
		}
	}
	for number := range layers {
		if number > highest {
			delete(layers, number)
		}
	}
}

// Insert 装入一张纹理并返回所在层与偏移。
func (c *TextureArrayContainer) Insert(tex TextureDesc) (ArrayLayer, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.capsOK {
		c.stats.Failed++
		return ArrayLayer{}, ErrInvalidCaps
	}
	if tex.Name == "" || tex.Width <= 0 || tex.Height <= 0 ||
		tex.Mips < 1 || tex.Mips > maxMipLevels(tex.Width, tex.Height) {
		c.stats.Failed++
		return ArrayLayer{}, ErrInvalidTexture
	}
	if _, exists := c.names[tex.Name]; exists {
		c.stats.Failed++
		return ArrayLayer{}, ErrDuplicateTexture
	}

	span, ok := textureSpan(tex.Width, tex.Height, tex.Mips, c.caps.LayerCapacity)
	if !ok || span <= 0 || span > c.caps.LayerCapacity {
		c.stats.Failed++
		return ArrayLayer{}, ErrNoLayer
	}

	var target *layerState
	freeStart, offset := 0, 0
	for _, number := range c.sortedLayerNumbers() {
		layer := c.layers[number]
		limit := c.caps.LayerCapacity - layer.reserved
		if limit > 0 {
			if start, off, fits := layer.findPlacement(span, c.caps.Alignment, limit); fits {
				target = layer
				freeStart, offset = start, off
				break
			}
		}
	}

	if target == nil {
		if len(c.layers) >= c.caps.MaxLayers {
			c.stats.Failed++
			return ArrayLayer{}, ErrNoLayer
		}
		number, ok := c.smallestFreeLayerNumber()
		if !ok {
			c.stats.Failed++
			return ArrayLayer{}, ErrNoLayer
		}
		target = newLayerState(number)
		c.layers[number] = target
		freeStart, offset = 0, 0
	}

	handle := c.nextHandle
	c.nextHandle++
	s := &slot{
		handle: handle,
		name:   tex.Name,
		layer:  target.number,
		offset: offset,
		span:   span,
		mips:   tex.Mips,
	}
	target.placeSlot(s, freeStart, offset)
	c.slots[handle] = s
	c.names[tex.Name] = handle
	c.stats.Inserts++

	return ArrayLayer{
		Handle: handle,
		Layer:  s.layer,
		Offset: s.offset,
		Span:   s.span,
	}, nil
}

// Remove 释放一个已装入的槽位。
func (c *TextureArrayContainer) Remove(layer ArrayLayer) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.capsOK {
		c.stats.Failed++
		return ErrInvalidCaps
	}

	if s, ok := c.slots[layer.Handle]; ok {
		if owner := c.layers[s.layer]; owner != nil {
			owner.removeSlot(s.handle)
		}
		delete(c.slots, s.handle)
		delete(c.names, s.name)
		c.removed[s.handle] = struct{}{}
		c.stats.Removes++
		return nil
	}
	if _, ok := c.removed[layer.Handle]; ok {
		return nil
	}

	c.stats.Failed++
	return ErrUnknownHandle
}

// Reserve 在指定层尾部预留一段容量。
func (c *TextureArrayContainer) Reserve(layer int, texels int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.capsOK {
		c.stats.Failed++
		return ErrInvalidCaps
	}
	if texels <= 0 {
		c.stats.Failed++
		return ErrInvalidInput
	}
	l, ok := c.layers[layer]
	if !ok {
		c.stats.Failed++
		return ErrInvalidLayer
	}

	available := c.caps.LayerCapacity - l.reserved - l.highWater()
	if available < 0 || texels > available {
		c.stats.Failed++
		return ErrLayerFull
	}
	l.reserved += texels
	return nil
}

// Layers 返回各层使用情况，按层号升序。
func (c *TextureArrayContainer) Layers() []LayerInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if !c.capsOK {
		return nil
	}
	numbers := c.sortedLayerNumbers()
	out := make([]LayerInfo, 0, len(numbers))
	for _, number := range numbers {
		out = append(out, c.layers[number].info(c.caps.LayerCapacity))
	}
	return out
}

func cloneLayersAndSlots(layers map[int]*layerState) (map[int]*layerState, map[uint64]*slot) {
	clonedLayers := make(map[int]*layerState, len(layers))
	clonedSlots := make(map[uint64]*slot)
	for number, old := range layers {
		layer := &layerState{
			number:   number,
			slots:    make(map[uint64]*slot, len(old.slots)),
			pads:     make([]padBlock, 0, len(old.pads)),
			reserved: old.reserved,
		}
		for handle, oldSlot := range old.slots {
			cp := *oldSlot
			layer.slots[handle] = &cp
			clonedSlots[handle] = &cp
		}
		for _, oldPad := range old.pads {
			refs := make(map[uint64]struct{}, len(oldPad.refs))
			for handle := range oldPad.refs {
				refs[handle] = struct{}{}
			}
			layer.pads = append(layer.pads, padBlock{
				start: oldPad.start,
				end:   oldPad.end,
				refs:  refs,
			})
		}
		clonedLayers[number] = layer
	}
	return clonedLayers, clonedSlots
}

// Compact 迁移槽位以释放整层空间。
func (c *TextureArrayContainer) Compact() ([]Move, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.capsOK {
		c.stats.Failed++
		return nil, ErrInvalidCaps
	}

	layers, slots := cloneLayersAndSlots(c.layers)
	handles := make([]uint64, 0, len(slots))
	for handle := range slots {
		handles = append(handles, handle)
	}
	sort.Slice(handles, func(i, j int) bool { return handles[i] < handles[j] })

	moves := make([]Move, 0)
	for _, handle := range handles {
		s := slots[handle]
		if s.layer <= 0 {
			continue
		}
		for number := 0; number < s.layer; number++ {
			target, exists := layers[number]
			created := false
			if !exists {
				if len(layers) >= c.caps.MaxLayers {
					continue
				}
				target = newLayerState(number)
				created = true
			}

			limit := c.caps.LayerCapacity - target.reserved
			start, offset, fits := target.findPlacement(s.span, c.caps.Alignment, limit)
			if !fits {
				continue
			}
			if created {
				layers[number] = target
			}

			source := layers[s.layer]
			if source == nil {
				continue
			}
			source.removeSlot(handle)

			from := s.layer
			s.layer = number
			s.offset = offset
			target.placeSlot(s, start, offset)
			moves = append(moves, Move{
				Handle: handle,
				From:   from,
				To:     number,
				Offset: offset,
			})
			break
		}
	}

	if len(moves) == 0 {
		c.stats.Failed++
		return nil, ErrNothingToCompact
	}

	pruneTrailingEmptyLayers(layers)
	c.layers = layers
	c.slots = slots
	c.stats.Compactions++
	c.stats.Moves += len(moves)

	out := make([]Move, len(moves))
	copy(out, moves)
	return out, nil
}

// Snapshot 导出全部槽位记录。
func (c *TextureArrayContainer) Snapshot() ContainerSnapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()

	records := make([]SlotRecord, 0, len(c.slots))
	for _, s := range c.slots {
		records = append(records, SlotRecord{
			Handle: s.handle,
			Name:   s.name,
			Layer:  s.layer,
			Offset: s.offset,
			Span:   s.span,
			Mips:   s.mips,
		})
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i].Handle < records[j].Handle
	})
	return ContainerSnapshot{Slots: records}
}

// Restore 整份替换容器内容。
func (c *TextureArrayContainer) Restore(snap ContainerSnapshot) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.capsOK {
		return ErrInvalidCaps
	}

	handles := make(map[uint64]struct{}, len(snap.Slots))
	names := make(map[string]struct{}, len(snap.Slots))
	byLayer := make(map[int][]*slot)
	var maxHandle uint64

	for _, record := range snap.Slots {
		if record.Handle == 0 || record.Name == "" || record.Mips < 1 {
			return ErrInvalidSnapshot
		}
		if record.Layer < 0 || record.Layer >= c.caps.MaxLayers {
			return ErrInvalidSnapshot
		}
		if record.Offset < 0 || record.Span <= 0 ||
			record.Offset%c.caps.Alignment != 0 ||
			record.Offset > c.caps.LayerCapacity ||
			record.Span > c.caps.LayerCapacity-record.Offset {
			return ErrInvalidSnapshot
		}
		if _, exists := handles[record.Handle]; exists {
			return ErrInvalidSnapshot
		}
		if _, exists := names[record.Name]; exists {
			return ErrInvalidSnapshot
		}
		handles[record.Handle] = struct{}{}
		names[record.Name] = struct{}{}

		s := &slot{
			handle: record.Handle,
			name:   record.Name,
			layer:  record.Layer,
			offset: record.Offset,
			span:   record.Span,
			mips:   record.Mips,
		}
		byLayer[record.Layer] = append(byLayer[record.Layer], s)
		if record.Handle > maxHandle {
			maxHandle = record.Handle
		}
	}

	newLayers := make(map[int]*layerState, len(byLayer))
	newSlots := make(map[uint64]*slot, len(snap.Slots))
	newNames := make(map[string]uint64, len(snap.Slots))
	for number, records := range byLayer {
		sort.Slice(records, func(i, j int) bool {
			if records[i].offset != records[j].offset {
				return records[i].offset < records[j].offset
			}
			return records[i].handle < records[j].handle
		})
		for i := 1; i < len(records); i++ {
			previous := records[i-1]
			if records[i].offset < previous.offset+previous.span {
				return ErrInvalidSnapshot
			}
		}

		layer := newLayerState(number)
		for _, s := range records {
			layer.slots[s.handle] = s
			newSlots[s.handle] = s
			newNames[s.name] = s.handle
		}
		for i := 1; i < len(records); i++ {
			left := records[i-1]
			right := records[i]
			gapStart := left.offset + left.span
			gapEnd := right.offset
			if gapEnd > gapStart && gapEnd == alignUp(gapStart, c.caps.Alignment) {
				layer.pads = append(layer.pads, padBlock{
					start: gapStart,
					end:   gapEnd,
					refs: map[uint64]struct{}{
						left.handle:  {},
						right.handle: {},
					},
				})
			}
		}
		newLayers[number] = layer
	}

	nextHandle := c.nextHandle
	if maxHandle >= nextHandle {
		if maxHandle == ^uint64(0) {
			nextHandle = maxHandle
		} else {
			nextHandle = maxHandle + 1
		}
	}
	if nextHandle == 0 {
		nextHandle = 1
	}

	newRemoved := make(map[uint64]struct{}, len(c.removed)+len(c.slots))
	for handle := range c.removed {
		newRemoved[handle] = struct{}{}
	}
	for handle := range c.slots {
		if _, stillActive := newSlots[handle]; !stillActive {
			newRemoved[handle] = struct{}{}
		}
	}
	for handle := range newSlots {
		delete(newRemoved, handle)
	}

	c.layers = newLayers
	c.slots = newSlots
	c.names = newNames
	c.removed = newRemoved
	c.nextHandle = nextHandle
	return nil
}

// Find 按句柄查询槽位。
func (c *TextureArrayContainer) Find(handle uint64) (ArrayLayer, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	s, ok := c.slots[handle]
	if !ok {
		return ArrayLayer{}, false
	}
	return ArrayLayer{
		Handle: s.handle,
		Layer:  s.layer,
		Offset: s.offset,
		Span:   s.span,
	}, true
}

// Usage 返回单层使用情况。
func (c *TextureArrayContainer) Usage(layer int) (LayerInfo, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if !c.capsOK {
		return LayerInfo{}, ErrInvalidCaps
	}
	l, ok := c.layers[layer]
	if !ok {
		return LayerInfo{}, ErrInvalidLayer
	}
	return l.info(c.caps.LayerCapacity), nil
}

// Stats 返回当前统计计数。
func (c *TextureArrayContainer) Stats() ContainerStats {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.stats
}

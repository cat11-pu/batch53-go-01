package task

import (
	"container/list"
	"errors"
	"math"
	"sort"
	"sync"
	"sync/atomic"
)

var (
	ErrInvalidProbe   = errors.New("invalid probe")
	ErrDuplicateProbe = errors.New("duplicate probe")
	ErrUnknownProbe   = errors.New("unknown probe")
	ErrOffGrid        = errors.New("probe off grid")
	ErrProbeLimit     = errors.New("probe limit exceeded")
	ErrOutOfGrid      = errors.New("sample point out of grid")
	ErrIncompleteCell = errors.New("incomplete probe cell")
	ErrOutsideCell    = errors.New("sample point outside cell")
	ErrBadSnapshot    = errors.New("bad snapshot")
)

// Vec3 是三维坐标。
type Vec3 struct {
	X float32
	Y float32
	Z float32
}

// ProbeGrid 描述探针网格：原点、间距与每轴格子数。
type ProbeGrid struct {
	Origin  Vec3
	Spacing float32
	Cells   [3]int
}

// ProbeLimits 是插值器的硬上限。
type ProbeLimits struct {
	MaxProbes int
	MaxCells  int
}

// ProbeCell 是一个四面体单元，IDs 按顶点顺序排列。
type ProbeCell struct {
	IDs   [4]uint32
	Index int
}

// ProbeRecord 是一条探针记录。
type ProbeRecord struct {
	ID  uint32
	Pos Vec3
	SH  [9]float32
}

// ProbeStats 是插值器计数。
type ProbeStats struct {
	Probes    int
	Cells     int
	Samples   int
	Fallbacks int
}

// ProbeSnapshot 是可导出的插值器状态。
type ProbeSnapshot struct {
	Probes []ProbeRecord
	Cells  []ProbeCell
}

type gridKey struct {
	X int
	Y int
	Z int
}

type probeEntry struct {
	pos     Vec3
	sh      [9]float32
	version uint64
}

type cacheEntry struct {
	cell     ProbeCell
	versions [4]uint64
	elem     *list.Element
}

// TetraInterpolator 在探针网格上做四面体插值。
type TetraInterpolator struct {
	mu     sync.Mutex
	grid   ProbeGrid
	limits ProbeLimits

	probes map[uint32]*probeEntry
	gridAt map[gridKey]uint32

	cache map[ProbeCell]*cacheEntry
	lru   *list.List

	samples   int
	fallbacks int
}

var tetraOffsets = [6][4]gridKey{
	{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}, {1, 1, 1}},
	{{0, 0, 0}, {1, 0, 0}, {1, 0, 1}, {1, 1, 1}},
	{{0, 0, 0}, {0, 1, 0}, {1, 1, 0}, {1, 1, 1}},
	{{0, 0, 0}, {0, 1, 0}, {0, 1, 1}, {1, 1, 1}},
	{{0, 0, 0}, {0, 0, 1}, {1, 0, 1}, {1, 1, 1}},
	{{0, 0, 0}, {0, 0, 1}, {0, 1, 1}, {1, 1, 1}},
}

// NewInterpolator 建立插值器。
func NewInterpolator(grid ProbeGrid, limits ProbeLimits) *TetraInterpolator {
	return &TetraInterpolator{
		grid:   grid,
		limits: limits,
		probes: make(map[uint32]*probeEntry),
		gridAt: make(map[gridKey]uint32),
		cache:  make(map[ProbeCell]*cacheEntry),
		lru:    list.New(),
	}
}

// AddProbe 登记一个探针。
func (p *TetraInterpolator) AddProbe(id uint32, pos Vec3, sh [9]float32) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if id == 0 || !finiteVec(pos) {
		return ErrInvalidProbe
	}
	if _, ok := p.probes[id]; ok {
		return ErrDuplicateProbe
	}
	key, snapped, ok := p.snapPosition(pos)
	if !ok {
		return ErrOffGrid
	}
	if p.limits.MaxProbes <= 0 || len(p.probes) >= p.limits.MaxProbes {
		return ErrProbeLimit
	}

	p.probes[id] = &probeEntry{pos: snapped, sh: sh, version: 1}
	if oldID, exists := p.gridAt[key]; !exists || id < oldID {
		p.gridAt[key] = id
	}
	return nil
}

// UpdateProbe 更新一个探针的球谐系数。
func (p *TetraInterpolator) UpdateProbe(id uint32, sh [9]float32) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	probe, ok := p.probes[id]
	if !ok {
		return ErrUnknownProbe
	}
	probe.sh = sh
	atomic.AddUint64(&probe.version, 1)
	p.removeCellsWithProbeLocked(id)
	return nil
}

// Probe 查询探针的位置与系数。
func (p *TetraInterpolator) Probe(id uint32) (Vec3, [9]float32, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	probe, ok := p.probes[id]
	if !ok {
		return Vec3{}, [9]float32{}, false
	}
	return probe.pos, probe.sh, true
}

// Locate 定位采样点所属的四面体单元。
func (p *TetraInterpolator) Locate(pos Vec3) (ProbeCell, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.locateLocked(pos)
}

// Weights 计算采样点相对单元的四个重心权重。
func (p *TetraInterpolator) Weights(cell ProbeCell, pos Vec3) ([4]float32, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	weights, _, err := p.weightsLocked(cell, pos)
	return weights, err
}

// Sample 对采样点做球谐插值。
func (p *TetraInterpolator) Sample(pos Vec3) ([9]float32, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.samples++

	cell, err := p.locateLocked(pos)
	if err != nil {
		if errors.Is(err, ErrOutOfGrid) {
			return [9]float32{}, err
		}
		return p.fallbackSampleLocked(pos, err)
	}

	weights, degenerate, err := p.weightsLocked(cell, pos)
	if err != nil {
		return p.fallbackSampleLocked(pos, err)
	}

	versions, ok := p.cellVersionsLocked(cell)
	if !ok {
		return p.fallbackSampleLocked(pos, ErrIncompleteCell)
	}
	if entry, hit := p.cache[cell]; hit && entry.versions == versions {
		p.lru.MoveToFront(entry.elem)
	} else {
		if hit {
			p.removeCacheEntryLocked(entry)
		}
		p.addCacheEntryLocked(cell, versions)
	}

	if degenerate {
		p.fallbacks++
	}

	var out [9]float32
	for i := 0; i < len(out); i++ {
		var sum float64
		for j := 0; j < 4; j++ {
			probe := p.probes[cell.IDs[j]]
			sum += float64(weights[j]) * float64(probe.sh[i])
		}
		out[i] = float32(sum)
	}
	return out, nil
}

// Invalidate 让包含指定探针的缓存单元失效。
func (p *TetraInterpolator) Invalidate(id uint32) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.removeCellsWithProbeLocked(id)
}

// Cells 返回当前缓存的单元数。
func (p *TetraInterpolator) Cells() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.cache)
}

// Stats 返回插值器计数。
func (p *TetraInterpolator) Stats() ProbeStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return ProbeStats{
		Probes:    len(p.probes),
		Cells:     len(p.cache),
		Samples:   p.samples,
		Fallbacks: p.fallbacks,
	}
}

// Snapshot 导出探针与单元缓存。
func (p *TetraInterpolator) Snapshot() ProbeSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()

	probes := make([]ProbeRecord, 0, len(p.probes))
	for id, probe := range p.probes {
		probes = append(probes, ProbeRecord{
			ID:  id,
			Pos: probe.pos,
			SH:  probe.sh,
		})
	}
	sort.Slice(probes, func(i, j int) bool { return probes[i].ID < probes[j].ID })

	cells := make([]ProbeCell, 0, len(p.cache))
	for elem := p.lru.Front(); elem != nil; elem = elem.Next() {
		cells = append(cells, elem.Value.(*cacheEntry).cell)
	}
	return ProbeSnapshot{Probes: probes, Cells: cells}
}

// Restore 用快照整份替换插值器状态。
func (p *TetraInterpolator) Restore(s ProbeSnapshot) error {
	if len(s.Probes) > p.limits.MaxProbes {
		return ErrBadSnapshot
	}

	probes := make(map[uint32]*probeEntry, len(s.Probes))
	gridAt := make(map[gridKey]uint32, len(s.Probes))
	for _, record := range s.Probes {
		if record.ID == 0 || !finiteVec(record.Pos) {
			return ErrBadSnapshot
		}
		if _, exists := probes[record.ID]; exists {
			return ErrBadSnapshot
		}
		key, _, ok := p.snapPosition(record.Pos)
		if !ok || !p.sameGridPoint(record.Pos, key) {
			return ErrBadSnapshot
		}

		probes[record.ID] = &probeEntry{
			pos:     record.Pos,
			sh:      record.SH,
			version: 1,
		}
		if oldID, exists := gridAt[key]; !exists || record.ID < oldID {
			gridAt[key] = record.ID
		}
	}

	cache := make(map[ProbeCell]*cacheEntry)
	lru := list.New()
	for _, cell := range s.Cells {
		if !validCellShape(cell) {
			return ErrBadSnapshot
		}
		seen := make(map[uint32]bool, 4)
		for _, id := range cell.IDs {
			if _, exists := probes[id]; !exists || seen[id] {
				return ErrBadSnapshot
			}
			seen[id] = true
		}
		if _, exists := cache[cell]; exists {
			continue
		}

		entry := &cacheEntry{
			cell:     cell,
			versions: versionsForCell(probes, cell),
		}
		entry.elem = lru.PushBack(entry)
		cache[cell] = entry
	}
	if len(cache) > p.limits.MaxCells {
		return ErrBadSnapshot
	}

	p.mu.Lock()
	p.probes = probes
	p.gridAt = gridAt
	p.cache = cache
	p.lru = lru
	p.mu.Unlock()
	return nil
}

func (p *TetraInterpolator) fallbackSampleLocked(pos Vec3, reason error) ([9]float32, error) {
	probe, ok := p.nearestProbeLocked(pos)
	if !ok {
		return [9]float32{}, reason
	}
	p.fallbacks++
	return probe.sh, nil
}

func (p *TetraInterpolator) locateLocked(pos Vec3) (ProbeCell, error) {
	base, _, ok := p.cellForPosition(pos)
	if !ok {
		return ProbeCell{}, ErrOutOfGrid
	}

	var ids [8]uint32
	for i := 0; i < 8; i++ {
		key := gridKey{
			X: base.X + i&1,
			Y: base.Y + (i>>1)&1,
			Z: base.Z + (i>>2)&1,
		}
		id, exists := p.gridAt[key]
		if !exists {
			return ProbeCell{}, ErrIncompleteCell
		}
		ids[i] = id
	}

	for index, offsets := range tetraOffsets {
		var cell ProbeCell
		cell.Index = index
		for i, offset := range offsets {
			corner := offset.X | offset.Y<<1 | offset.Z<<2
			cell.IDs[i] = ids[corner]
		}
		if _, _, err := p.weightsLocked(cell, pos); err == nil {
			return cell, nil
		}
	}

	return ProbeCell{}, ErrOutsideCell
}

func (p *TetraInterpolator) weightsLocked(cell ProbeCell, pos Vec3) ([4]float32, bool, error) {
	if !validCellShape(cell) || !finiteVec(pos) {
		return [4]float32{}, false, ErrOutsideCell
	}

	var points [4]Vec3
	for i, id := range cell.IDs {
		probe, ok := p.probes[id]
		if !ok {
			return [4]float32{}, false, ErrOutsideCell
		}
		points[i] = probe.pos
	}

	p0 := vecTo64(points[0])
	p1 := vecTo64(points[1])
	p2 := vecTo64(points[2])
	p3 := vecTo64(points[3])
	a := sub3(p1, p0)
	b := sub3(p2, p0)
	c := sub3(p3, p0)
	rhs := sub3(vecTo64(pos), p0)

	det := dot3(a, cross3(b, c))
	scale := math.Max(length3(a), math.Max(length3(b), length3(c)))
	volumeScale := scale * scale * scale
	if math.Abs(det) <= 1e-10*volumeScale {
		return p.degenerateWeightsLocked(cell.IDs, pos), true, nil
	}

	w1 := dot3(rhs, cross3(b, c)) / det
	w2 := dot3(a, cross3(rhs, c)) / det
	w3 := dot3(a, cross3(b, rhs)) / det
	w0 := 1 - w1 - w2 - w3

	const weightEpsilon = 1e-6
	if w0 < -weightEpsilon || w1 < -weightEpsilon ||
		w2 < -weightEpsilon || w3 < -weightEpsilon {
		return [4]float32{}, false, ErrOutsideCell
	}

	weights := [4]float64{w0, w1, w2, w3}
	var sum float64
	for i := range weights {
		if weights[i] < 0 {
			weights[i] = 0
		}
		sum += weights[i]
	}
	if sum == 0 {
		return [4]float32{}, false, ErrOutsideCell
	}

	var out [4]float32
	for i := range out {
		out[i] = float32(weights[i] / sum)
	}
	return out, false, nil
}

func (p *TetraInterpolator) degenerateWeightsLocked(ids [4]uint32, pos Vec3) [4]float32 {
	var out [4]float32
	bestID := uint32(math.MaxUint32)
	bestDistance := math.Inf(1)
	bestIndex := 0
	for i, id := range ids {
		probe := p.probes[id]
		distance := distanceSquared(pos, probe.pos)
		if distance < bestDistance ||
			(distance == bestDistance && id < bestID) {
			bestDistance = distance
			bestID = id
			bestIndex = i
		}
	}
	out[bestIndex] = 1
	return out
}

func (p *TetraInterpolator) nearestProbeLocked(pos Vec3) (*probeEntry, bool) {
	var best *probeEntry
	bestID := uint32(math.MaxUint32)
	bestDistance := math.Inf(1)

	for id, probe := range p.probes {
		distance := distanceSquared(pos, probe.pos)
		if distance < bestDistance ||
			(distance == bestDistance && id < bestID) {
			best = probe
			bestID = id
			bestDistance = distance
		}
	}
	return best, best != nil
}

func (p *TetraInterpolator) cellVersionsLocked(cell ProbeCell) ([4]uint64, bool) {
	var versions [4]uint64
	for i, id := range cell.IDs {
		probe, ok := p.probes[id]
		if !ok {
			return [4]uint64{}, false
		}
		versions[i] = atomic.LoadUint64(&probe.version)
	}
	return versions, true
}

func versionsForCell(probes map[uint32]*probeEntry, cell ProbeCell) [4]uint64 {
	var versions [4]uint64
	for i, id := range cell.IDs {
		versions[i] = atomic.LoadUint64(&probes[id].version)
	}
	return versions
}

func (p *TetraInterpolator) addCacheEntryLocked(cell ProbeCell, versions [4]uint64) {
	if p.limits.MaxCells <= 0 {
		return
	}
	for len(p.cache) >= p.limits.MaxCells {
		oldest := p.lru.Back()
		if oldest == nil {
			break
		}
		p.removeCacheEntryLocked(oldest.Value.(*cacheEntry))
	}

	entry := &cacheEntry{cell: cell, versions: versions}
	entry.elem = p.lru.PushFront(entry)
	p.cache[cell] = entry
}

func (p *TetraInterpolator) removeCacheEntryLocked(entry *cacheEntry) {
	if entry == nil {
		return
	}
	delete(p.cache, entry.cell)
	if entry.elem != nil {
		p.lru.Remove(entry.elem)
		entry.elem = nil
	}
}

func (p *TetraInterpolator) removeCellsWithProbeLocked(id uint32) int {
	var remove []*cacheEntry
	for _, entry := range p.cache {
		for _, vertex := range entry.cell.IDs {
			if vertex == id {
				remove = append(remove, entry)
				break
			}
		}
	}
	for _, entry := range remove {
		p.removeCacheEntryLocked(entry)
	}
	return len(remove)
}

func (p *TetraInterpolator) cellForPosition(pos Vec3) (gridKey, [3]float64, bool) {
	if !finiteVec(pos) || !p.validGrid() {
		return gridKey{}, [3]float64{}, false
	}

	var local [3]float64
	var baseCoords [3]int
	coords := [3]float64{float64(pos.X), float64(pos.Y), float64(pos.Z)}
	origins := [3]float64{
		float64(p.grid.Origin.X),
		float64(p.grid.Origin.Y),
		float64(p.grid.Origin.Z),
	}

	for axis := 0; axis < 3; axis++ {
		cells := p.grid.Cells[axis]
		if cells <= 0 {
			return gridKey{}, [3]float64{}, false
		}
		u := (coords[axis] - origins[axis]) / float64(p.grid.Spacing)
		const coordinateEpsilon = 1e-6
		if u < -coordinateEpsilon || u > float64(cells)+coordinateEpsilon {
			return gridKey{}, [3]float64{}, false
		}
		if u < 0 {
			u = 0
		}
		if u > float64(cells) {
			u = float64(cells)
		}

		index := int(math.Floor(u))
		if index == cells {
			index--
		}
		local[axis] = u - float64(index)
		baseCoords[axis] = index
	}

	return gridKey{X: baseCoords[0], Y: baseCoords[1], Z: baseCoords[2]}, local, true
}

func (p *TetraInterpolator) snapPosition(pos Vec3) (gridKey, Vec3, bool) {
	if !finiteVec(pos) || !p.validGrid() {
		return gridKey{}, Vec3{}, false
	}

	coords := [3]float64{float64(pos.X), float64(pos.Y), float64(pos.Z)}
	origins := [3]float64{
		float64(p.grid.Origin.X),
		float64(p.grid.Origin.Y),
		float64(p.grid.Origin.Z),
	}
	var indices [3]int
	var snapped [3]float32

	for axis := 0; axis < 3; axis++ {
		u := (coords[axis] - origins[axis]) / float64(p.grid.Spacing)
		if math.IsNaN(u) || math.IsInf(u, 0) {
			return gridKey{}, Vec3{}, false
		}
		rounded := math.Round(u)
		if rounded < 0 || rounded > float64(p.grid.Cells[axis]) {
			return gridKey{}, Vec3{}, false
		}
		index := int(rounded)
		indices[axis] = index
		snapped[axis] = float32(origins[axis] + float64(index)*float64(p.grid.Spacing))
		if !finite32(snapped[axis]) {
			return gridKey{}, Vec3{}, false
		}
	}

	return gridKey{X: indices[0], Y: indices[1], Z: indices[2]},
		Vec3{X: snapped[0], Y: snapped[1], Z: snapped[2]}, true
}

func (p *TetraInterpolator) sameGridPoint(pos Vec3, key gridKey) bool {
	if !finiteVec(pos) || !p.validGrid() {
		return false
	}
	actual := [3]float64{float64(pos.X), float64(pos.Y), float64(pos.Z)}
	origins := [3]float64{float64(p.grid.Origin.X), float64(p.grid.Origin.Y), float64(p.grid.Origin.Z)}
	indices := [3]int{key.X, key.Y, key.Z}
	for axis := 0; axis < 3; axis++ {
		expected := float32(origins[axis] + float64(indices[axis])*float64(p.grid.Spacing))
		if !finite32(expected) {
			return false
		}
		ulp := math.Abs(float64(math.Nextafter32(expected, float32(math.Inf(1)))) - float64(expected))
		tolerance := math.Max(1e-6*math.Abs(float64(p.grid.Spacing)), 8*ulp)
		if math.Abs(actual[axis]-float64(expected)) > tolerance {
			return false
		}
	}
	return true
}

func (p *TetraInterpolator) validGrid() bool {
	if !finiteVec(p.grid.Origin) || p.grid.Spacing <= 0 ||
		math.IsNaN(float64(p.grid.Spacing)) || math.IsInf(float64(p.grid.Spacing), 0) {
		return false
	}
	for _, cells := range p.grid.Cells {
		if cells < 0 {
			return false
		}
	}
	return true
}

func validCellShape(cell ProbeCell) bool {
	if cell.Index < 0 || cell.Index >= len(tetraOffsets) {
		return false
	}
	for i, id := range cell.IDs {
		if id == 0 {
			return false
		}
		for j := 0; j < i; j++ {
			if cell.IDs[j] == id {
				return false
			}
		}
	}
	return true
}

func finiteVec(v Vec3) bool {
	return finite32(v.X) && finite32(v.Y) && finite32(v.Z)
}

func finite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

type vec64 struct {
	x float64
	y float64
	z float64
}

func vecTo64(v Vec3) vec64 {
	return vec64{x: float64(v.X), y: float64(v.Y), z: float64(v.Z)}
}

func sub3(a, b vec64) vec64 {
	return vec64{x: a.x - b.x, y: a.y - b.y, z: a.z - b.z}
}

func dot3(a, b vec64) float64 {
	return a.x*b.x + a.y*b.y + a.z*b.z
}

func cross3(a, b vec64) vec64 {
	return vec64{
		x: a.y*b.z - a.z*b.y,
		y: a.z*b.x - a.x*b.z,
		z: a.x*b.y - a.y*b.x,
	}
}

func length3(v vec64) float64 {
	return math.Sqrt(dot3(v, v))
}

func distanceSquared(a, b Vec3) float64 {
	dx := float64(a.X) - float64(b.X)
	dy := float64(a.Y) - float64(b.Y)
	dz := float64(a.Z) - float64(b.Z)
	return dx*dx + dy*dy + dz*dz
}

package task

import (
	"errors"
	"math"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
)

// 调用方按错误码判断构建失败的原因。
var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidMesh   = errors.New("invalid mesh")
	ErrMeshNotFound  = errors.New("mesh not found")
	ErrBuildBudget   = errors.New("build budget exceeded")
	ErrIndexRange    = errors.New("index out of range")
	ErrInvalidLayout = errors.New("uv layout mismatch")
)

// Vec2 是一个纹理坐标。
type Vec2 struct {
	U float32
	V float32
}

// Vec3 是对象空间中的位置或方向。
type Vec3 struct {
	X float32
	Y float32
	Z float32
}

// TangentFrame 是单个顶点的切线空间基。
type TangentFrame struct {
	Tangent    Vec3
	Bitangent  Vec3
	Normal     Vec3
	Handedness float32
}

// BuildLimits 是一次构建任务的容量上限。
type BuildLimits struct {
	MaxVertices   int
	MaxBlocks     int
	BlockVertices int
}

// BuildStats 汇总构建器当前的规模信息。
type BuildStats struct {
	Meshes     int
	Built      int
	Vertices   int
	Degenerate int
}

// BuildSnapshot 是构建器的可恢复状态。
type BuildSnapshot struct {
	Order  []uint32
	Frames map[uint32][]TangentFrame
	Built  map[uint32]bool
}

// Builder 负责登记网格并生成逐顶点切线空间。
type Builder struct {
	limits BuildLimits

	mu         sync.RWMutex
	meshes     map[uint32]*meshRegistration
	meshOrder  []uint32
	built      map[uint32]*builtMesh
	builtOrder []uint32
}

// NewBuilder 按给定上限创建构建器。
func NewBuilder(limits BuildLimits) *Builder {
	return &Builder{
		limits: limits,
		meshes: make(map[uint32]*meshRegistration),
		built:  make(map[uint32]*builtMesh),
	}
}

// AddMesh 登记一个带 UV 的网格。
func (b *Builder) AddMesh(meshID uint32, pos []Vec3, uv []Vec2, idx []uint32) error {
	if len(uv) != len(pos) || len(idx)%3 != 0 {
		return ErrInvalidLayout
	}
	for _, index := range idx {
		if uint64(index) >= uint64(len(pos)) {
			return ErrIndexRange
		}
	}
	if len(pos) > b.limits.MaxVertices {
		return ErrBuildBudget
	}

	positions := append([]Vec3(nil), pos...)
	uvs := append([]Vec2(nil), uv...)
	indices := append([]uint32(nil), idx...)
	topology := buildTopology(positions, uvs, indices)

	b.mu.Lock()
	defer b.mu.Unlock()

	existing := b.meshes[meshID]
	version := uint64(1)
	if existing != nil {
		version = existing.version + 1
	}
	b.meshes[meshID] = &meshRegistration{
		pos:     topology.pos,
		uv:      topology.uv,
		idx:     topology.idx,
		remap:   topology.remap,
		aliases: topology.aliases,
		version: version,
	}
	if existing == nil {
		b.meshOrder = append(b.meshOrder, meshID)
	}
	b.dropBuiltLocked(meshID)
	return nil
}

// Build 为指定网格生成逐顶点切线空间。
func (b *Builder) Build(meshID uint32) ([]TangentFrame, error) {
	b.mu.RLock()
	mesh := b.meshes[meshID]
	if mesh == nil {
		b.mu.RUnlock()
		return nil, ErrMeshNotFound
	}
	version := mesh.version
	vertexCount := len(mesh.pos)
	positions := mesh.pos
	uvs := mesh.uv
	indices := mesh.idx
	aliases := mesh.aliases
	cached := b.built[meshID]
	b.mu.RUnlock()

	if vertexCount > b.limits.MaxVertices {
		return nil, ErrBuildBudget
	}
	blocks, ok := blockCount(vertexCount, b.limits)
	if !ok {
		return nil, ErrBuildBudget
	}
	if cached != nil && cached.version == version && len(cached.frames) == vertexCount {
		return cloneFrames(cached.frames), nil
	}

	triangles, degenerate := prepareTriangles(positions, uvs, indices)
	frames := buildFrames(positions, indices, triangles, blocks, b.limits.BlockVertices)
	for _, alias := range aliases {
		if int(alias.from) < len(frames) && int(alias.to) < len(frames) {
			frames[alias.from] = frames[alias.to]
		}
	}

	b.mu.Lock()
	if current := b.meshes[meshID]; current != nil && current.version == version {
		b.built[meshID] = &builtMesh{
			frames:     cloneFrames(frames),
			degenerate: degenerate,
			version:    version,
		}
		b.addBuiltOrderLocked(meshID)
	}
	b.mu.Unlock()

	return frames, nil
}

// BuildAll 构建全部已登记网格，结果以 meshID 为键。
func (b *Builder) BuildAll() (map[uint32][]TangentFrame, error) {
	b.mu.RLock()
	order := append([]uint32(nil), b.meshOrder...)
	b.mu.RUnlock()

	result := make(map[uint32][]TangentFrame, len(order))
	for _, meshID := range order {
		frames, err := b.Build(meshID)
		if err != nil {
			return nil, err
		}
		result[meshID] = frames
	}
	return result, nil
}

// Frame 取出某个顶点已经构建好的切线空间。
func (b *Builder) Frame(meshID uint32, vertex uint32) (TangentFrame, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	entry := b.built[meshID]
	if entry == nil || uint64(vertex) >= uint64(len(entry.frames)) {
		return TangentFrame{}, false
	}
	return entry.frames[vertex], true
}

// Remap 返回接缝顶点复制之后的索引数组。
func (b *Builder) Remap(meshID uint32) ([]uint32, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	mesh := b.meshes[meshID]
	if mesh == nil {
		return nil, ErrMeshNotFound
	}
	return append([]uint32(nil), mesh.remap...), nil
}

// VertexCount 返回网格在接缝复制之后的顶点数。
func (b *Builder) VertexCount(meshID uint32) (int, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	if mesh := b.meshes[meshID]; mesh != nil {
		return len(mesh.pos), nil
	}
	if entry := b.built[meshID]; entry != nil {
		return len(entry.frames), nil
	}
	return 0, ErrMeshNotFound
}

// DegenerateCount 返回构建时跳过的退化三角形数量。
func (b *Builder) DegenerateCount(meshID uint32) (int, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	if entry := b.built[meshID]; entry != nil {
		return entry.degenerate, nil
	}
	if b.meshes[meshID] != nil {
		return 0, nil
	}
	return 0, ErrMeshNotFound
}

// Invalidate 丢弃某个网格的构建结果，保留登记数据。
func (b *Builder) Invalidate(meshID uint32) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	mesh := b.meshes[meshID]
	entry := b.built[meshID]
	if mesh == nil && entry == nil {
		return ErrMeshNotFound
	}
	if mesh != nil {
		mesh.version++
	}
	b.dropBuiltLocked(meshID)
	return nil
}

// Snapshot 导出构建器状态。
func (b *Builder) Snapshot() BuildSnapshot {
	b.mu.RLock()
	defer b.mu.RUnlock()

	order := make([]uint32, 0, len(b.builtOrder))
	frames := make(map[uint32][]TangentFrame, len(b.built))
	built := make(map[uint32]bool, len(b.built))
	for _, meshID := range b.builtOrder {
		entry := b.built[meshID]
		if entry == nil {
			continue
		}
		order = append(order, meshID)
		frames[meshID] = cloneFrames(entry.frames)
		built[meshID] = true
	}
	return BuildSnapshot{Order: order, Frames: frames, Built: built}
}

// Restore 用快照整份替换构建器状态。
func (b *Builder) Restore(snap BuildSnapshot) error {
	order := make([]uint32, 0, len(snap.Order))
	seenOrder := make(map[uint32]bool, len(snap.Order))
	for _, meshID := range snap.Order {
		if _, ok := snap.Frames[meshID]; !ok {
			return ErrMeshNotFound
		}
		if !seenOrder[meshID] {
			seenOrder[meshID] = true
			order = append(order, meshID)
		}
	}
	for meshID, isBuilt := range snap.Built {
		if isBuilt {
			if _, ok := snap.Frames[meshID]; !ok {
				return ErrMeshNotFound
			}
		}
	}

	frameIDs := make([]uint32, 0, len(snap.Frames))
	restored := make(map[uint32]*builtMesh, len(snap.Frames))
	for meshID, frames := range snap.Frames {
		frameIDs = append(frameIDs, meshID)
		restored[meshID] = &builtMesh{frames: cloneFrames(frames)}
	}
	sort.Slice(frameIDs, func(i, j int) bool { return frameIDs[i] < frameIDs[j] })
	for _, meshID := range frameIDs {
		if !seenOrder[meshID] {
			seenOrder[meshID] = true
			order = append(order, meshID)
		}
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	for _, entry := range b.meshes {
		entry.version++
	}
	for meshID, entry := range restored {
		if mesh := b.meshes[meshID]; mesh != nil {
			entry.version = mesh.version
		}
	}
	b.built = restored
	b.builtOrder = order
	return nil
}

// Stats 返回构建器的规模统计。
func (b *Builder) Stats() BuildStats {
	b.mu.RLock()
	defer b.mu.RUnlock()

	ids := make(map[uint32]struct{}, len(b.meshes)+len(b.built))
	for meshID := range b.meshes {
		ids[meshID] = struct{}{}
	}
	for meshID := range b.built {
		ids[meshID] = struct{}{}
	}
	stats := BuildStats{Meshes: len(ids), Built: len(b.built)}
	for _, entry := range b.built {
		stats.Vertices += len(entry.frames)
		stats.Degenerate += entry.degenerate
	}
	return stats
}

type meshRegistration struct {
	pos     []Vec3
	uv      []Vec2
	idx     []uint32
	remap   []uint32
	aliases []frameAlias
	version uint64
}

type builtMesh struct {
	frames     []TangentFrame
	degenerate int
	version    uint64
}

type topology struct {
	pos     []Vec3
	uv      []Vec2
	idx     []uint32
	remap   []uint32
	aliases []frameAlias
}

type frameAlias struct {
	from uint32
	to   uint32
}

type triangleFrame struct {
	indices    [3]uint32
	tangent    Vec3
	bitangent  Vec3
	normal     Vec3
	tangentDir Vec3
	normalDir  Vec3
	sign       float32
	valid      bool
}

const seamAngleCosine = 0.5

func buildTopology(pos []Vec3, uv []Vec2, idx []uint32) topology {
	expandedPos := append([]Vec3(nil), pos...)
	expandedUV := append([]Vec2(nil), uv...)
	remap := append([]uint32(nil), idx...)
	if len(pos) == 0 || len(idx) == 0 {
		return topology{pos: expandedPos, uv: expandedUV, idx: remap, remap: append([]uint32(nil), remap...)}
	}

	triangles := make([]triangleFrame, len(idx)/3)
	for tri := range triangles {
		base := tri * 3
		frame := triangleFrame{
			indices: [3]uint32{idx[base], idx[base+1], idx[base+2]},
		}
		frame.tangent, frame.bitangent, frame.normal, frame.valid = triangleBasis(
			pos[frame.indices[0]],
			pos[frame.indices[1]],
			pos[frame.indices[2]],
			uv[frame.indices[0]],
			uv[frame.indices[1]],
			uv[frame.indices[2]],
		)
		frame.tangentDir = normalized(frame.tangent)
		frame.normalDir = normalized(frame.normal)
		if frame.valid {
			cross := crossVec(frame.normalDir, frame.tangentDir)
			switch {
			case dotVec(cross, frame.bitangent) < 0:
				frame.sign = -1
			case dotVec(cross, frame.bitangent) > 0:
				frame.sign = 1
			default:
				frame.sign = 1
			}
		}
		triangles[tri] = frame
	}

	wedgesBySource := make([][]int, len(pos))
	for wedge, source := range idx {
		wedgesBySource[source] = append(wedgesBySource[source], wedge)
	}

	groupOf := make([]int, len(idx))
	for source, wedges := range wedgesBySource {
		groupRoots := make([]int, 0, 1)
		for _, wedge := range wedges {
			frame := &triangles[wedge/3]
			if !frame.valid {
				groupOf[wedge] = -1
				continue
			}

			assigned := -1
			for _, root := range groupRoots {
				if seamCompatible(frame, &triangles[root/3]) {
					assigned = root
					break
				}
			}
			if assigned < 0 {
				assigned = wedge
				groupRoots = append(groupRoots, wedge)
			}
			groupOf[wedge] = assigned
		}

		if len(groupRoots) == 0 {
			for _, wedge := range wedges {
				groupOf[wedge] = wedges[0]
			}
		} else {
			for _, wedge := range wedges {
				if groupOf[wedge] < 0 {
					groupOf[wedge] = groupRoots[0]
				}
			}
		}

		roots := make([]int, 0, len(groupRoots))
		seen := make(map[int]bool, len(groupRoots))
		for _, wedge := range wedges {
			root := groupOf[wedge]
			if !seen[root] {
				seen[root] = true
				roots = append(roots, root)
			}
		}
		rootOutput := make(map[int]uint32, len(roots))
		rootOutput[roots[0]] = uint32(source)
		for _, root := range roots[1:] {
			rootOutput[root] = uint32(len(expandedPos))
			expandedPos = append(expandedPos, pos[source])
			expandedUV = append(expandedUV, uv[source])
		}
		for _, wedge := range wedges {
			remap[wedge] = rootOutput[groupOf[wedge]]
		}
	}

	used := make([]bool, len(pos))
	for _, source := range idx {
		used[source] = true
	}
	sourcesByPosition := make(map[Vec3][]uint32)
	positionOrder := make([]Vec3, 0)
	aliases := make([]frameAlias, 0)
	for source := range pos {
		if !used[source] {
			continue
		}
		position := pos[source]
		if _, ok := sourcesByPosition[position]; !ok {
			positionOrder = append(positionOrder, position)
		}
		sourcesByPosition[position] = append(sourcesByPosition[position], uint32(source))
	}
	for _, position := range positionOrder {
		sources := sourcesByPosition[position]
		if len(sources) < 2 {
			continue
		}
		distinctUVs := make(map[Vec2]struct{}, len(sources))
		for _, source := range sources {
			distinctUVs[uv[source]] = struct{}{}
		}
		if len(distinctUVs) < 2 {
			continue
		}

		primaryUV := uv[sources[0]]
		for _, source := range sources[1:] {
			if uv[source] == primaryUV {
				continue
			}
			copyIndex := uint32(len(expandedPos))
			expandedPos = append(expandedPos, pos[source])
			expandedUV = append(expandedUV, uv[source])
			for wedge, output := range remap {
				if output == source {
					remap[wedge] = copyIndex
				}
			}
			aliases = append(aliases, frameAlias{from: source, to: copyIndex})
		}
	}

	return topology{
		pos:     expandedPos,
		uv:      expandedUV,
		idx:     remap,
		remap:   append([]uint32(nil), remap...),
		aliases: aliases,
	}
}

func seamCompatible(a, b *triangleFrame) bool {
	if a.sign != b.sign {
		return false
	}
	if lengthSquared(a.tangentDir) > 0 && lengthSquared(b.tangentDir) > 0 &&
		dotVec(a.tangentDir, b.tangentDir) < seamAngleCosine {
		return false
	}
	if lengthSquared(a.normalDir) > 0 && lengthSquared(b.normalDir) > 0 &&
		dotVec(a.normalDir, b.normalDir) < seamAngleCosine {
		return false
	}
	return true
}

func prepareTriangles(pos []Vec3, uv []Vec2, idx []uint32) ([]triangleFrame, int) {
	triangles := make([]triangleFrame, len(idx)/3)
	degenerate := 0
	for tri := range triangles {
		base := tri * 3
		frame := triangleFrame{
			indices: [3]uint32{idx[base], idx[base+1], idx[base+2]},
		}
		frame.tangent, frame.bitangent, frame.normal, frame.valid = triangleBasis(
			pos[frame.indices[0]],
			pos[frame.indices[1]],
			pos[frame.indices[2]],
			uv[frame.indices[0]],
			uv[frame.indices[1]],
			uv[frame.indices[2]],
		)
		if !frame.valid {
			degenerate++
			triangles[tri] = frame
			continue
		}
		frame.tangentDir = normalized(frame.tangent)
		frame.normalDir = normalized(frame.normal)
		cross := crossVec(frame.normalDir, frame.tangentDir)
		switch {
		case dotVec(cross, frame.bitangent) < 0:
			frame.sign = -1
		case dotVec(cross, frame.bitangent) > 0:
			frame.sign = 1
		default:
			frame.sign = 1
		}
		triangles[tri] = frame
	}
	return triangles, degenerate
}

func triangleBasis(p0, p1, p2 Vec3, uv0, uv1, uv2 Vec2) (Vec3, Vec3, Vec3, bool) {
	edge1 := subVec(p1, p0)
	edge2 := subVec(p2, p0)
	duv1 := Vec2{U: uv1.U - uv0.U, V: uv1.V - uv0.V}
	duv2 := Vec2{U: uv2.U - uv0.U, V: uv2.V - uv0.V}
	determinant := duv1.U*duv2.V - duv2.U*duv1.V
	if determinant == 0 || math.IsNaN(float64(determinant)) || math.IsInf(float64(determinant), 0) {
		return Vec3{}, Vec3{}, Vec3{}, false
	}

	inverse := 1 / determinant
	tangent := Vec3{
		X: (edge1.X*duv2.V - edge2.X*duv1.V) * inverse,
		Y: (edge1.Y*duv2.V - edge2.Y*duv1.V) * inverse,
		Z: (edge1.Z*duv2.V - edge2.Z*duv1.V) * inverse,
	}
	bitangent := Vec3{
		X: (edge2.X*duv1.U - edge1.X*duv2.U) * inverse,
		Y: (edge2.Y*duv1.U - edge1.Y*duv2.U) * inverse,
		Z: (edge2.Z*duv1.U - edge1.Z*duv2.U) * inverse,
	}
	normal := crossVec(edge1, edge2)
	if !finiteVec(tangent) || !finiteVec(bitangent) || !finiteVec(normal) {
		return Vec3{}, Vec3{}, Vec3{}, false
	}
	return tangent, bitangent, normal, true
}

func blockCount(vertexCount int, limits BuildLimits) (int, bool) {
	if vertexCount == 0 {
		if limits.MaxBlocks < 0 {
			return 0, false
		}
		return 0, true
	}
	if limits.BlockVertices <= 0 || limits.MaxBlocks <= 0 {
		return 0, false
	}
	blocks := (vertexCount-1)/limits.BlockVertices + 1
	if blocks > limits.MaxBlocks {
		return 0, false
	}
	return blocks, true
}

func buildFrames(pos []Vec3, idx []uint32, triangles []triangleFrame, blocks, blockVertices int) []TangentFrame {
	frames := make([]TangentFrame, len(pos))
	if blocks == 0 {
		return frames
	}

	incident := make([][]int, len(pos))
	for tri, frame := range triangles {
		if !frame.valid {
			continue
		}
		for _, vertex := range frame.indices {
			incident[vertex] = append(incident[vertex], tri)
		}
	}

	workers := runtime.GOMAXPROCS(0)
	if workers > blocks {
		workers = blocks
	}
	if workers < 1 {
		workers = 1
	}

	var next int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for worker := 0; worker < workers; worker++ {
		go func() {
			defer wg.Done()
			for {
				block := int(atomic.AddInt64(&next, 1)) - 1
				if block >= blocks {
					return
				}
				start := block * blockVertices
				end := start + blockVertices
				if end > len(pos) {
					end = len(pos)
				}
				for vertex := start; vertex < end; vertex++ {
					frames[vertex] = vertexFrame(vertex, incident[vertex], triangles)
				}
			}
		}()
	}
	wg.Wait()
	return frames
}

func vertexFrame(vertex int, incident []int, triangles []triangleFrame) TangentFrame {
	var tangentSum, bitangentSum, normalSum Vec3
	for _, tri := range incident {
		frame := &triangles[tri]
		tangentSum = addVec(tangentSum, frame.tangent)
		bitangentSum = addVec(bitangentSum, frame.bitangent)
		normalSum = addVec(normalSum, frame.normal)
	}

	normal := normalized(normalSum)
	if lengthSquared(normal) == 0 {
		return TangentFrame{}
	}

	tangent := subVec(tangentSum, scaleVec(normal, dotVec(normal, tangentSum)))
	tangent = normalized(tangent)
	if lengthSquared(tangent) == 0 {
		return TangentFrame{Normal: normal}
	}

	handedness := float32(1)
	if dotVec(crossVec(normal, tangent), bitangentSum) < 0 {
		handedness = -1
	}
	bitangent := scaleVec(crossVec(normal, tangent), handedness)
	frame := TangentFrame{
		Tangent:    tangent,
		Bitangent:  bitangent,
		Normal:     normal,
		Handedness: handedness,
	}
	if !finiteVec(frame.Tangent) || !finiteVec(frame.Bitangent) || !finiteVec(frame.Normal) {
		return TangentFrame{}
	}
	return frame
}

func (b *Builder) addBuiltOrderLocked(meshID uint32) {
	for _, id := range b.builtOrder {
		if id == meshID {
			return
		}
	}
	b.builtOrder = append(b.builtOrder, meshID)
}

func (b *Builder) dropBuiltLocked(meshID uint32) {
	delete(b.built, meshID)
	for i, id := range b.builtOrder {
		if id == meshID {
			copy(b.builtOrder[i:], b.builtOrder[i+1:])
			b.builtOrder = b.builtOrder[:len(b.builtOrder)-1]
			return
		}
	}
}

func cloneFrames(frames []TangentFrame) []TangentFrame {
	return append([]TangentFrame(nil), frames...)
}

func addVec(a, b Vec3) Vec3 {
	return Vec3{X: a.X + b.X, Y: a.Y + b.Y, Z: a.Z + b.Z}
}

func subVec(a, b Vec3) Vec3 {
	return Vec3{X: a.X - b.X, Y: a.Y - b.Y, Z: a.Z - b.Z}
}

func scaleVec(v Vec3, scale float32) Vec3 {
	return Vec3{X: v.X * scale, Y: v.Y * scale, Z: v.Z * scale}
}

func dotVec(a, b Vec3) float32 {
	return a.X*b.X + a.Y*b.Y + a.Z*b.Z
}

func crossVec(a, b Vec3) Vec3 {
	return Vec3{
		X: a.Y*b.Z - a.Z*b.Y,
		Y: a.Z*b.X - a.X*b.Z,
		Z: a.X*b.Y - a.Y*b.X,
	}
}

func lengthSquared(v Vec3) float32 {
	return dotVec(v, v)
}

func normalized(v Vec3) Vec3 {
	length2 := lengthSquared(v)
	if length2 <= 0 || math.IsNaN(float64(length2)) || math.IsInf(float64(length2), 0) {
		return Vec3{}
	}
	inverse := 1 / float32(math.Sqrt(float64(length2)))
	result := scaleVec(v, inverse)
	if !finiteVec(result) {
		return Vec3{}
	}
	return result
}

func finiteVec(v Vec3) bool {
	return !math.IsNaN(float64(v.X)) && !math.IsInf(float64(v.X), 0) &&
		!math.IsNaN(float64(v.Y)) && !math.IsInf(float64(v.Y), 0) &&
		!math.IsNaN(float64(v.Z)) && !math.IsInf(float64(v.Z), 0)
}

// Package task stitches the borders of neighbouring terrain chunks into
// triangle seam bands, so that chunks rendered at different levels of detail
// do not show cracks or overlapping strips.
package task

import (
	"errors"
	"sort"
	"sync"
)

const (
	// EdgeCount is the number of edges every tile exposes.
	EdgeCount = 4
	// MaxCoord is the largest absolute tile coordinate accepted.
	MaxCoord = 1000000
)

// Errors reported by the stitcher.
var (
	ErrInvalidTile    = errors.New("tile coordinate out of range")
	ErrInvalidLOD     = errors.New("level of detail out of range")
	ErrInvalidEdge    = errors.New("edge vertex list is invalid")
	ErrRingBroken     = errors.New("tile corner vertices do not close")
	ErrEdgeMismatch   = errors.New("neighbour edge vertices do not align")
	ErrTooManyTiles   = errors.New("tile table is full")
	ErrTileMissing    = errors.New("tile is not registered")
	ErrBudgetExceeded = errors.New("frame stitch budget exceeded")
	ErrInvalidBudget  = errors.New("stitch budget is invalid")
	ErrFrameOrder     = errors.New("frame id does not advance")
	ErrBadSnapshot    = errors.New("stitch snapshot is invalid")
)

// TileKey addresses one terrain chunk by chunk coordinates.
type TileKey struct {
	X int32
	Y int32
}

// SeamPatch is the triangle band generated along one tile edge.
// Ring holds the boundary vertices in the patched tile's edge direction.
type SeamPatch struct {
	Tile TileKey
	Edge int
	LOD  int
	Ring []uint32
	Tris int
}

// StitchLimits bounds one stitcher.
type StitchLimits struct {
	MaxTiles int
	MaxVerts int
	MaxLOD   int
}

// TileState is the registered geometry of one tile.
type TileState struct {
	Tile      TileKey
	LOD       int
	EdgeVerts [4][]uint32
}

// StitchStats reports stitcher occupancy.
type StitchStats struct {
	Tiles     int
	Patches   int
	Triangles int
	Pending   int
}

// StitchSnapshot is an independent copy of the whole stitcher state.
type StitchSnapshot struct {
	Frame   uint64
	Budget  int
	Used    int
	Tiles   map[TileKey]TileState
	Patches map[TileKey]map[int]SeamPatch
	Pending []TileKey
}

// Stitcher builds seam patches for a terrain tile grid.
type Stitcher struct {
	mu sync.Mutex

	limits StitchLimits
	maxLOD int

	tiles   map[TileKey]TileState
	patches map[TileKey]map[int]SeamPatch

	frame   uint64
	budget  int // 0 means unlimited
	used    int
	pending map[TileKey]struct{}
	built   map[TileKey]struct{}
}

// NewStitcher returns a stitcher bounded by limits.
func NewStitcher(limits StitchLimits) *Stitcher {
	maxLOD := limits.MaxLOD
	if maxLOD < 1 {
		maxLOD = 8
	}
	return &Stitcher{
		limits:  limits,
		maxLOD:  maxLOD,
		tiles:   make(map[TileKey]TileState),
		patches: make(map[TileKey]map[int]SeamPatch),
		pending: make(map[TileKey]struct{}),
		built:   make(map[TileKey]struct{}),
	}
}

var neighbourOffset = [EdgeCount]struct{ dx, dy int32 }{
	{0, -1}, // north
	{1, 0},  // east
	{0, 1},  // south
	{-1, 0}, // west
}

var oppositeEdge = [EdgeCount]int{2, 3, 0, 1}

func neighbourOf(tile TileKey, edge int) TileKey {
	off := neighbourOffset[edge]
	return TileKey{X: tile.X + off.dx, Y: tile.Y + off.dy}
}

func validTile(tile TileKey) bool {
	return tile.X >= -MaxCoord && tile.X <= MaxCoord &&
		tile.Y >= -MaxCoord && tile.Y <= MaxCoord
}

func (s *Stitcher) validateEdges(edges [4][]uint32) error {
	for i := 0; i < EdgeCount; i++ {
		n := len(edges[i])
		if n < 2 || n > s.limits.MaxVerts {
			return ErrInvalidEdge
		}
	}
	for i := 0; i < EdgeCount; i++ {
		cur := edges[i]
		next := edges[(i+1)%EdgeCount]
		if cur[len(cur)-1] != next[0] {
			return ErrRingBroken
		}
	}
	return nil
}

func cloneEdges(edges [4][]uint32) [4][]uint32 {
	var out [4][]uint32
	for i := range edges {
		if edges[i] == nil {
			continue
		}
		out[i] = append([]uint32(nil), edges[i]...)
	}
	return out
}

func clonePatch(p SeamPatch) SeamPatch {
	p.Ring = append([]uint32(nil), p.Ring...)
	return p
}

func tileStateEqual(a, b TileState) bool {
	if a.Tile != b.Tile || a.LOD != b.LOD {
		return false
	}
	for i := 0; i < EdgeCount; i++ {
		if len(a.EdgeVerts[i]) != len(b.EdgeVerts[i]) {
			return false
		}
		for j := range a.EdgeVerts[i] {
			if a.EdgeVerts[i][j] != b.EdgeVerts[i][j] {
				return false
			}
		}
	}
	return true
}

func reversedVertices(v []uint32) []uint32 {
	out := make([]uint32, len(v))
	for i := range v {
		out[i] = v[len(v)-1-i]
	}
	return out
}

func tileLimit(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

// SetTile registers or replaces the geometry of one tile.
func (s *Stitcher) SetTile(tile TileKey, lod int, edgeVerts [4][]uint32) error {
	if !validTile(tile) {
		return ErrInvalidTile
	}
	if lod < 0 || lod > s.maxLOD {
		return ErrInvalidLOD
	}
	if err := s.validateEdges(edgeVerts); err != nil {
		return err
	}

	next := TileState{Tile: tile, LOD: lod, EdgeVerts: cloneEdges(edgeVerts)}

	s.mu.Lock()
	defer s.mu.Unlock()

	old, exists := s.tiles[tile]
	if !exists && len(s.tiles) >= tileLimit(s.limits.MaxTiles) {
		return ErrTooManyTiles
	}
	if exists && tileStateEqual(old, next) {
		return nil
	}

	s.tiles[tile] = next
	owners := s.invalidateReferencesLocked(tile)
	delete(s.built, tile)
	for edge := 0; edge < EdgeCount; edge++ {
		neighbourKey := neighbourOf(tile, edge)
		neighbour, ok := s.tiles[neighbourKey]
		if !ok || neighbour.LOD == next.LOD {
			continue
		}
		if !exists || old.LOD == neighbour.LOD {
			delete(s.built, neighbourKey)
		}
	}

	for owner := range owners {
		if _, ok := s.tiles[owner]; ok {
			s.pending[owner] = struct{}{}
		}
	}
	return nil
}

// RemoveTile unregisters one tile.
func (s *Stitcher) RemoveTile(tile TileKey) error {
	if !validTile(tile) {
		return ErrInvalidTile
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	owners := s.invalidateReferencesLocked(tile)
	delete(s.built, tile)
	delete(s.pending, tile)
	delete(s.tiles, tile)

	for owner := range owners {
		if owner == tile {
			continue
		}
		if _, ok := s.tiles[owner]; ok {
			s.pending[owner] = struct{}{}
		}
	}
	return nil
}

// buildPatchLocked stitches one owner edge to its neighbour edge.
func buildPatchLocked(owner TileState, edge int, neighbour TileState, neighbourEdge int) (SeamPatch, error) {
	var fine, coarse []uint32
	if owner.LOD < neighbour.LOD {
		fine = owner.EdgeVerts[edge]
		coarse = reversedVertices(neighbour.EdgeVerts[neighbourEdge])
	} else {
		fine = reversedVertices(neighbour.EdgeVerts[neighbourEdge])
		coarse = owner.EdgeVerts[edge]
	}

	if len(fine) <= len(coarse) {
		return SeamPatch{}, ErrEdgeMismatch
	}
	if fine[0] != coarse[0] || fine[len(fine)-1] != coarse[len(coarse)-1] {
		return SeamPatch{}, ErrEdgeMismatch
	}

	return SeamPatch{
		Tile: owner.Tile,
		Edge: edge,
		LOD:  owner.LOD,
		Ring: append([]uint32(nil), fine...),
		Tris: len(fine) - len(coarse),
	}, nil
}

func (s *Stitcher) patchesLocked(tile TileKey) []SeamPatch {
	edges := s.patches[tile]
	if len(edges) == 0 {
		return nil
	}
	out := make([]SeamPatch, 0, len(edges))
	for edge := 0; edge < EdgeCount; edge++ {
		if p, ok := edges[edge]; ok {
			out = append(out, clonePatch(p))
		}
	}
	return out
}

// Build generates the seam patches of one tile for the current frame.
func (s *Stitcher) Build(tile TileKey) ([]SeamPatch, error) {
	if !validTile(tile) {
		return nil, ErrInvalidTile
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	state, ok := s.tiles[tile]
	if !ok {
		return nil, ErrTileMissing
	}
	if _, ok := s.built[tile]; ok {
		return s.patchesLocked(tile), nil
	}

	desired := make(map[int]SeamPatch, EdgeCount)
	triangles := 0
	for edge := 0; edge < EdgeCount; edge++ {
		neighbourKey := neighbourOf(tile, edge)
		neighbour, ok := s.tiles[neighbourKey]
		if !ok || neighbour.LOD == state.LOD {
			continue
		}
		patch, err := buildPatchLocked(state, edge, neighbour, oppositeEdge[edge])
		if err != nil {
			return nil, err
		}
		desired[edge] = patch
		triangles += patch.Tris
	}

	if triangles > 0 && s.budget > 0 && triangles > s.budget-s.used {
		s.pending[tile] = struct{}{}
		return nil, ErrBudgetExceeded
	}

	edges := s.patches[tile]
	if edges == nil {
		edges = make(map[int]SeamPatch, len(desired))
	}
	for edge := 0; edge < EdgeCount; edge++ {
		if patch, ok := desired[edge]; ok {
			edges[edge] = patch
		} else {
			delete(edges, edge)
		}
	}
	if len(edges) == 0 {
		delete(s.patches, tile)
	} else {
		s.patches[tile] = edges
	}

	s.used += triangles
	s.built[tile] = struct{}{}
	delete(s.pending, tile)
	return s.patchesLocked(tile), nil
}

// Patch returns the live patch of one tile edge.
func (s *Stitcher) Patch(tile TileKey, edge int) (SeamPatch, bool) {
	if !validTile(tile) || edge < 0 || edge >= EdgeCount {
		return SeamPatch{}, false
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.tiles[tile]; !ok {
		return SeamPatch{}, false
	}
	edges := s.patches[tile]
	patch, ok := edges[edge]
	if !ok {
		return SeamPatch{}, false
	}
	return clonePatch(patch), true
}

// invalidateReferencesLocked drops the patches owned by tile and every patch
// whose stored edge references tile. It returns the owners of removed patches.
func (s *Stitcher) invalidateReferencesLocked(tile TileKey) map[TileKey]struct{} {
	owners := make(map[TileKey]struct{})
	for owner, edges := range s.patches {
		for edge := range edges {
			if owner != tile && neighbourOf(owner, edge) != tile {
				continue
			}
			delete(edges, edge)
			owners[owner] = struct{}{}
			delete(s.built, owner)
		}
		if len(edges) == 0 {
			delete(s.patches, owner)
		}
	}
	return owners
}

// Invalidate drops the patches that belong to one tile.
func (s *Stitcher) Invalidate(tile TileKey) error {
	if !validTile(tile) {
		return ErrInvalidTile
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	owners := s.invalidateReferencesLocked(tile)
	delete(s.built, tile)
	for owner := range owners {
		if _, ok := s.tiles[owner]; ok {
			s.pending[owner] = struct{}{}
		}
	}
	return nil
}

// Budget sets the per-frame triangle ceiling.
func (s *Stitcher) Budget(perFrame int) error {
	if perFrame <= 0 {
		return ErrInvalidBudget
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.budget = perFrame
	return nil
}

// BeginFrame advances the frame counter and resets the frame budget usage.
func (s *Stitcher) BeginFrame(frame uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if frame <= s.frame {
		return ErrFrameOrder
	}
	s.frame = frame
	s.used = 0
	s.pending = make(map[TileKey]struct{})
	s.built = make(map[TileKey]struct{})
	return nil
}

// Frame reports the current frame id.
func (s *Stitcher) Frame() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.frame
}

// Pending reports the tiles that still wait for a rebuild.
func (s *Stitcher) Pending() []TileKey {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]TileKey, 0, len(s.pending))
	for tile := range s.pending {
		out = append(out, tile)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].X != out[j].X {
			return out[i].X < out[j].X
		}
		return out[i].Y < out[j].Y
	})
	return out
}

// Snapshot returns a deep copy of the stitcher state.
func (s *Stitcher) Snapshot() StitchSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	snap := StitchSnapshot{
		Frame:   s.frame,
		Budget:  s.budget,
		Used:    s.used,
		Tiles:   make(map[TileKey]TileState, len(s.tiles)),
		Patches: make(map[TileKey]map[int]SeamPatch, len(s.patches)),
	}
	for tile, state := range s.tiles {
		snap.Tiles[tile] = TileState{
			Tile:      state.Tile,
			LOD:       state.LOD,
			EdgeVerts: cloneEdges(state.EdgeVerts),
		}
	}
	for tile, edges := range s.patches {
		copied := make(map[int]SeamPatch, len(edges))
		for edge, patch := range edges {
			copied[edge] = clonePatch(patch)
		}
		snap.Patches[tile] = copied
	}
	snap.Pending = make([]TileKey, 0, len(s.pending))
	for tile := range s.pending {
		snap.Pending = append(snap.Pending, tile)
	}
	sort.Slice(snap.Pending, func(i, j int) bool {
		if snap.Pending[i].X != snap.Pending[j].X {
			return snap.Pending[i].X < snap.Pending[j].X
		}
		return snap.Pending[i].Y < snap.Pending[j].Y
	})
	return snap
}

// Restore replaces the stitcher state with a snapshot.
func (s *Stitcher) Restore(snap StitchSnapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if snap.Used < 0 {
		return ErrBadSnapshot
	}

	maxTiles := tileLimit(s.limits.MaxTiles)
	if len(snap.Tiles) > maxTiles {
		return ErrBadSnapshot
	}

	tiles := make(map[TileKey]TileState, len(snap.Tiles))
	for tile, state := range snap.Tiles {
		if !validTile(tile) || state.Tile != tile {
			return ErrBadSnapshot
		}
		if state.LOD < 0 || state.LOD > s.maxLOD {
			return ErrBadSnapshot
		}
		if err := s.validateEdges(state.EdgeVerts); err != nil {
			return ErrBadSnapshot
		}
		tiles[tile] = TileState{
			Tile:      tile,
			LOD:       state.LOD,
			EdgeVerts: cloneEdges(state.EdgeVerts),
		}
	}

	patches := make(map[TileKey]map[int]SeamPatch, len(snap.Patches))
	for owner, edges := range snap.Patches {
		state, ok := tiles[owner]
		if !ok {
			return ErrBadSnapshot
		}
		copied := make(map[int]SeamPatch, len(edges))
		for edge, patch := range edges {
			if edge < 0 || edge >= EdgeCount {
				return ErrBadSnapshot
			}
			if patch.Tile != owner || patch.Edge != edge || patch.LOD != state.LOD {
				return ErrBadSnapshot
			}
			if len(patch.Ring) < 2 || patch.Tris < 0 {
				return ErrBadSnapshot
			}
			neighbour, ok := tiles[neighbourOf(owner, edge)]
			if !ok || neighbour.LOD == state.LOD {
				return ErrBadSnapshot
			}
			copied[edge] = clonePatch(patch)
		}
		if len(copied) > 0 {
			patches[owner] = copied
		}
	}

	pending := make(map[TileKey]struct{}, len(snap.Pending))
	for _, tile := range snap.Pending {
		if !validTile(tile) {
			return ErrBadSnapshot
		}
		if _, ok := tiles[tile]; !ok {
			return ErrBadSnapshot
		}
		pending[tile] = struct{}{}
	}

	s.tiles = tiles
	s.patches = patches
	s.frame = snap.Frame
	s.budget = snap.Budget
	s.used = snap.Used
	s.pending = pending
	s.built = make(map[TileKey]struct{})
	if snap.Used > 0 {
		patchTriangles := 0
		for _, edges := range patches {
			for _, patch := range edges {
				patchTriangles += patch.Tris
			}
		}
		if patchTriangles == snap.Used {
			for owner := range patches {
				if _, waiting := pending[owner]; !waiting {
					s.built[owner] = struct{}{}
				}
			}
		}
	}
	return nil
}

// Stats reports stitcher occupancy.
func (s *Stitcher) Stats() StitchStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	stats := StitchStats{
		Tiles:   len(s.tiles),
		Pending: len(s.pending),
	}
	for _, edges := range s.patches {
		stats.Patches += len(edges)
		for _, patch := range edges {
			stats.Triangles += patch.Tris
		}
	}
	return stats
}

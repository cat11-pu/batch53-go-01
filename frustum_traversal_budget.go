package task

import (
	"errors"
	"sort"
	"sync"
)

// 对外错误码，测试与题面引用同一批名字。
var (
	ErrInvalidTree     = errors.New("invalid tree")
	ErrDuplicateNode   = errors.New("duplicate node id")
	ErrTreeTooDeep     = errors.New("tree too deep")
	ErrNoTree          = errors.New("tree not built")
	ErrInvalidBudget   = errors.New("invalid budget")
	ErrInvalidPlane    = errors.New("invalid plane")
	ErrNoFrame         = errors.New("frame not started")
	ErrUnknownNode     = errors.New("unknown node")
	ErrBudgetExhausted = errors.New("visit budget exhausted")
	ErrNoPreviousFrame = errors.New("no previous frame")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
)

const maxTreeDepth = 16

// Plane 是平面方程 NX*x+NY*y+NZ*z+D 的系数，非负一侧算视锥内侧。
type Plane struct {
	NX float32
	NY float32
	NZ float32
	D  float32
}

// Box 是轴对齐包围盒。
type Box struct {
	MinX float32
	MinY float32
	MinZ float32
	MaxX float32
	MaxY float32
	MaxZ float32
}

// BVHNode 是层次包围体节点，Children 为空表示叶子。
type BVHNode struct {
	ID       uint32
	Bounds   Box
	Children []*BVHNode
}

// VisitState 是一次节点判定的结果。
type VisitState int

// 判定结果取值。
const (
	VisitOutside VisitState = iota
	VisitInside
	VisitCrossing
	VisitUnknown
)

// NodeVisit 是一次访问的返回值。
type NodeVisit struct {
	NodeID uint32
	State  VisitState
	Spend  int
}

// CullSnapshot 是整份可恢复的遍历状态。
type CullSnapshot struct {
	Frame     uint64
	Visible   []uint32
	Budget    int
	Remaining int
}

// CullStats 汇总逐帧统计。
type CullStats struct {
	Frames   int
	Nodes    int
	Inside   int
	Outside  int
	Crossing int
	Unknown  int
	Reused   int
}

type indexedNode struct {
	id       uint32
	bounds   Box
	children []uint32
	parent   uint32
	depth    int
}

type treeIndex struct {
	root  uint32
	nodes map[uint32]*indexedNode
}

// FrustumTraversal 在层次包围体上执行带访问预算的视锥剔除。
type FrustumTraversal struct {
	mu   sync.RWMutex
	tree *treeIndex

	frameStarted bool
	frame        uint64
	planes       [6]Plane
	budget       int
	remaining    int

	results map[uint32]VisitState
	visible map[uint32]struct{}
	pending map[uint32]struct{}

	// retryNext 只保存因预算耗尽而未完成的下探子树根。
	retryNext   map[uint32]struct{}
	retrySeeded bool

	hasPrevious bool
	prevVisible map[uint32]struct{}

	reusedThisFrame map[uint32]struct{}

	stats CullStats
}

// NewFrustumTraversal 建立一次新的遍历器。
func NewFrustumTraversal() *FrustumTraversal {
	f := &FrustumTraversal{}
	f.clearTraversalLocked()
	return f
}

// Build 装载层次包围体。
func (f *FrustumTraversal) Build(root *BVHNode) error {
	tree, err := buildIndex(root)
	if err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.tree = tree
	f.clearTraversalLocked()
	f.stats = CullStats{}
	return nil
}

// BeginFrame 载入六个裁剪平面与每帧访问预算。
func (f *FrustumTraversal) BeginFrame(planes [6]Plane, budget int) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.tree == nil {
		return ErrNoTree
	}
	if budget <= 0 {
		return ErrInvalidBudget
	}
	for _, plane := range planes {
		if plane.NX == 0 && plane.NY == 0 && plane.NZ == 0 {
			return ErrInvalidPlane
		}
	}

	if f.frameStarted {
		f.hasPrevious = true
		f.prevVisible = cloneSet(f.visible)
	}

	carry := cloneSet(f.retryNext)
	if f.frameStarted && (f.remaining == 0 || f.retrySeeded) {
		unionSet(carry, f.pending)
	}

	f.frameStarted = true
	f.frame++
	f.planes = planes
	f.budget = budget
	f.remaining = budget

	f.results = make(map[uint32]VisitState)
	f.visible = make(map[uint32]struct{})
	f.pending = carry
	f.retryNext = make(map[uint32]struct{})
	f.retrySeeded = len(carry) != 0
	f.reusedThisFrame = make(map[uint32]struct{})

	f.stats.Frames++
	return nil
}

// Visit 判定单个节点并消耗一格预算。
func (f *FrustumTraversal) Visit(nodeID uint32) (NodeVisit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if !f.frameStarted {
		return NodeVisit{NodeID: nodeID}, ErrNoFrame
	}
	node, ok := f.tree.nodes[nodeID]
	if !ok {
		return NodeVisit{NodeID: nodeID}, ErrUnknownNode
	}

	if state, ok := f.results[nodeID]; ok {
		return NodeVisit{NodeID: nodeID, State: state, Spend: 0}, nil
	}

	if f.remaining <= 0 {
		f.stats.Unknown++
		f.visible[nodeID] = struct{}{}
		f.pending[nodeID] = struct{}{}
		unionSet(f.retryNext, f.pending)
		f.retryNext[nodeID] = struct{}{}
		f.retrySeeded = true
		return NodeVisit{NodeID: nodeID, State: VisitUnknown, Spend: 0}, ErrBudgetExhausted
	}

	f.remaining--
	f.stats.Nodes++

	state := classifyBox(node.bounds, f.planes)
	f.results[nodeID] = state
	delete(f.pending, nodeID)

	switch state {
	case VisitOutside:
		f.stats.Outside++
		// 已剔除的整棵子树都不再需要下探。
		f.removePendingSubtree(nodeID)
	case VisitInside:
		f.stats.Inside++
		if len(node.children) == 0 {
			f.visible[nodeID] = struct{}{}
		} else {
			f.expandInside(nodeID)
		}
	case VisitCrossing:
		f.stats.Crossing++
		if len(node.children) == 0 {
			f.visible[nodeID] = struct{}{}
		} else {
			for _, child := range node.children {
				if _, settled := f.results[child]; !settled {
					f.pending[child] = struct{}{}
				}
			}
		}
	}

	if f.remaining == 0 && len(f.pending) != 0 {
		unionSet(f.retryNext, f.pending)
		f.retrySeeded = true
	}

	return NodeVisit{NodeID: nodeID, State: state, Spend: 1}, nil
}

// Visible 返回本帧判定为可见的节点，升序。
func (f *FrustumTraversal) Visible() []uint32 {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return sortedSet(f.visible)
}

// Pending 返回跨面但尚未下探完的节点，升序。
func (f *FrustumTraversal) Pending() []uint32 {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return sortedSet(f.pending)
}

// ReuseLastFrame 复用上一帧可见集并重新测试其祖先。
func (f *FrustumTraversal) ReuseLastFrame() error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if !f.hasPrevious || f.tree == nil {
		return ErrNoPreviousFrame
	}

	candidates := sortedSet(f.prevVisible)
	for _, id := range candidates {
		if !f.visibleChain(id) {
			continue
		}
		f.visible[id] = struct{}{}
		if _, counted := f.reusedThisFrame[id]; !counted {
			f.reusedThisFrame[id] = struct{}{}
			f.stats.Reused++
		}
	}
	return nil
}

// Snapshot 导出本帧遍历状态。
func (f *FrustumTraversal) Snapshot() CullSnapshot {
	f.mu.RLock()
	defer f.mu.RUnlock()

	return CullSnapshot{
		Frame:     f.frame,
		Visible:   sortedSet(f.visible),
		Budget:    f.budget,
		Remaining: f.remaining,
	}
}

// Restore 整份替换遍历状态。
func (f *FrustumTraversal) Restore(snap CullSnapshot) error {
	if snap.Budget < 0 || snap.Remaining < 0 || snap.Remaining > snap.Budget {
		return ErrInvalidSnapshot
	}
	for i, id := range snap.Visible {
		if id == 0 {
			return ErrInvalidSnapshot
		}
		if i > 0 && id <= snap.Visible[i-1] {
			return ErrInvalidSnapshot
		}
	}

	visible := make(map[uint32]struct{}, len(snap.Visible))
	for _, id := range snap.Visible {
		visible[id] = struct{}{}
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.frameStarted = snap.Frame != 0 || snap.Budget != 0
	f.frame = snap.Frame
	f.budget = snap.Budget
	f.remaining = snap.Remaining
	f.visible = visible
	f.results = make(map[uint32]VisitState)
	f.pending = make(map[uint32]struct{})
	f.retryNext = make(map[uint32]struct{})
	f.retrySeeded = false
	f.reusedThisFrame = make(map[uint32]struct{})
	f.hasPrevious = false
	f.prevVisible = make(map[uint32]struct{})
	return nil
}

// Stats 返回当前统计计数。
func (f *FrustumTraversal) Stats() CullStats {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.stats
}

// BudgetLeft 返回本帧剩余可访问节点数。
func (f *FrustumTraversal) BudgetLeft() int {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.remaining
}

func (f *FrustumTraversal) clearTraversalLocked() {
	f.frameStarted = false
	f.frame = 0
	f.planes = [6]Plane{}
	f.budget = 0
	f.remaining = 0
	f.results = make(map[uint32]VisitState)
	f.visible = make(map[uint32]struct{})
	f.pending = make(map[uint32]struct{})
	f.retryNext = make(map[uint32]struct{})
	f.retrySeeded = false
	f.hasPrevious = false
	f.prevVisible = make(map[uint32]struct{})
	f.reusedThisFrame = make(map[uint32]struct{})
}

func (f *FrustumTraversal) expandInside(id uint32) {
	stack := []uint32{id}
	for len(stack) != 0 {
		last := len(stack) - 1
		cur := stack[last]
		stack = stack[:last]

		node := f.tree.nodes[cur]
		f.results[cur] = VisitInside
		f.visible[cur] = struct{}{}
		delete(f.pending, cur)
		stack = append(stack, node.children...)
	}
}

func (f *FrustumTraversal) removePendingSubtree(id uint32) {
	stack := []uint32{id}
	for len(stack) != 0 {
		last := len(stack) - 1
		cur := stack[last]
		stack = stack[:last]

		delete(f.pending, cur)
		node := f.tree.nodes[cur]
		stack = append(stack, node.children...)
	}
}

// visibleChain 重新测试从根到 id 的整条路径。任何一个节点被剔除，
// 该节点及其后代都不能沿用上一帧的可见结果。
func (f *FrustumTraversal) visibleChain(id uint32) bool {
	for cur := id; cur != 0; {
		node, ok := f.tree.nodes[cur]
		if !ok {
			return false
		}
		if classifyBox(node.bounds, f.planes) == VisitOutside {
			return false
		}
		cur = node.parent
	}
	return true
}

func classifyBox(box Box, planes [6]Plane) VisitState {
	inside := true
	for _, plane := range planes {
		nx, ny, nz := float64(plane.NX), float64(plane.NY), float64(plane.NZ)

		var farX, nearX float64
		if plane.NX >= 0 {
			farX, nearX = float64(box.MaxX), float64(box.MinX)
		} else {
			farX, nearX = float64(box.MinX), float64(box.MaxX)
		}

		var farY, nearY float64
		if plane.NY >= 0 {
			farY, nearY = float64(box.MaxY), float64(box.MinY)
		} else {
			farY, nearY = float64(box.MinY), float64(box.MaxY)
		}

		var farZ, nearZ float64
		if plane.NZ >= 0 {
			farZ, nearZ = float64(box.MaxZ), float64(box.MinZ)
		} else {
			farZ, nearZ = float64(box.MinZ), float64(box.MaxZ)
		}

		far := nx*farX + ny*farY + nz*farZ + float64(plane.D)
		if far < 0 {
			return VisitOutside
		}

		near := nx*nearX + ny*nearY + nz*nearZ + float64(plane.D)
		if near < 0 {
			inside = false
		}
	}
	if inside {
		return VisitInside
	}
	return VisitCrossing
}

func buildIndex(root *BVHNode) (*treeIndex, error) {
	if root == nil {
		return nil, ErrInvalidTree
	}

	tree := &treeIndex{
		root:  root.ID,
		nodes: make(map[uint32]*indexedNode),
	}

	var walk func(node *BVHNode, parent uint32, depth int) error
	walk = func(node *BVHNode, parent uint32, depth int) error {
		if node == nil {
			return ErrInvalidTree
		}
		if node.ID == 0 || tree.nodes[node.ID] != nil {
			return ErrDuplicateNode
		}
		if depth > maxTreeDepth {
			return ErrTreeTooDeep
		}
		if node.Bounds.MinX > node.Bounds.MaxX ||
			node.Bounds.MinY > node.Bounds.MaxY ||
			node.Bounds.MinZ > node.Bounds.MaxZ {
			return ErrInvalidTree
		}

		indexed := &indexedNode{
			id:       node.ID,
			bounds:   node.Bounds,
			children: make([]uint32, 0, len(node.Children)),
			parent:   parent,
			depth:    depth,
		}
		tree.nodes[node.ID] = indexed

		for _, child := range node.Children {
			if child == nil {
				return ErrInvalidTree
			}
			indexed.children = append(indexed.children, child.ID)
			if err := walk(child, node.ID, depth+1); err != nil {
				return err
			}
		}
		return nil
	}

	if err := walk(root, 0, 1); err != nil {
		return nil, err
	}
	return tree, nil
}

func sortedSet(set map[uint32]struct{}) []uint32 {
	out := make([]uint32, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func cloneSet(set map[uint32]struct{}) map[uint32]struct{} {
	out := make(map[uint32]struct{}, len(set))
	for id := range set {
		out[id] = struct{}{}
	}
	return out
}

func unionSet(dst, src map[uint32]struct{}) {
	for id := range src {
		dst[id] = struct{}{}
	}
}

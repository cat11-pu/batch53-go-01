package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidPass     = errors.New("invalid pass")
	ErrDuplicate       = errors.New("duplicate pass")
	ErrUnknownPass     = errors.New("unknown pass")
	ErrTooManyRefs     = errors.New("too many resource refs")
	ErrPassLimit       = errors.New("pass limit exceeded")
	ErrVersionLimit    = errors.New("resource version limit exceeded")
	ErrInvalidResource = errors.New("invalid resource")
	ErrCycle           = errors.New("cycle detected")
	ErrUnknownResource = errors.New("unknown resource")
	ErrBadSnapshot     = errors.New("bad snapshot")
)

// ResourceRef 是通道对某一个资源的引用。
type ResourceRef struct {
	Name string
}

// GraphLimits 是渲染图的硬上限。
type GraphLimits struct {
	MaxPasses      int
	MaxRefsPerPass int
	MaxVersions    int
}

// PassVertex 是渲染图里的一个通道顶点。
type PassVertex struct {
	Name   string
	Reads  []string
	Writes []string
	Deps   []string
	Depth  int
}

// PassSpec 是可导出的通道声明。
type PassSpec struct {
	Name   string
	Reads  []string
	Writes []string
}

// GraphSnapshot 是可导出的图状态。
type GraphSnapshot struct {
	Passes   []PassSpec
	Versions map[string]int
	Order    []string
}

type passRecord struct {
	name   string
	reads  []string
	writes []string
}

type topologyResult struct {
	vertices []PassVertex
	deps     map[string][]string
	order    []string
	cycle    []string
}

// RenderGraph 保存通道声明、资源版本与已发布的拓扑。
type RenderGraph struct {
	mu     sync.Mutex
	limits GraphLimits

	passes []*passRecord
	index  map[string]int

	versions map[string]int

	publishedOrder []string
	publishedDeps  map[string][]string
	hasPublished   bool
	fallback       bool
	restoredOrder  bool
}

// NewGraph 建立渲染图。
func NewGraph(limits GraphLimits) *RenderGraph {
	return &RenderGraph{
		limits:        limits,
		index:         make(map[string]int),
		versions:      make(map[string]int),
		publishedDeps: make(map[string][]string),
	}
}

// AddPass 登记一个通道的资源读写声明。
func (g *RenderGraph) AddPass(name string, reads, writes []ResourceRef) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if name == "" {
		return ErrInvalidPass
	}
	if _, ok := g.index[name]; ok {
		return ErrDuplicate
	}
	for _, ref := range reads {
		if ref.Name == "" {
			return ErrInvalidResource
		}
	}
	for _, ref := range writes {
		if ref.Name == "" {
			return ErrInvalidResource
		}
	}
	if len(reads)+len(writes) > g.limits.MaxRefsPerPass {
		return ErrTooManyRefs
	}
	if len(g.passes) >= g.limits.MaxPasses {
		return ErrPassLimit
	}
	if int64(len(writes)) > int64(g.limits.MaxVersions)-versionTotal(g.versions) {
		return ErrVersionLimit
	}

	record := &passRecord{
		name:   name,
		reads:  stringRefs(reads),
		writes: stringRefs(writes),
	}

	g.passes = append(g.passes, record)
	g.index[name] = len(g.passes) - 1
	for _, resource := range record.reads {
		if _, ok := g.versions[resource]; !ok {
			g.versions[resource] = 0
		}
	}
	for _, resource := range record.writes {
		g.versions[resource]++
	}

	result := computeTopology(g.passes)
	if len(result.cycle) == 0 {
		g.publish(result)
	} else {
		g.restoredOrder = false
	}

	return nil
}

// RemovePass 删除一个通道。
func (g *RenderGraph) RemovePass(name string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	idx, ok := g.index[name]
	if !ok {
		return ErrUnknownPass
	}

	copy(g.passes[idx:], g.passes[idx+1:])
	g.passes[len(g.passes)-1] = nil
	g.passes = g.passes[:len(g.passes)-1]
	g.rebuildIndex()

	result := computeTopology(g.passes)
	if len(result.cycle) == 0 {
		g.publish(result)
	} else {
		g.restoredOrder = false
	}

	return nil
}

// Build 建边并返回全部顶点。
func (g *RenderGraph) Build() ([]PassVertex, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	result := computeTopology(g.passes)
	if len(result.cycle) != 0 {
		g.fallback = g.hasPublished
		g.restoredOrder = false
		return cloneVertices(result.vertices), ErrCycle
	}

	g.publish(result)
	return cloneVertices(result.vertices), nil
}

// Cull 裁剪没有消费者的纯写通道。
func (g *RenderGraph) Cull() ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	var culled []string
	for {
		readers := make(map[string]map[int]struct{})
		for i, pass := range g.passes {
			for _, resource := range uniqueStrings(pass.reads) {
				if readers[resource] == nil {
					readers[resource] = make(map[int]struct{})
				}
				readers[resource][i] = struct{}{}
			}
		}

		removed := make([]bool, len(g.passes))
		changed := false
		for i, pass := range g.passes {
			if writesSideEffect(pass.writes) {
				continue
			}
			removable := true
			for _, resource := range uniqueStrings(pass.writes) {
				for reader := range readers[resource] {
					if reader != i {
						removable = false
						break
					}
				}
				if !removable {
					break
				}
			}
			if removable {
				removed[i] = true
				changed = true
				culled = append(culled, pass.name)
			}
		}
		if !changed {
			break
		}

		kept := make([]*passRecord, 0, len(g.passes))
		for i, pass := range g.passes {
			if !removed[i] {
				kept = append(kept, pass)
			}
		}
		g.passes = kept
		g.rebuildIndex()
	}

	if len(culled) == 0 {
		return []string{}, nil
	}

	sort.Strings(culled)
	result := computeTopology(g.passes)
	if len(result.cycle) == 0 {
		g.publish(result)
	} else {
		g.restoredOrder = false
	}

	return culled, nil
}

// TopoOrder 返回确定性的拓扑序。
func (g *RenderGraph) TopoOrder() ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.restoredOrder {
		return cloneStrings(g.publishedOrder), nil
	}

	result := computeTopology(g.passes)
	if len(result.cycle) != 0 {
		if g.fallback && g.hasPublished {
			return cloneStrings(g.publishedOrder), nil
		}
		return nil, ErrCycle
	}

	g.publish(result)
	return cloneStrings(result.order), nil
}

// Depends 返回某通道的直接前驱。
func (g *RenderGraph) Depends(name string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.index[name]; !ok {
		return nil, ErrUnknownPass
	}

	if g.restoredOrder {
		if deps, ok := g.publishedDeps[name]; ok {
			return cloneStrings(deps), nil
		}
	}

	result := computeTopology(g.passes)
	if len(result.cycle) != 0 {
		if g.fallback && g.hasPublished {
			if deps, ok := g.publishedDeps[name]; ok {
				return cloneStrings(deps), nil
			}
			return nil, ErrUnknownPass
		}
		return cloneStrings(result.deps[name]), nil
	}

	return cloneStrings(result.deps[name]), nil
}

// Version 返回某个资源的当前写版本号。
func (g *RenderGraph) Version(resource string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	version, ok := g.versions[resource]
	if !ok {
		return 0, ErrUnknownResource
	}
	return version, nil
}

// Passes 按登记顺序返回通道名。
func (g *RenderGraph) Passes() []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	names := make([]string, 0, len(g.passes))
	for _, pass := range g.passes {
		names = append(names, pass.name)
	}
	return names
}

// Snapshot 导出图状态。
func (g *RenderGraph) Snapshot() GraphSnapshot {
	g.mu.Lock()
	defer g.mu.Unlock()

	passes := make([]PassSpec, 0, len(g.passes))
	for _, pass := range g.passes {
		passes = append(passes, PassSpec{
			Name:   pass.name,
			Reads:  cloneStrings(pass.reads),
			Writes: cloneStrings(pass.writes),
		})
	}

	versions := make(map[string]int, len(g.versions))
	for resource, version := range g.versions {
		versions[resource] = version
	}

	return GraphSnapshot{
		Passes:   passes,
		Versions: versions,
		Order:    cloneStrings(g.publishedOrder),
	}
}

// Restore 用快照整份替换图状态。
func (g *RenderGraph) Restore(s GraphSnapshot) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(s.Passes) > g.limits.MaxPasses {
		return ErrBadSnapshot
	}

	index := make(map[string]int, len(s.Passes))
	passes := make([]*passRecord, 0, len(s.Passes))
	for i, spec := range s.Passes {
		if spec.Name == "" {
			return ErrBadSnapshot
		}
		if _, ok := index[spec.Name]; ok {
			return ErrBadSnapshot
		}
		if len(spec.Reads)+len(spec.Writes) > g.limits.MaxRefsPerPass {
			return ErrBadSnapshot
		}
		for _, resource := range spec.Reads {
			if resource == "" {
				return ErrBadSnapshot
			}
		}
		for _, resource := range spec.Writes {
			if resource == "" {
				return ErrBadSnapshot
			}
		}

		index[spec.Name] = i
		passes = append(passes, &passRecord{
			name:   spec.Name,
			reads:  cloneStrings(spec.Reads),
			writes: cloneStrings(spec.Writes),
		})
	}

	versions := make(map[string]int, len(s.Versions))
	for resource, version := range s.Versions {
		if resource == "" || version < 0 {
			return ErrBadSnapshot
		}
		versions[resource] = version
	}
	if versionTotal(versions) > int64(g.limits.MaxVersions) {
		return ErrBadSnapshot
	}
	for _, pass := range passes {
		for _, resource := range pass.reads {
			if _, ok := versions[resource]; !ok {
				versions[resource] = 0
			}
		}
		for _, resource := range pass.writes {
			if _, ok := versions[resource]; !ok {
				versions[resource] = 0
			}
		}
	}

	seenOrder := make(map[string]struct{}, len(s.Order))
	for _, name := range s.Order {
		if _, ok := index[name]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := seenOrder[name]; ok {
			return ErrBadSnapshot
		}
		seenOrder[name] = struct{}{}
	}

	result := computeTopology(passes)

	g.passes = passes
	g.index = index
	g.versions = versions
	g.publishedOrder = cloneStrings(s.Order)
	g.publishedDeps = cloneDeps(result.deps)
	g.hasPublished = true
	g.fallback = false
	g.restoredOrder = len(s.Order) != 0

	return nil
}

func (g *RenderGraph) rebuildIndex() {
	g.index = make(map[string]int, len(g.passes))
	for i, pass := range g.passes {
		g.index[pass.name] = i
	}
}

func (g *RenderGraph) publish(result topologyResult) {
	g.publishedOrder = cloneStrings(result.order)
	g.publishedDeps = cloneDeps(result.deps)
	g.hasPublished = true
	g.fallback = false
	g.restoredOrder = false
}

func computeTopology(passes []*passRecord) topologyResult {
	n := len(passes)
	depSets := make([]map[int]struct{}, n)
	for i := range depSets {
		depSets[i] = make(map[int]struct{})
	}
	addDep := func(pass, dep int) {
		if pass != dep {
			depSets[pass][dep] = struct{}{}
		}
	}

	lastWriter := make(map[string]int)
	for i, pass := range passes {
		for _, resource := range uniqueStrings(pass.writes) {
			if writer, ok := lastWriter[resource]; ok {
				addDep(i, writer)
			}
		}
		for _, resource := range uniqueStrings(pass.writes) {
			lastWriter[resource] = i
		}
	}

	for i, pass := range passes {
		for _, resource := range uniqueStrings(pass.reads) {
			if writer, ok := lastWriter[resource]; ok {
				addDep(i, writer)
			}
		}
	}

	deps := make(map[string][]string, n)
	for i, pass := range passes {
		names := make([]string, 0, len(depSets[i]))
		for dep := range depSets[i] {
			names = append(names, passes[dep].name)
		}
		sort.Strings(names)
		deps[pass.name] = names
	}

	cycle := findCycleMembers(depSets, passes)
	if len(cycle) != 0 {
		sort.Strings(cycle)
		cycleSet := make(map[string]struct{}, len(cycle))
		for _, name := range cycle {
			cycleSet[name] = struct{}{}
		}
		vertices := make([]PassVertex, 0, len(cycle))
		for _, pass := range passes {
			if _, ok := cycleSet[pass.name]; !ok {
				continue
			}
			vertices = append(vertices, PassVertex{
				Name:   pass.name,
				Reads:  cloneStrings(pass.reads),
				Writes: cloneStrings(pass.writes),
				Deps:   cloneStrings(deps[pass.name]),
				Depth:  0,
			})
		}
		sort.Slice(vertices, func(i, j int) bool {
			return vertices[i].Name < vertices[j].Name
		})
		return topologyResult{
			vertices: vertices,
			deps:     deps,
			cycle:    cycle,
		}
	}

	indegree := make([]int, n)
	dependents := make([][]int, n)
	for pass := 0; pass < n; pass++ {
		indegree[pass] = len(depSets[pass])
		for dep := range depSets[pass] {
			dependents[dep] = append(dependents[dep], pass)
		}
	}

	depth := make([]int, n)
	queue := make([]int, 0, n)
	for i, degree := range indegree {
		if degree == 0 {
			queue = append(queue, i)
		}
	}
	for head := 0; head < len(queue); head++ {
		pass := queue[head]
		for _, next := range dependents[pass] {
			if depth[next] < depth[pass]+1 {
				depth[next] = depth[pass] + 1
			}
			indegree[next]--
			if indegree[next] == 0 {
				queue = append(queue, next)
			}
		}
	}

	vertices := make([]PassVertex, 0, n)
	for i, pass := range passes {
		vertices = append(vertices, PassVertex{
			Name:   pass.name,
			Reads:  cloneStrings(pass.reads),
			Writes: cloneStrings(pass.writes),
			Deps:   cloneStrings(deps[pass.name]),
			Depth:  depth[i],
		})
	}

	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		left, right := order[i], order[j]
		if depth[left] != depth[right] {
			return depth[left] < depth[right]
		}
		return passes[left].name < passes[right].name
	})
	orderNames := make([]string, 0, n)
	for _, i := range order {
		orderNames = append(orderNames, passes[i].name)
	}

	return topologyResult{
		vertices: vertices,
		deps:     deps,
		order:    orderNames,
	}
}

func findCycleMembers(depSets []map[int]struct{}, passes []*passRecord) []string {
	n := len(passes)
	index := make([]int, n)
	lowlink := make([]int, n)
	onStack := make([]bool, n)
	for i := range index {
		index[i] = -1
	}

	var stack []int
	nextIndex := 0
	cycle := make(map[string]struct{})

	var visit func(int)
	visit = func(v int) {
		index[v] = nextIndex
		lowlink[v] = nextIndex
		nextIndex++
		stack = append(stack, v)
		onStack[v] = true

		for dep := range depSets[v] {
			if index[dep] == -1 {
				visit(dep)
				if lowlink[dep] < lowlink[v] {
					lowlink[v] = lowlink[dep]
				}
			} else if onStack[dep] && index[dep] < lowlink[v] {
				lowlink[v] = index[dep]
			}
		}

		if lowlink[v] != index[v] {
			return
		}

		component := make([]int, 0)
		for {
			last := len(stack) - 1
			member := stack[last]
			stack = stack[:last]
			onStack[member] = false
			component = append(component, member)
			if member == v {
				break
			}
		}

		if len(component) > 1 {
			for _, member := range component {
				cycle[passes[member].name] = struct{}{}
			}
			return
		}
		if len(component) == 1 {
			if _, selfLoop := depSets[component[0]][component[0]]; selfLoop {
				cycle[passes[component[0]].name] = struct{}{}
			}
		}
	}

	for i := 0; i < n; i++ {
		if index[i] == -1 {
			visit(i)
		}
	}

	names := make([]string, 0, len(cycle))
	for name := range cycle {
		names = append(names, name)
	}
	return names
}

func stringRefs(refs []ResourceRef) []string {
	out := make([]string, len(refs))
	for i, ref := range refs {
		out[i] = ref.Name
	}
	return out
}

func uniqueStrings(values []string) []string {
	if len(values) < 2 {
		return values
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func writesSideEffect(resources []string) bool {
	for _, resource := range resources {
		if strings.HasPrefix(resource, "@") {
			return true
		}
	}
	return false
}

func versionTotal(versions map[string]int) int64 {
	var total int64
	for _, version := range versions {
		total += int64(version)
	}
	return total
}

func cloneStrings(values []string) []string {
	out := make([]string, len(values))
	copy(out, values)
	return out
}

func cloneDeps(deps map[string][]string) map[string][]string {
	out := make(map[string][]string, len(deps))
	for name, values := range deps {
		out[name] = cloneStrings(values)
	}
	return out
}

func cloneVertices(vertices []PassVertex) []PassVertex {
	out := make([]PassVertex, len(vertices))
	for i, vertex := range vertices {
		out[i] = PassVertex{
			Name:   vertex.Name,
			Reads:  cloneStrings(vertex.Reads),
			Writes: cloneStrings(vertex.Writes),
			Deps:   cloneStrings(vertex.Deps),
			Depth:  vertex.Depth,
		}
	}
	return out
}

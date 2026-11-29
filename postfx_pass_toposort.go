package task

import (
	"container/heap"
	"errors"
	"sort"
)

// 调用方按错误码判断通道拓扑处理失败的原因。
var (
	ErrDuplicate       = errors.New("duplicate pass")
	ErrUnknownPass     = errors.New("unknown pass")
	ErrCycle           = errors.New("dependency cycle")
	ErrPassLimit       = errors.New("pass limit reached")
	ErrDependencyLimit = errors.New("dependency limit reached")
	ErrSelfDependency  = errors.New("self dependency")
	ErrConflictingEdge = errors.New("conflicting dependency")
	ErrInvalidPass     = errors.New("invalid pass")
)

// PostFxPass 是一个后处理通道及其资源读写声明。
type PostFxPass struct {
	Name    string
	Reads   []string
	Writes  []string
	Enabled bool
}

// SortLimits 是排序器的容量上限。
type SortLimits struct {
	MaxPasses      int
	MaxDepsPerPass int
}

// SortEdge 是一条带方向的通道依赖。
type SortEdge struct {
	Before string
	After  string
	Auto   bool
}

// SortStats 汇总排序器当前的规模信息。
type SortStats struct {
	Passes   int
	Edges    int
	Ordered  int
	Disabled int
}

// SortSnapshot 是排序器的可恢复状态。
type SortSnapshot struct {
	Passes []PostFxPass
	Edges  []SortEdge
}

type edgeKey struct {
	before string
	after  string
}

// Sorter 维护后处理通道的依赖并输出稳定的执行序。
type Sorter struct {
	limits   SortLimits
	passes   []PostFxPass
	index    map[string]int
	edges    map[edgeKey]SortEdge
	edgeList []SortEdge
	cycle    []string
}

// NewSorter 按给定上限创建排序器。
func NewSorter(limits SortLimits) *Sorter {
	return &Sorter{
		limits: limits,
		index:  make(map[string]int),
		edges:  make(map[edgeKey]SortEdge),
	}
}

// Register 登记一个后处理通道并按资源读写补边。
func (s *Sorter) Register(pass PostFxPass) error {
	if pass.Name == "" {
		return ErrInvalidPass
	}
	if _, ok := s.index[pass.Name]; ok {
		return ErrDuplicate
	}
	if s.limits.MaxPasses > 0 && len(s.passes) >= s.limits.MaxPasses {
		return ErrPassLimit
	}

	trial := s.clone()
	registered := clonePass(pass)
	trial.index[registered.Name] = len(trial.passes)
	trial.passes = append(trial.passes, registered)

	for _, edge := range trial.autoEdgesFor(registered) {
		if err := trial.addEdge(edge.Before, edge.After, true); err != nil {
			if errors.Is(err, ErrCycle) {
				s.cycle = cloneStrings(trial.cycle)
			}
			return err
		}
	}

	*s = *trial
	return nil
}

// AddDependency 显式声明 before 必须先于 after 执行。
func (s *Sorter) AddDependency(before, after string) error {
	return s.addEdge(before, after, false)
}

// SetEnabled 打开或关闭一个通道。
func (s *Sorter) SetEnabled(name string, on bool) error {
	idx, ok := s.index[name]
	if !ok {
		return ErrUnknownPass
	}
	s.passes[idx].Enabled = on
	return nil
}

// Order 返回当前有效的稳定执行序。
func (s *Sorter) Order() ([]string, error) {
	enabled := make(map[string]bool, len(s.passes))
	for _, pass := range s.passes {
		enabled[pass.Name] = pass.Enabled
	}

	adj := make(map[string]map[string]bool)
	indegree := make(map[string]int)
	enabledCount := 0
	for _, pass := range s.passes {
		if pass.Enabled {
			enabledCount++
		}
	}

	for _, pass := range s.passes {
		if !pass.Enabled {
			continue
		}
		seen := make(map[string]bool)
		var targets []string
		for _, next := range s.successors(pass.Name) {
			s.collectEnabled(next, enabled, seen, &targets)
		}
		for _, target := range targets {
			if target == pass.Name {
				continue
			}
			if adj[pass.Name] == nil {
				adj[pass.Name] = make(map[string]bool)
			}
			if !adj[pass.Name][target] {
				adj[pass.Name][target] = true
				indegree[target]++
			}
		}
	}

	ready := &indexHeap{names: make([]string, 0, enabledCount), index: s.index}
	heap.Init(ready)
	for _, pass := range s.passes {
		if pass.Enabled && indegree[pass.Name] == 0 {
			heap.Push(ready, pass.Name)
		}
	}

	order := make([]string, 0, enabledCount)
	for ready.Len() > 0 {
		name := heap.Pop(ready).(string)
		order = append(order, name)
		for _, next := range s.sortedNames(adj[name]) {
			indegree[next]--
			if indegree[next] == 0 {
				heap.Push(ready, next)
			}
		}
	}
	if len(order) != enabledCount {
		return nil, ErrCycle
	}
	return order, nil
}

// Passes 按登记顺序返回全部通道名。
func (s *Sorter) Passes() []string {
	names := make([]string, 0, len(s.passes))
	for _, pass := range s.passes {
		names = append(names, pass.Name)
	}
	return names
}

// Dependents 返回直接依赖某个通道的通道名。
func (s *Sorter) Dependents(name string) []string {
	if _, ok := s.index[name]; !ok {
		return []string{}
	}
	return s.successors(name)
}

// Cycle 返回最近一次检出环时环上的通道名。
func (s *Sorter) Cycle() []string {
	return cloneStrings(s.cycle)
}

// Snapshot 导出排序器状态。
func (s *Sorter) Snapshot() SortSnapshot {
	passes := make([]PostFxPass, len(s.passes))
	for i, pass := range s.passes {
		passes[i] = clonePass(pass)
	}
	edges := make([]SortEdge, len(s.edgeList))
	copy(edges, s.edgeList)
	return SortSnapshot{Passes: passes, Edges: edges}
}

// Restore 用快照整份替换排序器状态。
func (s *Sorter) Restore(snap SortSnapshot) error {
	if s.limits.MaxPasses > 0 && len(snap.Passes) > s.limits.MaxPasses {
		return ErrPassLimit
	}

	passes := make([]PostFxPass, len(snap.Passes))
	index := make(map[string]int, len(snap.Passes))
	for i, pass := range snap.Passes {
		if pass.Name == "" {
			return ErrInvalidPass
		}
		if _, ok := index[pass.Name]; ok {
			return ErrDuplicate
		}
		passes[i] = clonePass(pass)
		index[pass.Name] = i
	}

	edges := make(map[edgeKey]SortEdge, len(snap.Edges))
	edgeList := make([]SortEdge, 0, len(snap.Edges))
	outDegree := make(map[string]int, len(passes))
	for _, edge := range snap.Edges {
		if _, ok := index[edge.Before]; !ok {
			return ErrUnknownPass
		}
		if _, ok := index[edge.After]; !ok {
			return ErrUnknownPass
		}
		if edge.Before == edge.After {
			return ErrSelfDependency
		}

		key := edgeKey{before: edge.Before, after: edge.After}
		if _, ok := edges[key]; ok {
			continue
		}
		if _, ok := edges[edgeKey{before: edge.After, after: edge.Before}]; ok {
			return ErrConflictingEdge
		}
		outDegree[edge.Before]++
		if s.limits.MaxDepsPerPass > 0 && outDegree[edge.Before] > s.limits.MaxDepsPerPass {
			return ErrDependencyLimit
		}
		edges[key] = edge
		edgeList = append(edgeList, edge)
	}

	trial := &Sorter{
		limits:   s.limits,
		passes:   passes,
		index:    index,
		edges:    edges,
		edgeList: edgeList,
	}
	if _, ok := trial.findCycle(); ok {
		return ErrCycle
	}

	s.passes = passes
	s.index = index
	s.edges = edges
	s.edgeList = edgeList
	s.cycle = nil
	return nil
}

// Stats 返回排序器的规模统计。
func (s *Sorter) Stats() SortStats {
	stats := SortStats{
		Passes: len(s.passes),
		Edges:  len(s.edges),
	}
	for _, pass := range s.passes {
		if !pass.Enabled {
			stats.Disabled++
		}
	}
	if order, err := s.Order(); err == nil {
		stats.Ordered = len(order)
	}
	return stats
}

// Reset 清空全部通道与依赖。
func (s *Sorter) Reset() {
	s.passes = nil
	s.index = make(map[string]int)
	s.edges = make(map[edgeKey]SortEdge)
	s.edgeList = nil
	s.cycle = nil
}

func (s *Sorter) addEdge(before, after string, auto bool) error {
	if _, ok := s.index[before]; !ok {
		return ErrUnknownPass
	}
	if _, ok := s.index[after]; !ok {
		return ErrUnknownPass
	}
	if before == after {
		return ErrSelfDependency
	}

	key := edgeKey{before: before, after: after}
	if _, ok := s.edges[key]; ok {
		return nil
	}
	if _, ok := s.edges[edgeKey{before: after, after: before}]; ok {
		return ErrConflictingEdge
	}
	if s.limits.MaxDepsPerPass > 0 && s.outDegree(before) >= s.limits.MaxDepsPerPass {
		return ErrDependencyLimit
	}

	s.cycle = nil
	if path, ok := s.findPath(after, before); ok {
		s.cycle = path
		return ErrCycle
	}

	edge := SortEdge{Before: before, After: after, Auto: auto}
	s.edges[key] = edge
	s.edgeList = append(s.edgeList, edge)
	return nil
}

func (s *Sorter) clone() *Sorter {
	clone := &Sorter{
		limits:   s.limits,
		passes:   make([]PostFxPass, len(s.passes)),
		index:    make(map[string]int, len(s.index)),
		edges:    make(map[edgeKey]SortEdge, len(s.edges)),
		edgeList: make([]SortEdge, len(s.edgeList)),
		cycle:    cloneStrings(s.cycle),
	}
	for i, pass := range s.passes {
		clone.passes[i] = clonePass(pass)
	}
	for name, idx := range s.index {
		clone.index[name] = idx
	}
	for key, edge := range s.edges {
		clone.edges[key] = edge
	}
	copy(clone.edgeList, s.edgeList)
	return clone
}

func (s *Sorter) autoEdgesFor(pass PostFxPass) []SortEdge {
	var edges []SortEdge
	for _, other := range s.passes {
		if other.Name == pass.Name {
			continue
		}
		for _, resource := range pass.Writes {
			if contains(other.Reads, resource) {
				edges = append(edges, SortEdge{Before: pass.Name, After: other.Name, Auto: true})
			}
		}
		for _, resource := range pass.Reads {
			if contains(other.Writes, resource) {
				edges = append(edges, SortEdge{Before: other.Name, After: pass.Name, Auto: true})
			}
		}
	}
	return edges
}

func (s *Sorter) outDegree(name string) int {
	count := 0
	for _, pass := range s.passes {
		if _, ok := s.edges[edgeKey{before: name, after: pass.Name}]; ok {
			count++
		}
	}
	return count
}

func (s *Sorter) successors(name string) []string {
	names := make([]string, 0)
	for _, pass := range s.passes {
		if _, ok := s.edges[edgeKey{before: name, after: pass.Name}]; ok {
			names = append(names, pass.Name)
		}
	}
	return names
}

func (s *Sorter) collectEnabled(name string, enabled map[string]bool, seen map[string]bool, out *[]string) {
	if enabled[name] {
		*out = append(*out, name)
		return
	}
	if seen[name] {
		return
	}
	seen[name] = true
	for _, next := range s.successors(name) {
		s.collectEnabled(next, enabled, seen, out)
	}
}

func (s *Sorter) sortedNames(names map[string]bool) []string {
	result := make([]string, 0, len(names))
	for name := range names {
		result = append(result, name)
	}
	sort.Slice(result, func(i, j int) bool {
		return s.index[result[i]] < s.index[result[j]]
	})
	return result
}

func (s *Sorter) findPath(from, to string) ([]string, bool) {
	visited := make(map[string]bool)
	var walk func(string) ([]string, bool)
	walk = func(name string) ([]string, bool) {
		if name == to {
			return []string{name}, true
		}
		if visited[name] {
			return nil, false
		}
		visited[name] = true
		for _, next := range s.successors(name) {
			if path, ok := walk(next); ok {
				return append([]string{name}, path...), true
			}
		}
		return nil, false
	}
	return walk(from)
}

func (s *Sorter) findCycle() ([]string, bool) {
	state := make(map[string]int, len(s.passes))
	stack := make([]string, 0, len(s.passes))
	stackIndex := make(map[string]int, len(s.passes))

	var walk func(string) ([]string, bool)
	walk = func(name string) ([]string, bool) {
		state[name] = 1
		stackIndex[name] = len(stack)
		stack = append(stack, name)

		for _, next := range s.successors(name) {
			switch state[next] {
			case 1:
				start := stackIndex[next]
				return cloneStrings(stack[start:]), true
			case 0:
				if cycle, ok := walk(next); ok {
					return cycle, true
				}
			}
		}

		stack = stack[:len(stack)-1]
		delete(stackIndex, name)
		state[name] = 2
		return nil, false
	}

	for _, pass := range s.passes {
		if state[pass.Name] == 0 {
			if cycle, ok := walk(pass.Name); ok {
				return cycle, true
			}
		}
	}
	return nil, false
}

func clonePass(pass PostFxPass) PostFxPass {
	pass.Reads = cloneStrings(pass.Reads)
	pass.Writes = cloneStrings(pass.Writes)
	return pass
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	clone := make([]string, len(values))
	copy(clone, values)
	return clone
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

type indexHeap struct {
	names []string
	index map[string]int
}

func (h indexHeap) Len() int {
	return len(h.names)
}

func (h indexHeap) Less(i, j int) bool {
	return h.index[h.names[i]] < h.index[h.names[j]]
}

func (h indexHeap) Swap(i, j int) {
	h.names[i], h.names[j] = h.names[j], h.names[i]
}

func (h *indexHeap) Push(value any) {
	h.names = append(h.names, value.(string))
}

func (h *indexHeap) Pop() any {
	old := h.names
	last := len(old) - 1
	value := old[last]
	h.names = old[:last]
	return value
}

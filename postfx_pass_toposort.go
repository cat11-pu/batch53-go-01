package task

import "errors"

// 调用方按错误码判断通道拓扑处理失败的原因。
var (
	errNotImplemented = errors.New("not implemented")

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

// Sorter 维护后处理通道的依赖并输出稳定的执行序。
type Sorter struct {
	limits SortLimits
}

// NewSorter 按给定上限创建排序器。
func NewSorter(limits SortLimits) *Sorter {
	return &Sorter{limits: limits}
}

// Register 登记一个后处理通道并按资源读写补边。
func (s *Sorter) Register(pass PostFxPass) error {
	return errNotImplemented
}

// AddDependency 显式声明 before 必须先于 after 执行。
func (s *Sorter) AddDependency(before, after string) error {
	return errNotImplemented
}

// SetEnabled 打开或关闭一个通道。
func (s *Sorter) SetEnabled(name string, on bool) error {
	return errNotImplemented
}

// Order 返回当前有效的稳定执行序。
func (s *Sorter) Order() ([]string, error) {
	return nil, errNotImplemented
}

// Passes 按登记顺序返回全部通道名。
func (s *Sorter) Passes() []string {
	return nil
}

// Dependents 返回直接依赖某个通道的通道名。
func (s *Sorter) Dependents(name string) []string {
	return nil
}

// Cycle 返回最近一次检出环时环上的通道名。
func (s *Sorter) Cycle() []string {
	return nil
}

// Snapshot 导出排序器状态。
func (s *Sorter) Snapshot() SortSnapshot {
	return SortSnapshot{}
}

// Restore 用快照整份替换排序器状态。
func (s *Sorter) Restore(snap SortSnapshot) error {
	return errNotImplemented
}

// Stats 返回排序器的规模统计。
func (s *Sorter) Stats() SortStats {
	return SortStats{}
}

// Reset 清空全部通道与依赖。
func (s *Sorter) Reset() {}

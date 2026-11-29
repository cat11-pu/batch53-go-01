package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// TetraInterpolator 在探针网格上做四面体插值。
type TetraInterpolator struct {
	mu     sync.Mutex
	grid   ProbeGrid
	limits ProbeLimits
}

// NewInterpolator 建立插值器。
func NewInterpolator(grid ProbeGrid, limits ProbeLimits) *TetraInterpolator {
	return &TetraInterpolator{grid: grid, limits: limits}
}

// AddProbe 登记一个探针。
func (p *TetraInterpolator) AddProbe(id uint32, pos Vec3, sh [9]float32) error {
	return errNotImplemented
}

// UpdateProbe 更新一个探针的球谐系数。
func (p *TetraInterpolator) UpdateProbe(id uint32, sh [9]float32) error {
	return errNotImplemented
}

// Probe 查询探针的位置与系数。
func (p *TetraInterpolator) Probe(id uint32) (Vec3, [9]float32, bool) {
	return Vec3{}, [9]float32{}, false
}

// Locate 定位采样点所属的四面体单元。
func (p *TetraInterpolator) Locate(pos Vec3) (ProbeCell, error) {
	return ProbeCell{}, errNotImplemented
}

// Weights 计算采样点相对单元的四个重心权重。
func (p *TetraInterpolator) Weights(cell ProbeCell, pos Vec3) ([4]float32, error) {
	return [4]float32{}, errNotImplemented
}

// Sample 对采样点做球谐插值。
func (p *TetraInterpolator) Sample(pos Vec3) ([9]float32, error) {
	return [9]float32{}, errNotImplemented
}

// Invalidate 让包含指定探针的缓存单元失效。
func (p *TetraInterpolator) Invalidate(id uint32) int {
	return 0
}

// Cells 返回当前缓存的单元数。
func (p *TetraInterpolator) Cells() int {
	return 0
}

// Stats 返回插值器计数。
func (p *TetraInterpolator) Stats() ProbeStats {
	return ProbeStats{}
}

// Snapshot 导出探针与单元缓存。
func (p *TetraInterpolator) Snapshot() ProbeSnapshot {
	return ProbeSnapshot{}
}

// Restore 用快照整份替换插值器状态。
func (p *TetraInterpolator) Restore(s ProbeSnapshot) error {
	return errNotImplemented
}

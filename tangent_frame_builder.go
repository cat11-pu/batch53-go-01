package task

import "errors"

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
}

// NewBuilder 按给定上限创建构建器。
func NewBuilder(limits BuildLimits) *Builder {
	return &Builder{limits: limits}
}

// AddMesh 登记一个带 UV 的网格。
func (b *Builder) AddMesh(meshID uint32, pos []Vec3, uv []Vec2, idx []uint32) error {
	return errNotImplemented
}

// Build 为指定网格生成逐顶点切线空间。
func (b *Builder) Build(meshID uint32) ([]TangentFrame, error) {
	return nil, errNotImplemented
}

// BuildAll 构建全部已登记网格，结果以 meshID 为键。
func (b *Builder) BuildAll() (map[uint32][]TangentFrame, error) {
	return nil, errNotImplemented
}

// Frame 取出某个顶点已经构建好的切线空间。
func (b *Builder) Frame(meshID uint32, vertex uint32) (TangentFrame, bool) {
	return TangentFrame{}, false
}

// Remap 返回接缝顶点复制之后的索引数组。
func (b *Builder) Remap(meshID uint32) ([]uint32, error) {
	return nil, errNotImplemented
}

// VertexCount 返回网格在接缝复制之后的顶点数。
func (b *Builder) VertexCount(meshID uint32) (int, error) {
	return 0, errNotImplemented
}

// DegenerateCount 返回构建时跳过的退化三角形数量。
func (b *Builder) DegenerateCount(meshID uint32) (int, error) {
	return 0, errNotImplemented
}

// Invalidate 丢弃某个网格的构建结果，保留登记数据。
func (b *Builder) Invalidate(meshID uint32) error {
	return errNotImplemented
}

// Snapshot 导出构建器状态。
func (b *Builder) Snapshot() BuildSnapshot {
	return BuildSnapshot{}
}

// Restore 用快照整份替换构建器状态。
func (b *Builder) Restore(snap BuildSnapshot) error {
	return errNotImplemented
}

// Stats 返回构建器的规模统计。
func (b *Builder) Stats() BuildStats {
	return BuildStats{}
}

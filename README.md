# 光照探针四面体插值（图形渲染）

关卡切到室内场景之后，光照组连着收到三张故障单：墙角附近每次转身亮度都会轻微跳一下，回放里同一个采样点被算成两个不同单元；把一排探针的球谐系数整体调亮后，紧邻的那几个单元还在返回旧值，只有整条链路重新加载才恢复；探针数量涨上去以后单元缓存没有边界，内存曲线一路爬升，最后触发告警。三张单子都指向同一份插值代码：模块路径 `gsb/batch53-go-game-b-16`，文件名 `probe_tetra_interpolator.go`，包名 `task`，核心类型 `ProbeCell`，插值器是 `TetraInterpolator`。探针登记、单元定位、权重计算、缓存失效与状态导出都在这里收口。

调用方按下面的签名使用：`NewInterpolator(grid ProbeGrid, limits ProbeLimits) *TetraInterpolator`、`AddProbe(id uint32, pos Vec3, sh [9]float32) error`、`UpdateProbe(id uint32, sh [9]float32) error`、`Probe(id uint32) (Vec3, [9]float32, bool)`、`Locate(pos Vec3) (ProbeCell, error)`、`Weights(cell ProbeCell, pos Vec3) ([4]float32, error)`、`Sample(pos Vec3) ([9]float32, error)`、`Invalidate(id uint32) int`、`Cells() int`、`Stats() ProbeStats`、`Snapshot() ProbeSnapshot`、`Restore(s ProbeSnapshot) error`。

```go
type Vec3 struct {
	X float32
	Y float32
	Z float32
}
type ProbeGrid struct {
	Origin  Vec3
	Spacing float32
	Cells   [3]int
}
type ProbeLimits struct {
	MaxProbes int
	MaxCells  int
}
type ProbeCell struct {
	IDs   [4]uint32
	Index int
}
type ProbeRecord struct {
	ID  uint32
	Pos Vec3
	SH  [9]float32
}
type ProbeStats struct {
	Probes    int
	Cells     int
	Samples   int
	Fallbacks int
}
type ProbeSnapshot struct {
	Probes []ProbeRecord
	Cells  []ProbeCell
}
```

需要落实的行为：

1) `AddProbe` 的 `id` 为零、位置分量出现 NaN 或 Inf 返回 `ErrInvalidProbe`；重复 `id` 返回 `ErrDuplicateProbe`；位置按网格吸附到最近格点，吸附结果落在每轴格子数之外返回 `ErrOffGrid`；探针总数超过 `MaxProbes` 返回 `ErrProbeLimit`。
2) 网格由原点、间距与每轴格子数确定；采样点落在格子覆盖范围之外返回 `ErrOutOfGrid`，被拒绝的采样不得进入单元缓存。
3) `Locate` 用采样点所在格子的八个角探针，按沿对角线 000 到 111 的标准分解拆成六个四面体，返回包含该点的单元与四面体序号（0 到 5），`IDs` 按顶点顺序给出四个互不相同的探针号；该格子有任何角探针缺失时返回 `ErrIncompleteCell`。
4) 采样点恰好落在两个相邻四面体的公共面上时，归入序号更小的那个单元，同一点重复查询必须给出完全相同的单元。
5) `Weights` 返回四个重心权重，总和为 1（浮点误差不超过 1e-4），任一权重不为负；采样点落在单元之外返回 `ErrOutsideCell`。
6) 四面体退化（四个顶点共面或重合，体积近似为零）时回退到最近的探针，该探针权重为 1、其余为 0，并返回 nil 错误；距离相同取探针号最小的一个。
7) `Sample` 用四个权重对九阶球谐系数做加权求和；采样点不在任何单元内时回退到最近探针的系数，回退计数加一。
8) `UpdateProbe` 只改系数不改位置，未知探针返回 `ErrUnknownProbe`；更新后所有包含该探针的缓存单元立即失效，缓存单元以四个探针的版本号组成指纹，任一探针版本变化即视为未命中并重算，相邻单元不得继续返回旧系数。
9) 单元缓存条目数受 `MaxCells` 约束，超限按最近最少使用淘汰；`Invalidate` 显式让包含指定探针的单元失效并返回失效条数，重复失效同一批单元计数为 0。
10) 并发 `UpdateProbe` 与 `Sample` 必须让读者看到完整的旧系数或完整的新系数，不得读到只写了一半的数组。
11) `Snapshot` 导出探针表与单元缓存，`Restore` 整份替换；快照里探针号为零、探针号重复、位置不在网格上或单元引用了不存在的探针时返回 `ErrBadSnapshot` 且现有状态一点不动；恢复后同一采样点的插值结果与恢复前逐字段一致。

硬约束：并发与原子性上，系数更新与采样读取必须使用原子版本号判定可见性，缓存命中判断与重算不能交错出半份数据；容量上探针总数与缓存条目数两处上限都要严格守住；幂等与顺序上重复失效、重复恢复同一份快照都不能产生第二条记录；快照与重启要求整份生效。

验收要求：`go test ./...` 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发更新与快照恢复自行验证；只做本地实现。

## 运行方式

模块路径 `gsb/batch53-go-game-b-16`，包名 `task`，实现在 `probe_tetra_interpolator.go`，测试位于 `tests/` 目录。在模块目录执行：

```
go test ./... -count=1
```

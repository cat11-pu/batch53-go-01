# 渲染图依赖拓扑（图形渲染）

一次大版本合并之后，渲染图重排工具连着报出三类问题：同一个通道名被登记两次，最后一次静默覆盖了前一次的读写声明，画面上阴影整帧不更新；某个中转通道只往一张中间纹理里写，下游没有任何读者，它却照常占掉一个通道的执行时间；把两条互相依赖的通道一起加进图里时，排序结果看上去合法，实际提交后帧卡在同步点上不动。工具侧最后把问题都归到同一份拓扑代码：模块路径 `gsb/batch53-go-game-b-13`，文件名 `render_graph_topology.go`，包名 `task`，顶点结构 `PassVertex`，图对象是 `RenderGraph`。建边、裁剪、拓扑序、版本号和状态导出都在这里收口。

调用方按下面的签名使用：`NewGraph(limits GraphLimits) *RenderGraph`、`AddPass(name string, reads, writes []ResourceRef) error`、`RemovePass(name string) error`、`Build() ([]PassVertex, error)`、`Cull() ([]string, error)`、`TopoOrder() ([]string, error)`、`Depends(name string) ([]string, error)`、`Version(resource string) (int, error)`、`Passes() []string`、`Snapshot() GraphSnapshot`、`Restore(s GraphSnapshot) error`。

```go
type ResourceRef struct {
	Name string
}
type GraphLimits struct {
	MaxPasses      int
	MaxRefsPerPass int
	MaxVersions    int
}
type PassVertex struct {
	Name   string
	Reads  []string
	Writes []string
	Deps   []string
	Depth  int
}
type PassSpec struct {
	Name   string
	Reads  []string
	Writes []string
}
type GraphSnapshot struct {
	Passes   []PassSpec
	Versions map[string]int
	Order    []string
}
```

需要落实的行为：

1) `AddPass` 的通道名为空返回 `ErrInvalidPass`，同名重复登记返回 `ErrDuplicate`，读写引用里的资源名为空返回 `ErrInvalidResource`，reads 与 writes 合计超过 `MaxRefsPerPass` 返回 `ErrTooManyRefs`，通道总数超过 `MaxPasses` 返回 `ErrPassLimit`；被拒绝的登记不得留下通道、边或版本。
2) 读边连到该资源在登记顺序里的最后一个写者；该资源没有任何写者时按外部输入处理，不建边，`Version` 返回 0。
3) 写边连到同一资源的上一个写者，多个写者按登记顺序串行化；同一资源每被写一次版本号加一，资源版本合计超过 `MaxVersions` 时拒绝本次登记并返回 `ErrVersionLimit`。
4) 同一通道既读又写同一资源时，只按写侧推进版本，不得为这个资源建自环，也不得因此判出环。
5) `Build` 返回全部顶点，`Deps` 是直接前驱并按名字升序，`Depth` 是最长前驱链长度（无前驱为 0），`Reads`、`Writes` 与登记内容一致；`Build` 本身不改变已登记的声明。
6) 检出环时返回参与环的通道并以 `ErrCycle` 结束；这次失败不得覆盖上一次成功发布的拓扑，`TopoOrder` 与 `Depends` 继续返回旧结果。
7) `TopoOrder` 给出确定性顺序，同层通道按名字升序；当前声明有环时返回 `ErrCycle`，不得给出部分顺序。
8) `Cull` 摘除“写出的资源没有任何读者且不写外部副作用资源”的通道，反复执行直到不动点，返回按名字升序的被裁剪通道名；资源名以 `@` 开头表示外部副作用目标（如 `@present`），写这类资源的通道一律保留；对同一份图再次调用返回空切片。
9) 裁剪不得回退被裁通道写出的资源版本号，之后同名资源继续从当前版本递增；`Passes` 按登记顺序返回剩余通道名。
10) `Depends` 对未知通道返回 `ErrUnknownPass`；`RemovePass` 删除通道后指向它的边一并消失，未知通道返回 `ErrUnknownPass`，重复删除同一通道也按未知处理。
11) `Snapshot` 导出通道声明、资源版本与已发布顺序，`Restore` 整份替换；版本号为负、通道重名、声明里的资源名为空或顺序里出现未知通道时返回 `ErrBadSnapshot`，现有状态一点不动；恢复后 `Version`、`Passes`、`TopoOrder` 必须与导出时一致。

硬约束：并发与原子性上，并发调用 `AddPass` 与 `Build` 不得看到半登记的通道，失败的登记不能留下半条边；容量上通道数、单通道引用数与资源版本合计三处上限都要严格守住；幂等与顺序上 `Cull`、`RemovePass` 重复调用不得产生第二条记录，拓扑序在相同声明下必须逐项一致；快照与重启要求整份生效，不允许半份状态可见。

验收要求：`go test ./...` 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发登记与快照恢复自行验证；只做本地实现。

## 运行方式

模块路径 `gsb/batch53-go-game-b-13`，包名 `task`，实现在 `render_graph_topology.go`，测试位于 `tests/` 目录。在模块目录执行：

```
go test ./... -count=1
```

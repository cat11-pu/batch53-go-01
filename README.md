# 帧图屏障规划（图形渲染）

帧图管线换到新版本后，性能分析连着报三笔账：相邻两个通道对同一张纹理分别做读和写，本来一条状态过渡就够，现在各自下发一条，每帧屏障数量翻了三倍；有些通道声明的起止状态完全一样，空屏障也照发，把提交预算吃掉；最严重的一次是跨队列的拷贝被合并进了图形队列的序列，屏幕上出现整片花屏。三份记录最后都落到同一份屏障规划代码：模块路径 `gsb/batch53-go-game-b-14`，文件名 `barrier_plan_builder.go`，包名 `task`，核心类型 `BarrierOp`，规划器是 `BarrierPlanBuilder`。声明收集、归并、跨队列拆分、预算与状态导出都在这里收口。

调用方按下面的签名使用：`NewBuilder(limits BarrierLimits) *BarrierPlanBuilder`、`Declare(pass string, before, after ResourceState) error`、`Insert(pass string, op BarrierOp) error`、`Plan(order []string) ([]BarrierOp, error)`、`Merge(ops []BarrierOp) ([]BarrierOp, error)`、`Clear(pass string) error`、`Passes() []string`、`LastPlan() []BarrierOp`、`Stats() BarrierStats`、`Snapshot() BarrierSnapshot`、`Restore(s BarrierSnapshot) error`。

```go
type StateKind int // StateUndefined / StateVertexRead / StatePixelWrite / StateComputeRead / StateCopySource
type QueueKind int // QueueGraphics / QueueCompute / QueueCopy
type ResourceState struct {
	Resource string
	State    StateKind
	Queue    QueueKind
}
type BarrierOp struct {
	Pass string
	From ResourceState
	To   ResourceState
}
type BarrierLimits struct {
	MaxBarriers int
	MaxPasses   int
}
type BarrierStats struct {
	Passes   int
	Declared int
	Barriers int
	Merged   int
	Budget   int
}
type PassDecl struct {
	Pass string
	Ops  []BarrierOp
}
type BarrierSnapshot struct {
	Passes []PassDecl
}
```

需要落实的行为：

1) `Declare` 的通道名为空返回 `ErrInvalidPass`；起止资源名不同或任一为空返回 `ErrInvalidDecl`；同一通道同一资源的重复声明按最后一次生效，保持幂等，不得留下第二条记录；被拒绝的声明一点痕迹都不留。
2) 起止状态完全一致（资源、状态、队列三者都相同）的声明按空屏障处理，不进结果，也不占屏障预算。
3) `Plan` 的入参顺序必须恰好覆盖全部已声明通道各一次：缺通道返回 `ErrOrderMismatch`，重复通道返回 `ErrDuplicateOrder`，出现未登记通道返回 `ErrUnknownPass`；失败时不得覆盖上一次成功的结果。
4) `Plan` 按入参顺序展开每个通道的屏障，同一通道内按声明先后输出，`Insert` 追加的屏障排在该通道声明之后。
5) 合并规则：相邻两条屏障资源相同、所在队列相同、且前一条的到达状态与后一条的起始状态完全一致时合并为一条，起点取第一条、终点取最后一条，合并结果挂在最后一条所属的通道上。
6) 起点与终点不在同一队列的屏障是显式拆分点，自身不参与合并，也不允许被相邻屏障吞并。
7) 归并不改变任何通道的可见性顺序：结果序列里每条资源的状态迁移先后关系必须与归并前一致。
8) `MaxBarriers` 是合并后屏障数量的硬上限，超出返回 `ErrBarrierBudget` 且本次不生效；`order` 长度超过 `MaxPasses` 同样返回 `ErrBarrierBudget`。
9) `Merge` 对任意屏障序列套用同一套归并与拆分判定，空输入返回空切片而不是 nil；不合法输入（资源名为空、起止资源不一致）返回 `ErrInvalidDecl`。
10) `Insert` 在指定通道追加显式屏障，通道未登记返回 `ErrUnknownPass`，追加后的总量仍受预算约束；`Clear` 清空通道声明，未知通道返回 `ErrUnknownPass`。
11) `Snapshot` 导出全部通道声明，`Restore` 整份替换；资源名为空、同一通道重复出现或某条屏障起止资源不一致时返回 `ErrBadSnapshot` 且现有状态不变；恢复后对同一入参顺序执行 `Plan`，结果必须逐字段相同。

硬约束：并发与原子性上，并发 `Declare` 与 `Plan` 不得看到半登记的屏障，失败的规划不能改动已完成的结果；容量上屏障总数与单次规划的通道数两处上限都要严格守住；幂等与顺序上重复声明、重复 `Clear` 都不得产生第二条记录，归并顺序必须稳定；快照与重启要求整份生效，恢复后的规划结果逐字段一致。

验收要求：`go test ./...` 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发声明与快照恢复自行验证；只做本地实现。

## 运行方式

模块路径 `gsb/batch53-go-game-b-14`，包名 `task`，实现在 `barrier_plan_builder.go`，测试位于 `tests/` 目录。在模块目录执行：

```
go test ./... -count=1
```

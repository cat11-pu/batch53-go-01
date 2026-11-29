# 后处理通道的依赖建边、环回退与开关后的稳定重排

## 题面

业务故障单：某动作游戏更新版本后，后处理链路在开镜瞬间整屏泛白：泛光通道还没写完，色调映射就把半成品读走；美术把一个已经停用的描边通道留在渲染管线中间，它上游的锐化和下游的颗粒一起失效；策划在设置里反复开关画质选项，执行顺序有时能恢复有时不能，非要重启关卡才彻底正常；日志里那条被拒绝的依赖边在下一轮开关后又冒出来，执行序每帧都可能漂移。工具组要求把 gsb/batch53-go-game-b-10 的 postfx_pass_toposort.go 里的 Sorter 与 PostFxPass 补齐，调用方按下面的签名使用：NewSorter(limits SortLimits) *Sorter、Register(pass PostFxPass) error、AddDependency(before, after string) error、SetEnabled(name string, on bool) error、Order() ([]string, error)、Passes() []string、Dependents(name string) []string、Cycle() []string、Snapshot() SortSnapshot、Restore(snap SortSnapshot) error、Stats() SortStats、Reset()。

需要落实的行为：
1) Register 要求通道名非空，空名返回 ErrInvalidPass；同名重复登记返回 ErrDuplicate；通道总数超过 MaxPasses 返回 ErrPassLimit。
2) 登记时按资源读写自动补边：某个通道写出的资源被另一个通道读取时，写者排在读者之前；同一对通道只保留一条边。
3) AddDependency 校验两端都已登记，未知通道返回 ErrUnknownPass；自己依赖自己返回 ErrSelfDependency。
4) 反向边已经存在时再添加相反方向返回 ErrConflictingEdge，被拒绝的边不得写入；单个通道的依赖数超过 MaxDepsPerPass 返回 ErrDependencyLimit。
5) Order 输出稳定执行序：入度相同的通道按登记先后排列，显式依赖与自动边必须同时满足。
6) 检出环时 AddDependency 返回 ErrCycle 且不写入该边，Cycle 给出环上的通道名，Order 仍然返回上一次有效的顺序。
7) SetEnabled 关闭的通道不出现在 Order 里，其余通道的相对顺序保持不变；Stats 的 Disabled 计入关闭数量。
8) 被关闭的通道夹在两个通道中间时，它的上游与下游直接连成一条边，执行序里不能留下断点。
9) Snapshot 导出通道与依赖，Restore 整份替换；恢复后 Order、Stats 与快照时一致，快照引用了未知通道返回 ErrUnknownPass。
10) Passes 按登记顺序返回全部通道名，Dependents 只返回直接后继，同样按登记顺序排列。
11) 环被拒绝之后再次启用同一个通道，之前残留的边不得影响新的执行序。
12) Stats 的 Passes、Edges、Ordered 分别反映登记通道数、依赖边数与当前执行序长度。

硬约束：顺序上，同一入度的通道无论开关多少次都要保持登记先后，被拒绝的边不得部分生效；容量上，通道总数与单通道依赖数两个上限在增量登记时都要守住；快照恢复必须整份生效，恢复失败不得留下半份拓扑。

验收要求：go test ./... 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；增量重排与快照恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-b-10`
- 实现文件：`postfx_pass_toposort.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`PostFxPass`

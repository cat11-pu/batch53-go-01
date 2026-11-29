# 背包堆叠上限的合并拆分、溢出槽位与部分成功的整单回滚

## 题面

周三凌晨的例行维护之后，运营群同时爆出三件事：玩家把五十组药水一次性拖进背包，界面显示入库成功，重连后只剩三十组，多出来的部分凭空消失；另一个玩家买了两组同款强化石，背包里却分成两堆，点整理按钮毫无反应；最麻烦的是昨晚一次批量补发，十件道具只落进去七件，运维想按补发单撤销，翻遍日志也找不到可用的凭据。值班同学对了一遍日志，确认问题不在客户端，而在物品入库这一段：堆叠合并、槽位分配、溢出缓冲和整单撤销各写各的，谁也没保证顺序和原子性。

需要处理的是模块 gsb/batch53-go-game-a-06 下的 bag_stack_limiter.go，包名 task，核心类型 StackBag，配套的 StackPlan 记录一张入库单的可回滚信息。对外的契约已经定下来，签名不得改动：

```go
func NewStackBag(cfg BagConfig) *StackBag
func (b *StackBag) Add(item ItemID, count int64) (AddResult, error)
func (b *StackBag) Remove(item ItemID, count int64) (int64, error)
func (b *StackBag) Merge(item ItemID) int
func (b *StackBag) Overflow() []OverflowEntry
func (b *StackBag) Commit(token TokenID) error
func (b *StackBag) Rollback(token TokenID) error
func (b *StackBag) Slots(item ItemID) []int64
func (b *StackBag) SetQualityCap(q Quality, cap int64) error
func (b *StackBag) SetBound(item ItemID, bound bool) error
func (b *StackBag) Snapshot() Snapshot
func (b *StackBag) Replay(entries []LogEntry) error
func (b *StackBag) PurgeOverflow(now int64) int
func (b *StackBag) Log() []LogEntry
```

需要落地的行为与边界共十二条：

一、数量小于等于零的入库直接拒绝，返回 ErrInvalidCount，背包状态不得发生任何变化。
二、入库先按堆序号从小到大填未满的堆，堆填满后才占用编号最小的空闲槽位开新堆，新堆的批次序号单调递增。
三、堆叠上限按三级取值：Items 里的显式 Cap 优先，其次 QualityCaps 按品质覆盖，最后落到 DefaultCap。
四、槽位全部占满后余量进入溢出缓冲，每条记录带单调序号与到期时间，到期时间取入库时刻加 OverflowTTL。
五、溢出缓冲条目数达到 OverflowSize 时整单拒绝并返回 ErrOverflowFull，此前已填的槽位不得留下任何部分结果。
六、单次数量超过全部槽位容量之和时，按堆序填满所有槽位，剩余数量整笔记入溢出缓冲，截断顺序必须可复现。
七、消耗从最早入库的批次开始，绝不跨堆留下负数量；总量不足时返回实际消耗数量并带上 ErrInsufficient。
八、堆被消耗到零后槽位立即回收，后续开新堆优先复用编号最小的空闲槽位。
九、合并把同一物品的未满堆按序号收拢，返回被清空的堆数；品质上限被下调后，既有超限堆只允许消耗，不再接收任何合并数量。
十、Commit 之后的入库单不可撤销，再次 Commit 或 Rollback 都返回 ErrPlanSealed，未知凭据返回 ErrUnknownPlan。
十一、未被后续消耗的入库单回滚时，槽位与溢出条目一并回退；如果该物品在回滚前已经被消耗过，返回 ErrRollbackConflict，并且不做部分回退。
十二、绑定状态不同的堆即使物品与品质相同也不参与彼此合并；同一份日志重复 Replay 必须得到完全相同的槽位与溢出序号。

硬约束方面：Add、Remove、Merge 允许被多个协程并发调用，任何一次入库要么全部落位要么完全不落位；Replay 与 Snapshot 必须能在重启后还原出同一份状态；溢出条目数、槽位数与单堆上限都是硬上限，任何路径都不得越界。验收以 go test ./... 为准，十五条用例必须全过；不得改动用例、不得跳过、不得按固定输入写死结果；并发与重放路径自行构造验证；只做本地实现，不引入外部依赖。

## 运行方式

在任务包根目录执行：

```bash
go build ./...
go vet ./...
go test ./... -count=1
```

测试文件位于 `tests/test_bag_stack_limiter_test.go`，与实现同属 `task` 包。

## 模块信息

- 模块路径：`gsb/batch53-go-game-a-06`
- 包名：`task`
- 实现文件：`bag_stack_limiter.go`
- 测试文件：`tests/test_bag_stack_limiter_test.go`

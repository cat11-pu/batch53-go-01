# inotify 事件流的窗口去重与溢出重扫

## 题面

文件服务器的审计旁路在周二下午出现一串对不上的记录：一次批量改名在消费端变成两条互不相干的事件，原路径凭空消失、新路径凭空出现，下游按删除处理直接清理了缓存；值班同学把限速窗口调小后，重命名风暴期间的事件被整段吞掉，台账上只剩一个计数；最麻烦的是一次内核队列溢出，后面的正常事件还在派发，消费端据此得出「目录已恢复稳定」的错误结论，而实际扫描早就漏了一大片。

问题落在 `gsb/batch53-go-safety-d-02` 的 `watch_event_deduplicator.go`，包名 `task`，去重器类型 `Deduper`，配置 `Config` 含 Window、MaxWindow、Burst、Refill、RenameGrace。原始事件 `WatchEvent` 有 Wd、Mask、Path、Cookie、At；派发结果 `Emit` 有 Wd、Path、From、Kind、Count；孤儿 `Orphan` 有 Wd、Cookie、Path、Kind、ExpiredAt；计数 `Stats` 有 Observed、Emitted、Suppressed、Throttled、Dropped、Coalesced；窗口条目 `WindowEntry` 有 Path、Kind、First、Count；可迁移状态 `State` 有 Windows、Pending、Rescan、Stats、Renames。事件位常量是 `MaskCreate`、`MaskDelete`、`MaskModify`、`MaskMoveFrom`、`MaskMoveTo`、`MaskOverflow`；归一化种类常量是 `KindCreate`、`KindDelete`、`KindModify`、`KindMoved`。

公开入口保持不变：

```go
func NewDeduper(cfg Config) *Deduper
func (d *Deduper) Observe(ev WatchEvent) (Emit, bool)
func (d *Deduper) PairRename(cookie uint32, from, to string, at time.Time) error
func (d *Deduper) SweepExpired(now time.Time) []Orphan
func (d *Deduper) MarkOverflow(wd int) error
func (d *Deduper) Pending(wd int) []WatchEvent
func (d *Deduper) Reset(wd int) error
func (d *Deduper) Stats() Stats
func (d *Deduper) Watches() []int
func (d *Deduper) Renames() []Emit
func (d *Deduper) Snapshot() State
func (d *Deduper) Restore(s State) error
```

需要落地的行为与边界：

① `Observe` 把掩码归一成 `KindCreate`、`KindDelete` 或 `KindModify`，首次见到某个 (wd, path, kind) 时派发 `Emit`（Count 为 1）并返回 true，Observed 与 Emitted 同步加一；掩码里带 `MaskOverflow` 时转交 `MarkOverflow`，不派发。

② 同一 (wd, path, kind) 在 Window 内再次到达只累加该键的 Count，返回最新计数与 false，Suppressed 加一；从首次出现起算满一个 Window 后同一键视为新事件，重新派发且 Count 归 1。

③ 每个 wd 的窗口最多 MaxWindow 个键，超出时淘汰最旧的键，Dropped 加一，被淘汰的键可以立即再次派发。

④ 每个 wd 一个令牌桶，容量 Burst，每派发一条消耗一个令牌；距上次补满满一个 Refill 周期时令牌补满到 Burst。桶空时事件不派发，只追加进 Pending，Throttled 加一。

⑤ `MaskMoveFrom` 与 `MaskMoveTo` 按 Cookie 记成两半，单独到达都不派发；`PairRename` 要求两半都已观察到且 from、to 与记录一致，否则 `ErrPairMismatch`，Cookie 从未出现报 `ErrPairUnknown`，配对时刻早于任一已见半边报 `ErrPairOutOfOrder`；成功后产出一条 `KindMoved`（Path 取 to、From 取 from、Wd 取移出半边）到 `Renames`，Coalesced 加一，该 Cookie 作废，再次配对报 `ErrCookieRetired`。

⑥ `SweepExpired` 中任一半等待超过 RenameGrace 即整条 Cookie 判为无法配对：已见半边全部降级返回，移出半边记 `KindDelete`、移入半边记 `KindCreate`，并清除记录；同一批孤儿不得在后续调用中重复返回。

⑦ `MarkOverflow` 让该 wd 进入重扫态（从未出现过的 wd 也一并建立），此后到达的事件只记入 Pending、Observed 加一，不派发也不参与窗口合并，直到 `Reset`；`Watches` 按升序返回已登记的 wd。

⑧ `Reset` 对未知 wd 报 `ErrWatchUnknown`；成功时清空该 wd 的 Pending、去重窗口与重扫态，并把令牌桶补满，Reset 之后同一路径可以立即再次派发。

⑨ 同一路径在窗口内先删除后创建时，应合并成一条修改事件，而不是删除加创建两条。

⑩ 溢出标记与正常事件在同一 wd 上交错到达时，溢出前已经派发的事件不得回收，溢出后的事件按到达顺序留在台账里，派发顺序必须与到达顺序一致。

⑪ `Snapshot` 复制窗口、Pending、重扫态、Renames 与全部计数；`Restore` 校验计数非负、窗口条目 Kind 合法，否则报 `ErrStateInvalid`，合法快照恢复后窗口与计数原样生效。

⑫ 并发：多个 reader 同时调用 `Observe`，按 (wd, path) 串行化，同一键不得产生两条派发，Stats 不得丢计数或重复计数；`MarkOverflow`、`Reset`、`Snapshot` 与派发互斥。

硬约束：限速与窗口都是有上限的资源约束，溢出与限速都只能把事件留在台账里、不能静默丢弃；重扫态必须显式复位，重启或状态迁移之后窗口、令牌桶与重扫标记原样延续，不得因恢复而放宽限速。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与状态迁移场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-d-02
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-d-02`，包名 `task`，实现文件 `watch_event_deduplicator.go`，测试位于 `tests/test_watch_event_deduplicator_test.go`。

# 遮挡查询回读窗口与可见位滞回

## 题面

开放世界切到新城区后，远处建筑的剔除开始抽搐：同一栋楼在相邻两帧里忽隐忽现，镜头停下时偶尔有一帧整片楼房消失；抓帧发现某些对象的遮挡查询结果晚到了一帧，回来时对象编号已经复用，旧结果直接写进新对象的状态；同屏对象一多，提交的查询数超过池子容量后没有降级，后面几帧干脆一个结果都没有。

需要补齐 gsb/batch53-go-game-b-20 中 occlusion_query_window.go 的 Window（核心类型 QueryTicket），包名 task，只用标准库。签名如下，不得修改：

```go
func NewWindow(caps QueryCaps) *Window
func (w *Window) BeginFrame(frameID uint64)
func (w *Window) Submit(objID uint32, bounds Bounds) (QueryTicket, error)
func (w *Window) Resolve(ticket QueryTicket, visible bool) error
func (w *Window) Visible(objID uint32) bool
func (w *Window) Pending() int
func (w *Window) Snapshot() QuerySnapshot
func (w *Window) Restore(snap QuerySnapshot) error
func (w *Window) Stats() QueryStats
func (w *Window) Retire(objID uint32) error
func (w *Window) Frame() uint64
func (w *Window) InFlight(objID uint32) int
func (w *Window) Ticket(objID uint32) (QueryTicket, bool)
```

故障单要求落地下面这些行为：

① QueryCaps 的 MaxInFlight 小于等于 0 时按 64、PerObject 小于等于 0 时按 3、MaxSubmitsPerFrame 小于等于 0 时按 32、Hysteresis 小于等于 0 时按 2 处理；每个对象的在途查询数不得超过 PerObject，达到上限返回 ErrWindowFull。
② Bounds 的半径必须大于零且所有分量是有限值，否则返回 ErrInvalidBounds，不消耗任何配额。
③ 全局在途查询数不得超过 MaxInFlight，满时返回 ErrPoolExhausted；每帧提交数不得超过 MaxSubmitsPerFrame，超限返回 ErrFrameQuotaExceeded，并把该对象标记为保守可见、沿用上一次可见位。
④ 首次提交会建档，新对象默认可见；ticket 的代际从 1 起单调递增，帧号取当前帧。
⑤ Resolve 只接受仍在途、且对象号、代际与帧号完全一致的 ticket；重复 Resolve 同一 ticket 幂等返回 nil 且不重复计数；从未提交或已跨帧丢弃的 ticket 返回 ErrStaleTicket，计入 Stale，不得改动可见位。
⑥ 可见位带滞回：连续 Hysteresis 次与当前位相反的结果才翻转，中间出现一次相同结果就把计数清零。
⑦ 有效回读会清掉该对象的保守可见标记。
⑧ 对象被销毁时其状态与在途 ticket 一并移除，晚到的结果按过期处理；销毁未知对象是幂等的。
⑨ 保守可见标记与滞回计数器的交互按实现决定：处于保守可见的对象收到回读时，滞回计数从头开始还是接着累计由实现选择，但不能让可见位抖动得更频繁。
⑩ BeginFrame 的帧号必须递增，否则整次调用被忽略；换帧清空上一帧已结算 ticket 的记录。Snapshot 返回深拷贝，对象按编号升序、ticket 按对象号与代际升序；Restore 校验重复对象、在途计数与 Pending 列表是否一致以及总数与每对象上限，不合法返回 ErrBadSnapshot 且不改动当前状态。

硬约束：Submit 与 Resolve 会被可见性线程和资源线程并发调用，池位领取、按对象计数与 ticket 建档必须在同一临界区内完成，任何一次并发 Submit 都不能突破全局池上限，也不能让同一对象超过窗口深度；池容量、每对象深度与每帧提交数都是硬上限，超限只能降级为保守可见并沿用旧位，不允许悄悄丢对象或复用尚未结算的槽位；快照与恢复之后，在途窗口、代际与滞回状态必须逐项一致。

验收：go test ./... 15 条必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发与快照恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-b-20`
- 实现文件：`occlusion_query_window.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`QueryTicket`

# 匹配扩圈：等待时长驱动三档放宽、撮合整组落定与重连续圈

## 故障单：排位赛开局后匹配排队时间忽长忽短

周二上午排位赛开服十分钟，客服同时收到两类工单：一类是分段只差几十点的玩家排队两分钟仍匹配不到人，另一类是被撮合之后立刻又收到「已在别处开局」的提示，重连回来还得从头排队。对局服复盘后确认，等待时间驱动的放宽没有真正逐档生效，撮合成功后票据状态没有整组落定，重连时又按新票据重新计时。相关代码在模块 `gsb/batch53-go-game-a-22` 的 `matchmaking_ring_widener.go`，包名 `task`，核心类型 `PoolRing`。

现有入口（包 `task`）：

- `func NewRingWidener(cfg RingConfig) *PoolRing`
- `func (w *PoolRing) Offer(t Ticket, now int64) (Ring, error)`
- `func (w *PoolRing) Escalate(tid TicketID, now int64) (Ring, bool)`
- `func (w *PoolRing) Candidate(tid TicketID, pool []Ticket) []Ticket`
- `func (w *PoolRing) Accepts(a, b Ticket, ring Ring) bool`
- `func (w *PoolRing) MarkMatched(tids []TicketID) error`
- `func (w *PoolRing) Reset(tid TicketID) error`
- `func (w *PoolRing) RingOf(tid TicketID) (Ring, bool)`
- `func (w *PoolRing) Waiting(tid TicketID, now int64) int64`
- `func (w *PoolRing) Status(tid TicketID) (TicketStatus, bool)`
- `func (w *PoolRing) Expire(now int64) []TicketID`
- `func (w *PoolRing) Snapshot() RingState`
- `func (w *PoolRing) Restore(s RingState) error`

需要落地的行为与边界：

① `Offer` 要求票据编号与区域都非空，否则返回 `ErrInvalidInput`；同一编号重复入池返回 `ErrTicketExists` 且不覆盖原圈层；入池时间一律取 `now`，票据自带的入池时间不被信任。

② 第 0 层圈层取步长表第 0 项：MMR 窗口、延迟差上限分别来自 `MMRSteps[0]` 与 `LatencySteps[0]`，区域范围是票据自己的区域；刚入池时 `Waiting` 为 0，状态为 `StatusPending`。

③ `Escalate` 用 `(now - 入池时间) / StepInterval` 取整算出目标层，封顶 `MaxLevel`；目标层高于当前层时更新并返回 `true`，等于或低于当前层时原样返回 `false`，已经扩出来的圈层不允许回缩；已撮合的票据再调 `Escalate` 时返回当前圈层与 `false`，层号与状态都不改变。

④ 第 0 层只接受同区域；从第 1 层起区域范围变成通配，MMR 窗口与延迟差上限分别取步长表对应项，层数越过表长时取最后一项。

⑤ `Accepts` 的三条判据必须同时成立：MMR 差的绝对值不超过窗口；区域范围不是通配时双方区域必须相同；双方延迟差的绝对值不超过上限。

⑥ `Candidate` 只从传入的池子里挑当前票据的候选：跳过票据自身与已被本对象标记为已撮合的票据，保留 `Accepts` 为真的票据，按 MMR 差的绝对值升序排列，差值相同按编号升序，最后截到 `MaxCandidates` 条；已经扩圈的票据如果遇到明显更合适的对手，层号保持不变，但候选排序仍按差值优先。

⑦ 未知票据、已撮合票据、已超时票据调用 `Candidate` 一律返回空结果，不报错。

⑧ `MarkMatched` 对整组票据原子生效：列表为空返回 `ErrInvalidInput`；出现未知票据返回 `ErrTicketNotFound` 且整组都不改变；出现已撮合票据返回 `ErrAlreadyMatched`；出现已超时票据返回 `ErrTicketTimedOut`；全部合法时整组置为 `StatusMatched`。

⑨ 两张票据圈层不对称时，撮合判据以等待更久、圈层更宽那一方的圈层为准，不允许用先入池一方较窄的圈层把对手否掉。

⑩ 放宽到上限层之后仍未撮合的票据在 `Expire` 中转为 `StatusTimedOut`，返回按编号升序排列的票据列表；没到上限层的票据不会被收走，重复调用不重复返回。

⑪ `Reset` 把待撮合票据移出本对象，之后 `RingOf` 与 `Status` 都查不到，再次 `Reset` 返回 `ErrTicketNotFound`；已撮合票据不允许 `Reset`。

⑫ 圈层状态随票据一起持久化：`Snapshot` 取出票据、层号、入池时间、已撮合与已超时集合、队列顺序；`Restore` 用快照整体替换当前状态，重连后的 `Waiting` 从原入池时间继续累计；`Restore` 遇到区域为空的票据或负层号返回 `ErrInvalidSnapshot`，失败时保留原状态。

硬约束两条：一是 `MarkMatched` 与 `Escalate` 对同一批票据的并发调用必须串行化，任何时刻不允许出现「一部分已置已撮合、另一部分仍是待撮合」的中间态；二是快照与恢复必须跨重启保留圈层与等待时长，恢复之后层号不得回退。

验收口径：`go test ./...` 的 15 条必须全部通过；不得修改、跳过或按固定输入写死结果；并发与恢复需要自行验证；只做本地实现，只允许使用标准库。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

模块路径 `gsb/batch53-go-game-a-22`，源文件 `matchmaking_ring_widener.go`，包名 `task`；用例位于 `tests/test_matchmaking_ring_widener_test.go`。

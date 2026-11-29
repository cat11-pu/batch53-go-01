# 排位票据池的入池、分桶撮合与房间绑定

## 题面

排位赛高峰时段，运营接到两批投诉：一组固定五排的玩家连续点击排队，客户端各自拿到不同的排队号，进场后同一批人被拆到两个房间；另一头，两支队伍明明同模式同延迟段，匹配到的房间号却是空的，进房脚本直接报错退出。值班同学把范围缩小到 gsb/batch53-go-game-a-01 的 match_ticket_pool.go，主类型 MatchTicket（票据池以 TicketPool 名字对外使用）目前的排队、撮合与房间绑定全都不可用，需要把它补齐。调用方按以下签名使用：NewTicketPool(cfg PoolConfig) *TicketPool、Submit(team []PlayerID, mode Mode, now int64) (TicketID, error)、Cancel(tid TicketID, reason string) error、TryMatch(now int64, limit int) []MatchGroup、BindRoom(tid TicketID, room RoomID) error、SweepExpired(now int64) int、ReportLatency(pid PlayerID, ms int) error、Lookup(tid TicketID) (Ticket, bool)、Queued(mode Mode) []TicketID、Stat() PoolStat、Events() []TicketEvent、Restore(events []TicketEvent) error。

需要落地的行为：

① 空队伍或 nil 队伍提交返回 ErrEmptyTeam；队伍人数超过 MaxTeamSize 返回 ErrTeamTooLarge；同一队伍里出现重复玩家返回 ErrDuplicatePlayer，这些拒绝都不能改变池内计数，也不能写事件日志。
② 队伍里任一玩家已经挂在另一张未结束的票据上时，整组提交必须被拒绝，不允许把该玩家剔掉后让其余人入池。
③ 完全相同的队伍（成员集合一致）重复提交返回第一次的票据号，不新建票据、不重复写日志；部分重叠按上一条拒绝。
④ 票据总数达到 MaxTickets 返回 ErrPoolFull，单模式队列达到 MaxPerMode 返回 ErrModeFull，都不得静默丢弃；错误路径同样不写事件日志。
⑤ 撮合只允许同一模式、同一延迟桶内的票据两两成组。队伍延迟取队内最大值，桶号等于延迟除以 BucketStepMS 向下取整，延迟正好等于桶宽时归入下一桶；不同模式的票据即使等待最久也不会被撮合到一起。
⑥ TryMatch 的 limit 限制本次最多产出的组数，limit 小于等于零时不产出任何组且不改动状态；成组时两张票据同时从队列摘除并切到 matched，此时组内还没有房间号。
⑦ matched 只是中间态：BindRoom 必须给整组票据写入同一个房间号才算终态；房间号为空返回 ErrBadRoom，房间已被其它组占用返回 ErrRoomTaken，任何一次绑定失败都要把整组票据回滚为 queued，不能留下半绑定状态。
⑧ Cancel 只接受 queued 票据：票据不存在返回 ErrUnknownTicket，已经 matched、cancelled 或 expired 返回 ErrTicketNotQueued；取消成功的票据不再参与撮合，统计计入 cancelled。
⑨ Cancel 与 TryMatch 同时命中同一张票据时，先拿到池锁的一方生效，落败方必须拿到确定错误码，并保证票据不会被重复出池或重复计数。
⑩ SweepExpired 按入池时刻与 TicketTTLMS 淘汰 queued 票据，返回本次淘汰条数，被淘汰票据状态为 expired；matched 票据不受 TTL 影响。
⑪ 持久化只追加票据事件日志：提交、撮合、绑定、取消、过期各写一条，Events 返回副本；Restore 用日志重建池，只有最终状态为 queued 的票据重新入池，matched 票据必须带房间号才算终态，缺房间号的记录直接丢弃，日志里出现未知事件或重复票据号时返回 ErrBadEvent 且池内容保持原样。
⑫ Stat 按状态汇总条数并提供 PerMode 明细，Queued 按入池先后返回该模式下的票据号，Lookup 返回票据副本，外部修改不得影响池内状态。

硬约束：TryMatch 的候选摘除与状态迁移必须在同一临界区内完成，Cancel、BindRoom、SweepExpired 与之并发时不能出现同一票据既在队列又被标记 matched 的情况；重复提交、重复取消必须幂等；票据总数、单模式条数、队伍人数都是硬上限，不能靠拆票绕开。验收：go test ./... 的 15 条测试必须全部通过，测试不得修改、跳过或按固定输入写死；并发与重启恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-a-01`
- 实现文件：`match_ticket_pool.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`MatchTicket`（对外名称 `TicketPool`）

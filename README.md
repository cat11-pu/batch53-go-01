# 公会申请队列的全局唯一待审、成员位与过期裁决

## 题面

公会招募周结束当天，客服收到一串互相矛盾的工单：同一个玩家在两个公会各挂了一条待审申请，两边会长都点了通过，成员位被占了双份；另一个玩家被甲公会拒掉之后重新申请乙公会，系统提示他已有待审申请，翻遍列表却找不到那一条；还有公会在申请列表满员后继续点同意，把最早的那条申请直接顶没了，被顶掉的玩家既没收到拒绝也没法重新申请。值班同学把现象归成三类：跨公会的待审唯一性没有落实、成员位与申请状态的扣减顺序不对、过期与解散的清理没有统一入口。问题定位到 `gsb/batch53-go-game-a-14` 的 `guild_application_queue.go`，核心类型 `GuildApplication`（构造入口 `NewApplicationQueue` 返回它的别名 `ApplicationQueue`），包名 `task`，调用方按下面的签名接入：`NewApplicationQueue(cfg QueueConfig) *ApplicationQueue`、`Apply(guild GuildID, player PlayerID, now UnixMilli) (AppID, error)`、`Withdraw(app AppID, player PlayerID) error`、`Approve(app AppID, officer PlayerID) (MemberSlot, error)`、`Reject(app AppID, reason string) error`、`Expire(now UnixMilli) int`、`List(guild GuildID) []Application`、`State(app AppID) (AppState, bool)`、`Pending(player PlayerID) (AppID, bool)`、`SlotsLeft(guild GuildID) int`、`Reason(app AppID) (string, bool)`、`PendingCount(guild GuildID) int`、`Dissolve(guild GuildID) int`。

需要落实的行为：

1）`Apply` 校验公会与玩家编号，任一非正返回 `ErrInvalidApp`；成功返回从 1 起递增的 `AppID`，状态为待审。
2）同一玩家全局最多一条待审申请：换公会再申请时返回已有 `AppID` 与 `ErrDuplicateApplication`，不得新建第二条。
3）队列按申请时刻先进先出，同一时刻按 `AppID` 升序；`List` 返回该公会全部申请（含已决），顺序同上。
4）每公会待审数达到 `Capacity` 时 `Apply` 返回 `ErrQueueFull`，不得挤掉旧申请。
5）`Withdraw` 只允许申请人本人调用，他人调用返回 `ErrForbidden`；非待审状态返回 `ErrStaleApp`。
6）`Approve` 同时占用成员位与消费申请：成功返回 `MemberSlot`，`Index` 从 0 起按通过顺序递增；成员位不足返回 `ErrNoSlot` 且申请保持待审。
7）同一申请重复审批、先拒后批、先撤后批一律返回 `ErrStaleApp`；已过期申请审批返回 `ErrAppExpired`。
8）`Reject` 记录原因并置为已拒，`Reason` 可查。
9）`Expire(now)` 把 `now` 不早于申请时刻加 `TTL` 的待审申请置为过期并返回条数；过期申请不再计入 `Pending`。
10）`SlotsLeft` 与 `PendingCount` 反映实时剩余成员位与待审数，审批与拒绝之后立即变化。
11）被拒的申请解除玩家的全局互斥，玩家可以立刻申请另一个公会；拒绝态本身不能再被审批。
12）公会解散时队列内待审申请全部作废并返回作废条数，已发出的成员位不再是审批依据，残留申请不得再被审批；审批与撤回并发到达时以先落库者为准，落败方返回 `ErrStaleApp`；过期扫描与审批并发时，被判过期的申请不得再占用成员位。

硬约束：并发与原子性上，`Approve` 的成员位扣减与申请状态迁移必须同一次提交，审批、撤回、过期扫描之间不得出现两份成功结果；容量上每个公会的队列长度与成员位数双向封顶；幂等与顺序上重复申请返回已有编号而不是新建记录，同一时刻的申请按编号稳定排序。

验收要求：`go test ./...` 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发审批与过期清理自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-a-14`
- 实现文件：`guild_application_queue.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`GuildApplication`（别名 `ApplicationQueue`）

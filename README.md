# 断线补偿：时长折算、事件去重与每日额度封顶

## 故障单：跨服对战批量掉线后补偿额度算不平

版本更新后的第一个晚上，跨服对战批量掉线，补偿发放出现三种异常：有人掉线四十分钟只收到一笔两分钟的补偿，有人反复重连拿到好几笔，还有人当天的补偿总额突破了运营公布的每日上限。第二天对账又发现跨零点的断线只算进了前一天。财务要求先把核算链路查清楚。相关代码在模块 `gsb/batch53-go-game-a-23` 的 `reconnect_compensation_ledger.go`，包名 `task`，核心类型 `ReconnectGrant`。

现有入口（包 `task`）：

- `func NewCompensationLedger(cfg CompConfig) *ReconnectGrant`
- `func DayOf(at int64) DayKey`
- `func (l *ReconnectGrant) OnDisconnect(player PlayerID, at int64) (SessionID, error)`
- `func (l *ReconnectGrant) OnReconnect(player PlayerID, at int64) (CompGrant, error)`
- `func (l *ReconnectGrant) Estimate(player PlayerID, from, to int64) CompGrant`
- `func (l *ReconnectGrant) Grant(player PlayerID, g CompGrant) (GrantID, error)`
- `func (l *ReconnectGrant) Cap(player PlayerID, day DayKey) int`
- `func (l *ReconnectGrant) Reconcile(player PlayerID, now int64) int`
- `func (l *ReconnectGrant) Settle(player PlayerID, match MatchID, amount int, at int64) (GrantID, error)`
- `func (l *ReconnectGrant) SessionOf(player PlayerID) (Session, bool)`
- `func (l *ReconnectGrant) Snapshot() LedgerState`
- `func (l *ReconnectGrant) Restore(s LedgerState) error`

需要落地的行为与边界：

① `DayOf` 把毫秒时间戳换算成 UTC 日期键，格式形如 `2023-11-15`，同一 UTC 日内的所有时间点必须得到同一个键，跨零点立即换键。

② `OnDisconnect` 为玩家开启一次断线会话：会话编号非空且互不重复，会话记录开启时间与过期时间（开启时间加配置的会话有效期），同一玩家已有未结束会话时返回 `ErrAlreadyDisconnected`；活跃会话数达到上限返回 `ErrTooManySessions`。

③ 重连时断线时长小于最短阈值的不补，返回 `ErrBelowThreshold`，会话照常关闭且不记账；等于阈值按满一分钟折算。

④ 折算规则：整分钟数取断线时长除以一分钟的整数部分，分钟数乘每分钟补偿额得到应发额度，再按 UTC 日切分并受当日剩余额度裁剪，裁剪掉的部分直接丢弃、不顺延到次日；跨日区间里属于次日的那一段按次日剩余额度单独计算，切分点取 UTC 零点，当日额度先满时次日额度不受影响。

⑤ 补偿写入每日额度：已用额度由 `Cap` 给出，超过当日上限的部分不发放也不结转。

⑥ 重复重连必须幂等：同一段断线会话结算过之后再调 `OnReconnect`，返回首次那笔补偿的编号与金额，既不重复记账也不新增会话。

⑦ 断线后一直没重连、会话过了有效期才回来的，按过期会话处理，不补发；补发窗口以会话过期时间为界。

⑧ `Estimate` 只做折算：返回区间对应的分钟数、应发额度与覆盖的日期键，不写账、不改动当日额度；结束时间不晚于开始时间时返回零值补偿。

⑨ `Grant` 按调用方给出的额度记账，不再重新折算；同一会话、同一区间的重复发放返回首次编号且不重复计入；额度为零或负数返回 `ErrInvalidInput`。

⑩ `Settle` 用于对局结束后的差额补偿，同一对局只发放一次，重复调用返回首次编号；对局结算与断线补偿共用同一套事件去重键，同一对局不允许既按时长补一笔又按结算差额补一笔；金额为负返回 `ErrInvalidInput`。

⑪ `Reconcile` 回收已经过期且仍未重连的会话，返回回收条数；重复调用不重复计数。重连发生在对局结束之后的，按结算差额口径处理，不再叠加时长折算。

⑫ `Snapshot` 导出会话、每日额度、补偿记录与编号游标；`Restore` 用快照整体替换当前状态，恢复后 `Cap` 与重复发放判定必须和恢复前一致；空状态或每日额度表为 nil 时返回 `ErrInvalidSnapshot`，失败时保留原状态。

硬约束两条：一是同一玩家的断线、重连、发放、结算必须原子完成，任何时刻不允许出现会话已关闭但额度未写、或额度写了却重复写的情况；二是快照与恢复必须跨重启保留会话、每日额度与去重键，恢复后不得把已经发过的补偿再发一次。

验收口径：`go test ./...` 的 15 条必须全部通过；不得修改、跳过或按固定输入写死结果；并发与恢复需要自行验证；只做本地实现，只允许使用标准库。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

模块路径 `gsb/batch53-go-game-a-23`，源文件 `reconnect_compensation_ledger.go`，包名 `task`；用例位于 `tests/test_reconnect_compensation_ledger_test.go`。

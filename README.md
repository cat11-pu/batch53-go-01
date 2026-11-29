# 战斗结算：服务端重算摘要、异常隔离与同局落账幂等

## 故障单：赛季首日结算奖励重复到账且胜负被误判

赛季首日晚上，客服同时收到两类投诉：一类是同一场对局结束后奖励到账两次，另一类是明明赢了对局却被判成异常、奖励一直不发。运维在结算日志里看到，客户端上报的伤害值与服务端重算结果对不上时，服务直接把对局判负并放进了异常队列，没有再给补事件的机会；同一条结算请求在重试链路里被执行了两遍。相关代码在模块 `gsb/batch53-go-game-a-24` 的 `battle_settlement_verifier.go`，包名 `task`，核心类型 `SettlementProof`。

现有入口（包 `task`）：

- `func NewSettlementVerifier(cfg VerifyConfig) *SettlementProof`
- `func (v *SettlementProof) Submit(result BattleResult) (Verdict, error)`
- `func (v *SettlementProof) Recompute(result BattleResult) (Digest, error)`
- `func (v *SettlementProof) Compare(clientDigest, serverDigest Digest) Verdict`
- `func (v *SettlementProof) Settle(matchID MatchID) (Settlement, error)`
- `func (v *SettlementProof) Quarantine(matchID MatchID, reason string) error`
- `func (v *SettlementProof) Replay(matchID MatchID) (Verdict, error)`
- `func (v *SettlementProof) Release(matchID MatchID) error`
- `func (v *SettlementProof) Pending() []MatchID`
- `func (v *SettlementProof) Snapshot() VerifierState`
- `func (v *SettlementProof) Restore(s VerifierState) error`

需要落地的行为与边界：

① `Recompute` 先做输入校验：对局编号为空、事件列表为空、事件序号不是正整数都返回 `ErrInvalidInput`；事件条数超过 `MaxEvents` 返回 `ErrEventBudget`；序号重复返回 `ErrDuplicateEvent`。

② 服务端摘要按序号升序把每条事件拼成 `序号|类型|来源|数值|时间` 一行，行间用换行连接，再取 SHA-256 的小写十六进制文本；同一批事件换个输入顺序必须得到同一份摘要，任何一条事件的数值变化都要改变摘要。

③ `Compare` 只比摘要：两份相等时结论为 `VerdictVerified` 且不带任何原因；不相等时结论为 `VerdictMismatch`，至少给出一条非空原因，并把两份摘要原样回填到结论里。

④ `Submit` 用重算摘要与客户端摘要比对：一致时结论为 `VerdictVerified`，`ServerDigest` 必须是重算值而不是照抄客户端；不一致时结论为 `VerdictQuarantined`，给出原因并把对局放进隔离队列，不直接判负。

⑤ 隔离之后再次 `Submit` 同一对局，保持首次结论不变，既不重复入队也不重复产生告警；同一对局的重复告警只记一次。

⑥ 事件流允许乱序但必须完整：序号出现断档时该对局按待补处理，结论为 `VerdictPending` 并进入 `Pending` 列表；等待超过 `WaitLimitMs` 仍未补齐的按弃权结算，不再等待。客户端摘要正确但事件流缺一条非关键事件时，同样先按待补处理，不允许直接放行结算。

⑦ `Settle` 只对校验通过的对局落账：未知对局返回 `ErrMatchUnknown`，待补对局返回 `ErrPendingEvents`，隔离中的对局返回 `ErrQuarantined`；伤害值累加类型为 `damage` 的事件数值，掉落按物品名聚合并升序排列，额度取伤害值乘单价后与 `MaxReward` 的较小者，时间取对局结束时间，时长原样保留。

⑧ 奖励去重键固定为「对局编号加服务端摘要」，跨系统按同一键去重；同一场对局不得因为结算与掉线补偿两条链路同时触发而各发一次奖励。

⑨ 同一对局只能结算一次，重复 `Settle` 返回首次结果，不允许重复加发奖励，也不允许把首次结果里的字段改掉。

⑩ `Quarantine` 的原因不能为空，否则返回 `ErrInvalidInput`；未知对局返回 `ErrMatchUnknown`；`Release` 用于人工放行，放行之后 `Settle` 可以正常落账，重复 `Release` 不报错也不改变结算结果。

⑪ `Replay` 不写账、不改结算，只按已存结果重新给出首次结论；未知对局返回 `ErrMatchUnknown`。

⑫ `Snapshot` 导出对局结果、校验结论、结算记录、隔离与放行集合；`Restore` 用快照整体替换当前状态，恢复后 `Settle` 与 `Replay` 的结果必须和恢复前一致；空状态返回 `ErrInvalidSnapshot`，失败时保留原状态。

硬约束两条：一是同一对局的 `Submit`、`Quarantine`、`Release`、`Settle` 必须串行化，任何时刻不允许出现「校验通过但结算写了两次」或「已隔离却落了账」的中间态；二是快照与恢复要跨重启保留结论与结算，恢复后不得重新发放已经发过的奖励。

验收口径：`go test ./...` 的 15 条必须全部通过；不得修改、跳过或按固定输入写死结果；并发与恢复需要自行验证；只做本地实现，只允许使用标准库。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

模块路径 `gsb/batch53-go-game-a-24`，源文件 `battle_settlement_verifier.go`，包名 `task`；用例位于 `tests/test_battle_settlement_verifier_test.go`。

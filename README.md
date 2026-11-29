# 粒子发射配额账本的借支、截断与欠账结转

## 题面

业务故障单：某弹幕射击游戏的关卡在混战阶段出现粒子时多时少：同一波敌人，普通关里火花特效正常，进了活动关的连战模式，后半段的爆炸特效整批消失；策划给低优先级的背景浮尘留了额度，它却把当帧总预算提前吃完，主力技能的特效被截掉；更麻烦的是服务回滚到上一帧快照之后，欠账与已用额度对不上，下一帧的预算凭空多出一截。渲染组要求把 gsb/batch53-go-game-b-09 的 emission_budget_ledger.go 里的 Ledger 与 EmitQuota 补齐，调用方按下面的签名使用：NewLedger(caps BudgetCaps) *Ledger、BeginFrame(frameID uint64) error、Request(emitterID uint32, want int, priority int) (EmitQuota, error)、Commit(quota EmitQuota, emitted int) error、Refund(quota EmitQuota) error、Rollover() ([]EmitQuota, error)、Outstanding(emitterID uint32) (EmitQuota, bool)、Debt(emitterID uint32) int、Remaining() int、Snapshot() LedgerSnapshot、Restore(snap LedgerSnapshot) error、Stats() LedgerStats。

需要落实的行为：
1) 没有进入帧时 Request 返回 ErrFrameNotStarted；帧号必须递增，回退返回 ErrFrameOrder 且当前帧状态不变。
2) want 非正返回 ErrInvalidRequest；want 超过 MaxPerEmitter 时只发 MaxPerEmitter，超出部分记入该配额的 Debt。
3) 优先级大于等于零按剩余额度发放，剩余不足时只发剩下的部分，完全没有额度返回 ErrBudgetExhausted 且 Granted 为零；优先级小于零可以向后续帧借支，借支额写进 Borrowed 与 Debt，Remaining 不得为负。
4) 同一发射器同一帧重复 Request 合并为一份配额，Granted 与 Seq 保持不变，不得二次扣减。
5) Commit 的 emitted 不得大于 Granted，超出返回 ErrOverEmit 且配额保持未结算；未用完的部分立即退回本帧额度。
6) 一份配额只能结算一次，重复 Commit、或整份 Refund 之后再次 Refund 都返回 ErrQuotaClosed。
7) 本帧累计活跃粒子数不得超过 MaxActiveParticles，超出的申请截断并把差额记入 Debt。
8) Rollover 返回带欠账的条目，欠账在下一帧开始时从可用额度里扣除；没有欠账时返回空切片。
9) 发射器在欠账没还清时被注销，欠账仍留在账本上由后续帧继续抵扣，注销动作本身不能抹账。
10) Snapshot 导出帧号、剩余额度、在途配额与欠账表，Restore 整份替换；恢复之后 Remaining、Debt 与 Outstanding 必须与快照时一致。
11) 并发 Request 用原子领取保证发放总额不超过 FrameBudget，也不会因为竞争把同一份额度发两次。
12) 爆量截断产生的欠账在 Refund 与 Rollover 之间按固定顺序抵扣：先抵截断差额再抵借支，两条路径交替调用时最终余额不得为负。

硬约束：并发与原子性上，抢额度、结算、归还三步必须彼此可见地串行，任何时刻都不能超额发放；幂等与顺序上，重复 Request、重复 Commit、重复 Refund 都要按各自错误码收口，欠账抵扣顺序固定；快照恢复必须整份生效，恢复失败不得留下半份账。

验收要求：go test ./... 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发申请与快照恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-b-09`
- 实现文件：`emission_budget_ledger.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`EmitQuota`

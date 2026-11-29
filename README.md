# 掉落权重的确定性抽取、互斥组与批次幂等

## 题面

周末活动上线后，掉落统计对不上：同一份通关日志重放两次，稀有装备的出现顺序和次数都不一样，客服拿不出可复核的凭据；更糟的是一批奖励请求因为网关重试被重复提交，玩家背包里同一件装备发了两次，而部分互斥组的饰品一次掉了两件。范围锁定到 gsb/batch53-go-game-a-05 的 drop_weight_sequencer.go，主类型 DropRoll（抽取器以 DropRoller 名字对外使用），权重归一化、确定性抽取与批次幂等都没有落地。调用方按以下签名使用：NewDropRoller(tables []DropTable, seed uint64) *DropRoller、Roll(req RollRequest) (RollResult, error)、RollBatch(reqs []RollRequest) ([]RollResult, error)、Explain(rollID RollID) RollTrace、ApplyGuarantee(group GroupID, counter int) int、Verify(result RollResult) error、Reset(scope ScopeID) error、Tables() []string、Seq() uint64、ScopeCount(scope ScopeID) int、Guarantee(group GroupID) int、Entries(table string) ([]DropEntry, error)。

需要落地的行为：

① 掉落表在建索引前整体校验：表号为空、条目为空、权重为负、同一张表内物品重复都返回 ErrBadTable，重复的表号同样拒绝，坏表不影响其余表可用；Tables 按注册顺序返回表号，Entries 返回表副本。
② 权重为零的条目永不命中；权重总和为零的整张表在抽取时返回 ErrBadRequest，而不是退化成平均概率。
③ 同一互斥组在一次请求内最多命中一项，组内权重按占比归一；权重全为零的互斥组整组跳过，跳过原因写进 Explain 的跳过组列表；组内权重总和超过三十二位整型时仍按整数归一，余数从权重最大的条目开始分配。
④ 抽取使用 seed 与全局递增序号派生的确定性随机流，序号从一递增；同一 roller 上同一请求重放必须得到完全相同的物品序列与序号，两个相同 seed 的 roller 处理同一串请求也要得到同一结果。
⑤ 失败的请求不消耗随机流也不占用序号：未知表号返回 ErrUnknownTable，数量小于等于零或票据号为空返回 ErrBadRequest，之后第一次成功请求的序号仍然是一。
⑥ 结果按 rollID 幂等保存：同一 rollID 重复提交返回首次的物品与序号；同一 rollID 换成另一张表返回 ErrRollIDConflict，首次结果保持不变。
⑦ RollBatch 按请求顺序逐条执行并返回同序结果，任一请求失败则整批拒绝，失败前的结果不得留在幂等表里，序号也不推进；同一批次内出现重复 rollID 时以首次结果为准，不重复抽取。
⑧ 单批请求条数超过 MaxBatchSize 时整批返回 ErrBatchTooLarge，不执行任何一条，序号保持原值。
⑨ Explain 返回该 rollID 的抽取明细：是否已落库、使用的序号、命中的物品与跳过的互斥组；未落库的 rollID 返回 Rolled 为假的空明细。
⑩ ApplyGuarantee 把互斥组的保底计数推进到给定值并返回生效值，负数按零处理；Guarantee 读当前计数；被整组跳过的互斥组不推进保底计数。
⑪ Verify 复核结果与已保存明细的一致性：物品不在对应表内、违反互斥组约束或序号对不上返回 ErrVerifyFailed；rollID 未落库返回 ErrUnknownRoll。
⑫ Reset 清空指定作用域下的幂等结果与抽取明细，ScopeAll 表示全部作用域；清空后同一 rollID 可以重新抽取，但全局序号不回退，重置不存在的作域不报错。

硬约束：Roll、RollBatch 会被多个奖励协程同时调用，序号分配、幂等表写入与明细写入必须在同一临界区内完成，不能出现同一 rollID 被两个协程各抽一次，也不能出现明细已写而结果丢失的半状态；批次条数与单请求数量都是硬上限。验收：go test ./... 的 15 条测试必须全部通过，测试不得修改、跳过或按固定输入写死；并发与重放自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-a-05`
- 实现文件：`drop_weight_sequencer.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`DropRoll`（对外名称 `DropRoller`）

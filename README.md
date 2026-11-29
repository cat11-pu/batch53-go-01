# 仇恨表的累积衰减、嘲讽窗口与目标滞回

## 题面

周一维护后，主坦反馈怪物在嘲讽结束后仍然追着已经脱离战斗的术士打，治疗被近战怪一口咬穿；另一队人说两个输出仇恨咬得很紧，怪物目标在两帧之间来回横跳，伤害统计全乱。策划还发现脱战重置后旧的仇恨条目还在，下一波怪一进场就直奔某个不该被看见的来源。范围锁定到 gsb/batch53-go-game-a-04 的 aggro_rank_board.go，类型名 AggroEntry，仇恨表整体由 AggroBoard 承载，累积、衰减、嘲讽与目标决策都还没有实现。调用方按以下签名使用：NewAggroBoard(cfg AggroConfig) *AggroBoard、AddThreat(mob MobID, src SourceID, amount int64, kind ThreatKind) int64、Decay(mob MobID, now int64) int、Taunt(mob MobID, src SourceID, until int64) error、CurrentTarget(mob MobID, now int64) (SourceID, bool)、Transfer(from, to SourceID, ratio float64) error、Snapshot(mob MobID) []AggroEntry、Clear(mob MobID) int、Drop(src SourceID) int、TauntActive(mob MobID, now int64) (SourceID, bool)、Restore(mob MobID, entries []AggroEntry) error、Total(mob MobID) int64。

需要落地的行为：

① AddThreat 按来源独立累计并返回该来源的新仇恨值；近战来源全额计入，非近战来源按 RangedFactor 折算后向下取整。
② 单来源仇恨受 MaxPerSource 截断，超过上限后继续加仇恨返回值停在上限，不允许溢出或回绕。
③ 仇恨增量为零或负数时整条请求被忽略，返回值保持原值，不写记录也不推进增长序号。
④ 每次有效增长分配一个全局递增序号，并列仇恨按最近一次增长优先排序；两个来源仇恨相同且增长序号也相同时，可见列表与决策列表必须给出同一个稳定顺序，不允许两次读取顺序不同。
⑤ CurrentTarget 取排序第一的来源；存在当前目标时，新候选必须超过当前目标仇恨乘以一加 Hysteresis 才允许切换，否则保持原目标。
⑥ 嘲讽窗口内，嘲讽来源强制成为目标，即使仇恨不是第一；until 时刻起窗口结束，目标回到仇恨排序结果，TauntActive 同步返回 false。
⑦ Taunt 只接受表内已有的怪物与来源：怪物没有记录返回 ErrUnknownMob，来源不在表内返回 ErrUnknownSource；嘲讽来源在窗口内被清零或被移出表时，强制窗口必须一并清理，目标回退到仇恨排序，不能继续指向一个不存在的来源。
⑧ Decay 按整秒结算：从上次结算时刻到 now 的完整秒数，每秒按 DecayPercentPerSec 等比削减各来源仇恨并向下取整，返回本次值发生变化的来源条数；不足一秒不结算，结算时钟从零起算，同一时刻重复调用返回零。
⑨ 衰减不会把仇恨算成负数；衰减到零的条目保留在表内，可以被后续仇恨重新激活，同一怪物上不允许出现第二条同来源记录。
⑩ Transfer 把来源 from 在每个怪物上的仇恨按比例转给 to，转移量向下取整，转移后 from 保留余数，to 不存在时新建条目；比例不在零到一之间返回 ErrBadRatio，from 不在任何怪物上返回 ErrUnknownSource。
⑪ Clear 清空单个怪物的整张表并解除嘲讽，返回清掉的条目数；Drop 把来源从所有怪物上移除，返回涉及的怪物数；Snapshot 返回按仇恨与序号排序的副本，外部修改不影响表内数据。
⑫ Restore 用给定条目覆盖单个怪物的表并重算合计；来源重复、仇恨为负或序号回退都返回 ErrBadSnapshot，原表保持不变。

硬约束：AddThreat、Decay、CurrentTarget 会被战斗循环的多个协程同时调用，同一怪物的读改写必须在同一临界区内完成，Snapshot 不得读到一半更新的表；单来源上限与每怪物条目数都是硬上限；目标决策必须记住当前目标，不能每次调用都按纯排序重新选择。验收：go test ./... 的 15 条测试必须全部通过，测试不得修改、跳过或按固定输入写死；并发与快照恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-a-04`
- 实现文件：`aggro_rank_board.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`AggroEntry`（仇恨表承载类型 `AggroBoard`）

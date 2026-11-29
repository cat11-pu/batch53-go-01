上周版本上线后，成就系统连出三起工单：同一场战斗的事件被网关重投两次，击杀进度直接翻倍，本该明天才解锁的成就当场亮起；一名玩家连续点了两次领取，背包里出现两份同名奖励；还有玩家在成就面板里提前看到了尚未解锁的隐藏成就，社区立刻把隐藏内容扒了个干净。客服把这三类投诉并成一张需求单，要求本周内给出结论。问题代码位于 gsb/batch53-go-game-a-18 的 achievement_unlock_gate.go，包名 task，类型 AchievementUnlock，求值入口是 UnlockGate。请按下列契约补齐进度、解锁、领取与撤销。

关键签名保持逐字一致：
NewUnlockGate(defs []AchievementDef) *UnlockGate
(g *UnlockGate) Observe(ev ProgressEvent) []UnlockCandidate
(g *UnlockGate) Unlock(player PlayerID, ach AchievementID, now UnixMilli) (UnlockResult, error)
(g *UnlockGate) Progress(player PlayerID, ach AchievementID) Progress
(g *UnlockGate) Claim(player PlayerID, ach AchievementID) (Reward, error)
(g *UnlockGate) Revoke(player PlayerID, ach AchievementID, reason string) error
(g *UnlockGate) State(player PlayerID) []UnlockState
(g *UnlockGate) Snapshot() ([]byte, error)
(g *UnlockGate) Restore(data []byte) error
(g *UnlockGate) Drain() []UnlockCandidate
(g *UnlockGate) Pending() int

行为与边界：
一、进度按玩家与成就分别累计，事件按事件 ID 去重，同一事件重投只计一次，不同玩家的同一事件 ID 互不影响。
二、进度大于等于阈值即视为达成，达成后在本轮完成解锁并把候选按拓扑序返回，候选里带上事件的达成时刻，同一玩家在同一轮里不会重复出现同一个成就。
三、单轮最多解锁 MaxUnlocksPerRound 个成就，超出的候选排队，由 Drain 取回并继续解锁，排队期间不得提前进入状态查询。
四、带父子依赖的成就必须父先子后：子成就只有在父成就已经解锁后才允许解锁，同一事件同时满足父子时按父先子后的顺序发放，父子各自计数。
五、解锁只发生一次：重复 Unlock 返回已解锁的结果，不重复发奖，也不刷新首次解锁时间。
六、Claim 要求成就已解锁，未解锁返回 ErrNotUnlocked；重复领取返回同一份奖励但 Granted 为假，积分不得二次入账。
七、Revoke 撤销解锁与领取状态；撤销之后玩家重新达成时是否再次解锁并重发奖励，需要给出明确且幂等的一致行为。
八、隐藏成就在解锁前不出现在状态查询里，也不出现在任何对外列表里，解锁后才连同进度一起可见。
九、State 按成就在定义里的顺序返回，包含进度、解锁标记与领取标记，未知成就返回 ErrUnknownAchievement。
十、全部进度、解锁与领取记录必须可以序列化导出，并在新实例上恢复；恢复之后事件去重与解锁状态保持不变，重复投递同一事件不得二次计数。
十一、并发投递同一玩家的多个事件时，进度不得丢失也不得重复计数，单轮解锁上限在并发下同样生效。

硬约束：进度累计、解锁与领取必须并发安全且幂等；同一事件无论投递多少次效果只生效一次；导出内容是自包含的，恢复后的行为必须与恢复前完全一致。

验收：go test ./... 的 15 条用例必须全部通过，不得修改测试、不得跳过、不得针对固定输入写死；并发与恢复自行验证；只提交本地实现。

## 运行方式

```bash
go test ./... -count=1
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-a-18`
- 主文件：`achievement_unlock_gate.go`
- 包名：`task`
- 测试入口：`tests/test_achievement_unlock_gate_test.go`（同样是 `package task`，通过 `impl "gsb/batch53-go-game-a-18"` 导入被测包）

# 直播码率档位在巡场时来回抖动

## 题面

直播转码集群的码率自适应在昨晚的一轮巡场里被投诉：同一路信号在三分钟内被推到最高档、又立刻掉回最低档，来回抖了十几次；事后翻采集记录，这段时间播放端的缓冲一直在一千二百毫秒以上，追查发现裁决只看吞吐，根本没看缓冲水位。另一路观众端连续卡顿两秒之后仍然被继续升档，冷却期形同虚设；还有一路运维把后台档位表从六档收成四档，服务的当前档位一夜之间指向了一个已经不存在的编号，直到整段服务重启才恢复。请到 `gsb/batch53-go-game-c-07` 的 `abr_switch_arbiter.go` 里把 `SwitchDecision` 修到可用，包名 `task`，调用方按下面的签名使用：`NewSwitchDecision(cfg AbrConfig) *SwitchDecision`、`SetLadder(rungs []Rung) error`、`Ladder() []Rung`、`Level() int`、`Observe(sample AbrSample) error`、`OnBufferLevel(ms int)`、`OnStall(dur time.Duration) error`、`Decide() (Decision, bool)`、`Cooldown() time.Duration`、`StallCount() int`、`Samples() int`、`Reset()`、`Snapshot() AbrSnapshot`、`Restore(s AbrSnapshot) error`。

需要落实的行为：

1) `SetLadder` 严格校验：空表、码率非正、档位编号不严格递增、码率不严格递增、条数超过 `MaxRungs` 都返回 `ErrBadLadder`，并且不得改动现有档位表；`MaxRungs` 小于等于零表示不设条数上限。
2) 档位表里 `Level` 与 `BitrateKbps` 必须同时严格递增；`Level()` 返回当前档位在表内的下标，初始为最低档；`Ladder()` 返回副本，改返回值不影响内部状态。
3) `Observe` 拒绝零时间戳、吞吐非正、缓冲为负、时间戳早于上一次观测的样本，一律返回 `ErrBadSample` 且不改变任何状态；接受后推进内部时钟、记下缓冲并累加 `Samples()`；`OnBufferLevel` 单独更新缓冲水位，负值按 0 处理。
4) 启动期每次 `Decide` 最多升一档：吞吐再宽裕也不许跨档，只能逐级爬升；已经处在最高档时不再升。
5) 升档必须同时满足四个条件：存在下一档、距上次切换已满 `MinDwell`、吞吐不低于下一档码率乘以一加 `ThroughputMargin`、缓冲达到或超过 `BufferGuardMs`；缓冲恰好等于守卫下限时允许升档，满足条件时返回的 `Reason` 为 `ReasonUp`。
6) 缓冲低于 `BufferLowMs` 时立即降一档，`Reason` 为 `ReasonBuffer`；已经是最低档则保持不动，不产生负下标。
7) 吞吐跌破当前档位码率乘以一减 `EmergencyMargin` 时视为硬性跌破，即使最小驻留期未满也强制降一档，`Reason` 为 `ReasonStall`。
8) `OnStall` 的持续时间非正返回 `ErrBadStall`；短于 `StallThreshold` 的上报直接忽略、不计数；达到阈值则 `StallCount` 加一。
9) 卡顿达到阈值后，冷却截止时刻记为当前观测时间加 `Cooldown`；冷却期内第一次 `Decide` 必须无条件降一档（已是最低档则保持），此后只允许继续降档、禁止升档；`Cooldown()` 返回相对当前观测时间的剩余时长，冷却结束升档恢复正常判定。
10) 档位表重设后当前档位必须落在新表的合法位置：新表仍含当前档位编号时保持同一编号，编号被移除时退到不超过原编号的最高一档，没有更低档时落到最低档。
11) `Reset()` 清空观测计数、卡顿计数与冷却并回到最低档，档位表保留，之后仍可正常裁决。
12) `Snapshot` 导出档位表、当前档位、时钟、冷却截止、计数与缓冲；`Restore` 整体替换这些状态，档位为空、下标越界或计数为负返回 `ErrBadSnapshot` 且不改变现有状态；恢复后驻留期与冷却期按快照时钟继续计算。

硬约束：并发与原子性上，同一份观测下多个调用同时裁决只能有一个切换成功，其余必须返回未切换，观测、裁决、重设档位表之间不得读到半更新状态；容量上档位表条数受 `MaxRungs` 限制；快照与重启上恢复必须是整份生效，不得让半份状态落地。状态未变化时 `Decide` 不得反复切换。

验收要求：`go test ./... -count=1` 全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发裁决与状态恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./... -count=1
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-c-07`
- 实现文件：`abr_switch_arbiter.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`SwitchDecision`

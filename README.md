# 音频声部池的抢占配额与淡出回收

## 题面

混战场景一开大招，音频线程就开始卡顿并伴随爆音：同一时刻进场的技能音效超过声部池容量后，新的施法音被直接吞掉；有几次更奇怪，被顶掉的音效还在淡出，同一个槽位就被新音效复用，斜坡没走完就硬切，听感上是一声脆响；战斗结束后长时间在线的老声部一直占着槽位，优先级更高的新音效反而抢不到。

需要补齐 gsb/batch53-go-game-c-01 中 voice_steal_arbiter.go 的 Voice（核心类型 Voice），包名 task，只用标准库。签名如下，不得修改：

```go
func NewVoice(caps PoolCaps) *Voice
func (v *Voice) Acquire(req VoiceRequest) (VoiceID, error)
func (v *Voice) Steal(victim VoiceID, rampMs int) error
func (v *Voice) Release(id VoiceID) error
func (v *Voice) SetCapacity(n int) error
func (v *Voice) Tick(nowMs int64) int
func (v *Voice) State(id VoiceID) (VoiceState, bool)
func (v *Voice) Info(id VoiceID) (VoiceInfo, bool)
func (v *Voice) Snapshot() PoolSnapshot
func (v *Voice) Restore(snap PoolSnapshot) error
func (v *Voice) Stats() PoolStats
func (v *Voice) Capacity() int
func (v *Voice) NowMs() int64
```

故障单要求落地下面这些行为：

① PoolCaps 的 Capacity 小于等于 0 时按 16、MaxStealsPerTick 小于等于 0 时按 4、DefaultRampMs 小于等于 0 时按 50、MaxPriority 小于等于 0 时按 15 处理。
② Acquire 的 Priority 必须落在 0 到 MaxPriority 之间，AgeMs 不得为负，Volume 必须在 0 到 1 之间，否则返回 ErrInvalidRequest；RampMs 不得为负且不得超过 5000，否则返回 ErrInvalidRamp；非法请求不占槽位也不扣配额。
③ 有空槽时总是取编号最小的空槽，返回的声部号从 1 起严格递增，已释放的编号不再复用。
④ 池满时只在优先级严格低于请求优先级的在用声部里挑牺牲者：先比优先级取最低，再比年龄取最老，优先级与年龄都相同时按槽位号最小的取胜。
⑤ 每次 Tick 最多发起 MaxStealsPerTick 次抢占，超出返回 ErrStealQuotaExhausted；没有可用牺牲者返回 ErrNoVictim。
⑥ 抢占成功后牺牲者进入淡出状态，请求方拿到一个待激活的新号，槽位在斜坡结束前不得复用；斜坡时长取请求里的 RampMs，为 0 时用 DefaultRampMs。
⑦ Steal 手动让一个在用声部淡出，槽位在 Tick 结算前保持占用；对未知声部返回 ErrUnknownVoice，对已在淡出的声部返回 ErrVoiceBusy。
⑧ Release 只接受在用声部并立即释放槽位，释放淡出中的声部返回 ErrVoiceBusy；Tick 的时钟只增不减，结算所有到期斜坡并返回完成数量，同时把本 tick 的抢占计数清零。
⑨ SetCapacity 只接受 1 到 256，越界返回 ErrInvalidCapacity；扩容新增空槽，缩容时超出新容量的高槽位立即腾空，其中正在淡出的高槽位是立即释放还是等斜坡走完由实现决定。
⑩ Snapshot 深拷贝槽位，包含淡出中的牺牲者与待激活的新号；Restore 校验槽位号连续、声部号唯一且小于 NextID、空槽无号、淡出槽必须带待激活号，不合法返回 ErrBadSnapshot 且不改动当前状态；恢复后斜坡结束时间与抢占计数逐项一致。
⑪ 淡出斜坡未结束时再次对同一槽位发起 Steal 必须报错，是否把已经扣掉的抢占配额回滚由实现决定。

硬约束：Acquire、Steal、Release、Tick 会被音频线程与游戏线程并发调用，候选选择、标记淡出、分配新号与配额扣减必须在同一临界区内完成，任何一次并发 Acquire 都不能让在用声部数超过容量，也不能把两个新号分到同一槽位；容量、每 tick 抢占次数与最大优先级都是硬上限，超限只能拒绝，不允许覆盖正在淡出的槽位；快照与恢复期间不得出现只写了一半的分配状态。

验收：go test ./... 15 条必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发与快照恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-c-01`
- 实现文件：`voice_steal_arbiter.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`Voice`

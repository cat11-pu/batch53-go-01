# 技能充能层、冷却组共享锁与离线补算

## 题面

周四的团本开荒里，同一套技能在客户端显示还能放两次，服务端只认一次；几个共用冷却组的爆发技能在同一毫秒被连续点下，两个都进了冷却，实际只有一个打出去。更麻烦的是维护重启之后，所有角色的充能层数直接从满层开始，和下线前对不上，玩家群里已经开始传卡充能。问题集中在 gsb/batch53-go-game-a-03 的 skill_charge_scheduler.go，主类型 SkillCharge（充能簿以 ChargeBook 名字对外使用），注册、推进、施放与落盘恢复都还没有打通。调用方按以下签名使用：NewChargeBook(cfg ChargeConfig) *ChargeBook、Register(skill SkillID, spec ChargeSpec) error、Advance(now int64) []RechargeEvent、Cast(skill SkillID, now int64) (ChargeCost, error)、Charges(skill SkillID) int、GroupLocked(group GroupID, now int64) bool、Reset(skill SkillID) error、NextRecharge(skill SkillID) (int64, bool)、LastSettled() int64、Snapshot() ChargeSnapshot、Restore(snap ChargeSnapshot) error、Skills() []SkillID、Warnings() int。

需要落地的行为：

① Register 校验充能上限必须大于零、回复周期必须为正、冷却时长不得为负，任一不满足返回 ErrBadSpec；同一技能重复注册返回 ErrSkillExists；技能数达到 MaxSkills 返回 ErrSkillLimit；注册成功的技能以满层开局，Skills 按注册顺序返回。
② Cast 在一次原子操作里完成扣层、占用冷却组与返回结算信息：成功后层数减一，ChargeCost 带剩余层数、所属冷却组与锁定到期时刻；层数为零时返回 ErrNoCharge，未知技能返回 ErrUnknownSkill。
③ 冷却组非空的技能施放成功后整组进入锁定，锁定期间 GroupLocked 为真；到达到期时刻起恢复正常，可以再次施放。
④ 多个技能共用同一冷却组时，只有先完成施放的技能拿到锁，后到的施放请求必须拿到确定的组冲突错误码，不能扣层也不能留下回复事件。
⑤ 从满层施放不会刷新回复锚点；施放失败时层数、锚点与锁定状态一律保持原样，不允许出现扣了层却没打出去的情况。
⑥ 回复按固定周期整数推进：Advance 跨过多个周期时一次补齐，但补到上限即止，溢出的层数直接丢弃，不排队也不补发事件。
⑦ Advance 返回本次实际回复的事件列表，按技能注册顺序排列，每条带技能、发生时刻与回复后的层数；没有任何回复时返回空列表而不是错误。
⑧ 充能满时 NextRecharge 返回 false，锚点清零；未满时返回下一次回复时刻；LastSettled 始终等于最近一次结算的 now。
⑨ Advance 传入的时刻早于上次结算时刻时按零推进处理：不回复、不改锚点、不推进结算时刻，只把告警计数加一，Warnings 可读。
⑩ Reset 把技能恢复为满层并清掉回复锚点，未知技能返回 ErrUnknownSkill；Reset 只作用于目标技能，不影响其它技能。
⑪ Snapshot 落盘结算时刻与每个技能的层数、锚点、锁定到期时刻；Restore 校验技能已经注册、层数在零到上限之间、锚点非负，任一不符返回 ErrBadSnapshot 并保持原状态。
⑫ 重启后先 Restore 再 Advance，按上次结算时刻离线补算，补算同样受上限约束，溢出部分不补，恢复后的事件时刻与离线期间的真实周期对齐。

硬约束：Cast 与 Advance 会被战斗协程和定时器同时调用，扣层、组锁占用与锚点推进必须落在同一临界区，不能出现两边都判断到有层数然后各扣一次；层数上限、技能数上限、单次补算层数都是硬上限。验收：go test ./... 的 15 条测试必须全部通过，测试不得修改、跳过或按固定输入写死；并发与重启补算自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-a-03`
- 实现文件：`skill_charge_scheduler.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`SkillCharge`（对外名称 `ChargeBook`）

维护后第一晚就有玩家反馈体力算错：离线十小时后上线只回了三点，客服核对发现系统只按最后一次心跳补算；另一名玩家连续消耗时界面短暂显示负数，随后又跳回正常值；跨时区重启之后，几名玩家的体力被重置成满值，恢复进度全丢；运营在后台还看到同一玩家两次结算之间的余额跳变对不上，补偿工单已经排到下周一。相关实现位于 gsb/batch53-go-game-a-19 的 stamina_regen_clock.go，包名 task，类型 StaminaPool。请按下列契约补齐结算、恢复与上限调整。

关键签名保持逐字一致：
NewStaminaPool(cfg StaminaConfig) *StaminaPool
(p *StaminaPool) Current(player PlayerID, now UnixMilli) int
(p *StaminaPool) Consume(player PlayerID, amount int, now UnixMilli) error
(p *StaminaPool) Grant(player PlayerID, amount int) (int, error)
(p *StaminaPool) Advance(now UnixMilli) []RegenEvent
(p *StaminaPool) SetCap(player PlayerID, limit int) error
(p *StaminaPool) Snapshot(player PlayerID) StaminaState
(p *StaminaPool) Restore(state StaminaState) error
(p *StaminaPool) Warnings(player PlayerID) int
(p *StaminaPool) Cap(player PlayerID) int

行为与边界：
一、新玩家以配置上限满体力开始，Current 只读，只按锚点与当前时刻推算，不写入状态、不创建记录，也不触发任何恢复事件。
二、每 RegenSeconds 秒恢复一点，恢复锚点只在满体力或首次消耗时重置；连续消耗不额外重置锚点，避免玩家在秒级反复点击时刷出额外的恢复点。
三、Advance 结算到 now，为每个有恢复的玩家返回一条事件，事件按玩家 ID 升序排列，事件里的 At 就是本次结算时刻；满体力的玩家不产生事件，结算后的锚点跟随到已经结算的时间。
四、离线补算最多补到上限，单次补算点数不超过 MaxCatchUp，超出预算的部分直接丢弃，不允许留到下一次调用继续补。
五、消耗先结算到 now 再扣减，余额不足时整笔拒绝并返回 ErrInsufficientStamina，不允许先扣一部分再报错。
六、消耗数量非正返回 ErrInvalidAmount，当前值与锚点都保持不变。
七、Grant 只把当前值抬到上限并返回新值，不触发恢复结算，非正数量返回 ErrInvalidAmount，溢出上限的部分直接丢弃。
八、SetCap 调整单个玩家的上限，非正上限返回 ErrInvalidCap；上调后按新上限继续恢复，下调时超出部分的保留与后续恢复需要给出明确且一致的行为，不能出现上限刚被下调又立刻回填的抖动。
九、时间回拨按零恢复处理，并累计一次时钟告警，余额保持不变，锚点回退到回拨后的时刻，后续按新锚点继续结算。
十、状态按玩家保存，可以导出与恢复，重启后从最后锚点继续补算，恢复前后相同输入必须得到相同余额。
十一、消耗、恢复、上限调整并发执行时，同一玩家的余额不得出现负数或超过上限，事件里的当前值必须是结算之后的真实值。

硬约束：消耗与恢复必须在同一原子操作里结算，读改写不能拆成两步；时钟回拨与单次补算上限必须严格生效；导出状态恢复后继续补算的结果必须与不重启时一致，单次补算预算也不能因为重启被悄悄重置。

验收：go test ./... 的 15 条用例必须全部通过，不得修改测试、不得跳过、不得针对固定输入写死；并发与恢复自行验证；只提交本地实现。

## 运行方式

```bash
go test ./... -count=1
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-a-19`
- 主文件：`stamina_regen_clock.go`
- 包名：`task`
- 测试入口：`tests/test_stamina_regen_clock_test.go`（同样是 `package task`，通过 `impl "gsb/batch53-go-game-a-19"` 导入被测包）

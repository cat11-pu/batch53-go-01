签到活动上线第二天，客服同时收到三类投诉：凌晨三点签到的玩家被算成前一天，连签从七天掉回一天；一名玩家把周期第一天用补签补掉之后，连签计数直接错乱；还有玩家在同一个自然日刷新页面重复签到，记录里多出一条，奖励发了两份。活动策划核对后台时还发现补签消耗没有随次数递增，几名玩家用最低价格把整周的空档全部补齐，付费礼包的销量直接被冲掉。相关实现位于 gsb/batch53-go-game-a-20 的 signin_cycle_tracker.go，包名 task，类型 SignInCycle。请按下列契约补齐签到、补签、周期与截止时间。

关键签名保持逐字一致：
NewSignInCycle(cfg SignInConfig) *SignInCycle
(s *SignInCycle) SignIn(player PlayerID, now UnixMilli) (SignInResult, error)
(s *SignInCycle) MakeUp(player PlayerID, day DayIndex, now UnixMilli) error
(s *SignInCycle) Cycle(player PlayerID, now UnixMilli) CycleView
(s *SignInCycle) Reset(player PlayerID) error
(s *SignInCycle) Deadline(player PlayerID) UnixMilli
(s *SignInCycle) History(player PlayerID) []SignInRecord
(s *SignInCycle) DayOf(now UnixMilli) DayIndex
(s *SignInCycle) Signed(player PlayerID, day DayIndex) bool

行为与边界：
一、日界按服务器时区 04:00 切分：给定毫秒时刻先加 ZoneOffsetMinutes，再减去 CutoffMinutes，按整天取整得到日键，同一日键内的任意时刻归同一天。
二、同一日重复签到返回 AlreadySigned 为真、奖励为零，不新增记录也不改变连签与档位。
三、连签按连续日键递增，漏签一天使连签归零，但本周期已经达到的档位不回退，后续连签超过旧档位时才继续抬升。
四、档位等于本周期内达到的最高连签天数，奖励按档位乘以十发放，重复签到不发奖。
五、周期长度固定，跨周期后 DayOfCycle 从 1 重新计数，档位与连签分别重置；跨月边界的一天只归属一个周期，连续两次跨周期请求也必须给出稳定结果。
六、补签只能补当前周期内、早于今天的日键，其它情况返回 ErrMakeUpOutOfCycle 或 ErrInvalidDay，未来日期不得补签。
七、补签次数受 MakeUpLimit 限制，超出返回 ErrMakeUpLimit；补签消耗按基础值加次数步进递增，由 CycleView 的 MakeUpCostNext 暴露。
八、补签与正常签到共用同一玩家日键记录，同一天不会出现两条记录；补签恰好补周期第一天（空档）时对连签的影响需要给出明确且一致的处理。
九、History 按日键升序返回，包含日键、时间戳与补签标记，未签到的日期不得出现在记录里。
十、Reset 清空该玩家的全部记录与档位，Deadline 返回最近一次活动之后的下一个 04:00 服务器时区时刻。
十一、并发签到同一玩家同一天只落一条记录，其余请求按已签返回，连签与奖励只推进一次。

硬约束：签到与补签必须在同一临界区内完成记录写入与连签推进，同一天的两条请求不能都按首次签到记账；日键在同一自然日内必须唯一；周期重置与档位回退规则必须精确，不得为了通过用例把连续签到当成特例。

验收：go test ./... 的 15 条用例必须全部通过，不得修改测试、不得跳过、不得针对固定输入写死；并发与跨周期自行验证；只提交本地实现。

## 运行方式

```bash
go test ./... -count=1
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-a-20`
- 主文件：`signin_cycle_tracker.go`
- 包名：`task`
- 测试入口：`tests/test_signin_cycle_tracker_test.go`（同样是 `package task`，通过 `impl "gsb/batch53-go-game-a-20"` 导入被测包）

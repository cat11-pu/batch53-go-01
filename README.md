# 赛季段位积分的逐局增减、晋升双条件与赛季重置的幂等结算

## 题面

赛季最后一天的晚上，排行榜接连出现解释不了的数据：同一场对局被客户端补报了三次，积分跟着涨了三遍；有玩家在青铜段位赢一局加二十分，升到白银之后赢一局还是二十分，跟他段位对应的系数完全没有生效；更奇怪的是有人连胜两局直接从青铜跳到黄金，中间的段位像是被吞掉了；赛季结算按钮被误点两次，奖励邮件发了两轮；管理员执行赛季重置后，几名老玩家的历史最高段位直接清零。运营把这几个玩家的对局流水拉出来逐条比对，确认对局结果本身没错，出问题的是积分记账和赛季结算这一段。

需要处理的是模块 gsb/batch53-go-game-a-08 下的 season_rating_ledger.go，包名 task，积分值类型是 SeasonRating，账本类型是 SeasonLedger。对外契约如下，签名不得改动：

```go
func NewSeasonLedger(cfg SeasonConfig) *SeasonLedger
func (l *SeasonLedger) ApplyMatch(res MatchResult) (RatingDelta, error)
func (l *SeasonLedger) Rating(player PlayerID) SeasonRating
func (l *SeasonLedger) Tier(player PlayerID) Tier
func (l *SeasonLedger) Promote(player PlayerID, now int64) (bool, error)
func (l *SeasonLedger) Settle(season SeasonID) ([]SeasonAward, error)
func (l *SeasonLedger) Reset(season SeasonID) error
func (l *SeasonLedger) Best(player PlayerID) Tier
func (l *SeasonLedger) Matches(player PlayerID) int
func (l *SeasonLedger) Season(player PlayerID) SeasonID
func (l *SeasonLedger) Awards(season SeasonID) []SeasonAward
func (l *SeasonLedger) Protection(player PlayerID) int
```

需要落地的行为与边界共十二条：

一、对局缺少编号或玩家时 ApplyMatch 返回 ErrInvalidMatch，账本不得写入任何字段。
二、同一对局编号重复提交必须幂等：返回首次的积分增量并把 Applied 置为 false，积分与场次都不再变化。
三、胜局按 WinPoints 加分，负局按 LossPoints 扣分，积分下限为零，RatingDelta 如实回填变化前后与段位。
四、加减分系数按段位序号加一，最低段为一倍，段位越高端内变动越大；跨段位边界后的下一局立即按新段位系数计算。
五、晋升需要积分与保护局数双条件：积分达到下一段位阈值且保护局数为零才升段，条件不足返回 false 且不改变段位，已在最高段返回 ErrTierBoundary。
六、掉段有三局保护期：跌破当前段位阈值时先进入保护期，保护期内不掉段；保护局数按局消耗，保护期结束后再次跌破阈值时重新计满三局。
七、同一玩家在一个 tick 内连赢两局导致跨两级晋升时，必须逐级记账，每一级按各自系数结算，不能一次跳级抹掉中间段位。
八、Settle 在同一赛季内只能成功一次，重复结算返回 ErrSeasonSettled，返回的奖励列表按玩家编号升序。
九、赛季结算与最后一局提交存在先后竞争：结算快照一旦生成，迟到的对局不得改写已结算数据，只能归属下一个赛季。
十、Reset 必须先完成结算，未结算返回 ErrSeasonOpen；Reset 本身幂等，重复调用返回 nil。
十一、Reset 清空当前积分与段位，但保留历史最好段位快照，Best 在重置后仍返回旧值。
十二、积分与段位按玩家相互隔离，Matches 与 Season 可随时查询；结算期间读取到的必须是结算前快照，不得读到半更新的中间状态。

硬约束：ApplyMatch 可能被多个协程并发调用，同一玩家的积分累加必须原子，同一对局编号只能生效一次；结算与重置要求快照语义，重启后按分片还原的数据必须与结算前一致；赛季结算结果不可回退。验收以 go test ./... 为准，十五条用例必须全过；不得改动、跳过或按固定输入写死；并发提交与结算顺序自行验证；只做本地实现，不引入外部依赖。

## 运行方式

在任务包根目录执行：

```bash
go build ./...
go vet ./...
go test ./... -count=1
```

测试文件位于 `tests/test_season_rating_ledger_test.go`，与实现同属 `task` 包。

## 模块信息

- 模块路径：`gsb/batch53-go-game-a-08`
- 包名：`task`
- 实现文件：`season_rating_ledger.go`
- 测试文件：`tests/test_season_rating_ledger_test.go`

本赛季结算前一天，排行榜页面出现两处异常：两名分数完全相同的玩家一个显示第 1、一个显示第 2，而同分段后面玩家的名次直接从 3 开始跳号；另一名玩家重新登录后提交了一次低于个人最好的分数，榜上成绩被改小，之前的达成时间也丢了。运维还发现榜单在结算瞬间刷新时，翻页出现了同一条记录重复出现、下一页少一条的情况，客服只能逐个玩家手工核对名次。相关代码位于 gsb/batch53-go-game-a-17 的 leaderboard_tie_breaker.go，包名 task，行结构是 LeaderboardRow，榜单类型 Board。请按下列契约补齐排序、名次、容量与翻页。

关键签名保持逐字一致：
NewLeaderboard(cfg BoardConfig) *Board
(b *Board) Submit(score Score) (RankChange, error)
(b *Board) RankOf(player PlayerID) (Rank, bool)
(b *Board) Top(n int) []LeaderboardRow
(b *Board) Page(cursor Cursor, size int) (PageResult, error)
(b *Board) Trim(keep int) int
(b *Board) Snapshot(gen Gen) BoardSnapshot
(b *Board) Best(player PlayerID) (int64, bool)
(b *Board) Size() int
(b *Board) Gen() Gen

行为与边界：
一、排序键依次为分数降序、达成时刻升序、玩家 ID 升序；同分同名次并按压缩名次给出，前三名分数相同时名次是 1、1、3。
二、同一玩家只保留最高分：提交低于已有成绩的分数不改变榜单内容，也不改动达成时刻；提交相同分数同样保持首次达成时刻不变。
三、榜容量固定，跌出榜尾的玩家后续查询返回未上榜，但个人最好成绩仍可单独查到，重新提交时按最好成绩参与比较。
四、Trim(keep) 把榜单裁剪到前 keep 名并返回被移除的人数，被裁掉的人同样保留个人最好成绩。
五、Top(n) 返回至多 n 行且按名次顺序排列，n 超过容量时按容量截断，空榜返回空切片。
六、Page 按游标与页大小翻页，页大小非正返回 ErrInvalidPageSize；游标越过末页时返回空页且 HasMore 为假。
七、分页游标绑定快照代号与偏移，翻页期间发生的提交、裁剪不得让某一页重复或漏掉记录；快照代号失效时返回 ErrSnapshotExpired。
八、每次改变榜单内容的操作推进内部代号，Gen 可查询当前代号，快照按调用方给定的代号登记，代号只增不减。
九、榜尾同分者被后来者挤占时，后达成的一方先出局，先达成者保留榜位。
十、并发提交下名次与容量不变式必须成立：不得出现重复玩家、跳号名次或超出容量。
十一、快照与分页读取不得被并发写入撕裂，读到的必须是某一个完整版本。

硬约束：提交、裁剪、快照必须并发安全；分页基于快照代号读取，中途更新不得影响已经开始的翻页；容量上限、裁剪人数与代号推进次数必须精确，不得为了凑够行数放宽容量。

验收：go test ./... 的 15 条用例必须全部通过，不得修改测试、不得跳过、不得针对固定输入写死；并发与翻页一致性自行验证；只提交本地实现。

## 运行方式

```bash
go test ./... -count=1
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-a-17`
- 主文件：`leaderboard_tie_breaker.go`
- 包名：`task`
- 测试入口：`tests/test_leaderboard_tie_breaker_test.go`（同样是 `package task`，通过 `impl "gsb/batch53-go-game-a-17"` 导入被测包）

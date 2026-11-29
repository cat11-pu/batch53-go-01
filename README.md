# 字幕批量修正把时间轴改坏了

## 题面

上一版的字幕批量修正工具在交付前被退了回来：运营把整条中文字幕轨整体后移两秒，末尾几条片尾字幕直接被推到轨道之外；把时间轴按两倍拉长之后，最早一条字幕的起点算成了负数，播放器读到负时间戳，整条轨渲染成空白；还有一次同一个修正指令被重试了三遍，每条字幕被平移了三次。更麻烦的是两条相邻字幕的间隔被压得很短，审核肉眼看不出来，播出时两条字幕同时压在画面上。请到 `gsb/batch53-go-game-c-09` 的 `subtitle_timeline_rewriter.go` 里把 `Timeline` 修到可用，包名 `task`，调用方按下面的签名使用：`NewTimeline(cfg TimelineConfig) *Timeline`、`Upsert(cue Cue) error`、`Remove(id string) error`、`Cues() []Cue`、`Count() int`、`Span() time.Duration`、`Shift(delta time.Duration) (Applied, error)`、`Scale(anchor time.Duration, factor float64) error`、`ResolveOverlaps(minGap time.Duration) int`、`Apply(op TimelineOp) (Result, error)`、`Validate() []Issue`、`Clamped() int`、`HasApplied(opID string) bool`、`Snapshot() TimelineSnapshot`、`Restore(s TimelineSnapshot) error`。

需要落实的行为：

1) `Upsert` 校验：ID 为空、`End` 小于等于 `Start`、`Start` 为负返回 `ErrBadCue` 且不入轨；同 ID 视为替换，不增加条数；`Cues` 按起点升序返回副本，`Span` 返回最大终点减最小起点。
2) 容量：新 ID 超过 `MaxCues` 返回 `ErrOutOfRange`；总跨度超过 `MaxSpan` 同样返回 `ErrOutOfRange` 且不落库。
3) `Shift` 对未锁定字幕整体平移，返回台账 `Shifted`、`Clamped`、`Skipped`；起点为负时钳到 0 并保留原时长，同时计入本次台账与累计 `Clamped()`。
4) `Scale` 以 `anchor` 为锚点按 `factor` 同时缩放起点与终点，`factor` 小于等于 0 返回 `ErrBadScale`；缩放后起点为负仍然钳到 0，钳制在缩放之后执行，不得先钳后缩。
5) 任何会让总跨度超过 `MaxSpan` 的操作整体拒绝并返回 `ErrOutOfRange`，已生效的字幕不得被改掉一半。
6) `ResolveOverlaps` 先按起点排序，短于 `MinDuration` 的字幕延长到 `MinDuration`，再把与前一条间隔不足 `minGap` 的字幕整体后移，返回被调整（含延长与后移）的条数；间隔恰好等于 `minGap` 时视为合法，不再后移。
7) 锁定字幕不参与平移与缩放，只按跳过计数；区间平移跨过锁定标记字幕时跳过该条，其余字幕的位置不受影响。
8) `Validate` 逐条返回问题：负起点、空区间、短于最小时长、与前一条间隔不足最短间隔，重叠问题记在后一条字幕上；没有问题时返回空结果。
9) `Apply` 按 `OpID` 幂等：同一 `OpID` 第二次及以后只返回 `Replayed` 为 true、`Changed` 为 0，不再二次位移；`OpID` 为空或 `Kind` 未知返回 `ErrBadOp`，失败的操不得记为已生效。
10) `Snapshot` 导出字幕、已生效的操作标识与钳制计数；`Restore` 对空 ID、重复 ID、`End` 小于等于 `Start`、负计数返回 `ErrBadSnapshot` 且不改变现有状态，恢复后重放同一操作标识仍然必须幂等。

硬约束：幂等与顺序上，同一操作标识无论重放多少次只能位移一次，恢复之后也不能例外；并发与原子性上，多个调用同时重放同一操作只能有一次真正生效，其余按重放返回，任何失败的操作都不得留下半份修改；容量上条数与总跨度双上限必须严格守住；快照与重启上恢复必须整份生效。

验收要求：`go test ./... -count=1` 全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发重放与恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./... -count=1
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-c-09`
- 实现文件：`subtitle_timeline_rewriter.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`Timeline`

# 视频帧跟不上音频主时钟

## 题面

短视频播放端切到蓝牙耳机后出现了三类对不上的现象：画面比声音慢半拍，声音已经播到第三句，画面还停在第二句的口型；切到后台再回前台，同一帧被连续画了两次，观众的截图里能看到重复的编号；弱网时积压的视频帧越排越多，播放器内存一路上涨，直到整段卡死。值班同学把这些现象归到视频帧对音频主时钟的跟随逻辑上：主时钟只认已播音频样本数，视频帧按 PTS 排队，迟到多少就按档位处理。请到 `gsb/batch53-go-game-c-08` 的 `render_clock_follower.go` 里把 `RenderClockFollower` 修到可用，包名 `task`，调用方按下面的签名使用：`NewRenderClockFollower(cfg FollowerConfig) *RenderClockFollower`、`Enqueue(frame VideoFrame) error`、`Next(masterSamples int64) (VideoFrame, Action, bool)`、`SetDriftTiers(t1, t2 time.Duration) error`、`Rebase(masterSamples int64) error`、`Drift() time.Duration`、`Dropped() int`、`Evicted() int`、`Adjusted() int`、`Presented() int`、`Blanks() int`、`Rebases() int`、`Pending() int`、`Snapshot() FollowerSnapshot`、`Restore(s FollowerSnapshot) error`。

需要落实的行为：

1) `Enqueue` 校验：ID 为空、PTS 为负、Duration 非正返回 `ErrBadFrame` 且不入队；合法帧按 PTS 升序插入槽位队列。
2) 同一 ID 重复入队、或该 ID 已经呈现过，返回 `ErrDuplicateFrame`；一帧只能呈现一次。PTS 相同的两帧按入队先后稳定呈现，不得因为排序实现而互换。
3) `Next` 把 `masterSamples` 按 `SampleRate` 折算成主时钟时间，与队首 PTS 比较：迟到量不超过 `TierSlow` 时直接呈现，返回 `ActionRender`，`Presented` 加一。
4) 迟到量大于 `TierSlow` 且不超过 `TierHard` 时仍然呈现，但计入 `Adjusted` 作为微调，呈现位置按主时钟对齐，返回 `ActionRender`。
5) 迟到量超过 `TierHard` 时丢弃队首，`Dropped` 加一，累计漂移增加这一帧的迟到量，返回 `ActionDrop`，该帧之后不得再出现。
6) 累计漂移超过 `DriftBudget` 时自动重锚：尚未呈现的帧整体后移同样的时间量，漂移归零，`Rebases` 加一；重锚只作用于尚未呈现的帧，正在呈现中的那一帧不回填丢弃计数。
7) `Rebase` 手动重锚：`masterSamples` 为负返回 `ErrBadClock`；成功时把累计漂移一次性清掉并对齐未呈现帧，`Rebases` 加一。
8) `SetDriftTiers`：t1 非正或 t2 小于等于 t1 返回 `ErrBadTiers`，成功则立即替换阈值；阈值始终按时间量纲解释，主时钟退回墙钟源时调用方要把墙钟折算成样本位置再传入，阈值不得按采样率放大或缩小。
9) 队列帧数超过 `MaxQueued` 时淘汰 PTS 最小的帧，计入 `Dropped` 与 `Evicted`；PTS 跨度超过 `MaxSpan` 时从最小端继续淘汰，直到跨度落入上限。
10) 队列取空后，若距上一帧呈现位置达到 `BlankGap`，`Next` 返回 `ActionBlank` 补一个空白槽并把上一帧呈现位置前移一个 `BlankGap`，`Blanks` 加一；否则返回 `ActionWait` 且 ok 为 false。补位只允许插入空白槽，不得伪造视频帧。
11) `Snapshot` 导出队列、阈值、漂移与全部计数；`Restore` 对负 PTS、非正 Duration、负计数、非法阈值返回 `ErrBadSnapshot` 且不改变现有状态，恢复后队列顺序、漂移与计数必须与导出时一致。

硬约束：并发与原子性上，多个 goroutine 同时调用 `Next` 时同一帧只能被呈现一次，队列长度、呈现计数与丢弃计数必须自洽，不得读到半更新的槽位；容量上帧数与 PTS 跨度双上限必须严格守住，淘汰顺序固定为最旧优先；快照与重启上恢复必须整份生效，半份状态不得落地。

验收要求：`go test ./... -count=1` 全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发呈现与状态恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./... -count=1
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-c-08`
- 实现文件：`render_clock_follower.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`RenderClockFollower`

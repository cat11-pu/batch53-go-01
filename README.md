# 声部交叉淡变在取消与重入时爆音

## 题面

上一版直播混音的声部切换被音频组打了回来：从主持声部切到嘉宾时，切换点两侧的响度差了一截，检测到两条声部的增益平方和在一段时间里明显小于一；主持人临时取消切换，声音瞬间弹回原声部，监听里能听到一下爆音；紧接着又反向重开同一次切换，原斜坡与新斜坡各走各的，两条声部的总能量叠成了一倍半。请到 `gsb/batch53-go-game-c-10` 的 `crossfade_ramp_scheduler.go` 里把 `Ramp` 修到可用，包名 `task`，调用方按下面的签名使用：`NewRamp(cfg RampConfig) *Ramp`、`Begin(from, to VoiceID, durSamples int, curve CurveKind) (RampID, error)`、`Advance(n int) ([]GainPair, error)`、`Cancel(id RampID) error`、`SetCurve(k CurveKind) error`、`Active() int`、`Completed() int`、`Canceled() int`、`Position(id RampID) (int, bool)`、`Ramps() []RampState`、`Snapshot() RampSnapshot`、`Restore(s RampSnapshot) error`。

需要落实的行为：

1) `Begin` 校验：`From` 与 `To` 相同或任一为空返回 `ErrBadVoices`；`durSamples` 为负或超过 `MaxDurSamples` 返回 `ErrBadDuration`；曲线未知返回 `ErrBadCurve`。`durSamples` 为 0 时斜坡立即完成，`Begin` 返回成功并计入 `Completed` 但不出现在存活集合里；为 1 时在第一次 `Advance(1)` 完成，不得触发除零。
2) 存活斜坡数达到 `MaxActive` 时新的声部对返回 `ErrTooManyRamps`；同一对声部不分方向重入时替换旧斜坡并发放新的斜坡标识，不增加存活数，也不计入 `Completed` 或 `Canceled`。
3) 每条斜坡从相位 0 走到相位 π/2：`From` 增益等于相位余弦、`To` 增益等于相位正弦，任一点两条增益的平方和为 1，容差 1e-9。
4) 进度 t 等于已推进样本数除以总样本数并钳到 0 到 1；`CurveLinear` 的阶段进度就是 t，`CurveEqualPower` 的阶段进度是 sin(t·π/2)，相位等于阶段进度乘以 π/2。
5) `Advance` 把每个存活斜坡推进 n 个样本并按标识升序返回增益；n 为负返回 `ErrBadAdvance` 且不推进；n 为 0 返回当前增益且不推进；推进到或超过总样本数的斜坡当拍返回 `Done` 且增益为终值，随后从存活集合移除。
6) 正常走完的斜坡计入 `Completed`，终值 `From` 为 0、`To` 为 1；已完成斜坡的标识再查询位置必须返回未找到。
7) `Cancel` 把斜坡改成反向回退：保持当前增益不跳变，用已推进的样本数作为回退长度，相位从当前值线性回到 0；回退完成时 `From` 为 1、`To` 为 0 并计入 `Canceled`；未知标识返回 `ErrUnknownRamp`。
8) 同一对声部重入新斜坡时继承当前两条增益作为起点，旧斜坡被接管后不再出现在返回结果里，新斜坡的起点相位取当前增益对应的相位。
9) 取消后立刻反向开始新斜坡时，新斜坡必须从取消瞬间的增益接上，不得回到 1 或 0 重新起跳，两条增益的平方和在接管点仍然为 1。
10) `SetCurve` 只影响之后新建的斜坡，已经在飞的斜坡保持创建时的曲线；未知曲线返回 `ErrBadCurve`。
11) `Snapshot` 导出存活斜坡、下一个标识、默认曲线与两个计数；`Restore` 对未知曲线、总样本数非正、已推进样本数越界、计数为负返回 `ErrBadSnapshot` 且不改变现有状态，恢复后相位、位置与计数必须与导出时一致。

硬约束：并发与原子性上，多个调用同时 `Advance` 时推进总量必须守恒，标识分配不得重复，`Begin` 与 `Cancel` 不得读到半更新的斜坡集合；容量上存活斜坡数与单斜坡样本数双上限必须严格守住；快照与重启上恢复必须整份生效，半份状态不得落地。

验收要求：`go test ./... -count=1` 全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发推进与恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./... -count=1
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-c-10`
- 实现文件：`crossfade_ramp_scheduler.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`Ramp`

# 直播流 33 位时间戳回绕与不连续的展开异常

## 题面

直播频道的播放器上线新版本后出现一类时间戳故障：同一路流在整点前后播放时间线突然倒退两秒，字幕跟着闪回；打包侧送来的节目时钟与显示时间戳在 33 位计数器回绕处对不上，接收端解码时把回绕当成乱序，丢掉了整整半分钟的画面帧；切换码率之后，时间线又出现一次约二十六小时的跳变，直到进程重启才恢复。问题收口在 gsb/batch53-go-game-c-13 的 pts_wrap_unwrapper.go 里，包名 task，核心类型 Timestamp，调用方按下面的签名使用：NewTimestamp(cfg TimestampConfig) *Timestamp、Unwrap(pts33 uint64) (int64, error)、ObserveProgramClock(pcr33 uint64) error、SetWrapEpoch(epoch int64) error、MarkDiscontinuity() error、Offset() int64、Regressions() int、Discontinuities() int、WrapBase() int64、Snapshot() UnwrapSnapshot、Restore(s UnwrapSnapshot) error。

需要落实的行为：

1. Unwrap 只接受小于 WrapPeriod 的原始值，越界返回 ErrBadPTS；第一个样本按 int64(pts33) 加 WrapBase 减 Epoch 再减 PCR 基准输出，并记为时间线锚点，不做跳变检查。
2. 相邻原始差值的绝对值小于半周期时按正常样本处理，展开值必须严格大于上一次输出，否则按乱序分支处理。
3. 差值不大于负半周期时判定为回绕，把 WrapBase 累加一个 WrapPeriod 后重新展开；累加结果超过 MaxWrapBase 返回 ErrWrapBaseExceeded。
4. 回绕后的展开值相对上一次输出的跳变超过 MaxJump 返回 ErrJumpTooLarge，状态保持不变。
5. 乱序样本沿用上一次的展开值返回，Regressions 加一；累计超过 RegressionTolerance 之后返回 ErrOutOfOrder。
6. 差值恰好等于正负半周期时的归属必须在实现里固定，不允许同一序列两次运行给出不同结果。
7. MarkDiscontinuity 之后的第一样本作为新锚，输出取展开值与上次输出加一的较大者，保证时间线不回退；Discontinuities 计数加一。
8. 不连续标记紧跟在一个回绕样本之后时，回绕基数与重锚只能生效一次，不得叠加修正。
9. ObserveProgramClock 只接受小于 WrapPeriod 的节目时钟，首次调用设定基准并让之后的时间线相对它展开；Offset 返回 WrapBase 减 Epoch 再减 PCR 基准。
10. SetWrapEpoch 立即改变偏移；若下一样本展开后不大于上次输出，返回 ErrTimelineBackwards 并跳过该样本。
11. 同一进程里多条轨道各自持有 Timestamp 时，对一条轨道设置 epoch 不得影响其它轨道。
12. Snapshot 导出上次原始值、展开值、回绕基数、乱序与不连续计数、锚点状态、Epoch 与 PCR 基准；Restore 整份替换状态，计数为负或原始值越界返回 ErrBadSnapshot，且不改变现有状态。

硬约束：

顺序：时间线必须单调，任何分支都不允许把已经输出的时间值改小，回绕、重锚与基准切换都要走同一条提交路径。
容量：回绕基数与乱序容忍都有硬上限，超限必须显式报错，不允许静默截断或回退到旧值。
恢复：快照重建之后，下一次展开结果必须与未重建时完全一致。

验收：go test ./... -count=1 的 15 条断言全部通过；不得修改或跳过测试，不得按固定输入写死；并发与恢复场景自行验证；只做本地实现。

## 类型

```go
type TimestampConfig struct {
	WrapPeriod          uint64
	MaxJump             int64
	MaxWrapBase         int64
	RegressionTolerance int
}

type UnwrapSnapshot struct {
	LastRaw         uint64
	LastOutput      int64
	LastPCR         uint64
	WrapBase        int64
	Shift           int64
	Regressions     int
	Discontinuities int
	Seen            bool
	PendingReanchor bool
	Epoch           int64
	PCRBase         int64
	HasPCR          bool
}

type Timestamp struct {
	cfg TimestampConfig
}
```

## 运行方式

模块路径 `gsb/batch53-go-game-c-13`，包名 `task`，测试位于 `tests/` 目录。在本目录执行：

```bash
go build ./...
go vet ./...
go test ./... -count=1
```

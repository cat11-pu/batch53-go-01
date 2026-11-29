# 实时音视频通话的回声参考延迟对齐异常

## 题面

客服坐席的实时音视频通话在上周三下午集中出现回声投诉：佩戴耳机的坐席听到自己零点几秒前的声音，免提坐席的残差里夹着明显的拖尾；同一台机器上换成另一款声卡后，延迟估计跳变，之后整整十分钟都没有再收敛；还有一路通话在双方同时说话时，参考缓冲恰好被写满覆盖，之后估计出来的延迟稳定偏大，只能重启进程才恢复。问题收口在 gsb/batch53-go-game-c-12 的 aec_delay_estimator.go 里，包名 task，核心类型 EchoTap，调用方按下面的签名使用：NewEchoTap(cfg AecConfig) *EchoTap、PushReference(pcm []int16) error、PushCapture(pcm []int16) ([]int16, error)、EstimateDelay() (int, float64)、SetDoubleTalk(on bool)、Freeze() error、Unfreeze() error、Capacity() int、WrapCount() uint64、Pending() int、Snapshot() AecSnapshot、Restore(s AecSnapshot) error。

需要落实的行为：

1. PushReference 与 PushCapture 遇到空块返回 ErrEmptyBlock；参考缓冲容量等于 AecConfig.BufferCapacity，超出容量按最旧样本覆盖，每覆盖一个样本 WrapCount 加一，Pending 返回缓冲中尚未被覆盖的有效样本数。
2. 处理任何采集块之前，EstimateDelay 返回 -1 和 0，表示延迟未知。
3. 收到参考与采集之后，在 SearchWindow 个样本的窗口内用归一化互相关求延迟，EstimateDelay 返回的置信度落在 [0, 1] 区间。
4. PushCapture 返回的残差长度必须与输入采集等长；没有参考历史或处于双讲状态时，残差逐样本等于采集，不做相减。
5. Freeze 之后 Snapshot().Frozen 为 true，重复调用按幂等成功；Unfreeze 解除冻结，并把冻结期累计的漂移按 MaxCorrection 一次性应用。
6. 新估计与当前延迟之差超过 DriftThreshold 时按 DriftStep 步进推进，不允许一次瞬切到目标值；单次推进量不超过 MaxCorrection。
7. 置信度低于 ConfidenceFloor 时是否保留旧延迟估计，必须在实现里定死，并且与置信度的上报口径保持一致。
8. 双讲标志与显式 Freeze 同时置位时必须有唯一确定的优先级，两种置位来源不得互相抵消。
9. 参考缓冲刚发生覆盖时，互相关窗口里新旧样本的取用规则必须固定，不得出现半新半旧的窗口参与打分。
10. Snapshot 导出延迟、置信度、WrapCount、冻结与双讲标志以及参考缓冲内容；Restore 整份替换状态，Delay 小于 -1、置信度越界或 Pending 与缓冲长度不一致时返回 ErrBadSnapshot，且不改变现有状态。
11. 冻结期间照常输出残差，但不更新延迟估计；解冻之后从冻结时的估计继续收敛。
12. Capacity 只读返回配置容量，不随写入变化；每帧采集的样本数可以是任意长度，不要求与容量对齐。

硬约束：

并发：PushReference、PushCapture 与 Snapshot 允许被多个采集线程并发调用，环形窗口的读写与 WrapCount 累加必须在同一个临界区内完成，导出的快照不得看到写了一半的窗口。
容量与恢复：参考缓冲容量固定，覆盖只影响最旧样本；快照恢复之后延迟、置信度和覆盖计数必须与导出时一致。

验收：go test ./... -count=1 的 15 条断言全部通过；不得修改或跳过测试，不得按固定输入写死；并发与恢复场景自行验证；只做本地实现。

## 类型

```go
type AecConfig struct {
	BufferCapacity  int
	SearchWindow    int
	DriftThreshold  int
	DriftStep       int
	MaxCorrection   int
	ConfidenceFloor float64
}

type AecSnapshot struct {
	Delay      int
	Confidence float64
	WrapCount  uint64
	Frozen     bool
	DoubleTalk bool
	Pending    int
	Reference  []int16
}

type EchoTap struct {
	cfg AecConfig
}
```

## 运行方式

模块路径 `gsb/batch53-go-game-c-12`，包名 `task`，测试位于 `tests/` 目录。在本目录执行：

```bash
go build ./...
go vet ./...
go test ./... -count=1
```

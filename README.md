# batch53-go-game-c-03

语音直播的转码服务上线后，运营发现解说频道的时长会随开播时间缓慢漂移：一小时的场次比节目单多出几十毫秒，短场次又偶尔少一两个样本，整场回放与字幕始终对不上。主备两路都有同样的现象，重启进程后偏差归零，跑得越久越明显。追查下来，重采样环节每次都按固定步长重新取整，空缓冲与写满时的相位没有接续，声道切换也没有重新对齐帧边界。请补完这个流式重采样器：模块路径 gsb/batch53-go-game-c-03，文件 stream_resampler_phase.go，包名 task，核心类型 Resampler。

接口如下：
NewResampler(cfg Config) (*Resampler, error)
(*Resampler) Configure(inRate, outRate, channels int) error
(*Resampler) Write(pcm []int16) error
(*Resampler) Read(dst []int16) (int, error)
(*Resampler) Flush() error
(*Resampler) Reset() error
(*Resampler) PendingInput() int
(*Resampler) Available() int
(*Resampler) Stats() ResamplerStats
(*Resampler) SetQueueLimit(frames int) error
(*Resampler) Close() error

Config 含 InRate、OutRate、Channels、QueueLimit；ResamplerStats 含 InSamples、OutSamples、PhaseSteps、Queued。样本按交织方式存放，一帧等于声道数个样本。错误码固定为 ErrInvalidRate、ErrInvalidConfig、ErrNotConfigured、ErrBackpressure、ErrFrameAlign。

行为与边界：
① InRate 或 OutRate 非正返回 ErrInvalidRate；Channels 不在 1 到 8 之间、QueueLimit 非正返回 ErrInvalidConfig。
② 尚未完成配置就 Write 返回 ErrNotConfigured。
③ 样本数不是声道数整数倍时 Write 返回 ErrFrameAlign，队列不发生任何变化。
④ 输入队列占用超过 QueueLimit 帧时 Write 返回 ErrBackpressure，被拒绝的这次写入不得部分入队，PendingInput 保持原值；队列按帧计数，不足一帧的残样不算占用。
⑤ 输出样本数完全由定点相位累加器推导：四万八千到四万四千一的比率下写入四千八百帧，Read 必须恰好给出四千四百一十帧，不允许按每块比例分别取整。
⑥ 四万八千到四万八千的同率配置必须逐样本原样透传，Read 返回的样本值与写入完全一致。
⑦ 输入率与输出率互质并长时间连续写入时，累计输出样本数与理论值的偏差不得随写入次数增长，累加器余量必须始终落在零到输出率之间。
⑧ Flush 用零阶保持补齐尾部，使累计输出样本数等于累计输入帧数乘以输出率再除以输入率的向上取整；Flush 之后 Available 反映补齐后的可读样本数，补齐不能改变已经读出的样本。
⑨ 声道由一变二时相位必须按帧推进，不能按交织样本推进，否则左右声道会互相错位。
⑩ Flush 之后紧接着 Reset 再 Configure 相同参数，必须回到全新相位，不能复用上一段残留的相位余量。
⑪ dst 小于本次可产样本数时只写满 dst，剩余相位保留，下次 Read 从断点继续，不得丢样或重复。

硬约束：Write、Read、Flush 可能被采集线程与播放线程同时调用，队列与相位变更必须原子完成，不允许读到半帧；输入队列的帧数上限是硬约束，宁可返回 ErrBackpressure 也不扩容。

验收：go test ./... 的 15 条用例必须全部通过，不允许改测试、跳过或按固定输入写死；并发读写与 Flush 后的恢复需要自行验证；只做本地实现，不接外部服务。

## 运行方式

模块路径 `gsb/batch53-go-game-c-03`，包名 `task`，实现文件 `stream_resampler_phase.go`，测试目录 `tests/`。

```bash
go build ./...
go vet ./...
go test ./...
```

# batch53-go-game-c-04

语音房连麦上线后，主播端与听众端的伴奏经常错位，卡顿时还会冒出一段重复鼓点。同一段伴奏在主播端是正常的，听众端却重放了已经播过的一小段，房间人数越多越容易出现。运维把抓包拿来对比，发现序号从六万多回绕到零之后，缓冲把新包当成旧包丢掉，随后整段欠载，只能靠重连恢复。另一边，晚高峰把目标深度调小之后，队列里已经等很久的帧没有重算等待时间，播放端仍然按旧深度出队。请补完抖动缓冲：模块路径 gsb/batch53-go-game-c-04，文件 jitter_depth_controller.go，包名 task，核心类型 JitterBuffer。

接口如下：
NewJitterBuffer(cfg JitterConfig) (*JitterBuffer, error)
(*JitterBuffer) Push(seq uint16, ts uint32, payload []byte) error
(*JitterBuffer) Pop(now time.Time) (AudioFrame, bool)
(*JitterBuffer) SetTargetDepth(ms int) error
(*JitterBuffer) TargetDepth() int
(*JitterBuffer) Rebase(seq uint16) error
(*JitterBuffer) Pending() int
(*JitterBuffer) Metrics() JitterMetrics
(*JitterBuffer) Snapshot() JitterSnapshot
(*JitterBuffer) Restore(s JitterSnapshot) error
(*JitterBuffer) SetLimits(maxFrames, maxBytes int) error

JitterConfig 含 MaxFrames、MaxBytes、TargetDepthMs；AudioFrame 含 Seq、Ts、Payload；JitterMetrics 至少含 Received、LateDrops、Overflows、Rebases、Underruns。错误码用 ErrInvalidConfig、ErrFrameLimit、ErrInvalidDepth、ErrStalePacket、ErrDuplicate。

行为与边界：
① MaxFrames 或 MaxBytes 非正，或 TargetDepthMs 小于 0 或大于 500，构造返回 ErrInvalidConfig。
② 单帧负载字节数超过 MaxBytes 时 Push 返回 ErrFrameLimit，队列与计数都不变。
③ 同一序号在队列里重复出现时 Push 返回 ErrDuplicate，Received 只记一次。
④ Pop 严格按序号顺序出队，且队首帧停留时间达到目标深度才可取出；深度以毫秒计，用到达时刻与传入时刻之差判断，未达到时返回零值与 false，且不消耗帧。
⑤ 空缓冲调用 Pop 返回 false，并把 Underruns 加一。
⑥ 序号比较按 16 位半区语义：65534、65535、0、1 四个包必须按这个顺序出队，回绕不能把 0 判成更早的旧包。
⑦ 已经出队或早于当前基准半个序号区间的包按过期处理，Push 返回 ErrStalePacket 并把 LateDrops 加一，不得打乱队列里已有的顺序，过期包只影响计数。
⑧ 待出队帧数超过 MaxFrames 时丢弃最旧的一帧再接纳新帧，Overflows 加一，Pending 始终不超过上限。
⑨ 序号差恰好为 32768 时归属新包还是旧包必须按统一约定判定，同一个包不能既被当作新包又被当作旧包。
⑩ 两次 Rebase 之间到达的旧序号包，不得因为基准变化被误判成新包。
⑪ Rebase 之后以给定序号为新基准，后续出队从该序号开始，Rebases 加一；Snapshot 与 Restore 需要把剩余帧、目标深度与计数一起带过去，恢复后的出队顺序与原缓冲一致，快照超出上限时返回 ErrFrameLimit。
⑫ 目标深度下调之后，队列内已有帧的等待时间是否追溯重算必须保持一致口径，不能一部分帧按旧深度、另一部分按新深度。

硬约束：Push 与 Pop 分别来自接收线程和播放线程，序号比较、队列增删与计数更新必须原子完成，不允许出现同一帧被两次取出；帧数与字节数是硬上限，超限只能按最旧丢弃并记账，不能无界增长。

验收：go test ./... 的 15 条用例必须全部通过，不允许改测试、跳过或按固定输入写死；并发与快照恢复需要自行验证；只做本地实现，不接外部服务。

## 运行方式

模块路径 `gsb/batch53-go-game-c-04`，包名 `task`，实现文件 `jitter_depth_controller.go`，测试目录 `tests/`。

```bash
go build ./...
go vet ./...
go test ./...
```

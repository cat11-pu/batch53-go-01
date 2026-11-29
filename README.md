# 心跳保活的迟到判定、抖动容忍与失联分级

## 题面

值守同事发现隧道保活开始误判：核心机房抖动的那两分钟里，一整片对端被判成失联，切流之后业务侧连接全断；抖动过去后又来回跳变，一条心跳就能把失联对端直接拉回存活，巡检日志里全是重复告警。要把 gsb/batch53-go-safety-c-22 里 heartbeat_liveness_judge.go 的 LivenessState 状态取值和 Judge 补齐，调用方按这些签名使用：NewJudge(cfg JudgeLimits) *Judge、Register(peer PeerID) error、Beat(peer PeerID, seq uint64, now time.Time) (LivenessState, error)、Evaluate(peer PeerID, now time.Time) LivenessState、Suspect(peer PeerID) bool、Fail(peer PeerID) bool、Recover(peer PeerID) bool、State(peer PeerID) LivenessState、IntervalSince(peer PeerID, now time.Time) time.Duration、Snapshot() ([]PeerLiveness, error)、Restore(states []PeerLiveness) error。

需要落地的行为：

1) 注册之后还没收到任何心跳的对端处于可疑态，既不算存活也不算失联；编号为空返回 ErrBadPeer，重复注册返回 ErrPeerExists。
2) Beat 只在序号严格递增时推进存活水位并刷新计时器；序号重复或更小返回 ErrStaleSeq，计时器与状态都不动。
3) Evaluate 按心跳间隔折算丢失心跳数，达到 SuspectAfter 转可疑，达到 FailAfter 转失联，分级必须先是可疑再是失联。
4) 间隔恰好落在判定阈值上时归属只能有一种结果，不能两个阈值同时命中，也不能同一时刻既是可疑又是失联。
5) Suspect、Fail、State 是三份只读视图：可疑态只有 Suspect 为真，失联态只有 Fail 为真；未注册的编号一律按失联返回。
6) 从失联恢复要求连续成功心跳达到 RecoverBeats，只有一条心跳时保持失联；满足门槛后状态回到存活且 Recover 返回 true。
7) 对端序号回绕、从 0 重新开始时，严格递增判定不能把所有心跳都当成重放丢掉，水位要按无符号口径继续推进。
8) 失联之后迟到的旧心跳不能把对端拉回存活，也不能刷新计时器，更不能让已归零的丢失计数重新开始。
9) 对端表有条数上限 MaxPeers：注册新对端时若已满，淘汰最近一次心跳最久远的那个，淘汰计数加一，其余对端状态不受影响。
10) IntervalSince 返回距上次心跳的时长，未注册或还没收到心跳时返回 0；Peers 按编号升序返回，Drop 删除成功返回 true、不存在返回 false。
11) Snapshot 深拷贝编号、状态、序号、心跳时刻、连续成功数与丢失数；Restore 校验编号非空、状态取值合法、编号不重复、计数非负，任一不符返回 ErrBadSnapshot 并保留当前对端表。

硬约束：每个对端的状态以整份替换发布，Beat、Evaluate 与 Snapshot 会被多个协程同时调用，判定与计时器更新必须在同一把锁内完成，读到同一代状态的对端不能出现半新半旧的字段；并发提交同一个序号时只能有一条心跳被接受，其余必须是序号不新；对端表容量是硬上限，长期运行不得靠无限扩表兜底。

验收：go test ./... 15 条必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发心跳与快照回滚自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-c-22`
- 实现文件：`heartbeat_liveness_judge.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`LivenessState`

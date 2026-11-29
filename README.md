# GPU 资源池延迟回收（图形渲染）

上周更新后，渲染组连着收到三张互相矛盾的故障单：一张说场景切换频繁时显存曲线一路往上，帧率掉到个位数，重启进程才回落；一张说同一张纹理句柄在一帧里被释放两次，第二次直接把还在被采样管线使用的资源销毁掉，画面上出现整块黑斑；还有一张说回放模式切换画质后偶发崩溃，日志里同一个整数句柄先后指向两种不同资源，前一次释放把后一次租借的缓冲写坏了。三张单子最后都落到同一个资源池：模块路径 `gsb/batch53-go-game-b-12`，文件名 `gpu_pool_reclaimer.go`，包名 `task`，核心类型 `PoolEntry`，池对象是 `GpuPool`。租借、引用计数、延迟回收、配额与状态导出都在这里收口。

调用方按下面的签名使用：`NewPool(caps PoolCaps) *GpuPool`、`SetFrame(frameID uint64)`、`Acquire(kind ResourceKind, size int) (Handle, error)`、`Retain(h Handle) error`、`Release(h Handle) error`、`Pin(h Handle) error`、`Unpin(h Handle) error`、`Collect(frameID uint64) ([]PoolEntry, error)`、`Leaked(frameID uint64) []PoolEntry`、`Lookup(h Handle) (PoolEntry, bool)`、`Stats() PoolStats`、`Snapshot() PoolSnapshot`、`Restore(s PoolSnapshot) error`。

```go
type ResourceKind int // KindBuffer / KindTexture / KindSampler
type Handle struct {
	ID  uint64
	Gen uint32
}
type PoolCaps struct {
	MaxTotalBytes int
	KindQuota     map[ResourceKind]int
	RetireFrames  uint64
	LeakFrames    uint64
}
type PoolEntry struct {
	Handle    Handle
	Kind      ResourceKind
	Size      int
	Refs      int
	Pinned    bool
	Pending   bool
	RetiredAt uint64
}
type PoolStats struct {
	Frame      uint64
	Live       int
	Pending    int
	Pinned     int
	TotalBytes int
	Reclaimed  int
	Skipped    int
}
type PoolSnapshot struct {
	NextID    uint64
	Frame     uint64
	Reclaimed int
	Entries   []PoolEntry
}
```

需要落实的行为：

1) `Acquire` 的类别必须是 `KindBuffer`、`KindTexture`、`KindSampler` 之一，`size` 必须为正；越界分别返回 `ErrInvalidKind` 与 `ErrInvalidSize`，被拒绝的申请不得登记条目。新句柄 ID 从 1 起单调递增，首次租借代际为 1，成功条目的 `Refs` 为 1、`Pending` 为假。
2) 本次申请后总字节超过 `MaxTotalBytes` 时，先尝试回收到期条目，仍放不下返回 `ErrPoolFull`，本次申请不改变总字节数。
3) `KindQuota` 里配置了某类的字节上限时，该类累计字节超限返回 `ErrQuotaExceeded`；没有配置的类别只受总上限约束。
4) `Retain` 让引用计数加一；`Release` 减一，减到零时条目进入延迟队列，`Pending` 置真，`RetiredAt` 记为当前帧加 `RetireFrames`，并继续占用总字节数。
5) 对已经在延迟队列里的句柄再次 `Release` 返回 nil，不改变 Pending 条数与 `RetiredAt`；未知句柄统一返回 `ErrUnknownHandle`；代际不匹配的旧句柄返回 `ErrStaleHandle`，且不得影响同 ID 的新句柄。
6) `Collect` 只释放 `RetiredAt` 不大于入参帧、引用为零且未 Pin 的条目，返回值按句柄 ID 升序；未到期条目留在延迟队列里，同一条目不得在两次调用中被重复返回。被真正释放的句柄号记为退役，之后对退役句柄的 `Retain`、`Release`、`Pin` 一律返回 `ErrStaleHandle`，与从未发放过的句柄号（返回 `ErrUnknownHandle`）区分开。
7) `Pin` 把条目的 `Pinned` 置真，窗口到期后仍不可回收，`Collect` 必须跳过它，跳过不产生任何计数变化；`Unpin` 之后条目按原 `RetiredAt` 重新参与回收；对未知或过期句柄做 Pin、Unpin 同样报错。
8) `Acquire` 时若延迟队列里存在同类别、容量不小于申请的条目，应当优先复用它，句柄 ID 不变、代际加一，并撤销它的回收计划；被 Pin 的条目不得借出。
9) `Leaked` 返回 `RetiredAt` 加 `LeakFrames` 早于入参帧的条目，只报告不释放，`Stats` 里的存活、延迟与已回收计数都不得变化。
10) `Stats` 返回当前帧、存活数、延迟数、Pin 数、总字节数、已回收数与跳过数；`Snapshot` 导出 NextID、当前帧、已回收数与全部条目，`Restore` 整份替换；快照里 NextID 为零、条目 size 非正、Refs 为负或句柄重复时返回 `ErrBadSnapshot`，现有状态一点不动；恢复后引用计数、延迟队列与已回收数必须与导出时一致。

硬约束：并发与原子性上，多个协程同时调用 `Acquire` 也不得突破总字节与分类配额，登记条目与计数更新必须在同一临界区完成；容量上两条上限都是硬上限，不允许先超再退；幂等上重复 `Release`、重复 `Pin`、重复恢复同一份快照都不能产生第二条记录；快照与重启同样要求整份生效，不允许半份状态可见。

验收要求：`go test ./...` 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发租借与快照恢复自行验证；只做本地实现。

## 运行方式

模块路径 `gsb/batch53-go-game-b-12`，包名 `task`，实现在 `gpu_pool_reclaimer.go`，测试位于 `tests/` 目录。在模块目录执行：

```
go test ./... -count=1
```

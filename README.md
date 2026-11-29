# 云游戏串流发送队列的丢弃闭包与保护失效

## 题面

云游戏串流节点在晚高峰出现两类互相矛盾的告警：一路对局里发送队列已经超过字节上限，丢弃逻辑却只删掉零散的单帧，接收端因为参考帧缺失连续花屏；另一路为了保证关键帧，把整条链路固定保护之后队列彻底不收敛，只能重启推流进程；运维还发现，同一条链中间位置的 B 帧被两个后续帧同时参考，丢弃它之后下游帧仍然留在队列里等待发送。问题收口在 gsb/batch53-go-game-c-15 的 frame_drop_dependency_graph.go 里，包名 task，核心类型 GopChain，调用方按下面的签名使用：NewGopChain(cfg QueueConfig) *GopChain、Enqueue(f VideoFrame) error、DropToFit(bytes int) int、Pin(gopID uint32) error、Unpin(gopID uint32) error、SetQueueCap(bytes int) error、Retransmit(id uint64) error、Len() int、QueueBytes() int、Dropped() int、FreedBytes() int64、Snapshot() QueueSnapshot、Restore(s QueueSnapshot) error。

需要落实的行为：

1. Enqueue 校验帧号与 GOP 号为正、字节数为正，否则返回 ErrInvalidFrame；队列里已经有同号帧返回 ErrDuplicateFrame。
2. 单帧字节数超过 MaxBytes 返回 ErrFrameTooLarge；入队之后总字节超过当前字节上限返回 ErrQueueFull，并且不把该帧放入队列。
3. 单条 GOP 的帧数达到 MaxGopFrames 之后继续入队返回 ErrGopTooLarge。
4. 参考帧必须仍然在队列里，任一参考帧不在队列（包括已经被淘汰）返回 ErrMissingReference。
5. DropToFit 按最旧 GOP 整链淘汰，直到总字节不大于目标值，返回被淘汰的帧数；目标值为负返回 -1 且不改动队列；淘汰帧数与释放字节累计到 Dropped 与 FreedBytes，被 Pin 跳过的 GOP 不计入。
6. 淘汰任一参考帧时，所有直接或间接依赖它的帧必须一起淘汰，闭包内不得留下任何一帧。
7. Pin 保护整个 GOP 不被淘汰，Unpin 解除保护；对不存在或已经空的 GOP 返回 ErrUnknownGop，重复 Pin 按幂等成功。
8. SetQueueCap 只修改字节上限，不立即淘汰帧；非正值返回 ErrInvalidCapacity。
9. Retransmit 把一帧标记为在飞重传，重复标记同一帧幂等且不增加在飞计数；在飞数达到 MaxInFlight 之后，新帧返回 ErrInFlightLimit。
10. 一帧被两个未来参考帧同时依赖时，闭包必须按依赖图一次算全，不能只删一层。
11. Pin 一个非关键帧是否隐式 Pin 它的依赖链上游，需要在实现里固定，并且不能因此让关键帧被淘汰。
12. 单条链自身就超过字节上限、又无法整链淘汰时，兜底放行与继续淘汰的边界必须固定，不能出现无限循环。

硬约束：

并发：Enqueue 与 DropToFit 允许被发送线程和拥塞控制线程并发调用，队列字节、淘汰闭包与台账累计必须在同一个临界区内完成，闭包计算期间不得让新帧看到半淘汰的队列。
容量：单帧字节、单 GOP 帧数、在飞重传数与队列总字节都有硬上限，超限必须显式报错而不是静默丢弃。
恢复：快照重建之后，队列顺序、Pin 集合、在飞重传集合与台账计数必须与导出时一致。

验收：go test ./... -count=1 的 15 条断言全部通过；不得修改或跳过测试，不得按固定输入写死；并发与恢复场景自行验证；只做本地实现。

## 类型

```go
type VideoFrame struct {
	ID     uint64
	GopID  uint32
	RefIDs []uint64
	IDR    bool
	Bytes  int
}

type QueueConfig struct {
	MaxBytes     int
	MaxGopFrames int
	MaxInFlight  int
}

type QueueSnapshot struct {
	Frames     []VideoFrame
	Pinned     []uint32
	Retransmit []uint64
	Dropped    int
	FreedBytes int64
}

type GopChain struct {
	cfg QueueConfig
}
```

## 运行方式

模块路径 `gsb/batch53-go-game-c-15`，包名 `task`，测试位于 `tests/` 目录。在本目录执行：

```bash
go build ./...
go vet ./...
go test ./... -count=1
```

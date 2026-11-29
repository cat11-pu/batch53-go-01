# WebSocket 分片与压缩炸弹的入站防护（安全 / 网络与通信安全）

## 现象

上午十点，实时推送网关被一波连接打挂：一个来源先发一条声明很大的文本消息，然后拆成上万个小分片慢慢灌进来，服务端按分片复制缓冲区，堆内存几分钟内翻了三倍；另一个来源发了一条线上只有几百字节、解压后接近两百兆的压缩消息，解压线程直接把工作进程拖死；更麻烦的是攻击者在分片中间穿插 ping 帧，正常的长消息因此迟迟得不到收尾，健康检查开始误判。安全组的结论是入站重组缺少预算：分片数、重组字节与解压膨胀比都没有硬上限，控制帧也没有被优先处理。防护逻辑收在模块 `gsb/batch53-go-safety-c-r2` 的 `ws_fragment_bomb_guard.go`，包名 `task`，核心类型 `FragmentBombGuard`。

## 接口

`NewFragmentBombGuard(cfg BombConfig) *FragmentBombGuard` 建立防护器；`BeginMessage(connID string, opcode byte, compressed bool) (MessageTicket, error)` 登记一条新消息；`AppendFrame(ticket MessageTicket, payload []byte, fin bool) (Assembly, error)` 追加分片；`InterleaveControl(connID string, frame ControlFrame) error` 处理穿插的控制帧；`Abort(ticket MessageTicket, reason string) error` 中止消息；`CloseConn(connID string, reason string) error` 断开连接；`PendingMessages(connID string) int` 与 `PendingBytes(connID string) int` 观测占用；`AuditLog() []AuditEvent` 取审计事件；`Snapshot() ([]byte, error)` 与 `Restore(data []byte) error` 迁移状态；`Stats() BombStats` 返回累计计数。

## 类型

```go
type BombConfig struct {
	MaxMessageBytes   int
	MaxFragments      int
	MaxExpansionRatio int
	MaxPendingPerConn int
	DecompressSize    func(payload []byte) (int, error)
}

type MessageTicket struct {
	ID         uint64
	ConnID     string
	Opcode     byte
	Compressed bool
}

type Assembly struct {
	ConnID    string
	Opcode    byte
	Bytes     int
	Fragments int
	Complete  bool
}

type ControlFrame struct {
	Opcode  byte
	Payload []byte
}

type AuditEvent struct {
	ConnID string
	Kind   string
	Reason string
	Bytes  int
}
```

## 行为要求

1. `BeginMessage` 只接受文本与二进制消息：`connID` 为空或 `opcode` 不是 `0x1`、`0x2` 时返回 `ErrInvalidInput`；票据的 `ConnID`、`Opcode`、`Compressed` 与请求一致，`ID` 从 1 起递增且不复用。
2. 同一连接未完成消息达到 `MaxPendingPerConn` 时，`BeginMessage` 返回 `ErrMessageLimit`，已有消息不受影响；`Stats().ActiveMessages` 是未完成消息总数。
3. `AppendFrame` 对未知票据返回 `ErrMessageUnknown`，对已完成或已中止的票据返回 `ErrMessageClosed`；每次调用计一个分片，空载荷也计数，`fin` 为真时 `Assembly.Complete` 为真并带上累计的 `Bytes`、`Fragments`。
4. 分片数超过 `MaxFragments` 时返回 `ErrFragmentLimit`，整条消息立即丢弃、占用全部释放，`Stats().RejectedMessages` 加一，并写入一条 `Kind` 为 `reject`、`Reason` 为 `fragment-limit` 的审计事件。
5. 单条消息解压后的累计字节超过 `MaxMessageBytes` 时返回 `ErrMessageByteLimit`，同样整条丢弃并计一次拒绝，不能只截断当前分片。
6. 压缩消息按整条消息的累计解压字节与线上字节计算膨胀比，超过 `MaxExpansionRatio` 返回 `ErrExpansionLimit` 并丢弃；线上字节为零时必须跳过比率判定，不能除零崩溃；`DecompressSize` 报错返回 `ErrDecompressionFailed` 并按丢弃处理。
7. `InterleaveControl` 只接受 `0x8`、`0x9`、`0xA` 三种控制帧，其它 opcode 或空连接标识返回 `ErrInvalidInput`，未知连接返回 `ErrConnNotFound`；成功时 `Stats().ControlFrames` 加一。
8. 控制帧穿插在数据分片之间时不得推进数据消息的重组进度：已累计字节数、分片数与剩余预算都保持原值，控制帧本身也不计入 `MaxFragments`。
9. `Abort` 要求原因为非空，否则返回 `ErrInvalidInput`；中止成功后消息被丢弃并释放占用，写入 `Kind` 为 `abort` 的审计事件；对已结束消息再次中止返回 `ErrMessageClosed`。
10. `CloseConn` 断开连接并丢弃其全部未完成消息，`Stats().RejectedMessages` 按丢弃条数累加，未知连接返回 `ErrConnNotFound`；`AuditLog` 按事件发生顺序返回。
11. `Snapshot`/`Restore` 必须保留未完成消息的连接、opcode、压缩标记、累计字节、分片数与累计计数，恢复后继续追加 `fin` 分片必须按原进度收尾。
12. 不同连接的消息可以并发 `BeginMessage` 与 `AppendFrame`，`PendingMessages`、`PendingBytes` 与累计计数必须与串行执行一致，同一条消息的占用不能被重复计算或提前释放。

## 硬约束

并发：同一连接的占用计数与消息状态迁移必须原子完成，拒绝时已占用的预算要一次性回滚。容量：分片数、重组字节、解压膨胀比、每连接未完成消息数四道上限缺一不可，超限必须给出对应错误码。恢复：快照重建后未完成消息的分片进度与字节计数必须连续。

## 验收

`go test ./... -count=1` 全部通过；不得修改或跳过测试，不得按固定输入写死；并发与重建场景自行验证；只做本地实现。模块路径 `gsb/batch53-go-safety-c-r2`，包名 `task`，测试位于 `tests/` 目录，在模块目录执行 `go test ./... -count=1`。

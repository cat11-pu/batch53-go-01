# HTTP/2 重置帧洪水下的连接治理（安全 / 网络与通信安全）

## 现象

凌晨两点，边缘网关的 HTTP/2 入口被打穿：一批来源分散的客户端建连后立刻开流、立刻发 RST_STREAM，单个源地址每秒重置上千条流，服务端的活跃流计数十几秒内被顶到上限，正常用户开始排队超时；同时另一批慢速来源挂着只开不关的流，把连接表占满。值班同学判定这是 Rapid Reset 型拒绝服务：攻击者用重置帧反复消耗服务端的流资源，再用半开连接拖住入口。防护逻辑收在模块 `gsb/batch53-go-safety-c-r1` 的 `h2_reset_budget_guard.go`，包名 `task`，核心类型 `ResetBudgetGuard`，需要同时守住流级与连接级两层预算。

## 接口

`NewResetBudgetGuard(cfg GuardConfig) *ResetBudgetGuard` 按配置建立防护器；`OpenStream(connID string, streamID uint32, peer string) (StreamTicket, error)` 打开一条流并返回票据；`CloseStream(ticket StreamTicket) error` 正常关闭；`ResetStream(connID string, streamID uint32) error` 接收对端的重置帧；`Tick(now time.Time) []Eviction` 推进逻辑时间并驱逐；`EvictConn(connID, reason string) error` 主动断开；`ActiveStreams(connID string) int`、`ResetCount(connID string) int`、`IsOpen(connID string, streamID uint32) bool`、`Conns() []string`、`Stats() GuardStats` 供观测；`Snapshot() ([]byte, error)` 与 `Restore(data []byte) error` 负责状态迁移。

## 类型

```go
type GuardConfig struct {
	MaxStreamsPerConn int
	ResetBudget       int
	Window            time.Duration
	MaxConns          int
	IdleTimeout       time.Duration
}

type StreamTicket struct {
	ConnID   string
	StreamID uint32
	Peer     string
	OpenedAt time.Time
}

type Eviction struct {
	ConnID        string
	Peer          string
	Reason        string
	ActiveStreams int
}

type GuardStats struct {
	Conns           int
	ActiveStreams   int
	ResetsTotal     int
	RejectedStreams int
	Evictions       int
}
```

## 行为要求

1. `Tick(now)` 推进逻辑时间，`OpenStream` 的 `OpenedAt` 取最近一次 `Tick` 的时间，尚未推进时为零值；`NewResetBudgetGuard` 只保存配置。
2. `OpenStream` 在 `connID` 或 `peer` 为空时返回 `ErrInvalidInput`；同一连接上重复打开同一个 `streamID` 也返回 `ErrInvalidInput`，活跃流计数不变，非法请求不登记连接。
3. 连接活跃流达到 `MaxStreamsPerConn` 后，新的 `OpenStream` 返回 `ErrStreamLimit`，`Stats().RejectedStreams` 加一，已打开的流不受影响。
4. `CloseStream` 对未知票据返回 `ErrTicketUnknown`，对已关闭票据再次调用返回 `ErrTicketClosed`；`ResetStream` 对未知连接返回 `ErrConnNotFound`，重置一条打开中的流会关闭它并计入一次重置。
5. 每条连接在一个窗口内最多计入 `ResetBudget` 次重置，超出返回 `ErrResetBudget`：该次不计数、不关闭目标流，连接被标记为超预算。
6. 窗口是按时长滚动的滑动窗口，跨秒不许把上一秒的额度整段清零，`ResetCount` 只统计 `now-Window` 之内的重置。
7. 已关闭流上再次到达的重置只做幂等确认，不消耗预算；同一个 `streamID` 的重复重置只计一次。
8. `Tick(now)` 把超预算连接整体驱逐，`Eviction.Reason` 为 `reset-budget`，关闭其全部活跃流，`ActiveStreams` 记录驱逐前的数量。
9. `Tick(now)` 还驱逐最近活动时间早于 `now-IdleTimeout` 的连接，`Reason` 为 `idle`，恰好等于 `IdleTimeout` 的保留；一次返回多条时按 `ConnID` 字典序排列。
10. `EvictConn(connID, reason)` 关闭该连接的全部流并计入 `Stats().Evictions`，未知连接返回 `ErrConnNotFound`；`Conns()` 返回排序后的连接标识，`Stats().Conns` 与它一致，`Stats().ActiveStreams` 是全局活跃流总数。
11. `Snapshot`/`Restore` 必须保留每条连接的重置窗口、活跃流、已关闭流标记与累计计数，恢复后的窗口与计数连续，不能回退为零。
12. 同一条连接上的 `OpenStream`、`CloseStream`、`ResetStream` 可被多个 goroutine 并发调用，活跃流数、拒绝计数与预算消耗必须与串行执行一致，不能把同一条流计入两次。

## 硬约束

并发：流上限判定与计数更新必须在同一临界区内完成，超限拒绝不能事后回滚。容量：每条连接的活跃流、重置次数、连接总数都有硬上限，超限必须给出明确错误码。恢复：快照重建后的窗口边界与计数必须与导出时一致，已关闭标记不能丢失。

## 验收

`go test ./... -count=1` 全部通过；不得修改或跳过测试，不得按固定输入写死；并发与重建场景自行验证；只做本地实现。模块路径 `gsb/batch53-go-safety-c-r1`，包名 `task`，测试位于 `tests/` 目录，在模块目录执行 `go test ./... -count=1`。

# 慢速连接耗尽下的入口配额治理（安全 / 网络与通信安全）

## 现象

周一早高峰，入口网关的连接数在二十分钟内从两千涨到六万，随后健康检查全部超时。抓包显示：一个 C 段地址开了上万条连接，请求头每十秒才发一个字节，永远到不了结尾；另外四十个地址各自只开略低于单地址上限的连接，合起来把全局槽位吃干净；还有几条连接在拿到请求行之后迅速切到正文阶段，然后挂着不结束。值班同学判断这是 Slowloris 型资源耗尽攻击，目标是：半开连接不能无限占用入口配额，头部阶段与正文阶段要分别设限，配额满时先挤掉最久没有动静的连接。防护逻辑收在模块 `gsb/batch53-go-safety-c-r4` 的 `slowloris_conn_quota.go`，包名 `task`，核心类型 `SlowlorisQuota`。

## 接口

`NewSlowlorisQuota(cfg QuotaConfig) *SlowlorisQuota` 建立配额器；`Acquire(peer, connID string) (ConnLease, error)` 为新连接申请租约；`Touch(lease ConnLease, stage string) error` 更新阶段与活动时间；`Release(lease ConnLease) error` 释放租约；`Advance(now time.Time) error` 只推进逻辑时间；`Sweep(now time.Time) []Eviction` 清理过期租约；`SetPeerLimit(peer string, limit int) error` 覆盖来源上限；`PeerActive(peer string) int`、`GlobalActive() int`、`Evictions() []Eviction`、`Stats() QuotaStats` 用于观测；`Snapshot() ([]byte, error)` 与 `Restore(data []byte) error` 负责状态迁移。

## 类型

```go
type QuotaConfig struct {
	GlobalLimit      int
	DefaultPeerLimit int
	HeaderTimeout    time.Duration
	BodyTimeout      time.Duration
}

type ConnLease struct {
	ConnID     string
	Peer       string
	Stage      string
	AcquiredAt time.Time
	LastSeen   time.Time
}

type Eviction struct {
	ConnID string
	Peer   string
	Reason string
	Age    time.Duration
}

type QuotaStats struct {
	Active   int
	Peers    int
	Acquired int
	Rejected int
	Evicted  int
	Expired  int
	Released int
}
```

## 行为要求

1. `Advance(now)` 只推进时钟，`Sweep(now)` 先推进再清理；`Acquire`、`Touch`、`Release` 使用最近一次给出的逻辑时间，未推进时为零值；`Advance` 对零值或回退的时间返回 `ErrInvalidInput`。
2. `Acquire` 在来源或连接标识为空时返回 `ErrInvalidInput`；同一 `connID` 已经持有租约时再次申请也返回 `ErrInvalidInput`，`GlobalActive` 不增加。
3. 同一来源的活跃连接达到生效上限（`SetPeerLimit` 覆盖值优先于 `DefaultPeerLimit`）时，新的 `Acquire` 返回 `ErrPeerQuota`，`Stats().Rejected` 加一，该来源已有的连接不被驱逐。
4. 全局活跃连接达到 `GlobalLimit` 时，`Acquire` 先驱逐最近活动时间最早的租约（并列时按 `ConnID` 字典序），`Reason` 为 `quota`，`Age` 为当前逻辑时间减去该租约的 `LastSeen`，然后接纳新连接；驱逐明细进入 `Evictions()`，`Stats().Evicted` 加一。
5. `Touch` 对未知租约返回 `ErrLeaseUnknown`；阶段只接受 `header` 与 `body`，其它取值或空串返回 `ErrInvalidInput`，非法调用不改变租约状态。
6. 阶段单向推进：`header` 可以转 `body`，`body` 再回 `header` 返回 `ErrInvalidStage`，租约保持原阶段。
7. 租约处于 `header` 阶段且当前逻辑时间达到 `AcquiredAt + HeaderTimeout` 时，`Touch` 返回 `ErrLeaseExpired`，租约立即回收，`Stats().Expired` 加一，配额立即可被新连接使用。
8. 租约进入 `body` 阶段后仍受 `AcquiredAt + BodyTimeout` 的总时长约束，达到即返回 `ErrLeaseExpired` 并回收；头部超时在正文阶段不再生效，正文阶段的存活只由总时长决定。
9. `Release` 对空 `ConnID` 返回 `ErrInvalidInput`，对其余情况幂等：首次释放回收租约并让 `Stats().Released` 加一，重复释放或释放已被驱逐的租约返回 `nil` 且不重复计数。
10. `Sweep(now)` 批量回收已超时的租约，`header` 阶段超时记为 `header-timeout`，`body` 阶段或总时长超时记为 `body-timeout`，`Age` 为 `now - AcquiredAt`；返回结果按 `ConnID` 字典序排列，仍有余量的租约保留；`Stats().Active` 等于 `GlobalActive()`，`Stats().Peers` 是有活跃租约的来源数。
11. `Snapshot`/`Restore` 必须保留每条租约的来源、阶段、`AcquiredAt`、`LastSeen`、来源上限覆盖与累计计数，恢复后按原时间戳继续判定过期，不能把剩余时长重新计时。
12. 同一来源的并发 `Acquire` 不得超发配额：上限判定、全局驱逐与插槽占用必须在同一临界区内完成；在临界区外排队等待的申请一旦被判定超时或拒绝，不得留下占位，也不得挤掉已有连接。

## 硬约束

并发：配额判定与占位必须原子完成，拒绝路径不能留下任何计数或占位残影。容量：全局连接数、单来源连接数、头部阶段时长、正文总时长四道限制缺一不可。恢复：快照重建后租约的绝对时间戳必须原样保留，过期判定要接着原时间线走。

## 验收

`go test ./... -count=1` 全部通过；不得修改或跳过测试，不得按固定输入写死；并发与重建场景自行验证；只做本地实现。模块路径 `gsb/batch53-go-safety-c-r4`，包名 `task`，测试位于 `tests/` 目录，在模块目录执行 `go test ./... -count=1`。

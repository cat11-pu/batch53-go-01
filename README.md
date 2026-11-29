# 限流令牌租约的滥用治理（安全 / 网络与通信安全）

## 现象

结算网关的限流服务在一周内被同一租户刷掉三成额度。追查发现：该租户把一份限流令牌租约连同 nonce 一起写进了日志，多个调用方拿着同一份租约各自用不同 nonce 兑换；另一个调用方每次请求都新签一份租约，把单份额度放大成几十份；还有调用方在租约被撤销后继续兑换成功，因为另一个副本没有及时失效。审计同学还发现一次误伤：同一个 nonce 在另一份租约上出现时，风控把整个租户的租约都停了。防护目标很清楚：租约必须绑定租户与主体，nonce 的作用域只能是单份租约，并发兑换不能超发，撤销必须立刻对所有副本生效。防护逻辑收在模块 `gsb/batch53-go-safety-c-r5` 的 `token_lease_abuse_guard.go`，包名 `task`，核心类型 `LeaseAbuseGuard`。

## 接口

`NewLeaseAbuseGuard(cfg LeaseConfig) *LeaseAbuseGuard` 建立防护器；`Issue(tenant, subject string, ttl time.Duration) (Lease, error)` 签发租约；`Redeem(lease Lease, nonce string, cost int) (RedeemResult, error)` 兑换额度；`Revoke(leaseID, reason string) error` 撤销；`Renew(lease Lease) (Lease, error)` 续期；`Advance(now time.Time) error` 推进逻辑时钟；`Balance(leaseID string) (int, bool)`、`State(leaseID string) (LeaseState, bool)`、`Leases(tenant string) []string`、`Stats() LeaseStats` 用于观测；`Snapshot() ([]byte, error)` 与 `Restore(data []byte) error` 负责状态迁移。

## 类型

```go
type LeaseConfig struct {
	DefaultQuota        int
	MaxLeasesPerSubject int
	MaxTTL              time.Duration
}

type Lease struct {
	ID         string
	Tenant     string
	Subject    string
	Quota      int
	ExpiresAt  time.Time
	Generation int
}

type RedeemResult struct {
	LeaseID   string
	Nonce     string
	Cost      int
	Remaining int
}

type LeaseStats struct {
	ActiveLeases  int
	IssuedTotal   int
	RedeemedTotal int
	RevokedTotal  int
	ExpiredTotal  int
	RejectedTotal int
}
```

## 行为要求

1. 逻辑时钟从 `2024-01-01T00:00:00Z` 起，`Advance` 只许前进，零值或回退时间返回 `ErrInvalidInput`；`Issue` 的 `ExpiresAt` 为当前时钟加 `ttl`，`Generation` 从 1 起。
2. `Issue` 在租户或主体为空时返回 `ErrInvalidInput`，`ttl` 不为正或超过 `MaxTTL` 时返回 `ErrInvalidTTL`；同一租户加主体的活跃租约数达到 `MaxLeasesPerSubject` 时返回 `ErrLeaseLimit`，不同主体互不影响。
3. 租约绑定租户与主体：`Redeem` 与 `Renew` 收到的租约若 `Tenant` 或 `Subject` 与签发记录不一致，返回 `ErrLeaseMismatch`；`ID` 不存在返回 `ErrLeaseUnknown`，两条路径都不得扣减额度。
4. `Redeem` 对空 `nonce` 或非正 `cost` 返回 `ErrInvalidInput`；`cost` 超过剩余额度返回 `ErrQuotaExhausted` 且不消费 `nonce`，换更小的 `cost` 仍可用同一个 `nonce` 成功。
5. 兑换成功的 `RedeemResult` 必须带 `LeaseID`、`Nonce`、`Cost` 与 `Remaining`，余额按 `cost` 扣减，`Balance` 对已存在租约返回剩余额度与 true；同一租约重复使用同一个 `nonce` 返回 `ErrNonceUsed`，余额保持不变。
6. `nonce` 的作用域是单份租约：同一个 `nonce` 出现在另一份租约上属于正常兑换，只按那份租约的额度扣减，不得牵连原租约，也不得把该租户其它租约一并拒绝。
7. 已过期的租约兑换返回 `ErrLeaseExpired`，已撤销的租约兑换返回 `ErrLeaseRevoked`；一份租约只按一次失效计入 `ExpiredTotal`，重复触发不能重复计数。
8. 过期与撤销同时发生时只按一次失效统计：先过期后撤销、先撤销后过期，`ExpiredTotal` 与 `RevokedTotal` 之和都不能因为同一份租约被加两次。
9. `Revoke` 对空 `LeaseID` 返回 `ErrInvalidInput`，未知租约返回 `ErrLeaseUnknown`；撤销立即生效，同一租约重复撤销返回 `nil` 且 `RevokedTotal` 只加一次，撤销后的租约状态为 `revoked`。
10. `Renew` 只对未过期且未撤销的租约生效：`ExpiresAt` 重置为当前时钟加原 `ttl`，`Generation` 加一，剩余额度保留；过期后续期返回 `ErrLeaseExpired`，撤销后续期返回 `ErrLeaseRevoked`。
11. `Snapshot`/`Restore` 必须保留租约标识、绑定关系、剩余额度、已用 `nonce`、撤销标记、逻辑时钟与全部累计计数，恢复后重复使用旧 `nonce` 仍返回 `ErrNonceUsed`，余额不得回滚。
12. 同一租约的并发兑换不得超发：判额、`nonce` 占位与扣减必须在同一临界区内完成，`RedeemedTotal`、`RejectedTotal` 与余额必须与实际成功次数一致；`Stats().ActiveLeases` 只统计未撤销且未过期的租约。

## 硬约束

并发：兑换的判额、占位、扣减三步必须原子完成，失败路径不得占用 `nonce` 或留下扣减。幂等与顺序：`nonce` 一次性、撤销幂等、失效只计一次。容量：每份租约额度独立，同一主体可持有的活跃租约数有硬上限。恢复：快照重建后时间线与额度必须连续。

## 验收

`go test ./... -count=1` 全部通过；不得修改或跳过测试，不得按固定输入写死；并发与重建场景自行验证；只做本地实现。模块路径 `gsb/batch53-go-safety-c-r5`，包名 `task`，测试位于 `tests/` 目录，在模块目录执行 `go test ./... -count=1`。

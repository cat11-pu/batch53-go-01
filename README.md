# batch53-go-safety-a-10 / workload_token_lease

模块路径 `gsb/batch53-go-safety-a-10`，包名 `task`，实现文件 `workload_token_lease.go`，令牌类型 `LeaseToken`，控制器类型 `LeaseController`。

<!-- PROMPT-START -->
服务账号改成短期令牌以后，平台组一周内处理了三次线上事故。订单服务的边车每五分钟续一次租约，某次滚动发布后同一个令牌被两个副本同时续期，两个后继令牌挂在同一条链的不同分支上，下游缓存里留下了两份互不认账的会话；另一次值班把链根吊销想止血，结果最新的令牌照样通过自检，只有最早那个失效，业务侧还在继续调用；最离谱的是一次内存告警后有人把单次有效期调大想减少续期次数，整条租约活过了合同约定的绝对上限，审计直接判了不合规。请把工作负载短期令牌的签发与续期补齐，模块路径 gsb/batch53-go-safety-a-10，实现文件 workload_token_lease.go，包名 task，对外类型 LeaseToken，控制器类型 LeaseController。

对外签名保持：NewLeaseController(cfg LeaseConfig) *LeaseController、Issue(req LeaseRequest) (LeaseToken, error)、Renew(tokenID, proof string) (LeaseToken, error)、Revoke(leaseID, reason string) error、Introspect(token string) (LeaseState, error)、ExpireAt(tokenID string) (time.Time, bool)、Chain(leaseID string) ([]string, error)、Stats() LeaseStats、Snapshot() ([]byte, error)、Restore(data []byte) error、Close() error。

要处理的具体故障与边界：

（1）Issue 校验请求：workload、audience、proof 去掉首尾空白后为空，或 ttl 非正，返回 ErrInvalidRequest；ttl 超过 MaxLeaseLifetime 返回 ErrLifetimeExceeded，被拒绝的请求不留下任何链或令牌。

（2）Issue 成功返回首个令牌：令牌 ID 与租约 ID 非空、Depth 为零、单次到期时间约等于当前时刻加 ttl、链绝对到期时间约等于当前时刻加 MaxLeaseLifetime；ExpireAt 能查到该令牌的单次到期时间。

（3）每个工作负载的活跃链数达到 MaxChainsPerWorkload 后，新的 Issue 返回 ErrChainLimit，不得驱逐仍然有效的链来腾位置。

（4）Renew 用后继令牌换掉旧令牌：后继 Depth 加一、沿用同一租约 ID 与同一链绝对到期时间，旧令牌立即变为已替代；可用令牌 Introspect 返回 Status 为 active 的状态，未知令牌返回 ErrUnknownToken，已过期令牌返回 ErrTokenExpired。

（5）续期不得延长链的绝对到期时间：当前时刻加 ttl 超过链绝对到期时间时返回 ErrLifetimeExceeded，链上不新增令牌。

（6）proof 与签发该链时登记的材料不一致返回 ErrBadProof，不得因为一次失败的材料就放过请求。

（7）单链长度达到 MaxChainLength 后 Renew 返回 ErrChainTooLong，链长度保持不变。

（8）Revoke 按租约吊销整条链：链上仍在使用的令牌 Introspect 与 Renew 一律返回 ErrChainRevoked；重复吊销返回 nil，从未签发的租约返回 ErrUnknownLease。

（9）被替代的旧令牌在宽限期内只允许完成已经开始的请求，不得再通过新的 introspect 检查。

（10）吊销链根之后，链上已经过期的令牌保持过期语义，未被替代的令牌全部立即失效。

（11）proof 材料与工作负载身份不匹配时按拒绝处理，且不消耗该令牌的续期机会。

（12）Chain 按签发顺序返回链上令牌 ID，未知租约返回 ErrUnknownLease；快照带出租约、令牌、链序与吊销状态，恢复后 Introspect 与 Chain 的结果和原来一致；任意字节被改写或截断的快照返回 ErrSnapshotCorrupt 且不得改动当前状态。

硬约束有三类。其一是并发与原子性：同一令牌的并发续期只能产生一个后继，败者要么拿到同一个后继要么收到明确拒绝，绝不出现分叉；吊销判定与续期提交必须在同一把锁里完成。其二是容量上限：每工作负载活跃链数与单链长度都是硬上限，超限拒绝签发或续期，而不是驱逐有效链。其三是恢复：快照恢复后吊销状态、链序与到期时间必须与原来逐字段一致。

验收：go test ./... 的 15 条用例必须全过，不得修改测试、跳过用例或按固定输入写死结果；并发与重启恢复自行验证；只做本地实现。
<!-- PROMPT-END -->

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```

测试位于 `tests/test_workload_token_lease_test.go`，通过模块路径导入被测包；只使用标准库。

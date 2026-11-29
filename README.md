# gsb/batch53-go-safety-d-r5

上周末，某代码托管平台的索引服务被一组读请求拖住近一小时：攻击者用几十个一次性账号对同一个大仓库反复申请读锁租约，并在租约到期前一刻续租，写请求在队列里一直等不到窗口；同时有人伪造撤销消息，把正常租户的租约误标为失效，还偷偷复制过期租约继续兑换。值班工程师重启服务后才发现，租约的到期、撤销与主动释放三套路径各自记账，同一个租约被算了两次失效，统计完全对不上。安全组要求把文件锁租约做成有续租上限、可降级回收、失效只记一次的防护组件，任何长期占用与伪造撤销都必须被拦截并留下审计记录。

落点是模块 gsb/batch53-go-safety-d-r5 的 lease_lock_poison_guard.go，包名 task，核心类型 LeaseLockGuard，配套公开类型有 LeasePolicy、Lease、LockMode、WriteVerdict 与 LockLeaseStats，时钟通过 LeasePolicy.Now 注入。关键签名如下：

func NewLeaseLockGuard(cfg LeasePolicy) *LeaseLockGuard

func (g *LeaseLockGuard) Acquire(path, owner string, mode LockMode, ttl time.Duration) (Lease, error)

func (g *LeaseLockGuard) Renew(lease Lease) (Lease, error)

func (g *LeaseLockGuard) Release(lease Lease) error

func (g *LeaseLockGuard) RequestWrite(path, owner string) (WriteVerdict, error)

func (g *LeaseLockGuard) Revoke(leaseID, reason string) error

func (g *LeaseLockGuard) Expire(now time.Time) []Lease

func (g *LeaseLockGuard) ActiveLeases(path string) []Lease

func (g *LeaseLockGuard) Lookup(leaseID string) (Lease, bool)

func (g *LeaseLockGuard) Snapshot() ([]byte, error)

func (g *LeaseLockGuard) Restore(data []byte) error

func (g *LeaseLockGuard) Stats() LockLeaseStats

行为与边界：

① Acquire 的 path 或 owner 为空返回 ErrInvalidInput；ttl 小于等于零返回 ErrInvalidTTL；ttl 超过 MaxHold 返回 ErrTTLTooLong，默认 TTL 只在调用方给出零值时生效。

② 读租约可以共享同一路径，写租约独占；路径上已有写租约或申请写租约时返回 ErrLockBusy，读租约之间互不阻塞。

③ 已过期的租约在任意操作入口惰性清理，过期租约不得继续阻塞读写，也不得被续租，清理计入过期计数。

④ Renew 把到期时间推后一个 TTL 并累加续租次数；续租次数达到 MaxRenewals 返回 ErrRenewalLimit，总持有时间超过 MaxHold 返回 ErrHoldLimit，两种拒绝都不得改变租约。

⑤ Revoke 立即让租约失效并累加撤销计数；被撤销的租约续租返回 ErrLeaseRevoked；重复撤销同一 ID 返回 nil 且计数只加一次。

⑥ Release 成功返回 nil 并累加释放计数；租约到期与主动释放同时发生时只允许一次成功，后到者收到 ErrLeaseExpired，失效计数不得重复累加。

⑦ RequestWrite 在路径空闲时直接返回 Granted；存在其他写租约返回 ErrLockBusy 并累加拒绝计数；只存在读租约时先按 WriteWait 等待，未超时返回 ErrWriteTimeout。

⑧ 等待超过 WriteWait 后按降级回收处理：按创建时间从老到新回收读租约，创建时间相同按租约 ID 升序，回收列表顺序即回收顺序；全部回收后返回 Granted。

⑨ 被回收的读租约按撤销处理并计入回收计数，此后续租返回 ErrLeaseRevoked；回收只能发生在等待超时之后。

⑩ Expire 删除所有到期租约并按到期时间升序、相同到期时间按 ID 升序返回；过期计数与返回长度一致。

⑪ ActiveLeases 只返回未到期且未撤销的租约，按创建时间升序、相同时间按 ID 升序；Lookup 对未知或已失效租约返回 false。

⑫ 并发获取、续租与释放必须串行化，同一路径的写独占判断不能出现两个赢家；Snapshot 与 Restore 保存租约、撤销集合、等待起点与全部计数，恢复后时钟语义与剩余额度不变。

硬约束：租约失效的判定与计数必须原子完成，到期、撤销、回收三路不能重复记账；续租次数与总持有时间双上限同时生效；等待与回收必须按注入时钟推进，不能依赖真实睡眠。

验收：go test ./... 的十五条用例必须全过，不得改动用例、跳调用例或按固定输入写死；并发与恢复场景自行验证；只做本地实现，只依赖标准库。

## 运行方式

模块路径 `gsb/batch53-go-safety-d-r5`，包名 `task`，实现文件 `lease_lock_poison_guard.go`，用例位于 `tests/`。

```bash
go test ./... -count=1
```

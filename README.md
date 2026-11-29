# cgroup 突发借用的回收顺序与额度泄漏故障

## 题面

集群做混部后，配额面板连续三天报出对不上的数字：父级池明明还有空余，某个租户的突发请求却被拒；另一些时候池子已经借空，新请求却成功放了出去，事后核对发现回收的是最早借入的票据而不是最晚的；到期未归还的额度在进程重启后凭空消失，子 cgroup 早被删掉、票据还挂在账上，池总量却少了一块，怎么也对不平。运维尝试把某个租户的保底调小，接口返回成功，但该租户手里的票据立刻失效，业务被误杀；再调回去时又提示额度不足，只能整组重启。

问题落在 `gsb/batch53-go-safety-d-10` 的 `cgroup_burst_lender.go`，包名 `task`；`BorrowTicket` 是一张借用票据，`Lender` 在父级池上做保底登记、突发借用与到期回收。现有行为与约定不符，请按下列接口修正：

```go
func NewLender(cfg Config) *Lender
func (l *Lender) Ensure(cg string, reserve, burst uint64) error
func (l *Lender) Borrow(cg string, n uint64) (BorrowTicket, error)
func (l *Lender) Repay(t BorrowTicket) error
func (l *Lender) Sweep(at time.Time) []BorrowTicket
func (l *Lender) Usage(cg string) (reserve, borrowed uint64)
func (l *Lender) ExplainDenied(cg string) Reason
func (l *Lender) Remove(cg string) error
func (l *Lender) Tickets() []BorrowTicket
func (l *Lender) PoolFree() uint64
```

行为清单：

1. `Ensure` 注册或更新保底与突发上限；cgroup 名为空返回 `ErrInvalidCgroup`，各 cgroup 保底之和超过 `PoolLimit` 返回 `ErrPoolExhausted`，被拒绝时不得留下半套配置；`burst` 是单 cgroup 的借用上限，不额外预占父池。
2. `Ensure` 收缩时，如果新的 burst 小于该 cgroup 已借出总量，返回 `ErrShrinkBlocked` 并完整保留旧配置；成功变更必须原子提交，返回后 `Usage` 立即读到新保底。
3. `Borrow` 要求 cgroup 已登记，否则返回 `ErrNotEnsured`；金额为 0 返回 `ErrInvalidAmount`；本 cgroup 已借出加本次超过 burst 返回 `ErrBurstExceeded`。
4. 父级池空余不足时按最晚借入优先、整张票据回收其他借用，借入时刻相同按编号大者优先，回收后仍不足则返回 `ErrPoolExhausted`，且不得留下部分回收或部分放款；`PoolFree` 等于池上限减去各租户保底之和与未归还借用之和。
5. 票据带自增编号、cgroup 名、金额、借入时刻与到期时刻，到期时刻为借入时刻加 `TTL`（未配置时按 1 分钟）；`Tickets` 按编号升序返回未归还票据。
6. `Repay` 归还票据并释放额度；同一票据重复归还幂等返回 nil，不得重复扣减；从未签发过的编号返回 `ErrTicketUnknown`。
7. `Sweep` 回收所有到期票据（at 不早于到期时刻），按编号升序返回被回收的票据并同步扣减用量；未到期票据不得被动到。
8. `ExplainDenied` 返回该 cgroup 最近一次被拒的原因，任何一次成功操作都要把原因清回 none；`Usage` 对未登记 cgroup 返回 0 和 0。
9. `Remove` 删除 cgroup 配置并释放其保底，未登记时返回 `ErrNotEnsured`；删除后可以重新登记。
10. 子 cgroup 已被删除而票据尚未归还时，票据金额必须继续计入父池总量，直到 `Repay` 或 `Sweep` 才释放，既不能凭空泄漏也不能双份扣减。
11. 同一 cgroup 两次 `Borrow` 之间被 `Ensure` 缩小保底后，旧票据仍然有效，后续借用按新的 burst 重新判定，不得因为保底变化把旧票据判废。

硬约束：`Ensure` 的配置变更必须原子生效，读方不能看到只改了一半的保底与 burst；父池容量的归还与回收必须守恒，并发借用下总额不得超过池上限，重复归还不能把额度放大。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与回收场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-d-10
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-d-10`，包名 `task`，实现文件 `cgroup_burst_lender.go`，测试位于 `tests/test_cgroup_burst_lender_test.go`。

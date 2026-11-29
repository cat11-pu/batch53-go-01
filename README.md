# gsb/batch53-go-safety-c-02

有客户在地铁里切换网络，服务端在路径验证阶段把票据判成已经用过，客户端被反复要求重新验证，连接在半分钟内断了四次；监控还发现某个 NAT 出口把同一四元组复用给几台机器，票据在错误的连接上兑换成功。更棘手的是连接迁移回旧路径之后，之前退役的票据又被客户端拿回来，账本里出现了重复兑换。安全组要求把签发、兑换、退役与过期清扫收敛到一个带双上限的票据账本，兑换只能发生一次且必须绑定签发时的路径。

落点是模块 gsb/batch53-go-safety-c-02 的 quic_path_ticket_ledger.go，包名 task，核心类型 PathTicket，配套公开类型有 PathAddr、Ledger、LedgerConfig、RedeemResult 与 Option。关键签名如下：

func NewLedger(cfg LedgerConfig, opts ...Option) *Ledger

func (l *Ledger) Issue(connID []byte, path PathAddr, now time.Time) (PathTicket, error)

func (l *Ledger) Redeem(ticket PathTicket, path PathAddr, now time.Time) (RedeemResult, error)

func (l *Ledger) Retire(connID []byte) int

func (l *Ledger) Sweep(now time.Time) int

func (l *Ledger) Snapshot() ([]PathTicket, error)

func (l *Ledger) Restore(tickets []PathTicket) error

func WithTicketTTL(d time.Duration) Option

func (p PathAddr) String() string

行为与边界：

① Issue 校验连接 ID 非空，空值返回 ErrEmptyConnID；地址要求 IP 非空且端口在 1 到 65535 之间，否则返回 ErrBadPath。

② 票据 ID 取十六字节随机数的十六进制，固定三十二个字符，同一账本内不得出现重复 ID。

③ 过期时间等于签发时间加 TTL，是绝对时间而不是滑动窗口；同一连接同一路径只允许一张有效票据，重复签发返回 ErrTicketExists。

④ 单连接票据数与全局票据数是两处硬上限，任一超限返回 ErrTicketLimit，不得为了腾出位置而淘汰仍在途的票据。

⑤ Redeem 在每连接互斥锁内完成，同一票据被并发兑换时只能有一个成功，其余一律返回已消费。

⑥ 兑换路径必须与签发时完全一致，不一致返回 path-mismatch，并且票据保持未消费，换回正确路径仍然可以兑换。

⑦ 兑换时间不早于过期时间返回 expired，票据继续留在账本里等待清扫，便于事后审计。

⑧ 未知票据返回 unknown，已退役票据返回 retired，两种结果都不改变账本内容。

⑨ 同一 NAT 端口复用的情况下，票据只认签发给它的那条连接，归属按签发连接结算，而不是按最近一次兑换的连接结算。

⑩ 过期瞬间与兑换并发时，以每连接锁内的判定时刻为准，先取得锁的一方决定胜负，另一方按判定结果返回，不能出现双方都成功。

⑪ Retire 把该连接下所有未清扫票据标记为退役并返回条数；退役票据不得复活，客户端迁移回旧路径重新出示也不放行。

⑫ Sweep 只清理已过期票据并返回清理条数，不得动未过期与正在兑换中的票据；Snapshot 与 Restore 保存票据的全部字段，恢复后容量计数与索引保持一致。

硬约束：每连接互斥锁保证同一票据只有一个赢家，计数与状态变更必须原子完成；单连接与全局两处容量上限都是硬上限，超限立即失败；快照恢复必须幂等，恢复后票据字段、容量计数与兑换状态要逐条对应。

验收：go test ./... 的十五条用例必须全过，不得改动用例、跳调用例或按固定输入写死；并发与状态恢复自行验证；只做本地实现，只依赖标准库。

## 运行方式

模块路径 `gsb/batch53-go-safety-c-02`，包名 `task`，实现文件 `quic_path_ticket_ledger.go`，用例位于 `tests/`。

```bash
go test ./... -count=1
```

# TCP 连接级重传预算与拥塞缩容

## 题面

运维值班组在凌晨的断线告警里发现一类反复出现的异常：同一台边缘网关上的长连接先被判定为超时重传，随后又因为发送额度被反复扣减而直接掉线，可抓包显示对端其实已经回过确认；另一些连接在拥塞信号到达后额度没有缩容，持续重传把出口带宽打满。更棘手的是，连接摘除之后仍有迟到的确认把额度加了回去，同一段序号也被登记了两次。请在 gsb/batch53-go-safety-c-03 的 tcp_retransmit_budget.go 里把 RetransmitBudget 补全，包名 task，调用方按下面的签名接入：NewRetransmitBudget(cfg RetransmitLimits) *RetransmitBudget、OnSegment(conn ConnID, seq uint32, sent time.Time) error、OnAck(conn ConnID, ack uint32, now time.Time) (Release, error)、OnTimeout(conn ConnID, now time.Time) (Backoff, error)、OnCongestion(conn ConnID, signal Signal) int、Conn(conn ConnID) (ConnBudget, bool)、Remove(conn ConnID) bool、Len() int、Stats() BudgetStats、Snapshot() ([]ConnBudget, error)、Restore([]ConnBudget) error。

需要落实的行为：

1) 配置里 Credit 至少为 1、BaseRTO 为正、MaxRTO 不小于 BaseRTO、MinRetransmits 至少为 1、MaxConns 至少为 1；任何一项不满足时，记账类操作一律返回 ErrBadLimits，不得留下半张连接表。
2) 首次登记某条连接时建立满额信用并记录活动时间；每成功登记一段扣减 1 个信用单位，同一连接重复登记同一序号返回 ErrDuplicateSeq，且不重复扣减；信用为零时继续登记返回 ErrBudgetExhausted，在途段数保持不变。
3) OnAck 以累计确认号释放覆盖到的段，返回释放段数、归还信用与剩余在途数；重复确认只返回零段零信用，不返回错误；连接不存在返回 ErrNoConn。
4) 同一个确认一次覆盖多个未确认段时，归还按实际覆盖段数计算，且总信用不得超过初始额度。
5) OnTimeout 让退避次数加一，重传间隔从 BaseRTO 起按 2 的幂增长并封顶 MaxRTO，每次超时消耗 1 个信用单位。
6) 退避次数达到 MinRetransmits 且信用已经耗尽时判定连接失败，从连接表摘除并返回 ErrConnFailed，结果里的 Exhausted 为真；未达门槛时只返回 ErrBudgetExhausted，连接保留。
7) OnCongestion 按信号缩容：loss 将剩余信用减半，ecn 按 Level 扣减，delay 扣 1，最低到 0 并返回剩余信用；未知连接返回 0，未知信号类型按拒绝处理且不改变额度。
8) 退避计时器与手动拥塞信号几乎同时到达时，两者的先后归属要稳定，不能出现信用被退避和拥塞各扣一次的结果。
9) 连接已从表中摘除后到达的迟到确认必须被忽略，不得复活连接、不得归还信用，也不得改动统计。
10) 连接数达到 MaxConns 后新连接仍要建表，按最后活动时间淘汰最久未活动的连接；淘汰只影响被选中的那一条。
11) Snapshot 按连接标识升序输出信用、在途段数、退避次数和最后活动时间；Restore 校验重复连接、负信用与超过初始额度的信用，非法内容返回 ErrBadSnapshot 且保持原状态，合法内容恢复后 Len、Conn、Stats 与快照前一致。

硬约束：同一条连接会被多个收发协程同时登记、确认与超时，信用扣减和归还必须在同一把锁内完成，任何时刻不得出现负信用或重复归还；快照与恢复要么全成要么全不成，恢复过程中并发读写只能看到旧表或新表。单条连接的在途段数受信用额度约束，连接表总量受 MaxConns 配额约束，反复超时不得把额度扣成负数。

验收要求：go test ./... 的 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发登记与快照恢复自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-c-03`
- 实现文件：`tcp_retransmit_budget.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`RetransmitBudget`

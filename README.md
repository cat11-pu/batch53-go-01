# batch53-go-game-c-06

线上发布会的直播里，主讲人切场景后观众端会花屏一两秒才恢复。回放看，切场景时关键帧请求发出去了，但没有真正落到应答台账上，部分观众会话的请求点没有被 IDR 覆盖，补发又因为去重窗口太粗被当成重复请求丢掉，台账里既查不到请求也查不到补发记录，只能等观众重连。请补完这套台账：模块路径 gsb/batch53-go-game-c-06，文件 keyframe_ack_ledger.go，包名 task，核心类型 KeyframeAck。

接口如下：
NewKeyframeAck(cfg LedgerConfig) (*KeyframeAck, error)
(*KeyframeAck) Request(session string, atSeq uint32) (Ticket, error)
(*KeyframeAck) OnIDR(seq uint32, ts uint32) int
(*KeyframeAck) Ack(t Ticket) error
(*KeyframeAck) PendingFor(session string) []Ticket
(*KeyframeAck) PendingCount() int
(*KeyframeAck) ReportLoss(session string, fromSeq uint32) int
(*KeyframeAck) Expire(now time.Time) int
(*KeyframeAck) Snapshot() LedgerSnapshot
(*KeyframeAck) Restore(s LedgerSnapshot) error
(*KeyframeAck) Stats() LedgerStats
(*KeyframeAck) SetLimits(maxInflight, dedupWindow int) error

LedgerConfig 含 MaxInflight、DedupWindow、TicketTTL；Ticket 含 ID、Session、AtSeq、Created；LedgerStats 至少含 Requested、Covered、Acked、Expired、Resends。错误码用 ErrInvalidConfig、ErrUnknownTicket、ErrAlreadyAcked、ErrSessionLimit、ErrDuplicateRequest。

行为与边界：
① MaxInflight、DedupWindow、TicketTTL 非正时构造返回 ErrInvalidConfig；Request 的会话名为空返回 ErrInvalidConfig。
② Request 返回票据，ID 全局递增且非零，票据带回会话名与请求点，已确认票据的编号不再复用；在飞票据数达到 MaxInflight 后再请求返回 ErrSessionLimit。
③ 同一会话在上次请求之后经过的 IDR 数不足 DedupWindow 时再次请求返回 ErrDuplicateRequest，达到窗口后允许再次请求。
④ OnIDR 只有在 IDR 序号不早于票据请求点时才把该票据计为覆盖，返回本次新覆盖的数量；同一 IDR 可以一次覆盖多个会话。
⑤ 被覆盖的票据从补发队列中移除但仍留在台账里等待确认，PendingFor 只返回该会话尚未确认且尚未被覆盖的票据，补发队列与台账计数是两份视图。
⑥ Ack 确认票据后再次确认返回 ErrAlreadyAcked；确认不在台账中的票据返回 ErrUnknownTicket。
⑦ ReportLoss 把该会话请求点不早于给定序号的票据重新放回补发队列并消耗去重窗口，返回重新入队数量，Resends 累加。
⑧ Expire 清理超过 TicketTTL 的未确认票据并返回数量，Expired 累加，清理后的台账不再统计为在飞票据。
⑨ 会话在 IDR 到达之后才第一次请求，且请求点早于该 IDR 时，不能把这个旧 IDR 当成覆盖；IDR 序号 uint32 回绕之后与请求点的先后比较必须仍然正确；票据过期与被覆盖落在同一时刻时，台账只能归入一类并只记一次账。
⑩ Snapshot 与 Restore 要把未确认票据、已确认集合与最近 IDR 一起带过去，恢复后补发队列与确认行为一致，快照中票据数超过 MaxInflight 时返回 ErrSessionLimit。

硬约束：Request、OnIDR、Ack、ReportLoss 可能被多个会话线程并发调用，票据编号分配、覆盖判定与队列增删必须原子完成，不允许同一张票据被覆盖两次或被确认两次；在飞票据数与去重窗口是硬上限，超限只能按上面的错误码拒绝。

验收：go test ./... 的 15 条用例必须全部通过，不允许改测试、跳过或按固定输入写死；并发与快照恢复需要自行验证；只做本地实现，不接外部服务。

## 运行方式

模块路径 `gsb/batch53-go-game-c-06`，包名 `task`，实现文件 `keyframe_ack_ledger.go`，测试目录 `tests/`。

```bash
go build ./...
go vet ./...
go test ./...
```

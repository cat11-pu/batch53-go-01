# batch53-go-safety-b-11

模块路径 `gsb/batch53-go-safety-b-11`，包名 `task`，源文件 `csp_nonce_ledger.go`，测试位于 `tests/test_csp_nonce_ledger_test.go`。

## 题面

安全值守组在月度审计里翻出一份棘手的工单：同一个页面被重复回放时，内联脚本仍然带着上一份响应的 nonce 照常执行，浏览器把内容安全策略整段忽略；另有几份告警显示网关追加的策略头把源站写的指令挤掉了。追查下来，签发侧把 nonce 当成随手拼的随机串，既不登记引用也不在消费后置位，页面正文里的多个脚本标签更是各写各的。现在要求把 `gsb/batch53-go-safety-b-11` 里的 `csp_nonce_ledger.go` 补齐，核心类型名 `Nonce`，包名 `task`，账本类型 `Ledger`。

公开签名按下面逐字落地：

```go
func NewNonceLedger(opts ...Option) *Ledger
func WithTTL(d time.Duration) Option
func WithCapacity(n int) Option
func WithPolicy(base string) Option
func WithClock(now func() time.Time) Option
func (l *Ledger) Issue(reqID string) (Nonce, error)
func (l *Ledger) Mark(n Nonce, sel string) (Nonce, error)
func (l *Ledger) Consume(n Nonce) (Verdict, error)
func (l *Ledger) Header(n Nonce) (string, error)
func (l *Ledger) Audit(body string, n Nonce) (Verdict, error)
func (l *Ledger) Snapshot() (LedgerState, error)
func (l *Ledger) Restore(st LedgerState) error
```

行为与边界：

① Issue 每次返回互不相同的 nonce，Value 非空，ReqID 原样记下，状态为 issued；reqID 为空报 ErrBadRequest。
② Value 用 base64 无填充的 URL-safe 变体编码；同一份 nonce 以标准 base64 写法或补了等号的写法传入时，账本按同一个 nonce 处理，不得多出条目。
③ Mark 记下脚本选择器并把状态推到 marked，选择器为空报 ErrBadSelector；已消费的 nonce 再 Mark 报 ErrInvalidState。
④ Consume 首次返回 Allowed 为真且不报错；再次消费不得二次成功，原样返回首次的判定并报 ErrNonceReused。
⑤ 账本里没有的 nonce 一律按拒绝处理，报 ErrUnknownNonce。
⑥ Header 在未配置基础策略时返回 `script-src 'nonce-<Value>'`（单引号包裹，值与 Value 完全一致）；未登记的 nonce 报 ErrUnknownNonce。
⑦ 构造时传入基础策略（例如 `default-src 'self'; img-src 'self'`）时，新生成的 script-src 指令排在已有指令之前，其余指令保持原有先后；基础策略里已有的 script-src 不再保留，以免后写的那份把新 nonce 吃掉。
⑧ Audit 在正文里查找 `nonce="<Value>"`，命中一次时 Allowed 为真且 Count 为 1；一次都没有报 ErrNonceMismatch。
⑨ 同一页面上多个脚本标签引用同一个 nonce 时，Count 按标签实际出现次数计算；同一份正文重复审计只保留一次记录，不把引用次数翻倍。
⑩ TTL 从签发时刻起算，过期条目在 Consume 时按拒绝处理并报 ErrExpired，且不再占用存活名额。
⑪ 存活条目达到容量上限时，Issue 先清理过期条目，仍不够才按签发顺序淘汰最旧的一条；被淘汰的 nonce 之后一律报 ErrUnknownNonce。
⑫ Snapshot 给出某一时刻的一致视图，Restore 之后在快照之后签发的 nonce 视为不存在；恢复的条目数超过容量报 ErrCapacity，代次比当前更新的状态不许覆盖进来。

硬约束：

- 同一 nonce 的并发消费必须严格一次：只有一个调用拿到成功，其余全部按重复消费返回；引用计数与状态置位在同一把锁内完成。
- 签发、过期清理与淘汰串行化，并发 Issue 不得让存活条目数越过容量。
- 快照与恢复必须能重复执行，恢复后的账本可以继续签发与消费，计数器不回到初始值。

验收：`go test ./...` 的 15 条必须全过；不得修改测试、跳过用例或按固定输入写死；并发与恢复场景自行验证；只做本地实现，不接外部存储与网络。

## 运行方式

```bash
cd batch53-go-safety-b-11
go build ./...
go vet ./...
go test ./... -count=1
```

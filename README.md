# batch53-go-safety-b-12

模块路径 `gsb/batch53-go-safety-b-12`，包名 `task`，源文件 `message_framing_reconciler.go`，测试位于 `tests/test_message_framing_reconciler_test.go`。

## 题面

运维在周四凌晨收到一串 502 告警，追下去发现同一批请求里有一部分被上游错切成两条消息，后一条的前缀被当成新请求处理，拦截日志里出现了从没见过的路径；另一部分请求则卡在连接上等一个永远不会到来的消息体。排查结论是入站侧对 Content-Length 与 Transfer-Encoding 的处理各写各的，重复头没有折叠，分块体的边界靠猜。现在要求把 `gsb/batch53-go-safety-b-12` 里的 `message_framing_reconciler.go` 补齐，核心类型名 `Framing`，包名 `task`，裁决器类型 `Reconciler`。

公开签名按下面逐字落地：

```go
func NewReconciler(opts ...Option) *Reconciler
func WithMaxHeaderBytes(n int) Option
func WithMaxChunkBytes(n int64) Option
func WithMaxChunks(n int) Option
func (r *Reconciler) Parse(head []byte) (Framing, error)
func (r *Reconciler) Reconcile(f Framing, pol Policy) (Framing, error)
func (r *Reconciler) Boundary(f Framing) (int64, error)
func (r *Reconciler) Drain(src io.Reader, f Framing) (int64, error)
func (r *Reconciler) Verdict(f Framing) (Decision, error)
func (r *Reconciler) Snapshot() (ConnState, error)
func (r *Reconciler) Restore(st ConnState) error
```

行为与边界：

① 头部必须以空行结尾、请求行三段齐全且版本为 HTTP/1.1 或 HTTP/1.0，否则分别报 ErrIncompleteHead 与 ErrBadRequestLine；任何一行缺少冒号报 ErrMalformedHeader。
② Host 头缺失报 ErrMissingHost，出现两次及以上报 ErrDuplicateHost，超出的那份不参与后续裁决。
③ 只有 Content-Length 时，ContentLength 取其数值，Chunked 为假，HeaderBytes 等于原始头部字节数。
④ 重复出现的 Content-Length 值完全相同时折叠成一条；值不一致时立刻报 ErrMalformedHeader，不允许挑其中一条继续。
⑤ 只有 Transfer-Encoding: chunked 时，Chunked 为真，ContentLength 记为 -1。
⑥ Transfer-Encoding 的取值按逗号拆开逐个做小写归一，最后一个编码不是 chunked 时（例如 `chunked, gzip`）按协议错误拒绝，报 ErrUnsupportedEncoding。
⑦ Content-Length 与 Transfer-Encoding 同时出现时把 Conflict 置真；Reconcile 在 Policy{Strict: true} 下把 Decision 置为 reject 并报 ErrConflictingFraming，非严格模式按 PreferChunked 选定唯一一种界定并把 Conflict 清掉。
⑧ Boundary 对定长帧返回声明的长度，对分块帧返回 -1，对冲突帧报 ErrConflictingFraming；既没有 Content-Length 也没有分块标记的帧报 ErrNoBoundary，不能默认按零长度处理。
⑨ Drain 处理定长帧时读满 ContentLength 字节，实际读到的字节数少于声明时报 ErrShortBody 并带回已经读到的字节数。
⑩ Drain 处理分块帧时按十六进制块长累加解码字节，块长行上分号后面的扩展不计入块大小，末尾的零块与尾随头一并吃掉。
⑪ 单个块超过 WithMaxChunkBytes 报 ErrChunkTooLarge，块数超过 WithMaxChunks 报 ErrTooManyChunks，两种越界都不做截断。
⑫ Parse 得到的帧带当前连接代次；一次 Drain 成功后代次自增，旧代次的帧再来做 Boundary、Drain 或 Verdict 一律报 ErrStaleGeneration；Snapshot 与 Restore 覆盖代次、已排空字节与关闭标记，恢复后同一帧可以重新排空，代次比当前更新的状态报 ErrStaleState。

硬约束：

- 同一连接的并发排空必须串行并按代次裁决：多个调用同时拿同一帧排空，只能有一个成功，其余全部按代次过期拒绝。
- 头字节数、单块长度与块数是硬上限，越界按协议错误关闭连接，不允许截断后继续交付消息体。
- 关闭后的连接对任何帧操作都报 ErrClosedConn，恢复状态不能把已关闭的连接重新打开成可用。

验收：`go test ./...` 的 15 条必须全过；不得修改测试、跳过用例或按固定输入写死；并发与恢复场景自行验证；只做本地实现，不接外部存储与网络。

## 运行方式

```bash
cd batch53-go-safety-b-12
go build ./...
go vet ./...
go test ./... -count=1
```

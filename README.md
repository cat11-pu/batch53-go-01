# batch53-go-safety-b-15

模块路径 `gsb/batch53-go-safety-b-15`，包名 `task`，源文件 `upload_magic_admission.go`，测试位于 `tests/test_upload_magic_admission_test.go`。

## 题面

运营后台的附件上传接口在本周被安全扫描标红：一批扩展名是 .png 的文件实际是可执行程序，落盘之后被当成图片预览；另有一批把一个压缩包伪装成 Word 文档，解压后内容与声明完全无关。复核发现准入侧只看客户端给的 Content-Type，用的还是“后缀在白名单里就放行”的老逻辑，多态文件、超大首部与重复上传都没有处理。现在要求把 `gsb/batch53-go-safety-b-15` 里的 `upload_magic_admission.go` 补齐，核心类型名 `SniffedUpload`，包名 `task`，准入器类型 `Gate`。

公开签名按下面逐字落地：

```go
func NewGate(opts ...Option) *Gate
func WithMaxBytes(n int64) Option
func WithMaxHeadBytes(n int) Option
func WithMaxEntries(n int) Option
func (g *Gate) Sniff(head []byte) (SniffedUpload, error)
func (g *Gate) Declare(u SniffedUpload, mime string) (SniffedUpload, error)
func (g *Gate) Admit(u SniffedUpload, pol Policy) (Verdict, error)
func (g *Gate) Rescan(r io.Reader, u SniffedUpload) (SniffedUpload, error)
func (g *Gate) Quarantine(u SniffedUpload) (string, error)
func (g *Gate) Snapshot() (QuarantineState, error)
func (g *Gate) Restore(st QuarantineState) error
```

行为与边界：

① Sniff 对空首部报 ErrEmptyHead，首部超过 WithMaxHeadBytes 报 ErrHeadTooLarge；成功时按首部字节算出摘要、长度与内容族。
② 识别 PNG、JPEG、GIF、PDF、ZIP、UTF-16、可执行文件与二进制兜底这几种族，魔数比对按字节前缀严格进行。
③ 以 `PK` 开头的首部先看容器内是否带 OOXML 的目录标记，带标记的归 ooxml，其余才归 zip，判定顺序不能反。
④ UTF-16 的 BOM 以及以空字节打头的文本归 utf16，不能因为首字节不是可打印字符就直接落到二进制兜底。
⑤ 首个魔数之后又出现另一族魔数时，把 Polymorphic 置真，Admit 遇到这种内容一律拒绝。
⑥ Declare 去掉分号后面的参数并转成小写，传入空串或缺少斜杠时报 ErrBadMime。
⑦ Admit 先拒可执行族（ErrExecutableRejected），再拒多态内容（ErrPolymorphic）；总字节超过策略上限时先隔离再报 ErrTooLarge，不做截断放行。
⑧ 声明类型与内容族不一致报 ErrTypeMismatch，声明类型不在允许列表里报 ErrNotAllowed，策略里列出的禁用族报 ErrBlockedFamily。
⑨ 声明为 `application/octet-stream` 时按内容族推导实际类型再走允许列表，不能因为类型含糊就直接放行。
⑩ Rescan 重读整个内容，读取时按上限多读一个字节做判断，长度超限报 ErrTooLarge，正常时更新长度、摘要与内容族。
⑪ Quarantine 以摘要为键，同一摘要重复隔离返回同一路径且只占一条记录，摘要为空报 ErrNoDigest；隔离区条目达到 WithMaxEntries 时新摘要报 ErrQuarantineFull，已经在册的摘要仍按幂等返回原路径。
⑫ Snapshot 与 Restore 覆盖隔离区条目与代次，恢复后代次比当前更新的状态报 ErrStaleState。

硬约束：

- 同一摘要的并发隔离必须原子去重：多个请求同时隔离同一份内容只能产生一条记录，并且返回同一路径。
- 首部探测字节、文件总字节与隔离区条目数是硬上限，越界直接拒绝或隔离，不允许截断后放行。
- 快照可以反复恢复，恢复后的条目、路径与代次一一对应，不影响正在隔离的请求。

验收：`go test ./...` 的 15 条必须全过；不得修改测试、跳过用例或按固定输入写死；并发与恢复场景自行验证；只做本地实现，不接外部存储与网络。

## 运行方式

```bash
cd batch53-go-safety-b-15
go build ./...
go vet ./...
go test ./... -count=1
```

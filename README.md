# Zip Slip 条目归属：归档条目名归一后必须落在解压根内，符号链接与硬链接目标同样受约束

周五下午，租户服务把一批客户上传的资料包解压到自己的目录，结果运维发现数据盘根下多出了几个不该存在的文件，一个包里的软链接还指向了宿主机上的密钥目录。排查后确认，解压服务只做了简单的字符串拼接，条目名里的上级目录跳转、绝对路径和链接目标都没有裁决，同一批条目被并发写出时统计也乱序提交，事后无法判断哪些文件写完整了。

出问题的代码在模块 gsb/batch53-go-safety-b-08，文件 archive_entry_containment.go，包名 task，核心类型是 ArchiveEntry，条目归一、落点裁决、链接解析与提取统计都由 Extractor 承担。现有对外契约如下，签名不得改动：

```go
func NewExtractor(opts ...Option) *Extractor
func WithMaxEntries(n int) Option
func WithMaxEntryBytes(n int64) Option
func WithMaxTotalBytes(n int64) Option
func (x *Extractor) Open(r io.ReaderAt, size int64) ([]ArchiveEntry, error)
func (x *Extractor) Normalize(e ArchiveEntry) (ArchiveEntry, error)
func (x *Extractor) Contain(e ArchiveEntry, root string) (Verdict, error)
func (x *Extractor) LinkTarget(e ArchiveEntry, root string) (string, error)
func (x *Extractor) Extract(e ArchiveEntry, root string) (Stats, error)
func (x *Extractor) Snapshot() (ExtractState, error)
func (x *Extractor) Restore(s ExtractState) error
func (x *Extractor) Register(e ArchiveEntry) error
func (x *Extractor) Sequence() ([]int, error)
```

故障单要求补齐下面这些行为：

① Normalize 以斜杠为分隔符消掉单个点与重复分隔符，结果不得以斜杠开头，空名返回 ErrInvalidEntry。
② 归一之后仍然含上级目录跳转、越出根的返回 ErrEscapesRoot，不做任何猜测式修正。
③ 条目名本身以斜杠开头视为绝对路径，返回 ErrAbsoluteName，不尝试截断成相对名。
④ Contain 把归一名接到 root 之下，成功时返回 Verdict.OK 为 true、Path 为绝对落点，路径里不出现重复斜杠，root 末尾的斜杠先被吃掉。
⑤ Contain 遇到越界或不合法条目返回 Verdict.OK 为 false、Code 为 escapes-root 与 ErrEscapesRoot。
⑥ LinkTarget 对符号链接条目返回 root 之下的绝对目标；链接目标为绝对路径或跳出租户根时返回 ErrEscapesRoot，不允许穿透。
⑦ Register 同一条目名先到者胜，后来者返回 ErrDuplicateEntry 且不得覆盖已登记的大小与序号。
⑧ 登记条目数超过 WithMaxEntries 时返回 ErrEntryLimit，已登记条目全部保留。
⑨ Sequence 按条目 Index 升序返回序号，与登记先后无关。
⑩ Extract 在单条目字节超过 WithMaxEntryBytes 或累计字节超过 WithMaxTotalBytes 时返回 ErrBytesExceeded，Stats.Partial 置为 true，已完成条目保留，超出预算的条目在写出之前就被拒绝。
⑪ 条目名里出现反斜杠或形如 C: 的驱动器前缀时，按外来归档名处理，不得当成目录跳转；名字以斜杠结尾代表目录条目，与空目录条目一样按目录落点处理。
⑫ 符号链接指向归档内另一个链接时需要二次解析，直到落到真实条目；解析次数要有上限，形成环时返回 ErrEscapesRoot 而不是递归下去。

硬性约束有三条。并发与账目：同一归档内的并发提取按条目序号顺序提交统计，重复条目名原子登记只成功一次，拒绝计数只增不减。状态与恢复：Snapshot 给出已登记条目数、累计字节与序号序列，Restore 之后 Sequence 与 Snapshot 必须与快照一致。容量上限：条目数、单条目解压字节与总解压字节都是硬上限，超限立即停止，已写文件标记为部分完成。

验收口径：go test ./... 的 15 条必须全部通过；不得修改、跳过或按固定输入写死结果；并发与快照恢复需要自行验证；只做本地实现，只允许使用标准库。

## 运行方式

模块路径 `gsb/batch53-go-safety-b-08`，包名 `task`。在包目录下依次执行：

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

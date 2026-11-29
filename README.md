# gsb/batch53-go-safety-b-21

凌晨巡检发现审计网关的日志行数与入库条数对不上：上游把用户提交的昵称直接拼进日志，有人在昵称里塞了回车和制表符，一条记录在采集端被切成三行，紧接着又出现一整段被终端解释的转义序列，值班同学把这批记录当成两条不同事件分别归档，事后回溯只能人工比对原始字节，排障时间被拖长了一整天。同一天还有一条字段超长的记录被写出半行，采集端解析失败后整批回滚。现在需要把日志字段的归一、转义、截断和写出收敛到一个可复用的编码器里，保证一行一条记录、超限整条丢弃，并且同一个写出器被多个协程共享时不会互相截断。

落点是模块 gsb/batch53-go-safety-b-21 的 log_record_encoder.go，包名 task，核心类型 LogRecord，配套公开类型有 Sink、Writer、WriterConfig、WriterState 与 Option。关键签名如下：

func NewRecord(fields map[string]any) (LogRecord, error)

func Encode(r LogRecord, sink Sink) ([]byte, error)

func Sanitize(v any, sink Sink) (any, error)

func Truncate(r LogRecord, max int) (LogRecord, error)

func ParseSink(name string) (Sink, error)

func WithMaxFieldBytes(n int) Option

func NewWriter(cfg WriterConfig, opts ...Option) *Writer

func (w *Writer) Enqueue(r LogRecord) error

func (w *Writer) Flush(dst io.Writer) (int, error)

func (w *Writer) Write(dst io.Writer, r LogRecord) (int, error)

func (w *Writer) Snapshot() (WriterState, error)

func (w *Writer) Restore(st WriterState) error

行为与边界：

① NewRecord 复制传入字段并拒绝空字段集，空字段集返回 ErrEmptyRecord，默认目标是 json。

② Encode 输出以单个换行结尾的单行结果，json 目标的键按字节升序排列，同一份字段两次编码必须逐字节相同，目标非法返回 ErrUnsupportedSink。

③ 文本目标把反斜杠、回车、换行、制表写成可见转义序列；syslog 目标对 ESC 与控制字节的处理与文本目标不同，按各自规则输出。

④ Sanitize 递归归一字符串与映射，映射键升序，嵌套深度超过八层返回错误，不支持的类型返回 ErrUnsupportedType。

⑤ 非 UTF-8 字节与不成对的 UTF-16 代理对一律替换为 U+FFFD，不中断整条编码。

⑥ Truncate 把字符串字段压到 max 字节以内并在尾部保留三个点的截断标记，截断点必须落在字符边界上，不许留下半个字符，max 小于标记长度返回 ErrTruncLimit。

⑦ 单字段超过 MaxFieldBytes 返回 ErrFieldOverLimit，单条记录超过 MaxRecordBytes 返回 ErrRecordOverLimit。

⑧ 待写队列达到 QueueDepth 时整条丢弃、丢弃计数加一并返回 ErrQueueOverflow，绝不写出半行。

⑨ 同一 Writer 被多个协程同时写入时，每条记录整体追加，行序与入队顺序一致。

⑩ 相同 Seq 的记录重复写入视为同一键，不产生重复行并返回零字节。

⑪ Snapshot 取出已写序号、丢弃计数与待写长度；Restore 遇到待写长度非零的状态返回 ErrInvalidState。

⑫ ParseSink 接受 json、text、syslog 三个名字，比较前去掉首尾空白，其他名字返回 ErrUnsupportedSink。

硬约束：字段字节、单条字节与队列长度是三处硬上限，超限一律丢弃而不是降级写出半行；并发场景下每条记录整体追加且顺序稳定；重试写入与状态重建必须幂等，恢复后序号、丢弃计数与字段上限保持一致。

验收：go test ./... 的十五条用例必须全过，不得改动用例、跳调用例或按固定输入写死；并发与状态恢复自行验证；只做本地实现，只依赖标准库。

## 运行方式

模块路径 `gsb/batch53-go-safety-b-21`，包名 `task`，实现文件 `log_record_encoder.go`，用例位于 `tests/`。

```bash
go test ./... -count=1
```

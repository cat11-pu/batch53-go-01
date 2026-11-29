# 接入层 PROXY 协议头解析错乱故障

## 题面

边缘接入层上线 PROXY protocol 解析后，两类故障同时出现：长连接复用场景下，客户端把 v1 头分成两个包发来，行结束符正好被拆到两个包里，网关把半个头当成畸形数据直接断开；v2 头声明的长度比当前读到的字节多时，解析器却按已有字节硬解，读出错乱的源地址，把访问控制判到了别的租户。还有一处更隐蔽：地址族为 UNSPEC 的头解析后仍带着上一跳的地址，审计日志把原始连接对端记错；健康检查使用的 LOCAL 连接也被写入了虚假源地址。值班同学回滚后还发现，粘包场景下同一段字节被解析了两遍，审计里出现重复的源地址记录。

问题落在 `gsb/batch53-go-safety-c-15` 的 `proxy_header_parser.go`，包名 `task`，解析结果类型 `ProxyHeader`，解析器 `Parser`，配置 `ParseLimits`（MaxHeaderBytes、MaxTLVs）。请按下列约定修正行为：

func NewParser(limits ParseLimits) *Parser
func (p *Parser) Feed(b []byte) (ProxyHeader, error)
func (p *Parser) Need() int
func (p *Parser) Local() bool
func (p *Parser) TLV(kind byte) ([]byte, bool)
func (p *Parser) Reset() error
func (p *Parser) Snapshot() (ParserState, error)
func (p *Parser) Restore(s ParserState) error
func (p *Parser) Consumed() int
func (p *Parser) Buffered() int
func (p *Parser) Done() bool

行为清单：

1. Feed 增量累积字节，任意切分的粘包与半包都要能正确拼出同一个头；未凑齐时返回 ErrIncomplete，不得丢弃已收到的前缀。
2. v1 行结束符 CRLF 被拆到两次 Feed 的边界时必须继续等待，不得把前半段当成协议错误。
3. v1 只接受 TCP4、TCP6 与 UNKNOWN 三种写法，其余传输协议返回 ErrProtocol 并清空缓冲，错误后不得再保留残包。
4. Need 在尚未看到 v1 终止符时返回 -1，长度已确定时返回还差的字节数，供上层决定是否继续读。
5. 头长度超过 MaxHeaderBytes 时返回 ErrHeaderTooLong，缓冲立即清空，不缓冲剩余数据，防止被慢速攻击拖爆内存。
6. v2 声明长度大于当前可用字节时必须等待更多数据，不得按已有字节截断解析，也不得提前消费。
7. v2 的地址族与协议字段必须一致，例如 AF_INET 搭配 UNSPEC 协议属于非法组合，返回 ErrProtocol。
8. 未知 TLV 类型跳过但计入头总长，已知 TLV 可按类型取回；TLV 数量超过 MaxTLVs 返回 ErrProtocol。
9. 地址族为 UNSPEC 时地址必须清空，源目的地址均为无效值，不得沿用上一跳或默认地址。
10. LOCAL 命令不得改变连接对端地址，解析结果中的源目的地址为空，Local 返回 true。
11. 已消费字节不可重复消费：Consumed 单调累计，解析完成后再 Feed 返回 ErrAlreadyDone，只有 Reset 之后才能解析新头并清空旧 TLV。
12. Snapshot 与 Restore 支持半包迁移，恢复后继续 Feed 必须得到同一个头，Consumed 与原始流中该头的字节数一致。

硬约束：解析进度只增不减，已确认的字节不得被二次解析或回退；头长与 TLV 数量是两条硬上限，任何一条触发都必须立刻释放缓冲；半包状态必须可快照迁移，迁移前后计数与缓冲内容完全一致。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；半包切分与状态迁移场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-c-15
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-c-15`，包名 `task`，实现文件 `proxy_header_parser.go`，测试位于 `tests/test_proxy_header_parser_test.go`。

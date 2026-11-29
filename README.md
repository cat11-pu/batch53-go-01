故障单：静态资源服务的路径穿越告警被误报淹没

静态资源服务上线两周后，安全运营每天收到上千条路径穿越告警，绝大多数是误报：带 `%2e%2e` 的正常请求被判成逃逸，含中文名的请求被判成多轮解码未收敛；更麻烦的是同一请求路径并发触发检查时，结论在「原样」和「已逃逸」之间来回跳，进程重启后拒绝原因与轮次计数全部丢失，值班同事只能凭日志手工复核。相关代码在模块 `gsb/batch53-go-safety-b-02` 的 `traversal_decode_auditor.go`，包名 `task`，核心类型 `RawTarget`。

现有入口（包 `task`）：

- `func Decode(raw string, rounds int) (RawTarget, error)`
- `func Normalize(t RawTarget) (RawTarget, error)`
- `func Explain(t RawTarget) ([]Reason, error)`
- `func NewTraversalAuditor(opts ...Option) *TraversalAuditor`
- `func WithDecodeRounds(n int) Option`
- `func (a *TraversalAuditor) Check(t RawTarget, root string) (Verdict, error)`
- `func (a *TraversalAuditor) Resolve(t RawTarget, root string) (string, error)`
- `func (a *TraversalAuditor) Snapshot() (AuditState, error)`
- `func (a *TraversalAuditor) Restore(s AuditState) error`

需要落地的行为与边界：

① `Decode` 逐轮做百分号解码，某一轮结果不再变化就停止；`Rounds` 记实际发生过变化的轮数，`Converged` 表示已经稳定；`rounds` 非正返回 `ErrBadRounds`。

② 非法转义（`%zz`、结尾孤立的 `%`）返回 `ErrBadEscape`；解码后出现非法编码序列时同样按失败处理，不得把原样字节当作合法结果放行。

③ 单目标字节上限是 `MaxTargetBytes`（4096）；超限时按原串前缀截断，`Incomplete` 置真并返回 `ErrTooLong`，不允许返回完整解码结果。

④ `Normalize` 把反斜杠和连续斜杠归一成单个斜杠，删除单点段，用栈压缩双点段，并让 `Segments` 给出不含空段的段序列，`Decoded` 给出归一后的文本。

⑤ 归一时双点段越过首段即记为逃逸，但 `Normalize` 本身不返回错误，逃逸由 `Check` 与 `Resolve` 定性。

⑥ 段尾的点与空格按固定顺序剥离，剥离后变空的段整体丢弃；Windows 盘符、备用数据流冒号与扩展路径前缀按大小写折叠处理，段内出现冒号时记一条可疑原因。

⑦ `Check` 的结论按 `Level` 从低到高分为 `LevelRaw`、`LevelConverged`、`LevelChanging`、`LevelEscaped`，取目标当前状态能达到的最高一级；`LevelChanging` 与 `LevelEscaped` 一律 `Rejected`。

⑧ 同一个 `TargetKey` 的并发 `Check` 必须原子合并，只保留最坏结论；后到的较轻结论不得把已登记的最坏结论降级，返回的 `Verdict` 必须是最坏结论。

⑨ `Resolve` 把归一后的段接到 `root` 之下返回绝对路径；`root` 必须以斜杠开头且不含双点段，否则返回 `ErrBadRoot`；目标逃逸时返回 `ErrEscaped` 且路径为空串。

⑩ `Explain` 按 `Reason.Code` 输出原因，至少覆盖 `dotdot`、`unstable`、`ads-colon`、`incomplete` 四类，同一目标多次调用输出顺序稳定。

⑪ `Snapshot` 返回 `MaxRounds`、累计 `Rounds`、不同键数 `Keys`、`Escaped` 与 `Rejected` 两个按最坏结论统计的键数，以及最坏结论表；`Restore` 拒绝 `MaxRounds` 非正的状态并返回 `ErrBadState`，恢复后最坏结论必须完整保留。

⑫ 并发检查同一个键时，任何一次调用都不能读到半更新的计数；同一个目标重复检查时结论保持一致，累计轮次只增不减。

硬约束有两条：一是同一键的并发判定必须原子合并并保留最坏结论，计数不允许半更新；二是快照与恢复必须能跨越进程重启还原轮次预算、最坏结论表与拒绝计数。

验收方式：`go test ./...` 的 15 条用例必须全部通过；不得改动用例、跳过用例或按固定输入写死；并发与恢复自行压测确认；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-b-02`，源文件 `traversal_decode_auditor.go`，包名 `task`；用例位于 `tests/test_traversal_decode_auditor_test.go`。

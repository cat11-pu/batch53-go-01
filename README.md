故障单：文档预览服务被实体展开拖垮

文档预览服务上周连续两次被同一类文件打挂：一次是上传文件内嵌的 XML 带外部实体，预览进程去拉远端 DTD 时卡死；另一次是内部子集里堆了几千条实体声明，展开阶段内存飙升被内核杀掉。运维复盘还发现，同一个文件两次上传得到相反结论，灰度实例之间也不一致，根因是裁决缓存没有指纹、也没有单调合并，重启之后拒绝位与实体计数全部丢失。相关代码在模块 `gsb/batch53-go-safety-b-04` 的 `doctype_entity_gate.go`，包名 `task`，核心类型 `Doctype`。

现有入口（包 `task`）：

- `func Scan(r io.Reader) (Doctype, error)`
- `func NewEntityGate(opts ...Option) *EntityGate`
- `func WithExternalEntities(allow bool) Option`
- `func (g *EntityGate) Decide(d Doctype, pol Policy) (Verdict, error)`
- `func (g *EntityGate) EntityBudget(d Doctype, max int) (Doctype, error)`
- `func (g *EntityGate) Rewrite(d Doctype) ([]byte, error)`
- `func (g *EntityGate) Explain(d Doctype) ([]Reason, error)`
- `func (g *EntityGate) Snapshot() (AuditState, error)`
- `func (g *EntityGate) Restore(s AuditState) error`

需要落地的行为与边界：

① `Scan` 只读文档前导，最多读 `MaxScanBytes`（64 KiB）；读到根元素开始仍未出现 `<!DOCTYPE` 时返回 `Present` 为假的 `Doctype` 且不报错；超过上限返回 `ErrTooLong`。

② `Scan` 解析名称、`PUBLIC` 与 `SYSTEM` 标识、内部子集里通用实体和参数实体的声明条数；`Offset` 记声明起始字节，`Excerpt` 截取声明前的一小段原文。

③ 前导里的 BOM、XML 声明前后的空白不得影响 `<!DOCTYPE` 的定位，允许它出现在任意空白之后。

④ 实体名大小写与 `&#x` 数值引用按同一条声明等价处理，计数时不重复累加；条件段 `<![IGNORE[` 内部的声明不计入预算。

⑤ 声明缺少名称、子集未闭合、引号不配对时返回 `ErrBadDoctype`，不得带着半份结果继续往下走。

⑥ `WithExternalEntities(false)` 时任何外部子集一律拒绝；`Decide` 的 `Allowed` 同时受 gate 开关与 `Policy` 约束，`Policy.AllowInternalSubset` 为假时内部子集同样拒绝。

⑦ `Policy` 里的参数实体默认拒绝，只有 `AllowParamEntities` 为真才放行；`MaxEntities`、`MaxDepth` 为正数时超限即拒绝，并在 `Reasons` 里带出触发偏移。

⑧ `Decide` 按 `Doctype.Digest()` 缓存结论，同一指纹的判定只升不降：先被拒的文件，之后用更宽的策略再判仍然被拒，不得被覆盖成放行。

⑨ `EntityBudget` 的 `max` 必须为正，否则返回 `ErrBadMax`；声明条数超限时把 `Entities` 截到 `max`、置 `FlagOverflow`、把 `OverflowOffset` 指向第一条越界声明，并返回 `ErrEntityBudget`。

⑩ `Rewrite` 输出去掉外部子集与参数实体声明之后的最小 `<!DOCTYPE 名称>` 文本；没有 DTD 时返回 `ErrNoDoctype`；带内部子集时保留通用实体声明。

⑪ `Explain` 按 `Reason.Code` 给出原因，至少覆盖 `external-subset`、`param-entity`、`entity-budget`、`nested-depth` 四类，同一份声明多次调用顺序稳定。

⑫ `Snapshot` 返回 `ExternalAllowed`、不同指纹数 `Docs`、被拒指纹数 `Rejects`、累计实体数与升序指纹表；`Restore` 拒绝计数为负的状态并返回 `ErrBadState`，恢复后缓存与开关必须与快照一致。

硬约束有两条：一是同一指纹的并发裁决必须原子合并且只升不降，缓存与计数不允许半更新；二是实体条数与嵌套深度都是硬预算，超限即停在拒绝态并带出触发偏移，快照恢复后预算与计数必须完整。

验收方式：`go test ./...` 的 15 条用例必须全部通过；不得改动用例、跳过用例或按固定输入写死；并发与恢复自行压测确认；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-b-04`，源文件 `doctype_entity_gate.go`，包名 `task`；用例位于 `tests/test_doctype_entity_gate_test.go`。

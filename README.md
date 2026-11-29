故障单：解码白名单冻结之后仍然放行新类型

消息网关在大促前做安全加固，把反序列化改成白名单模式，上线第二天就出事：运维在灰度实例上冻结了白名单，主实例却还在接受新类型注册；同一个包里的两个同名类型（一个用别名、一个用全名）被算成两条记录，闭包深度因此翻倍，正常消息被误判成超预算；并发注册同名类型时后到者覆盖了先到者的字段定义，解出来的对象字段错位，下游对账全部失败。安全组要求把注册、冻结、闭包与准入一次补齐。相关代码在模块 `gsb/batch53-go-safety-b-05` 的 `decoder_type_registry.go`，包名 `task`，核心类型 `TypeDescriptor`。

现有入口（包 `task`）：

- `func NewDecoderRegistry(opts ...Option) *DecoderRegistry`
- `func WithMaxTypes(n int) Option`
- `func (r *DecoderRegistry) Register(td TypeDescriptor) error`
- `func (r *DecoderRegistry) Freeze() (Registry, error)`
- `func (r *DecoderRegistry) Lookup(name string) (TypeDescriptor, bool)`
- `func (r *DecoderRegistry) Closure(root string, depth int) ([]TypeDescriptor, error)`
- `func (r *DecoderRegistry) Admit(name string, budget Budget) (Verdict, error)`
- `func (r *DecoderRegistry) Snapshot() (RegistryState, error)`
- `func (r *DecoderRegistry) Restore(s RegistryState) error`

需要落地的行为与边界：

① `Register` 校验描述符：名字为空返回 `ErrEmptyName`；`Kind` 不在 `KindStruct`、`KindPointer`、`KindSlice`、`KindMap`、`KindInterface` 之内返回 `ErrBadKind`；注册总数超过 `WithMaxTypes` 给出的上限返回 `ErrMaxTypes`，且注册表保持原状。

② 同名重复注册返回 `ErrDuplicate`；并发注册同名类型时只保留先到者的描述，后到者同样拿到 `ErrDuplicate`，已有条目不受影响。

③ 包路径别名与仅大小写不同的同名类型折叠成一条记录，`Key()` 给出折叠后的规范键；`Lookup` 同时接受原名、别名与规范键。

④ `Freeze` 生成只读视图：`Names` 按字典序，`Count` 与 `Names` 长度一致，`Version` 每次状态推进加一；重复 `Freeze` 幂等，`Version` 不再变化。

⑤ 冻结之后任何 `Register` 一律返回 `ErrFrozen`，不得部分生效：写入失败后 `Lookup` 仍查不到新名字，`Count` 保持不变。

⑥ `Closure` 从根出发沿 `Wraps` 与 `Fields` 逐层展开，`depth` 为允许的层数，0 表示只看根；`depth` 超过 `MaxClosureDepth`（8）或为负返回 `ErrDepthExceeded`。

⑦ 闭包里引用到未注册类型返回 `ErrMissingType`，错误里带出缺失的名字，闭包结果不返回半份。

⑧ 指针、切片、映射的包装层每层都计入闭包深度：`KindPointer` 与 `KindSlice` 的 `Wraps` 指向元素类型，`KindMap` 的 `Wraps` 依次是键与值类型，不能把包装层当成零成本。

⑨ `Admit` 对未注册的根返回 `ErrUnregistered`，`Verdict.Missing` 填根名字；闭包规模超过 `Budget.MaxInstances`、层数超过 `Budget.MaxDepth`、或注册总量超过 `Budget.MaxTypes` 时返回 `ErrBudgetExceeded`；预算字段为 0 表示不限。

⑩ `Admit` 放行时 `Verdict.Allowed` 为真、`Depth` 填闭包实际层数、`Reasons` 为空；拒绝时 `Reasons` 至少一条非空。

⑪ `Snapshot` 返回 `MaxTypes`、`Frozen`、`Version` 与升序名字表；`Restore` 拒绝 `MaxTypes` 非正或 `Version` 为负的状态并返回 `ErrBadState`；恢复后冻结态与版本必须与快照一致，`Restore` 是替换而不是合并。

⑫ 注册与冻结并发时视图必须原子切换：任何一次 `Lookup` 要么看到冻结前的完整集合，要么看到冻结后的完整集合，不允许看到半张名字表。

硬约束有两条：一是注册与冻结必须原子切换视图，冻结后写入不得部分生效；二是注册总数、单根闭包深度与单流可实例化数量都是硬上限，超限即拒绝并保持注册表原状。

验收方式：`go test ./...` 的 15 条用例必须全部通过；不得改动用例、跳过用例或按固定输入写死；并发与恢复自行压测确认；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-b-05`，源文件 `decoder_type_registry.go`，包名 `task`；用例位于 `tests/test_decoder_type_registry_test.go`。

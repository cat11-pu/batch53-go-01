# GraphQL 选择集深度、别名计费与片段展开准入

## 题面

运营后台把报表查询直接交给 GraphQL 网关做准入，上周凌晨连着出了三件事：一次合并查询把准入线程卡住，堆栈里全是片段展开；同一页面匿名多次刷新后响应体膨胀到几十兆，日志显示别名被成倍放大；还有人提交了互相引用的片段，服务重启后一直卡在解析阶段。请在模块路径 gsb/batch53-go-safety-b-17 的 selection_depth_budget.go 里把 Operation 这套预算组件补齐，类型名 Operation，包名 task，对外签名保持不变：Parse(doc string) (Operation, error)、Expand(op Operation) (Operation, error)、Depth(op Operation) (int, error)、Charge(op Operation, b Budget) (Cost, error)、Admit(op Operation, b Budget) (Verdict, error)、Explain(op Operation) (string, error)、Snapshot() (DocState, error)、Restore(st DocState) error、WithMaxDepth(n int) Option、Configure(opts ...Option) error、Reset()、CacheLen() int。

需要落实的行为：

1) Parse 收到空文档返回 ErrEmptyDoc，花括号不配对或字段名缺失返回 ErrBadSyntax，mutation 与 subscription 一律返回 ErrUnsupportedOp，只接受查询语义。

2) 同一文档出现两个同名片段定义返回 ErrDuplicateFragment；同一份文档重复解析只保留一个缓存条目，缓存按整份文档文本命中。

3) Depth 按字段选择集嵌套计层，顶层字段算第 1 层，片段展开之后再计算，返回值必须是整数层数。

4) Expand 负责片段展开：引用未定义片段返回 ErrUnknownFragment，片段互相引用成环返回 ErrFragmentCycle，遇到环必须立即中止，不允许递归到栈溢出。

5) Charge 统计展开后的字段出现次数、显式别名数量与最大深度；三项预算里有任何一项非正数时返回 ErrBadBudget。

6) Admit 按深度、别名、字段的顺序裁决，越界返回 Admitted 为假，Reason 分别取 depth、aliases、fields；FirstOver 按响应路径字典序给出前三个越界节点，没有越界时为空。

7) Explain 输出固定文本 depth=<n> aliases=<n> fields=<n>，数值取展开后的结果，字段顺序与空格固定。

8) 并发解析同一文档只产生一个缓存条目；Configure 应用新的默认深度并清空缓存，Reset 恢复默认深度并清空缓存。

9) Snapshot 返回按文档摘要升序排列的条目与默认深度；Restore 原子替换全部状态，空摘要、重复摘要或负深度返回 ErrBadState，且不改动现有状态。

10) 片段在多个父节点下被复用时是否重复计费：每次展开都按出现次数计费，不做跨父节点去重，同一片段挂在不同父节点下要分别入账。

11) 内联片段与类型条件对深度的影响：内联片段本身不额外增加层级，它的选择集并入所在层级；类型条件只做过滤，不改变深度。

12) introspection 字段是否计入预算：以双下划线开头的字段仍按普通字段计费，不得整类豁免。

硬约束：同一文档的并发解析、展开结果缓存与快照必须原子可见，读到的只能是展开前或展开后的完整结果；选择集深度、别名数量、字段总数与缓存条目数都是硬上限，任何一项超限都要按上面的错误码或裁决结果拒绝，不允许先展开再截断。

验收要求：go test ./... 15 条用例必须全部通过，测试文件不得修改、跳过或按固定输入写死；并发与恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-b-17`
- 实现文件：`selection_depth_budget.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`Operation`

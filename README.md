# 不可信正则的编译期成本估算与运行期步数预算

## 题面

内容风控网关上周把自定义正则开放给业务方配置，随后连着出了三件事：一条客户提交的表达式在批量审核时把工作线程跑满，接口大面积超时；同一批规则反复编译，估算出的步数上界忽大忽小，两个实例之间差了十倍；还有一条规则被重复提交，缓存里出现了多份副本，进程内存一路涨。请在模块路径 gsb/batch53-go-safety-b-16 的 pattern_cost_budget.go 里把 RegexSpec 这套成本组件补齐，类型名 RegexSpec，包名 task，对外签名保持不变：Compile(expr string) (RegexSpec, error)、Estimate(rs RegexSpec) (Cost, error)、Match(rs RegexSpec, in string) (Verdict, error)、Budget(rs RegexSpec, args BudgetArgs) (RegexSpec, error)、Explain(rs RegexSpec) (string, error)、Snapshot() (CacheState, error)、Restore(st CacheState) error、WithMaxSteps(n int64) Option、WithMaxEntries(n int) Option、Configure(opts ...Option) error、Reset()、CacheLen() int。

需要落实的行为：

1) Compile 收到空表达式返回 ErrEmptyExpr，字节数超过 512 返回 ErrExprTooLong；括号或字符类不配对、选择分支为空、反斜杠悬空一律返回 ErrBadSyntax。

2) Compile 同时算出 Cost：Bytes 是表达式字节数，Nodes 是字面字符、点号与字符类原子的个数，Nesting 是量词沿分组嵌套的最大层数，Branches 是所有选择组分支数之和。

3) Cost.Steps 取所有量词重复上限的乘积，再乘以 max(1,Branches)；星号与加号的上限取 8，问号取 1。例如 a+ 是 8，(a+)+ 是 64，(a|b)* 是 24，(a|b|c) 是 3。

4) 量词嵌套超过 3 层返回 ErrNestingLimit，必须在编译期拒绝，不允许截断后继续估算。

5) 同一表达式并发编译只产生一个缓存条目，两次 Compile 得到的 Cost 完全相等；Configure 应用新上限并清空缓存，Reset 恢复默认上限并清空缓存。

6) Match 判定整串匹配；未编译的零值 RegexSpec 返回 ErrUncompiled；输入字节数超过该 spec 的 MaxBytes 返回 ErrInputTooLong。

7) 匹配按每消费一个输入字节记一步；预算耗尽时 Verdict.TimedOut 为真、Steps 等于预算、错误为 ErrStepBudget，不得 panic，也不得静默返回不匹配；可空重复如 (a?)* 每轮空匹配也要记一步并在预算内收敛。

8) Budget 只收紧不放宽：MaxSteps 或 MaxBytes 非正返回 ErrBadBudget，超过默认上限时截到默认上限（步数 5000、输入 4096），派生出的 spec 保留原 Cost。

9) Explain 输出固定文本 expr=<表达式> nesting=<n> branches=<n> steps=<n>，字段顺序与空格固定；零值 spec 返回 ErrUncompiled。

10) Snapshot 返回按表达式升序排列的条目和两项默认上限；Restore 原子替换全部状态，重复条目、空表达式或负上限返回 ErrBadState，且不改动现有状态。

11) 嵌套可选组与原子组对回溯上界的影响：可选组展开和分组整体重复都要按最坏分支累计 Steps，不能因为短路求值把上界估低。

12) 字符类中 - 与 ] 的转义边界：[]]、[a-]、[a\-z] 这类写法按最长字面判定，转义字符不得开启区间。

硬约束：同一表达式的并发编译、缓存读取与快照必须原子可见，读到的只能是编译前或编译后的完整结果；表达式字节、嵌套层数、缓存条目数、输入字节与运行步数都是硬上限，任何一项超限都要按上面的错误码拒绝，不允许先跑再补救。

验收要求：go test ./... 15 条用例必须全部通过，测试文件不得修改、跳过或按固定输入写死；并发与恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-b-16`
- 实现文件：`pattern_cost_budget.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`RegexSpec`

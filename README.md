# gsb/batch53-go-safety-b-22

值班的安全同学在配置预处理服务上收到一份只有三十行的工单附件，解析时进程内存一路涨到容器上限被杀；同一批文件里还有一份把锚点指回自身，解析库递归到栈溢出。事后确认这类文件是故意构造的：先用一个锚点包住整棵子树，再用几十个别名反复引用，实际节点数按指数级放大，而文件体积小到能轻松通过上传校验。现在需要在真正解码之前先做一次展开预算评估，把节点数、嵌套深度与单锚点引用倍数卡住，超预算的文档直接拒绝，连解码阶段都不进入。

落点是模块 gsb/batch53-go-safety-b-22 的 yaml_alias_budget.go，包名 task，核心类型 AnchorGraph，配套公开类型有 Node、NodeKind、Budget、Cost、Verdict、Guard 与 DocCacheState。关键签名如下：

func Scan(src []byte) (AnchorGraph, error)

func Analyze(a AnchorGraph) (Cost, error)

func Expand(a AnchorGraph, b Budget) (AnchorGraph, error)

func Admit(a AnchorGraph, b Budget) (Verdict, error)

func DefaultBudget() Budget

func WithMaxNodes(n int) Option

func NewGuard(b Budget, opts ...Option) *Guard

func (g *Guard) Decode(src []byte, dst any) error

func (g *Guard) Snapshot() (DocCacheState, error)

func (g *Guard) Restore(st DocCacheState) error

func (g *Guard) Cached() int

行为与边界：

① Scan 按两个空格一级缩进解析键值与序列，遇到制表符缩进返回 ErrBadIndent，空文档返回 ErrEmptyDoc。

② 锚点写在值的前面，扫描时登记到该文档的锚点表；同一文档内锚点重名返回 ErrDuplicateAnchor，不允许后者静默覆盖前者。

③ 别名按出现顺序记入 Aliases，顺序必须与源文件一致，重复引用同一锚点也要逐条记录。

④ 多文档以分隔线切开，Docs 只统计文档段数；某一段里定义的锚点能否被相邻段引用，按 YAML 的文档边界语义判断，不能简单沿用上一段的锚点表。

⑤ 合并键与显式键同时出现时，显式键覆盖合并来源的同名键，覆盖顺序按源的书写顺序从后往前生效，不允许两者的相对顺序随实现漂移。

⑥ 别名互相引用或指回自身形成环时返回 ErrAnchorCycle，展开过程不得递归到栈溢出，也不得靠深度上限兜底。

⑦ Analyze 给出展开后的估算节点数、别名总次数、原树最大嵌套深度与单锚点最大引用倍数；引用了未登记的锚点返回 ErrUndefinedAnchor。

⑧ Expand 把每个别名替换为锚点节点的深拷贝，结果不再保留锚点表与别名标记，估算节点数超出预算返回 ErrBudgetExceeded。

⑨ Admit 依次判定节点数、深度、倍数，Verdict 的 Reason 分别取 nodes、depth、multiplier，通过时为空串。

⑩ Budget 的三个上限任一非正返回 ErrInvalidBudget；DefaultBudget 给出可直接使用的默认值，单个上限可用对应选项覆盖。

⑪ Guard.Decode 先按自身预算准入再转换写入 dst；准入不通过时返回 ErrBudgetExceeded，并且不修改 dst 的任何字节。

⑫ Guard 以文档摘要为键原子缓存结论，同一摘要并发进入时只做一次扫描与评估；Snapshot 与 Restore 保存摘要集合、通过计数与拒绝计数。

硬约束：并发下同一摘要的分析与缓存必须原子完成，重复进入不得重复累计；节点数、深度与引用倍数是三处硬上限，超限一律拒绝；缓存状态重建必须幂等，恢复后计数与摘要集合保持一致。

验收：go test ./... 的十五条用例必须全过，不得改动用例、跳调用例或按固定输入写死；并发与状态恢复自行验证；只做本地实现，只依赖标准库。

## 运行方式

模块路径 `gsb/batch53-go-safety-b-22`，包名 `task`，实现文件 `yaml_alias_budget.go`，用例位于 `tests/`。

```bash
go test ./... -count=1
```

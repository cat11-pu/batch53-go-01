# 原型污染键路径防护：深合并时拒绝 __proto__、constructor 与 prototype 路径并保持嵌套对象引用隔离

周三上午，配置中心把租户提交的功能开关合并进线上配置，上线十分钟后前端所有页面都多出一个陌生字段，页面上的弹窗逻辑被改写；另一次合并中途报错，运维发现配置树里只写进了一半的键，回滚也没有回到合并前的样子。安全组确认，合并逻辑没有拒绝原型相关的特殊键，失败时也没有整棵子树回滚，嵌套对象还是共享引用的，改一个租户的配置会串到另一个租户。

出问题的代码在模块 gsb/batch53-go-safety-b-09，文件 merge_key_path_guard.go，包名 task，核心类型是 KeyPath，键解析、深合并、引用隔离与差异补丁都由 Guard 承担。现有对外契约如下，签名不得改动：

```go
func NewGuard(opts ...Option) *Guard
func WithMaxDepth(n int) Option
func WithMaxLeaves(n int) Option
func WithMaxValueBytes(n int) Option
func (g *Guard) ParseKey(path string) (KeyPath, error)
func (g *Guard) DeepMerge(dst, src map[string]any) (map[string]any, error)
func (g *Guard) Check(path KeyPath) (Verdict, error)
func (g *Guard) Clone(v any) (any, error)
func (g *Guard) Diff(a, b map[string]any) (Patch, error)
func (g *Guard) Snapshot() (MergeState, error)
func (g *Guard) Restore(s MergeState) error
func (g *Guard) Apply(p Patch, dst map[string]any) (map[string]any, error)
```

故障单要求补齐下面这些行为：

① ParseKey 用点号切段，Raw 保留原串，Segments 逐段给出，Depth 为段数；空串或出现连续两个点号时返回 ErrInvalidPath。
② 段名等于 __proto__、constructor 或 prototype 时 ParseKey 返回 ErrProtoKey，构造函数与原型链一律不进配置树。
③ 危险段的大小写变体与 Unicode 同形字符同样按危险键处理，不能只比对全小写字面量。
④ Check 对合法路径返回 OK 为 true、Code 为空；命中危险段时返回 OK 为 false、Code 为 proto-key 与 ErrProtoKey。
⑤ DeepMerge 递归合并嵌套对象，同键标量由 src 覆盖，返回全新对象，过程中不得改动 dst。
⑥ 合并结果里的嵌套对象与 dst、src 都不共享引用，修改返回值不会影响任何入参。
⑦ src 出现危险段时整体返回 ErrProtoKey，dst 保持原样，不能留下半个键，也不能先写一部分再报错。
⑧ 嵌套深度按最深层级计，顶层键算第一层；深度超过 WithMaxDepth、叶子总数超过 WithMaxLeaves、单值字节超过 WithMaxValueBytes 时返回对应错误并回滚，原对象保持不变。
⑨ Diff 按键路径字典序输出变化项，格式为 add:路径、remove:路径、change:路径，并在 Patch 里给出增删改计数与变更后的值。
⑩ Apply 把补丁应用到 dst 的副本上，dst 本身不变；路径含危险段时返回 ErrProtoKey。Clone 深拷贝任意嵌套结构，返回值的修改不回写原值。
⑪ 形如 a[0].b 的括号下标写法与点号写的数组下标要能解析成同样的分段结果，不能把括号当成段名的一部分。
⑫ 合并 nil 值与显式删除标记必须区分开：nil 表示写入空值，删除只能由带标记的条目触发，不能把 nil 当删除。

硬性约束有三条。并发与原子性：同一目标对象的并发合并必须原子替换整棵子树，失败按快照回滚，不能出现半个键。状态与恢复：Snapshot 给出最近一次合并的深度、叶子数与结果树，Restore 之后 Diff 的结果与快照前完全一致。容量上限：嵌套深度、总叶子数与单值字节数都是硬上限，超限回滚并保持原对象。

验收口径：go test ./... 的 15 条必须全部通过；不得修改、跳过或按固定输入写死结果；并发与快照恢复需要自行验证；只做本地实现，只允许使用标准库。

## 运行方式

模块路径 `gsb/batch53-go-safety-b-09`，包名 `task`。在包目录下依次执行：

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

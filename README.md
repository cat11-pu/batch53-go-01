# 系统调用参数规则的求值同一致性故障

## 题面

深夜的容器准入告警牵连出三种矛盾：同一批灰度副本里，带偏移量的读调用在甲机被放行、在乙机却被拒绝；把两份参数规则并进一个下发包后，原本稳定生效的强制终止规则被前面一条允许规则盖住而失效；跑了几小时后，统计面板的命中数与入口总调用数对不上，进程重启后计数又清零，没人能说清是哪条规则在拦。更难受的是热更瞬间存在极短窗口，新旧两版规则同时判为不命中，本该拦截的调用混了过去。

问题落在 `gsb/batch53-go-safety-d-06` 的 `syscall_arg_matcher.go`，包名 `task`；`ArgRule` 是一条带参数条件的系统调用规则，`Program` 是编译产物，`Matcher` 供过滤器在系统调用入口调用。现有行为与约定不符，请按下列接口修正：

```go
func NewMatcher(rules []ArgRule) (*Matcher, error)
func Compile(rules []ArgRule) (Program, error)
func Merge(stack []Program) (Program, error)
func (p Program) Len() int
func (p Program) Syscalls() []int
func (p Program) Rules(nr int) []ArgRule
func (m *Matcher) Match(nr int, args [ArgCount]uint64) (Action, bool)
func (m *Matcher) Explain(nr int) []Trace
func (m *Matcher) Reload(rules []ArgRule) (uint64, error)
func (m *Matcher) Stats() HitStats
func (m *Matcher) Recent(n int) []Event
```

行为清单：

1. `NewMatcher` 逐条校验规则：调用号为负、参数下标不在 0 到 5、动作超出 allow/log/errno/kill、掩码为 0 而期望值非 0，一律返回 `ErrInvalidRule`，且不得留下半成品实例；空规则集视为合法输入。
2. `Compile` 按调用号分桶，桶内保持输入顺序；`Program.Len` 返回规则总数，`Syscalls` 升序去重，`Rules(nr)` 返回该桶副本、未知号返回空切片；空规则集合法编译出 Len 为 0 的程序。
3. `Match` 对没有任何规则的调用号返回 allow 与 false，不产生命中记录，但计入求值次数。
4. 参数判定按 `args[Index] & Mask == Value` 比较；掩码非 0 时逐位比较，下标越界的规则不会进入编译产物。
5. 同桶按顺序求值：任意非 allow 规则命中就立即返回该动作与 true；allow 命中先记账，等全部规则走完仍无非 allow 命中才返回 allow 与 true。
6. `Merge` 按入参顺序扫描，同一组调用号、下标、掩码与期望值只保留一条，动作取最严一档，输出顺序按首次出现排列；空栈或全空程序返回 `ErrEmptyProgram`。
7. 带 0x40000000 位的 32 位兼容调用号必须与去掉该位后的 64 位调用号落进同一个桶，桶内只按 64 位号展示一次。
8. 掩码为 0 且期望值为 0 的规则等价于无条件规则；它与同桶其他规则合并后的先后次序只由首次出现顺序决定，不得因为动作更严而插到前面。
9. `Reload` 以 epoch 原子切换：成功一次 epoch 加一、首个成功值为 1；规则非法时返回 `ErrInvalidRule` 并保留旧程序与旧 epoch；并发求值要么看到整版旧规则、要么看到整版新规则。
10. `Explain` 返回该号桶内全部候选规则按求值顺序的静态清单，序号从 0 递增；未知号返回空。
11. 命中统计使用容量固定为 256 的事件环形缓冲：`Evaluations` 每次求值加一，`Matched` 只在有规则命中时加一，`Allowed`/`Logged`/`Denied`/`Killed` 按最终动作累加（未命中计 Allowed），被覆盖的最早事件计入 `Evicted`；`Recent(n)` 按旧到新返回最近 n 条。

硬约束：`Reload` 与 `Match` 并发时不得出现半新半旧视图，统计计数不得因竞争丢失；环形缓冲容量固定，不得无界增长。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与切换场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-d-06
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-d-06`，包名 `task`，实现文件 `syscall_arg_matcher.go`，测试位于 `tests/test_syscall_arg_matcher_test.go`。

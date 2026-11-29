# 命令执行 argv 化：把参数向量组装为不经 shell 的调用并校验可执行名与参数白名单

周一凌晨，运维值班同学在批量执行平台上处理续费工单，有人把主机名参数写成了 web01; rm -rf /data，平台把整串参数拼进 shell 命令，三台机器上的数据目录被清空。复盘发现执行入口只有一个自由字符串，可执行名、参数准入与环境裁剪全部缺失，任何人只要在参数里放一个分号就能拿到业务机的命令执行权限。

出问题的代码在模块 gsb/batch53-go-safety-b-07，文件 argv_invocation_composer.go，包名 task，核心类型是 Invocation，参数组装、准入裁决与运行台账都由 Composer 承担。现有对外契约如下，签名不得改动：

```go
func NewComposer(pol Policy, opts ...Option) *Composer
func WithMaxArgs(n int) Option
func (c *Composer) Compose(bin string, args []string) (Invocation, error)
func (c *Composer) Validate(inv Invocation, pol Policy) (Verdict, error)
func (c *Composer) Argv(inv Invocation) ([]string, error)
func (c *Composer) Env(inv Invocation, allow []string) ([]string, error)
func (c *Composer) Run(ctx context.Context, inv Invocation) (Result, error)
func (c *Composer) Snapshot() (RunState, error)
func (c *Composer) Restore(s RunState) error
func (c *Composer) Ledger(key string) (Result, bool)
func (c *Composer) Reset() error
```

故障单要求补齐下面这些行为：

① Compose 去掉可执行名首尾空白后组装 Invocation，Args 顺序原样保留，Key 由可执行名与参数内容决定，同样的输入必须得到同样的 Key，参数不同则 Key 不同。
② 可执行名为空或全是空白时返回 ErrInvalidInput，不产生 Key。
③ 参数个数超过上限返回 ErrTooManyArgs，上限默认 32，WithMaxArgs 可以覆盖。
④ 单个参数超过 Policy.MaxArgBytes 字节返回 ErrArgTooLong，长度按字节计。
⑤ 参数里出现 NUL 字节或空串时按平台约定保留，不得静默丢弃或截断。
⑥ 可执行名里带路径分隔符时，相对部分按调用方给出的基准目录解释，不得直接落到 PATH 查找。
⑦ 第一个参数形如 名字=值 时不得被当成环境变量赋值，仍按普通参数准入。
⑧ Validate 要求可执行名出现在 Policy.AllowBins 中，否则返回 ErrDenied、Verdict.OK 为 false、Code 为 bin-not-allowed。
⑨ AllowArgs 里为该程序配置了白名单时，每个参数都必须命中，否则返回 ErrDenied、Code 为 arg-not-allowed；没有配置白名单的程序只做数量与长度校验。
⑩ Argv 返回以可执行名打头的切片，元素与 Invocation 一致；空 Invocation 返回 ErrInvalidInput。Env 只保留 allow 列表点名的键，条目缺少等号时返回 ErrInvalidInput。
⑪ Run 在策略不通过时直接返回 ErrDenied，不启动任何进程、不写台账、运行计数保持不变；通过时按调用键幂等落账，同一 Key 第二次调用返回第一次的 Result 而不再启动进程。Snapshot 给出 Ready、Running、Denied 与已完成台账，新建实例时 Ready 为 1、其余计数为 0，Restore 之后 Ledger 与计数必须与快照一致，Reset 清空台账并把计数归零。
⑫ 并发闸门：同一可执行名的准入计数原子累加，同时运行数达到 Policy.MaxRunning 时拒绝并返回 ErrGateClosed，拒绝之后不得留下半启动的进程，拒绝计数只增不减。

硬性约束有三条。并发与原子性：Validate 与 Run 共用一把内部状态，任何一次拒绝都要原子记账，不能出现计数与台账互相矛盾。幂等与顺序：同一 Key 的重复调用只生效一次，台账只保留首条结果。容量上限：参数个数、单参数字节数与同时运行数都是硬上限，超限一律拒绝。

验收口径：go test ./... 的 15 条必须全部通过；不得修改、跳过或按固定输入写死结果；并发与台账恢复需要自行验证；只做本地实现，只允许使用标准库。

## 运行方式

模块路径 `gsb/batch53-go-safety-b-07`，包名 `task`。在包目录下依次执行：

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

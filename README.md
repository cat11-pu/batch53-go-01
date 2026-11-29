# batch53-go-safety-b-13

模块路径 `gsb/batch53-go-safety-b-13`，包名 `task`，源文件 `authority_allowlist_binder.go`，测试位于 `tests/test_authority_allowlist_binder_test.go`。

## 题面

客户成功团队把一份渗透报告转了过来：某租户的域名白名单只写了一条，攻击者改用绝对形式的请求行、把主机换成自己的域名后照样拿到了后端路由；另一批告警里，Host 头被中间层拼成两段、末尾点号没有归一，同一个证书域被判成两个租户。运维希望入站侧先归一再裁决，别让大小写、尾点、默认端口和重复 Host 头各自为政。现在要求把 `gsb/batch53-go-safety-b-13` 里的 `authority_allowlist_binder.go` 补齐，核心类型名 `Authority`，包名 `task`，裁决器类型 `Binder`。

公开签名按下面逐字落地：

```go
func NewBinder(opts ...Option) *Binder
func WithDefaultPort(p int) Option
func WithMaxEntries(n int) Option
func WithMaxWildcardDepth(d int) Option
func (b *Binder) Parse(line string) (Authority, error)
func (b *Binder) WithHost(a Authority, host string) (Authority, error)
func (b *Binder) Normalize(a Authority) (Authority, error)
func (b *Binder) Bind(a Authority, t Tenant) (Authority, error)
func (b *Binder) Check(a Authority, set Set) (Verdict, error)
func (b *Binder) Canonical(a Authority) (string, error)
func (b *Binder) Load(set Set) error
func (b *Binder) Snapshot() (SetState, error)
func (b *Binder) Restore(st SetState) error
```

行为与边界：

① Parse 只认三段式请求行，版本必须是 HTTP/1.x，否则报 ErrBadRequestLine；源站形式的路径连同查询串原样保留，Absolute 为假。
② 绝对形式的请求行要拆出 scheme、host、port 与路径，端口超出 1 至 65535 报 ErrBadRequestLine。
③ WithHost 接收 Host 头：空值报 ErrMissingHost，含逗号按重复头报 ErrDuplicateHost，`主机:端口` 的写法要把端口拆出来。
④ 绝对形式已经带了 authority 时，Host 头与它不一致报 ErrAuthorityConflict，一致时以请求行为准。
⑤ Normalize 统一小写、去掉末尾点号、按 scheme 补默认端口（http 为 80、https 为 443），端口非法或主机里出现斜杠、反斜杠、空格报 ErrInvalidAuthority。
⑥ 主机名允许 IDN 原文与 punycode 两种写法，同一个域在两种写法下必须视为同一个，比对一律走 punycode 形式。
⑦ IPv6 字面量用方括号包裹，省略端口时按 scheme 补默认端口，方括号不能被当成非法字符。
⑧ Canonical 输出主机与端口，端口等于该 scheme 的默认端口时省略端口。
⑨ Bind 要求主机等于租户域名或它的子域，租户 ID 或域名为空报 ErrInvalidTenant，域名不符或端口不符报 ErrTenantMismatch。
⑩ Check 只接受版本等于当前生效版本的允许集，版本对不上报 ErrStaleSet；主机命中精确条目或 `*.` 通配条目才算通过，条目带路径前缀时请求路径必须以该前缀开头，端口为零表示不限端口，通配只覆盖一层标签、层数由 WithMaxWildcardDepth 约束。
⑪ Load 一次只接受一个完整版本：条目数超过 WithMaxEntries 报 ErrSetFull 且整体不生效，旧版本继续服务；版本号不比当前新报 ErrStaleSet。
⑫ Snapshot 与 Restore 覆盖版本号、条目与代次，恢复后旧版本重新生效；代次比当前更新的状态报 ErrStaleState。

硬约束：

- 允许集热更新必须原子换代：并发裁决只能看到完整的一代，不允许出现条目半新半旧或版本号与条目错配。
- 条目数是硬上限，超出时拒绝整次更新，不能部分生效。
- 快照可以反复恢复，恢复后的版本号与条目一一对应，且不影响正在等待裁决的调用。

验收：`go test ./...` 的 15 条必须全过；不得修改测试、跳过用例或按固定输入写死；并发与恢复场景自行验证；只做本地实现，不接外部存储与网络。

## 运行方式

```bash
cd batch53-go-safety-b-13
go build ./...
go vet ./...
go test ./... -count=1
```

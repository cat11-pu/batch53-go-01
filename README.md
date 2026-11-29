# batch53-go-safety-b-14

模块路径 `gsb/batch53-go-safety-b-14`，包名 `task`，源文件 `redirect_target_binder.go`，测试位于 `tests/test_redirect_target_binder_test.go`。

## 题面

市场部的一个活动页在周五晚上被大量投诉：点“立即报名”之后用户被带到站外一个仿冒登录页，收集完口令再跳回站内，前后不超过两秒。安全团队复算跳转链路，发现旧的校验只看目标串里有没有本站域名，`//evil.example` 这种协议相对写法、带反斜杠的变体、以及把本站域名塞进 userinfo 的写法全都放了过去；还有一部分跳转在超过三五跳之后仍在继续，Location 里带默认端口的形式也被判成跨站。现在要求把 `gsb/batch53-go-safety-b-14` 里的 `redirect_target_binder.go` 补齐，核心类型名 `Hop`，包名 `task`，裁决器类型 `Binder`。

公开签名按下面逐字落地：

```go
func NewBinder(opts ...Option) *Binder
func WithMaxHops(n int) Option
func WithMaxTargetBytes(n int) Option
func WithCacheSize(n int) Option
func WithMaxEntries(n int) Option
func (b *Binder) Parse(raw string) (Hop, error)
func (b *Binder) Resolve(base, ref string) (Hop, error)
func (b *Binder) Check(h Hop, allow Set) (Verdict, error)
func (b *Binder) Location(h Hop) (string, error)
func (b *Binder) Follow(h Hop, n int) (Hop, error)
func (b *Binder) Load(allow Set) error
func (b *Binder) Snapshot() (ChainState, error)
func (b *Binder) Restore(st ChainState) error
```

行为与边界：

① Parse 对空串报 ErrEmptyTarget，目标长度超过 WithMaxTargetBytes 报 ErrTargetTooLong，解析失败报 ErrBadTarget；解析成功时 Raw 保留调用方传入的原始串。
② 绝对目标要拆出 scheme、host、port、路径与查询串，查询串不带问号单独存放。
③ 以双斜杠开头的协议相对写法按“省略 scheme、带主机”的形式解析；反斜杠变体在解析前统一折成斜杠，不能只靠前缀判断蒙混过去。
④ 路径里的 `..` 段与 `%2e%2e` 这类编码写法要在归一阶段消掉，结尾的 `/..` 归一到上一级目录。
⑤ userinfo 里出现的 `@` 只作凭据分隔，主机判定取最后一个 `@` 之后的部分，不能把整段凭据当主机。
⑥ Resolve 以 base 为基准拼接引用，base 必须带 scheme 与主机，否则报 ErrBadBase；同一个 base 字符串的归一结果只算一次。
⑦ Check 只接受版本等于当前生效版本的允许集，版本对不上报 ErrStaleSet；scheme 不是 http 或 https 时报 ErrUnsafeScheme 并拒绝。
⑧ 主机命中精确条目或一层 `*.` 通配条目、并且路径以条目前缀开头才算放行；主机不匹配或路径越界返回 Allowed 为假的判定，不算错误。
⑨ Location 输出 scheme、主机与路径，端口等于该 scheme 的默认端口时省略；主机为空报 ErrInvalidHop。
⑩ Follow 把链路深度推进 n 跳，n 不为正数报 ErrBadHopCount；超过 WithMaxHops 时深度停在阈值上并报 ErrTooManyHops，已经走过的跳要保留。
⑪ Load 一次只接受一个完整版本，条目数超过 WithMaxEntries 报 ErrSetFull 且整体不生效，版本号不比当前新报 ErrStaleSet。
⑫ Snapshot 与 Restore 覆盖版本号、条目、已解析次数与跳链，恢复后旧版本重新生效；代次比当前更新的状态报 ErrStaleState。

硬约束：

- 同一个 base 键的并发解析只能产生一份归一结果，缓存换代与已解析计数在同一把锁内完成。
- 跳数、目标串长度与白名单条目数是硬上限，超限一律拒绝并保留已经走过的跳，不做截断。
- 快照可以反复恢复，恢复后的版本号、条目与跳链一一对应，不影响正在裁决的调用。

验收：`go test ./...` 的 15 条必须全过；不得修改测试、跳过用例或按固定输入写死；并发与恢复场景自行验证；只做本地实现，不接外部存储与网络。

## 运行方式

```bash
cd batch53-go-safety-b-14
go build ./...
go vet ./...
go test ./... -count=1
```

# gsb/batch53-go-safety-d-r3

周一清晨，某支付平台的日志服务被发现少了两天的审计记录：攻击者用一枚泄露的低权限运维账号先把保留天数从三十天改成一天，又篡改了几段历史登录日志的摘要，指望轮转器把证据整批删掉。轮转器确实照做了，还把正在写入的当前段一起删除，随后在摘要链已经对不上的情况下继续往前删，导致删除记录本身也失去依据。安全组要求把段登记、摘要校验、保留策略和删除顺序做成可恢复的防护组件，任何绕过保留策略的尝试都必须被拦截并留下可追溯的审计痕迹。

落点是模块 gsb/batch53-go-safety-d-r3 的 log_rotation_tamper_guard.go，包名 task，核心类型 LogRotationGuard，配套公开类型有 RetentionPolicy、SegmentMeta 与 RotationStats。关键签名如下：

func NewLogRotationGuard(cfg RetentionPolicy) *LogRotationGuard

func (g *LogRotationGuard) RegisterSegment(seg SegmentMeta) error

func (g *LogRotationGuard) Rotate(now time.Time) ([]string, error)

func (g *LogRotationGuard) Verify(segID string, digest string) error

func (g *LogRotationGuard) Delete(segID string) error

func (g *LogRotationGuard) SetRetention(days, bytes, segments int) error

func (g *LogRotationGuard) Segments() []SegmentMeta

func (g *LogRotationGuard) ActiveSegment() string

func (g *LogRotationGuard) Snapshot() ([]byte, error)

func (g *LogRotationGuard) Restore(data []byte) error

func (g *LogRotationGuard) Stats() RotationStats

行为与边界：

① RegisterSegment 的 ID 或路径为空、字节为负返回 ErrInvalidSegment；ID 重复返回 ErrDuplicateSegment；同一时刻只允许一个活跃段，再登记活跃段返回 ErrActiveExists，失败不得改动链。

② 新段的 PrevDigest 必须等于当前链尾摘要，否则返回 ErrChainBroken 且不得入链；首段的 PrevDigest 必须为空。

③ Verify 摘要一致返回 nil 并累加校验次数；不一致返回 ErrDigestMismatch，把该段标记为篡改并累加篡改计数；未知段返回 ErrUnknownSegment。

④ 保留策略的天数、总字节、段数三条约束按最严执行，任一条越界都触发删除，候选一律从最老段开始，删除后重新计算总字节与段数。

⑤ 当前写入段即使超过字节上限也不能被删除，只能作为轮转信号；活跃段不进入任何删除候选，单独一个活跃段超限时轮转返回空列表。

⑥ 删除顺序必须从最老到最新；Delete 只接受当前最老段，其他段返回 ErrNotOldest；活跃段返回 ErrActiveSegment，且活跃判断优先于最老判断。

⑦ 删除或轮转前必须确认目标段及其之前的段都未标记篡改，一旦遇到篡改立即停止后续删除并保留现场，不能跳过损坏段继续删更早的段。

⑧ 没有活跃段时 Rotate 返回 ErrNoActiveSegment，不得删除任何段；存在活跃段时 Rotate 返回本次删除的段 ID 列表，顺序与删除顺序一致。

⑨ SetRetention 允许收紧或放宽三条约束，收紧到低于当前用量不报错，下一次 Rotate 按新策略执行；负数参数按无该约束处理。

⑩ 轮转与删除计数必须与返回列表长度一致，拒绝计数覆盖每一次失败的登记、删除与校验调用。

⑪ 并发对同一最老段发起删除只能成功一次，其余返回 ErrUnknownSegment；并发轮转与删除也不得重复计算已删除的段。

⑫ Snapshot 与 Restore 保存段链、篡改标记、保留策略与全部计数，恢复后的实例可以继续轮转，删除顺序与摘要锚定和恢复前一致。

硬约束：保留策略的三条上限与删除顺序必须同时成立，不能为了腾空间删掉活跃段或跳过篡改段；删除与计数必须原子完成，并发下同一段只能被删一次；快照恢复必须幂等，恢复后的段链、标记与统计要和快照逐项一致。

验收：go test ./... 的十五条用例必须全过，不得改动用例、跳调用例或按固定输入写死；并发与恢复场景自行验证；只做本地实现，只依赖标准库。

## 运行方式

模块路径 `gsb/batch53-go-safety-d-r3`，包名 `task`，实现文件 `log_rotation_tamper_guard.go`，用例位于 `tests/`。

```bash
go test ./... -count=1
```

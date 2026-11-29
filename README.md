# 会话提权与续期异常（安全 / 身份认证）

## 现象

客服坐席平台在登录态切换上连续报障：用户在登录页停留几分钟再提交凭据，登录成功后浏览器里的会话标识一个字节都没变，安全组要求提权时必须换号；另一批坐席被强制下线后，旧标识在网关侧仍然能读到用户资料，直到缓存自然过期才消失；还有值班同学反馈，同一坐席开了多个标签页续期，页面上的剩余空闲时间忽长忽短。值班把三件事归成提权不换号、注销不生效、并发续期互相覆盖。会话登记簿放在 `gsb/batch53-go-safety-a-02`，文件名 `session_fixation_renewer.go`，包名 `task`，核心类型 `SessionEpoch`。

## 接口

`NewSessionEpoch(cfg EpochConfig) *SessionEpoch` 建立登记簿；`Create(anon AnonSession) (SessionEpoch, error)` 建立匿名会话；`Promote(sessionID, subject string) (SessionEpoch, error)` 完成提权；`Renew(sessionID string, now time.Time) (SessionEpoch, error)` 续期；`Revoke(sessionID, reason string) error` 撤销；`Resolve(sessionID string) (SessionEpoch, error)` 解析；`ListBySubject(subject string) []SessionEpoch` 按主体列会话；`ActiveCount(subject string) int`、`TombstoneCount() int` 分别给活跃会话数与墓碑数；`Snapshot() ([]byte, error)` 与 `Restore(data []byte) error` 负责导出与重建。

## 类型

```go
type EpochConfig struct {
	IdleTimeout           time.Duration
	AbsoluteTTL           time.Duration
	TombstoneTTL          time.Duration
	MaxSessionsPerSubject int
	MaxTombstones         int
	AttributeAllowlist    []string
}

type AnonSession struct {
	Attributes map[string]string
	Now        time.Time
}

type SessionEpoch struct {
	ID         string
	Subject    string
	Phase      SessionPhase
	CreatedAt  time.Time
	LastSeen   time.Time
	ExpiresAt  time.Time
	Attributes map[string]string
}
```

## 行为要求

1. `Create` 以 `anon.Now` 为基准：`CreatedAt` 与 `LastSeen` 都等于它，`ExpiresAt` 等于 `Now + AbsoluteTTL`，阶段为匿名态且 `Subject` 为空，每次都要产生新的标识。
2. `Promote` 要求主体非空（否则 `ErrInvalidSubject`）、会话存在（否则 `ErrSessionUnknown`）、该主体活跃会话数未达上限（否则 `ErrSubjectLimit`）；提权校验失败不得动原匿名会话。
3. 提权成功后标识必须更换，旧标识立即作废并写成墓碑；墓碑期内用旧标识解析返回 `ErrSessionRevoked`。
4. 匿名阶段携带的属性只能按 `AttributeAllowlist` 迁移到新会话，未列入的键不得跟随。
5. `Renew` 把 `LastSeen` 推进到传入时刻，标识与 `CreatedAt` 不变；空闲时长超过 `IdleTimeout` 返回 `ErrSessionExpired`；未知会话返回 `ErrSessionUnknown`。
6. 空闲时限从 `LastSeen` 起算，续期只延长空闲窗口，绝不能越过绝对寿命；绝对寿命到点后即使同一时刻刚续期成功也必须失效。
7. 同一会话的并发续期必须全部成功且结果一致：标识相同、`LastSeen` 相同，不得出现部分调用读到旧值。
8. `Resolve` 对活跃会话返回快照；空闲或绝对超时返回 `ErrSessionExpired`；墓碑期内返回 `ErrSessionRevoked`；墓碑保留期过后必须返回与会话不存在完全相同的 `ErrSessionUnknown`，不得泄露它曾经存在。
9. `Revoke` 撤销会话并写墓碑，未知会话返回 `ErrSessionUnknown`；墓碑条目数受 `MaxTombstones` 约束，超出上限按最旧优先淘汰。
10. `ListBySubject` 只返回该主体已认证的活跃会话，按标识升序；`ActiveCount` 的口径必须与之一致。
11. `Snapshot`/`Restore` 保留会话、墓碑与主体索引，重建后旧标识仍按墓碑处理；无法解析的内容返回 `ErrInvalidSnapshot`。

## 硬约束

并发：同一会话的并发续期只能推进一次，所有调用返回同一结果。容量：每主体活跃会话数与墓碑条目数都有硬上限。快照恢复：重建后的时限字段、阶段与墓碑必须与导出时一致，墓碑不得因重建而复活。

## 验收

`go test ./... -count=1` 全部通过；不得修改或跳过测试，不得按固定输入写死；并发与重建场景自行验证；只做本地实现。模块路径 `gsb/batch53-go-safety-a-02`，包名 `task`，测试位于 `tests/` 目录，在模块目录执行 `go test ./... -count=1`。

# 登录挑战台账异常（安全 / 身份认证）

## 现象

无密码登录上线两周后，风控侧拿到三组互相矛盾的记录：同一张登录挑战在同一秒被两个浏览器提交，两个都返回成功；某个浏览器重复提交同一个挑战，第二次居然还能拿到一次全新登录态；还有一批用户在手机上完成认证后被拒，日志显示挑战绑定的是另一台设备。更麻烦的是，某个前端在提权瞬间把用户标识传成空串，回调里始终解析不出主体。风控把三件事归为挑战可重复消费、绑定对象错位、空标识解析失败。挑战台账放在 `gsb/batch53-go-safety-a-04`，文件名 `webauthn_challenge_ledger.go`，包名 `task`，核心类型 `ChallengeTicket`。

## 接口

`NewChallengeTicket(cfg LedgerConfig) *ChallengeTicket` 建立台账；`RegisterSubject(rpID, handle, displayName string) (Subject, error)` 登记主体；`RegisterCredential(rpID string, cred CredentialID, handle string) error` 登记凭据；`Issue(rpID, userHandle string, allow []CredentialID, ttl time.Duration) (ChallengeTicket, error)` 签发挑战；`Consume(ticketID, rpID, userHandle string, assertion Assertion) (Ceremony, error)` 消费挑战；`Cancel(ticketID string) error` 作废；`Outstanding(rpID string) int` 计数；`Sweep(now time.Time) int` 清理；`ResolveUserHandle(rpID, handle string) (Subject, error)` 解析主体；`Snapshot() ([]byte, error)` 与 `Restore(data []byte) error` 导出与重建。

## 类型

```go
type LedgerConfig struct {
	MaxOutstandingPerRP   int
	MaxAllowedCredentials int
}

type CredentialID string

type Subject struct {
	ID          string
	RPID        string
	DisplayName string
}

type Assertion struct {
	CredentialID CredentialID
	Signature    string
	Counter      uint32
	ClientTime   time.Time
}

type Ceremony struct {
	TicketID     string
	RPID         string
	Subject      Subject
	CredentialID CredentialID
	Challenge    string
	ConsumedAt   time.Time
}

type ChallengeTicket struct {
	TicketID           string
	RPID               string
	UserHandle         string
	Challenge          string
	AllowedCredentials []CredentialID
	ExpiresAt          time.Time
}
```

## 行为要求

1. `RegisterSubject` 在同一 rpID 下把 userHandle 绑定到主体，重复登记返回 `ErrHandleConflict`，不同 rpID 可以复用同一 handle；`ResolveUserHandle` 对未登记的 handle 返回 `ErrHandleUnknown`。
2. `RegisterCredential` 要求 handle 已在该 rpID 下登记，否则返回 `ErrHandleUnknown`；凭据计数器以零为初值。
3. `Issue` 要求 rpID 与 userHandle 非空，允许凭据数不超过 `MaxAllowedCredentials`（否则 `ErrTooManyCredentials`），未消费且未过期的挑战数未达 `MaxOutstandingPerRP`（否则 `ErrQuotaExceeded`）；签发出的票据号唯一、挑战串随机且互不相同，`ExpiresAt` 等于签发时刻加 ttl。
4. `Consume` 以 `assertion.ClientTime` 作为判定时刻，拒绝顺序为：票据不存在 `ErrTicketUnknown`、已过期 `ErrTicketExpired`、rpID 不符 `ErrRPIDMismatch`、userHandle 不符 `ErrUserHandleMismatch`、凭据不在允许集合内 `ErrCredentialNotAllowed`；校验失败不得消耗票据。
5. 一张挑战只能成功消费一次，第二次返回 `ErrTicketConsumed`，成功消费后不计入 `Outstanding`。
6. 同一凭据的签名计数器必须严格递增，回退或相等返回 `ErrCounterReplay`。
7. 消费成功返回的 `Ceremony` 里，主体、凭据标识、挑战串、消费时刻要与票据与断言对应。
8. `Cancel` 作废未消费票据，未知票据返回 `ErrTicketUnknown`，作废后再消费返回 `ErrTicketUnknown`。
9. `Sweep` 清理过期票据并返回条数，过期票据不计入 `Outstanding`。
10. 允许凭据为空的可发现凭据流程里，userHandle 允许为空，此时必须按注册期绑定的凭据归属解析主体，不能直接拒绝。
11. 挑战消费成功但仪式结果落库失败时，票据不得回到未消费状态。
12. rpID 为子域时按注册域后缀规则校验，不能只做字符串相等比较。

## 硬约束

并发：同一张挑战的并发消费只有一个成功者，其余得到 `ErrTicketConsumed`，不得回滚成功者的结果。容量：每个 rpID 的未消费挑战数与单张挑战的允许凭据数都有硬上限。快照恢复：重建后主体、凭据、计数器与未消费票据必须与导出时一致，已消费的挑战不得因重建回到未消费状态。

## 验收

`go test ./... -count=1` 全部通过；不得修改或跳过测试，不得按固定输入写死；并发与重建场景自行验证；只做本地实现。模块路径 `gsb/batch53-go-safety-a-04`，包名 `task`，测试位于 `tests/` 目录，在模块目录执行 `go test ./... -count=1`。

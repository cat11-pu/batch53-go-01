# 授权码兑换异常（安全 / 身份认证）

## 现象

门户的扫码登录身份认证上线后连续报障：一部分用户在回调页点击继续，拿到的是“授权码无效”；另一部分用户同一个授权码被两条回调链路同时兑换，各自都拿到了一套令牌；安全审计还发现某个授权码在十分钟内被重复提交五次，对应的刷新令牌始终有效。值班同学把现象归成三类：有效期判定不对、同一码并发兑换、兑换后刷新不受控。授权端与令牌端点都在 `gsb/batch53-go-safety-a-01` 这个模块里收口，文件名 `auth_code_exchange_guard.go`，包名 `task`，核心类型 `CodeGrant`。

## 接口

`NewCodeGrant(cfg GrantConfig) *CodeGrant` 建立登记簿；`Issue(req CodeRequest) (CodeGrant, error)` 签发授权码，返回值的 `Code`、`ClientID`、`RedirectURI`、`FamilyID`、`ExpiresAt` 必须与请求对应；`Redeem(code, verifier, redirectURI string) (TokenBundle, error)` 在令牌端点兑换；`Refresh(familyID, refreshToken string) (TokenBundle, error)` 刷新令牌；`RevokeFamily(familyID string) error` 撤销令牌族；`Inspect(code string) (GrantState, bool)` 查询码状态；`Purge(now time.Time) int` 回收过期码；`FamilyState(familyID string) (FamilyStatus, bool)`、`PendingCodes(clientID string) int`、`Families() []string`、`Snapshot() ([]byte, error)`、`Restore(data []byte) error` 分别用于族状态、待兑换计数、族列表与状态重建。

## 类型

```go
type GrantConfig struct {
	CodeTTL             time.Duration
	MaxPendingPerClient int
	MaxFamilies         int
}

type CodeRequest struct {
	ClientID        string
	RedirectURI     string
	Challenge       string
	ChallengeMethod string
	Subject         string
	FamilyID        string
	Now             time.Time
}

type TokenBundle struct {
	AccessToken  string
	RefreshToken string
	FamilyID     string
	Subject      string
	IssuedAt     time.Time
}

type CodeGrant struct {
	Code        string
	ClientID    string
	RedirectURI string
	FamilyID    string
	ExpiresAt   time.Time
}
```

## 行为要求

1. `Issue` 的过期时刻等于 `Now + CodeTTL`，签发成功后码状态为生效；`ClientID`、`RedirectURI`、`Challenge` 任一为空返回 `ErrInvalidRequest`。
2. PKCE 只认 `base64url 无填充(SHA-256(verifier))` 形式的 challenge，按 S256 语义比对。
3. `Redeem` 的拒绝顺序为：码不存在 `ErrCodeUnknown`、已过期 `ErrCodeExpired`、已兑换 `ErrCodeUsed`、redirect_uri 与签发值不完全相等 `ErrRedirectMismatch`（不做前缀匹配、不做大小写或尾部斜杠归一，默认端口差异按不同值处理）、verifier 不匹配 `ErrPKCEMismatch`；任何拒绝都不得消耗授权码。
4. 兑换成功后码状态变为已兑换，返回的令牌对不得为空，`FamilyID`、`Subject` 与签发时一致，两次签发的内容互不相同。
5. 已兑换的码再次出现时返回 `ErrCodeUsed`，码状态改为已撤销，该码所属令牌族整体撤销，之后的 `Refresh` 一律返回 `ErrFamilyRevoked`。
6. `Refresh` 成功时返回同一族的新令牌对且刷新令牌必须更换；刷新令牌为空返回 `ErrInvalidRequest`，族不存在返回 `ErrGrantNotFound`。
7. `RevokeFamily` 对族标识为空返回 `ErrInvalidRequest`，族不存在返回 `ErrGrantNotFound`，成功则族状态变为已撤销；未被撤销的族状态为生效。
8. 同一 client 未兑换的码达到 `MaxPendingPerClient` 时再签发返回 `ErrTooManyPending`；新建令牌族超过 `MaxFamilies` 返回 `ErrTooManyFamilies`，已存在的族不受影响。
9. `Purge(now)` 只删除已过期且未兑换的码并返回条数；签发基准时间偏早不视为非法请求，过期判定留给兑换与回收。
10. 声明为 `plain` 的 challenge 一律按 S256 校验失败处理，且这次失败不消耗授权码，正确的 verifier 仍可完成兑换。
11. 过期但尚未被回收的授权码，兑换时必须返回 `ErrCodeExpired`，不能因为记录已不在而返回 `ErrCodeUnknown`。
12. `Snapshot`/`Restore` 必须保留待兑换的码、令牌族与撤销状态，重建后已撤销的族不能复活。

## 硬约束

并发：同一授权码的并发兑换只能有一个成功，其余一律 `ErrCodeUsed`，占位与状态迁移必须在同一临界区内完成。容量：每个 client 的未兑换码数与令牌族总数都有硬上限，超限必须显式报错。快照恢复：重建后待兑换码、撤销标记与族计数必须与导出时一致。

## 验收

`go test ./... -count=1` 全部通过；不得修改或跳过测试，不得按固定输入写死；并发与重建场景自行验证；只做本地实现。模块路径 `gsb/batch53-go-safety-a-01`，包名 `task`，测试位于 `tests/` 目录，在模块目录执行 `go test ./... -count=1`。

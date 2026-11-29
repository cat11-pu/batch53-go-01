package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidRequest   = errors.New("invalid request")
	ErrCodeUnknown      = errors.New("authorization code unknown")
	ErrCodeExpired      = errors.New("authorization code expired")
	ErrCodeUsed         = errors.New("authorization code already redeemed")
	ErrRedirectMismatch = errors.New("redirect uri mismatch")
	ErrPKCEMismatch     = errors.New("pkce verification failed")
	ErrFamilyRevoked    = errors.New("token family revoked")
	ErrGrantNotFound    = errors.New("grant not found")
	ErrTooManyPending   = errors.New("too many pending codes")
	ErrTooManyFamilies  = errors.New("too many token families")
	ErrInvalidSnapshot  = errors.New("invalid snapshot")
)

// GrantConfig 控制授权码与令牌族的容量上限及授权码有效期。
type GrantConfig struct {
	CodeTTL             time.Duration
	MaxPendingPerClient int
	MaxFamilies         int
}

// CodeRequest 是一次授权码签发请求。
type CodeRequest struct {
	ClientID        string
	RedirectURI     string
	Challenge       string
	ChallengeMethod string
	Subject         string
	FamilyID        string
	Now             time.Time
}

// GrantState 描述一个授权码所处的状态。
type GrantState string

const (
	GrantActive   GrantState = "active"
	GrantRedeemed GrantState = "redeemed"
	GrantRevoked  GrantState = "revoked"
)

// FamilyStatus 描述一个令牌族的状态。
type FamilyStatus string

const (
	FamilyActive  FamilyStatus = "active"
	FamilyRevoked FamilyStatus = "revoked"
)

// TokenBundle 是兑换或刷新成功后返回的令牌对。
type TokenBundle struct {
	AccessToken  string
	RefreshToken string
	FamilyID     string
	Subject      string
	IssuedAt     time.Time
}

// CodeGrant 既承载签发结果的字段，也持有同一份登记簿状态。
type CodeGrant struct {
	Code        string
	ClientID    string
	RedirectURI string
	FamilyID    string
	ExpiresAt   time.Time

	store *grantStore
}

type grantStore struct {
	mu sync.Mutex
}

// NewCodeGrant 建立授权码登记簿。
func NewCodeGrant(cfg GrantConfig) *CodeGrant {
	return &CodeGrant{store: &grantStore{}}
}

// Issue 签发一个与 client、redirect_uri、PKCE challenge 绑定的授权码。
func (g *CodeGrant) Issue(req CodeRequest) (CodeGrant, error) {
	return CodeGrant{}, errNotImplemented
}

// Redeem 在令牌端点兑换授权码。
func (g *CodeGrant) Redeem(code, verifier, redirectURI string) (TokenBundle, error) {
	return TokenBundle{}, errNotImplemented
}

// Refresh 使用刷新令牌换取新的令牌对。
func (g *CodeGrant) Refresh(familyID, refreshToken string) (TokenBundle, error) {
	return TokenBundle{}, errNotImplemented
}

// RevokeFamily 将一个令牌族整体置为撤销。
func (g *CodeGrant) RevokeFamily(familyID string) error {
	return errNotImplemented
}

// Inspect 返回授权码当前状态。
func (g *CodeGrant) Inspect(code string) (GrantState, bool) {
	return "", false
}

// Purge 回收已过期的授权码并返回删除条数。
func (g *CodeGrant) Purge(now time.Time) int {
	return 0
}

// Snapshot 导出登记簿状态。
func (g *CodeGrant) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore 用导出内容重建登记簿状态。
func (g *CodeGrant) Restore(data []byte) error {
	return errNotImplemented
}

// FamilyState 返回令牌族状态。
func (g *CodeGrant) FamilyState(familyID string) (FamilyStatus, bool) {
	return "", false
}

// PendingCodes 返回某 client 尚未兑换且未过期的授权码数量。
func (g *CodeGrant) PendingCodes(clientID string) int {
	return 0
}

// Families 返回全部令牌族标识。
func (g *CodeGrant) Families() []string {
	return nil
}

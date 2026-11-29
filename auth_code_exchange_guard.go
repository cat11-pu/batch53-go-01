package task

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

var (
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

// codeRecord 是授权码在登记簿中的完整状态。
type codeRecord struct {
	Code            string
	ClientID        string
	RedirectURI     string
	Challenge       string
	ChallengeMethod string
	Subject         string
	FamilyID        string
	IssuedAt        time.Time
	ExpiresAt       time.Time
	State           GrantState
}

// familyRecord 是令牌族的状态，持有当前有效的刷新令牌。
type familyRecord struct {
	FamilyID     string
	Subject      string
	Status       FamilyStatus
	RefreshToken string
}

type grantStore struct {
	mu       sync.Mutex
	cfg      GrantConfig
	codes    map[string]*codeRecord
	families map[string]*familyRecord
}

// snapshotData 是 Snapshot/Restore 使用的可序列化格式。
type snapshotData struct {
	Config   GrantConfig
	Codes    []*codeRecord
	Families []*familyRecord
}

// NewCodeGrant 建立授权码登记簿。
func NewCodeGrant(cfg GrantConfig) *CodeGrant {
	return &CodeGrant{
		store: &grantStore{
			cfg:      cfg,
			codes:    make(map[string]*codeRecord),
			families: make(map[string]*familyRecord),
		},
	}
}

// Issue 签发一个与 client、redirect_uri、PKCE challenge 绑定的授权码。
func (g *CodeGrant) Issue(req CodeRequest) (CodeGrant, error) {
	if req.ClientID == "" || req.RedirectURI == "" || req.Challenge == "" {
		return CodeGrant{}, ErrInvalidRequest
	}

	store := g.store
	store.mu.Lock()
	defer store.mu.Unlock()

	now := time.Now()
	if store.cfg.MaxPendingPerClient > 0 &&
		store.countPendingLocked(req.ClientID, now) >= store.cfg.MaxPendingPerClient {
		return CodeGrant{}, ErrTooManyPending
	}

	if _, exists := store.families[req.FamilyID]; !exists {
		if store.cfg.MaxFamilies > 0 && len(store.families) >= store.cfg.MaxFamilies {
			return CodeGrant{}, ErrTooManyFamilies
		}
	}

	code, err := randomToken("code")
	if err != nil {
		return CodeGrant{}, err
	}
	if _, exists := store.codes[code]; exists {
		return CodeGrant{}, errors.New("authorization code collision")
	}

	expiresAt := req.Now.Add(store.cfg.CodeTTL)
	store.codes[code] = &codeRecord{
		Code:            code,
		ClientID:        req.ClientID,
		RedirectURI:     req.RedirectURI,
		Challenge:       req.Challenge,
		ChallengeMethod: req.ChallengeMethod,
		Subject:         req.Subject,
		FamilyID:        req.FamilyID,
		IssuedAt:        req.Now,
		ExpiresAt:       expiresAt,
		State:           GrantActive,
	}
	if _, exists := store.families[req.FamilyID]; !exists {
		store.families[req.FamilyID] = &familyRecord{
			FamilyID: req.FamilyID,
			Subject:  req.Subject,
			Status:   FamilyActive,
		}
	}

	return CodeGrant{
		Code:        code,
		ClientID:    req.ClientID,
		RedirectURI: req.RedirectURI,
		FamilyID:    req.FamilyID,
		ExpiresAt:   expiresAt,
		store:       store,
	}, nil
}

// Redeem 在令牌端点兑换授权码。
func (g *CodeGrant) Redeem(code, verifier, redirectURI string) (TokenBundle, error) {
	store := g.store
	store.mu.Lock()
	defer store.mu.Unlock()

	record, ok := store.codes[code]
	if !ok {
		return TokenBundle{}, ErrCodeUnknown
	}

	now := time.Now()
	if now.After(record.ExpiresAt) {
		return TokenBundle{}, ErrCodeExpired
	}

	if record.State != GrantActive {
		record.State = GrantRevoked
		if family, ok := store.families[record.FamilyID]; ok {
			family.Status = FamilyRevoked
		}
		return TokenBundle{}, ErrCodeUsed
	}

	if redirectURI != record.RedirectURI {
		return TokenBundle{}, ErrRedirectMismatch
	}

	sum := sha256.Sum256([]byte(verifier))
	expected := base64.RawURLEncoding.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(expected), []byte(record.Challenge)) != 1 {
		return TokenBundle{}, ErrPKCEMismatch
	}

	record.State = GrantRedeemed

	accessToken, err := randomToken("at")
	if err != nil {
		return TokenBundle{}, err
	}
	refreshToken, err := randomToken("rt")
	if err != nil {
		return TokenBundle{}, err
	}

	family := store.families[record.FamilyID]
	family.RefreshToken = refreshToken

	return TokenBundle{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		FamilyID:     record.FamilyID,
		Subject:      record.Subject,
		IssuedAt:     now,
	}, nil
}

// Refresh 使用刷新令牌换取新的令牌对。
func (g *CodeGrant) Refresh(familyID, refreshToken string) (TokenBundle, error) {
	if refreshToken == "" {
		return TokenBundle{}, ErrInvalidRequest
	}

	store := g.store
	store.mu.Lock()
	defer store.mu.Unlock()

	family, ok := store.families[familyID]
	if !ok {
		return TokenBundle{}, ErrGrantNotFound
	}
	if family.Status == FamilyRevoked {
		return TokenBundle{}, ErrFamilyRevoked
	}
	if subtle.ConstantTimeCompare([]byte(refreshToken), []byte(family.RefreshToken)) != 1 {
		family.Status = FamilyRevoked
		return TokenBundle{}, ErrFamilyRevoked
	}

	accessToken, err := randomToken("at")
	if err != nil {
		return TokenBundle{}, err
	}
	nextRefreshToken, err := randomToken("rt")
	if err != nil {
		return TokenBundle{}, err
	}
	family.RefreshToken = nextRefreshToken

	return TokenBundle{
		AccessToken:  accessToken,
		RefreshToken: nextRefreshToken,
		FamilyID:     family.FamilyID,
		Subject:      family.Subject,
		IssuedAt:     time.Now(),
	}, nil
}

// RevokeFamily 将一个令牌族整体置为撤销。
func (g *CodeGrant) RevokeFamily(familyID string) error {
	if familyID == "" {
		return ErrInvalidRequest
	}

	store := g.store
	store.mu.Lock()
	defer store.mu.Unlock()

	family, ok := store.families[familyID]
	if !ok {
		return ErrGrantNotFound
	}
	family.Status = FamilyRevoked
	return nil
}

// Inspect 返回授权码当前状态。
func (g *CodeGrant) Inspect(code string) (GrantState, bool) {
	store := g.store
	store.mu.Lock()
	defer store.mu.Unlock()

	record, ok := store.codes[code]
	if !ok {
		return "", false
	}
	return record.State, true
}

// Purge 回收已过期的授权码并返回删除条数。
func (g *CodeGrant) Purge(now time.Time) int {
	store := g.store
	store.mu.Lock()
	defer store.mu.Unlock()

	removed := 0
	for code, record := range store.codes {
		if record.State == GrantActive && !record.ExpiresAt.After(now) {
			delete(store.codes, code)
			removed++
		}
	}
	return removed
}

// Snapshot 导出登记簿状态。
func (g *CodeGrant) Snapshot() ([]byte, error) {
	store := g.store
	store.mu.Lock()
	defer store.mu.Unlock()

	snapshot := snapshotData{
		Config:   store.cfg,
		Codes:    make([]*codeRecord, 0, len(store.codes)),
		Families: make([]*familyRecord, 0, len(store.families)),
	}
	for _, record := range store.codes {
		copyRecord := *record
		snapshot.Codes = append(snapshot.Codes, &copyRecord)
	}
	sort.Slice(snapshot.Codes, func(i, j int) bool {
		return snapshot.Codes[i].Code < snapshot.Codes[j].Code
	})
	for _, family := range store.families {
		copyFamily := *family
		snapshot.Families = append(snapshot.Families, &copyFamily)
	}
	sort.Slice(snapshot.Families, func(i, j int) bool {
		return snapshot.Families[i].FamilyID < snapshot.Families[j].FamilyID
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore 用导出内容重建登记簿状态。
func (g *CodeGrant) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}

	codes := make(map[string]*codeRecord, len(snapshot.Codes))
	for _, record := range snapshot.Codes {
		if record == nil || record.Code == "" {
			return ErrInvalidSnapshot
		}
		copyRecord := *record
		codes[copyRecord.Code] = &copyRecord
	}
	families := make(map[string]*familyRecord, len(snapshot.Families))
	for _, family := range snapshot.Families {
		if family == nil || family.FamilyID == "" {
			return ErrInvalidSnapshot
		}
		copyFamily := *family
		families[copyFamily.FamilyID] = &copyFamily
	}

	store := g.store
	store.mu.Lock()
	defer store.mu.Unlock()
	store.cfg = snapshot.Config
	store.codes = codes
	store.families = families
	return nil
}

// FamilyState 返回令牌族状态。
func (g *CodeGrant) FamilyState(familyID string) (FamilyStatus, bool) {
	store := g.store
	store.mu.Lock()
	defer store.mu.Unlock()

	family, ok := store.families[familyID]
	if !ok {
		return "", false
	}
	return family.Status, true
}

// PendingCodes 返回某 client 尚未兑换且未过期的授权码数量。
func (g *CodeGrant) PendingCodes(clientID string) int {
	store := g.store
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.countPendingLocked(clientID, time.Now())
}

// Families 返回全部令牌族标识。
func (g *CodeGrant) Families() []string {
	store := g.store
	store.mu.Lock()
	defer store.mu.Unlock()

	families := make([]string, 0, len(store.families))
	for familyID := range store.families {
		families = append(families, familyID)
	}
	sort.Strings(families)
	return families
}

// countPendingLocked 统计某 client 处于生效态且未过期的授权码数量，调用方须持锁。
func (s *grantStore) countPendingLocked(clientID string, now time.Time) int {
	count := 0
	for _, record := range s.codes {
		if record.ClientID == clientID &&
			record.State == GrantActive &&
			record.ExpiresAt.After(now) {
			count++
		}
	}
	return count
}

// randomToken 生成带用途前缀的高强度随机令牌。
func randomToken(prefix string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + "_" + base64.RawURLEncoding.EncodeToString(buf), nil
}

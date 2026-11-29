package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidSession  = errors.New("invalid session input")
	ErrInvalidSubject  = errors.New("invalid subject")
	ErrSessionUnknown  = errors.New("session unknown")
	ErrSessionExpired  = errors.New("session expired")
	ErrSessionRevoked  = errors.New("session revoked")
	ErrSubjectLimit    = errors.New("too many sessions for subject")
	ErrTombstoneLimit  = errors.New("too many tombstones")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
)

// EpochConfig 是会话登记簿的时限与容量配置。
type EpochConfig struct {
	IdleTimeout           time.Duration
	AbsoluteTTL           time.Duration
	TombstoneTTL          time.Duration
	MaxSessionsPerSubject int
	MaxTombstones         int
	AttributeAllowlist    []string
}

// SessionPhase 区分匿名阶段与已认证阶段。
type SessionPhase string

const (
	PhaseAnon   SessionPhase = "anon"
	PhaseAuthed SessionPhase = "authed"
)

// AnonSession 是建立匿名会话时提交的输入。
type AnonSession struct {
	Attributes map[string]string
	Now        time.Time
}

// SessionEpoch 既承载一条会话的字段，也持有同一份登记簿状态。
type SessionEpoch struct {
	ID         string
	Subject    string
	Phase      SessionPhase
	CreatedAt  time.Time
	LastSeen   time.Time
	ExpiresAt  time.Time
	Attributes map[string]string

	state *epochState
}

type epochState struct {
	mu sync.Mutex
}

// NewSessionEpoch 建立会话登记簿。
func NewSessionEpoch(cfg EpochConfig) *SessionEpoch {
	return &SessionEpoch{state: &epochState{}}
}

// Create 建立一个匿名会话。
func (s *SessionEpoch) Create(anon AnonSession) (SessionEpoch, error) {
	return SessionEpoch{}, errNotImplemented
}

// Promote 把匿名会话提权为已认证会话并轮换 ID。
func (s *SessionEpoch) Promote(sessionID, subject string) (SessionEpoch, error) {
	return SessionEpoch{}, errNotImplemented
}

// Renew 续期一条会话。
func (s *SessionEpoch) Renew(sessionID string, now time.Time) (SessionEpoch, error) {
	return SessionEpoch{}, errNotImplemented
}

// Revoke 撤销会话并写入墓碑。
func (s *SessionEpoch) Revoke(sessionID, reason string) error {
	return errNotImplemented
}

// Resolve 解析会话 ID 对应的会话。
func (s *SessionEpoch) Resolve(sessionID string) (SessionEpoch, error) {
	return SessionEpoch{}, errNotImplemented
}

// ListBySubject 返回某主体当前活跃的已认证会话，按 ID 升序。
func (s *SessionEpoch) ListBySubject(subject string) []SessionEpoch {
	return nil
}

// ActiveCount 返回某主体当前活跃的已认证会话数。
func (s *SessionEpoch) ActiveCount(subject string) int {
	return 0
}

// TombstoneCount 返回当前墓碑条目数。
func (s *SessionEpoch) TombstoneCount() int {
	return 0
}

// Snapshot 导出登记簿状态。
func (s *SessionEpoch) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore 用导出内容重建登记簿状态。
func (s *SessionEpoch) Restore(data []byte) error {
	return errNotImplemented
}

package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidInput        = errors.New("invalid input")
	ErrGenerationUnknown   = errors.New("generation unknown")
	ErrInvalidTransition   = errors.New("invalid generation transition")
	ErrRollbackForbidden   = errors.New("generation rollback forbidden")
	ErrTooManyGenerations  = errors.New("too many live generations")
	ErrBundleEmpty         = errors.New("empty ca bundle")
	ErrDuplicateCert       = errors.New("duplicate certificate in bundle")
	ErrTooManyCerts        = errors.New("too many certificates in bundle")
	ErrChainTooShort       = errors.New("chain too short")
	ErrChainTooLong        = errors.New("chain too long")
	ErrUntrustedAnchor     = errors.New("untrusted chain anchor")
	ErrChainBroken         = errors.New("chain issuer mismatch")
	ErrGenerationNotActive = errors.New("generation not serving")
	ErrInFlightDrain       = errors.New("generation still draining")
	ErrConnLimit           = errors.New("generation connection limit reached")
	ErrInvalidSnapshot     = errors.New("invalid snapshot")
)

// RotatorConfig 是信任库代际管理的容量配置。
type RotatorConfig struct {
	MaxCertsPerBundle int
	MaxChainLen       int
	MaxConns          int
}

// CertRef 是对一张证书的引用。
type CertRef struct {
	Fingerprint string
	Subject     string
	Issuer      string
}

// GenStatus 是代际状态。
type GenStatus string

const (
	GenPending  GenStatus = "pending"
	GenActive   GenStatus = "active"
	GenDraining GenStatus = "draining"
	GenRetired  GenStatus = "retired"
)

// GenerationState 是某一代际的对外快照。
type GenerationState struct {
	ID            string
	Number        int
	Status        GenStatus
	CreatedAt     time.Time
	DrainDeadline time.Time
	InFlight      int
	Certs         []CertRef
}

// PeerIdentity 是对端链校验通过后的身份信息。
type PeerIdentity struct {
	GenerationID      string
	LeafSubject       string
	LeafFingerprint   string
	AnchorFingerprint string
}

// TrustGeneration 既承载一代信任库的字段，也持有同一份轮转状态。
type TrustGeneration struct {
	ID     string
	Number int
	Status GenStatus
	Certs  []CertRef

	state *rotatorState
}

type rotatorState struct {
	mu sync.Mutex
}

// NewTrustGeneration 建立信任库代际管理器。
func NewTrustGeneration(cfg RotatorConfig) *TrustGeneration {
	return &TrustGeneration{state: &rotatorState{}}
}

// Stage 登记一代待生效的信任库。
func (r *TrustGeneration) Stage(caBundle []CertRef) (TrustGeneration, error) {
	return TrustGeneration{}, errNotImplemented
}

// Activate 激活一代信任库。
func (r *TrustGeneration) Activate(genID string) error {
	return errNotImplemented
}

// Drain 让一代信任库进入排空状态并记录截止时间。
func (r *TrustGeneration) Drain(genID string, deadline time.Time) error {
	return errNotImplemented
}

// Retire 退役一代信任库。
func (r *TrustGeneration) Retire(genID string) error {
	return errNotImplemented
}

// CheckPeer 用指定代际的信任锚校验对端证书链。
func (r *TrustGeneration) CheckPeer(genID string, chain []CertRef) (PeerIdentity, error) {
	return PeerIdentity{}, errNotImplemented
}

// AttachConn 为一代信任库登记一条新建连接。
func (r *TrustGeneration) AttachConn(genID string) error {
	return errNotImplemented
}

// DetachConn 为一代信任库注销一条连接。
func (r *TrustGeneration) DetachConn(genID string) error {
	return errNotImplemented
}

// Generations 返回全部代际快照，按代际号升序。
func (r *TrustGeneration) Generations() []GenerationState {
	return nil
}

// Generation 返回单代快照。
func (r *TrustGeneration) Generation(genID string) (GenerationState, bool) {
	return GenerationState{}, false
}

// ActiveGeneration 返回当前生效代际。
func (r *TrustGeneration) ActiveGeneration() (string, bool) {
	return "", false
}

// Snapshot 导出轮转状态。
func (r *TrustGeneration) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore 用导出内容重建轮转状态。
func (r *TrustGeneration) Restore(data []byte) error {
	return errNotImplemented
}

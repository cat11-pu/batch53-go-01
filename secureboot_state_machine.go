package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrIllegalTransition = errors.New("illegal stage transition")
	ErrStaleProof        = errors.New("missing or stale proof")
	ErrKeysIncomplete    = errors.New("stage key set incomplete")
	ErrBadOrder          = errors.New("illegal key enrollment order")
	ErrTicketExpired     = errors.New("ticket expired")
	ErrTicketUsed        = errors.New("ticket already used")
	ErrBadTicket         = errors.New("unknown ticket")
	ErrAllowListFull     = errors.New("allow list full")
	ErrVarNotFound       = errors.New("variable not found")
	ErrInvalidKey        = errors.New("invalid key")
)

// BootStage 是安全启动阶段。
type BootStage int

const (
	// StageDisabled 表示未启用安全启动。
	StageDisabled BootStage = iota
	// StageSetup 表示设置模式。
	StageSetup
	// StageUser 表示用户模式。
	StageUser
	// StageDeploy 表示部署模式。
	StageDeploy
)

// Proof 是一条推进凭据。
type Proof struct {
	Kind  string
	Value string
}

// VarKey 是一条登记到允许列表的密钥。
type VarKey struct {
	Name       string
	Data       []byte
	Attributes uint32
}

// VarState 是从平台读回的一条变量。
type VarState struct {
	Name       string
	Data       []byte
	Attributes uint32
}

// Ticket 是一次性重置票据。
type Ticket struct {
	ID        string
	Stage     BootStage
	ExpiresAt time.Time
	Used      bool
}

// Drift 是一条实读与登记的差异。
type Drift struct {
	Name string
	Want []byte
	Got  []byte
}

// Gate 是某个阶段的一项前置条件。
type Gate struct {
	Stage     BootStage
	Name      string
	Satisfied bool
}

// Config 是状态机的参数。
type Config struct {
	MaxAllowList int
	Now          func() time.Time
}

// Machine 是安全启动状态机。
type Machine struct {
	cfg Config
}

// NewMachine 构造状态机。
func NewMachine(cfg Config) *Machine {
	return &Machine{cfg: cfg}
}

// State 返回当前阶段。
func (m *Machine) State() (BootStage, error) {
	return StageDisabled, errNotImplemented
}

// Advance 推进到目标阶段。
func (m *Machine) Advance(to BootStage, proofs []Proof) error {
	return errNotImplemented
}

// Enroll 登记一条密钥。
func (m *Machine) Enroll(k VarKey) error {
	return errNotImplemented
}

// Reset 用票据把状态重置为禁用。
func (m *Machine) Reset(ticket Ticket) error {
	return errNotImplemented
}

// Reconcile 比对实读变量与登记密钥。
func (m *Machine) Reconcile(vars []VarState) []Drift {
	return nil
}

// Explain 返回目标阶段的前置条件。
func (m *Machine) Explain(stage BootStage) []Gate {
	return nil
}

// Ticket 签发一张限期票据。
func (m *Machine) Ticket(ttl time.Duration) (Ticket, error) {
	return Ticket{}, errNotImplemented
}

// Vars 返回已登记的密钥。
func (m *Machine) Vars() []VarKey {
	return nil
}

// Revoke 移除一条已登记密钥。
func (m *Machine) Revoke(name string) error {
	return errNotImplemented
}

// Profile 返回当前阶段与已登记密钥数量。
func (m *Machine) Profile() (BootStage, int) {
	return StageDisabled, 0
}

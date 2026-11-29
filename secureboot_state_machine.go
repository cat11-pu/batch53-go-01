package task

import (
	"bytes"
	"errors"
	"sort"
	"strconv"
	"sync"
	"time"
)

var (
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

const (
	namePK  = "PK"
	nameKEK = "KEK"
	nameDB  = "db"

	proofKEKAuth    = "kek-auth"
	proofDBSign     = "db-sign"
	proofPolicySign = "policy-sign"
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
	mu sync.Mutex

	cfg       Config
	stage     BootStage
	allowList map[string]VarKey

	ticketSeq int
	tickets   map[string]ticketRecord
}

// ticketRecord 是票据在状态机内部的兑换记录。
type ticketRecord struct {
	stage     BootStage
	expiresAt time.Time
	used      bool
}

// NewMachine 构造状态机。
func NewMachine(cfg Config) *Machine {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Machine{
		cfg:       cfg,
		stage:     StageDisabled,
		allowList: make(map[string]VarKey),
		tickets:   make(map[string]ticketRecord),
	}
}

// State 返回当前阶段。
func (m *Machine) State() (BootStage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stage, nil
}

// Advance 推进到目标阶段。
func (m *Machine) Advance(to BootStage, proofs []Proof) error {
	if to < StageDisabled || to > StageDeploy {
		return ErrIllegalTransition
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if to == m.stage {
		return nil
	}
	if to != m.stage+1 {
		return ErrIllegalTransition
	}

	switch to {
	case StageSetup:
		if !m.hasKeyLocked(namePK) {
			return ErrKeysIncomplete
		}
	case StageUser:
		if !m.hasKeyLocked(namePK) || !m.hasKeyLocked(nameKEK) {
			return ErrKeysIncomplete
		}
		if !hasProofLocked(proofs, proofKEKAuth) {
			return ErrStaleProof
		}
	case StageDeploy:
		if !m.hasKeyLocked(namePK) || !m.hasKeyLocked(nameKEK) || !m.hasKeyLocked(nameDB) {
			return ErrKeysIncomplete
		}
		if !hasProofLocked(proofs, proofDBSign) || !hasProofLocked(proofs, proofPolicySign) {
			return ErrStaleProof
		}
	}

	m.stage = to
	return nil
}

// Enroll 登记一条密钥。
func (m *Machine) Enroll(k VarKey) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.stage != StageDisabled && m.stage != StageSetup {
		return ErrIllegalTransition
	}
	if k.Name == "" {
		return ErrInvalidKey
	}
	if k.Name == namePK {
		if _, exists := m.allowList[namePK]; exists {
			return ErrBadOrder
		}
	}
	if _, exists := m.allowList[k.Name]; !exists && len(m.allowList) >= m.cfg.MaxAllowList {
		return ErrAllowListFull
	}

	m.allowList[k.Name] = cloneVarKey(k)
	return nil
}

// Reset 用票据把状态重置为禁用。
func (m *Machine) Reset(ticket Ticket) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	rec, ok := m.tickets[ticket.ID]
	if !ok {
		return ErrBadTicket
	}
	if m.cfg.Now().After(rec.expiresAt) {
		return ErrTicketExpired
	}
	if rec.used {
		return ErrTicketUsed
	}

	rec.used = true
	m.tickets[ticket.ID] = rec
	for id, outstanding := range m.tickets {
		if !outstanding.used {
			outstanding.used = true
			m.tickets[id] = outstanding
		}
	}

	m.stage = StageDisabled
	m.allowList = make(map[string]VarKey)
	return nil
}

// Reconcile 比对实读变量与登记密钥。
func (m *Machine) Reconcile(vars []VarState) []Drift {
	m.mu.Lock()
	defer m.mu.Unlock()

	actual := make(map[string]VarState, len(vars))
	for _, v := range vars {
		actual[v.Name] = v
	}

	names := make([]string, 0, len(m.allowList))
	for name := range m.allowList {
		names = append(names, name)
	}
	sort.Strings(names)

	drifts := make([]Drift, 0)
	for _, name := range names {
		want := m.allowList[name]
		got, ok := actual[name]
		if !ok {
			drifts = append(drifts, Drift{Name: name, Want: cloneBytes(want.Data), Got: nil})
			continue
		}
		if !bytes.Equal(want.Data, got.Data) || want.Attributes != got.Attributes {
			drifts = append(drifts, Drift{
				Name: name,
				Want: cloneBytes(want.Data),
				Got:  cloneBytes(got.Data),
			})
		}
	}
	return drifts
}

// Explain 返回目标阶段的前置条件。
func (m *Machine) Explain(stage BootStage) []Gate {
	var required []string
	switch stage {
	case StageSetup:
		required = []string{namePK}
	case StageUser:
		required = []string{namePK, nameKEK}
	case StageDeploy:
		required = []string{namePK, nameKEK, nameDB}
	default:
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	gates := make([]Gate, 0, len(required))
	for _, name := range required {
		_, ok := m.allowList[name]
		gates = append(gates, Gate{Stage: stage, Name: name, Satisfied: ok})
	}
	return gates
}

// Ticket 签发一张限期票据。
func (m *Machine) Ticket(ttl time.Duration) (Ticket, error) {
	if ttl <= 0 {
		return Ticket{}, ErrBadTicket
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.ticketSeq++
	now := m.cfg.Now()
	id := ticketID(m.ticketSeq)
	ticket := Ticket{
		ID:        id,
		Stage:     m.stage,
		ExpiresAt: now.Add(ttl),
		Used:      false,
	}
	m.tickets[id] = ticketRecord{
		stage:     m.stage,
		expiresAt: ticket.ExpiresAt,
		used:      false,
	}
	return ticket, nil
}

// Vars 返回已登记的密钥。
func (m *Machine) Vars() []VarKey {
	m.mu.Lock()
	defer m.mu.Unlock()

	names := make([]string, 0, len(m.allowList))
	for name := range m.allowList {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]VarKey, 0, len(names))
	for _, name := range names {
		out = append(out, cloneVarKey(m.allowList[name]))
	}
	return out
}

// Revoke 移除一条已登记密钥。
func (m *Machine) Revoke(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.allowList[name]; !ok {
		return ErrVarNotFound
	}
	delete(m.allowList, name)
	return nil
}

// Profile 返回当前阶段与已登记密钥数量。
func (m *Machine) Profile() (BootStage, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stage, len(m.allowList)
}

func (m *Machine) hasKeyLocked(name string) bool {
	_, ok := m.allowList[name]
	return ok
}

func hasProofLocked(proofs []Proof, kind string) bool {
	for _, proof := range proofs {
		if proof.Kind == kind {
			return true
		}
	}
	return false
}

func ticketID(seq int) string {
	return "tkt-" + strconv.Itoa(seq)
}

func cloneBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

func cloneVarKey(k VarKey) VarKey {
	return VarKey{Name: k.Name, Data: cloneBytes(k.Data), Attributes: k.Attributes}
}

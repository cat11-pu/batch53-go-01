package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidInput    = errors.New("invalid input")
	ErrEventBudget     = errors.New("event budget exceeded")
	ErrDuplicateEvent  = errors.New("duplicate event seq")
	ErrEventGap        = errors.New("event stream incomplete")
	ErrMatchUnknown    = errors.New("match unknown")
	ErrQuarantined     = errors.New("match quarantined")
	ErrPendingEvents   = errors.New("event stream pending")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
)

// MatchID 是对局编号。
type MatchID string

// Digest 是事件流摘要的十六进制文本。
type Digest string

// BattleEvent 是一条战斗事件。
type BattleEvent struct {
	Seq   int
	Kind  string
	Actor string
	Value int
	At    int64
}

// Drop 是一组掉落。
type Drop struct {
	Item string
	Qty  int
}

// BattleResult 是客户端上报的一次战斗结果。
type BattleResult struct {
	MatchID      MatchID
	Events       []BattleEvent
	ClientDigest Digest
	EndedAt      int64
	Duration     int64
}

// VerdictStatus 是校验结论。
type VerdictStatus string

const (
	VerdictVerified    VerdictStatus = "verified"
	VerdictMismatch    VerdictStatus = "mismatch"
	VerdictPending     VerdictStatus = "pending"
	VerdictQuarantined VerdictStatus = "quarantined"
)

// Verdict 是一次校验的结论。
type Verdict struct {
	MatchID      MatchID
	Status       VerdictStatus
	ServerDigest Digest
	ClientDigest Digest
	Reasons      []string
}

// Settlement 是一次战斗结算。
type Settlement struct {
	MatchID   MatchID
	Damage    int
	Drops     []Drop
	Duration  int64
	Amount    int
	RewardKey string
	At        int64
	Released  bool
}

// VerifyConfig 给出重算与奖励参数。
type VerifyConfig struct {
	MaxEvents      int
	WaitLimitMs    int64
	PricePerDamage int
	MaxReward      int
}

// VerifierState 是校验器的完整状态快照。
type VerifierState struct {
	Results     []BattleResult
	Verdicts    []Verdict
	Settlements []Settlement
	Quarantined []MatchID
	Released    []MatchID
}

// SettlementProof 负责结算重算、摘要比对与落账。
type SettlementProof struct {
	cfg VerifyConfig
	mu  sync.Mutex
}

// NewSettlementVerifier 用给定配置构造校验器。
func NewSettlementVerifier(cfg VerifyConfig) *SettlementProof {
	return &SettlementProof{cfg: cfg}
}

// Submit 校验客户端上报结果并给出结论。
func (v *SettlementProof) Submit(result BattleResult) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// Recompute 按事件流重算服务端摘要。
func (v *SettlementProof) Recompute(result BattleResult) (Digest, error) {
	return "", errNotImplemented
}

// Compare 比对两份摘要。
func (v *SettlementProof) Compare(clientDigest, serverDigest Digest) Verdict {
	return Verdict{}
}

// Settle 落账并返回结算结果。
func (v *SettlementProof) Settle(matchID MatchID) (Settlement, error) {
	return Settlement{}, errNotImplemented
}

// Quarantine 把对局放进隔离队列。
func (v *SettlementProof) Quarantine(matchID MatchID, reason string) error {
	return errNotImplemented
}

// Replay 重新给出已存结果的校验结论。
func (v *SettlementProof) Replay(matchID MatchID) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// Release 放行被隔离的对局。
func (v *SettlementProof) Release(matchID MatchID) error {
	return errNotImplemented
}

// Pending 列出仍在等待补事件的对局。
func (v *SettlementProof) Pending() []MatchID {
	return nil
}

// Snapshot 导出当前状态快照。
func (v *SettlementProof) Snapshot() VerifierState {
	return VerifierState{}
}

// Restore 用快照整体替换当前状态。
func (v *SettlementProof) Restore(s VerifierState) error {
	return errNotImplemented
}

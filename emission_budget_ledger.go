package task

import "errors"

// 调用方按错误码判断配额核算失败的原因。
var (
	errNotImplemented = errors.New("not implemented")

	ErrFrameNotStarted = errors.New("frame not started")
	ErrFrameOrder      = errors.New("frame id not increasing")
	ErrInvalidRequest  = errors.New("invalid request")
	ErrBudgetExhausted = errors.New("frame budget exhausted")
	ErrOverEmit        = errors.New("emitted exceeds grant")
	ErrQuotaClosed     = errors.New("quota already closed")
	ErrStaleQuota      = errors.New("quota from another frame")
	ErrEmitterLimit    = errors.New("emitter limit reached")
)

// BudgetCaps 是逐帧发射核算的容量上限。
type BudgetCaps struct {
	FrameBudget        int
	MaxPerEmitter      int
	MaxActiveParticles int
	MaxEmitters        int
}

// EmitQuota 是一次发射申请的核算结果。
type EmitQuota struct {
	EmitterID uint32
	FrameID   uint64
	Granted   int
	Borrowed  int
	Debt      int
	Priority  int
	Seq       uint64
}

// LedgerStats 汇总账本当前帧的核算状态。
type LedgerStats struct {
	FrameID        uint64
	Granted        int
	Borrowed       int
	DebtTotal      int
	ActiveEmitters int
}

// LedgerSnapshot 是账本的可恢复状态。
type LedgerSnapshot struct {
	FrameID   uint64
	Remaining int
	Active    []EmitQuota
	Debts     map[uint32]int
}

// Ledger 按帧核算各发射器的粒子发射配额。
type Ledger struct {
	caps BudgetCaps
}

// NewLedger 按给定上限创建账本。
func NewLedger(caps BudgetCaps) *Ledger {
	return &Ledger{caps: caps}
}

// BeginFrame 进入新的一帧并结算上一帧留下的欠账。
func (l *Ledger) BeginFrame(frameID uint64) error {
	return errNotImplemented
}

// Request 为某个发射器申请本帧的发射配额。
func (l *Ledger) Request(emitterID uint32, want int, priority int) (EmitQuota, error) {
	return EmitQuota{}, errNotImplemented
}

// Commit 登记一次配额实际发射的粒子数。
func (l *Ledger) Commit(quota EmitQuota, emitted int) error {
	return errNotImplemented
}

// Refund 归还一份整份未使用的配额。
func (l *Ledger) Refund(quota EmitQuota) error {
	return errNotImplemented
}

// Rollover 结束本帧并返回需要结转到下一帧的欠账条目。
func (l *Ledger) Rollover() ([]EmitQuota, error) {
	return nil, errNotImplemented
}

// Snapshot 导出账本状态。
func (l *Ledger) Snapshot() LedgerSnapshot {
	return LedgerSnapshot{}
}

// Restore 用快照整份替换账本状态。
func (l *Ledger) Restore(snap LedgerSnapshot) error {
	return errNotImplemented
}

// Remaining 返回本帧尚未发放的额度。
func (l *Ledger) Remaining() int {
	return 0
}

// Debt 返回某个发射器的未偿欠账。
func (l *Ledger) Debt(emitterID uint32) int {
	return 0
}

// Outstanding 返回某个发射器本帧仍可结算的配额。
func (l *Ledger) Outstanding(emitterID uint32) (EmitQuota, bool) {
	return EmitQuota{}, false
}

// Stats 返回本帧的核算统计。
func (l *Ledger) Stats() LedgerStats {
	return LedgerStats{}
}

// CloseEmitter 注销一个发射器并清掉它的在途配额。
func (l *Ledger) CloseEmitter(emitterID uint32) error {
	return errNotImplemented
}

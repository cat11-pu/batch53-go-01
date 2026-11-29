package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	// ErrInvalidConfig 表示上限、窗口等配置不合法。
	ErrInvalidConfig = errors.New("invalid config")
	// ErrUnknownTicket 表示票据不在台账中。
	ErrUnknownTicket = errors.New("unknown ticket")
	// ErrAlreadyAcked 表示该票据已经确认过。
	ErrAlreadyAcked = errors.New("already acknowledged")
	// ErrSessionLimit 表示在飞票据数超过上限。
	ErrSessionLimit = errors.New("ticket limit exceeded")
	// ErrDuplicateRequest 表示去重窗口内重复请求。
	ErrDuplicateRequest = errors.New("duplicate request within window")
)

// LedgerConfig 描述台账的容量与去重窗口。
type LedgerConfig struct {
	MaxInflight int
	DedupWindow int
	TicketTTL   time.Duration
}

// Ticket 是一次关键帧请求的票据。
type Ticket struct {
	ID      uint64
	Session string
	AtSeq   uint32
	Created time.Time
}

// LedgerSnapshot 是台账的可恢复快照。
type LedgerSnapshot struct {
	NextID  uint64
	Tickets []Ticket
	Acked   []uint64
	LastIDR uint32
	HasIDR  bool
}

// LedgerStats 是台账的累计计数。
type LedgerStats struct {
	Requested int
	Covered   int
	Acked     int
	Expired   int
	Resends   int
}

// KeyframeAck 是请求与应答的关键帧台账。
type KeyframeAck struct {
	cfg LedgerConfig
}

// NewKeyframeAck 按配置构造台账。
func NewKeyframeAck(cfg LedgerConfig) (*KeyframeAck, error) {
	return &KeyframeAck{cfg: cfg}, nil
}

// Request 为会话登记一次关键帧请求并返回票据。
func (k *KeyframeAck) Request(session string, atSeq uint32) (Ticket, error) {
	return Ticket{}, errNotImplemented
}

// OnIDR 登记一个到达的 IDR，返回本次新覆盖的票据数。
func (k *KeyframeAck) OnIDR(seq uint32, ts uint32) int {
	return 0
}

// Ack 确认一张票据。
func (k *KeyframeAck) Ack(t Ticket) error {
	return errNotImplemented
}

// PendingFor 返回该会话仍在补发队列中的票据。
func (k *KeyframeAck) PendingFor(session string) []Ticket {
	return nil
}

// PendingCount 返回未确认票据总数。
func (k *KeyframeAck) PendingCount() int {
	return 0
}

// ReportLoss 把该会话从序号缺口起受影响的票据重新放入补发队列。
func (k *KeyframeAck) ReportLoss(session string, fromSeq uint32) int {
	return 0
}

// Expire 清理超过有效期的未确认票据，返回清理数量。
func (k *KeyframeAck) Expire(now time.Time) int {
	return 0
}

// Snapshot 导出台账状态。
func (k *KeyframeAck) Snapshot() LedgerSnapshot {
	return LedgerSnapshot{}
}

// Restore 用快照覆盖台账状态。
func (k *KeyframeAck) Restore(s LedgerSnapshot) error {
	return errNotImplemented
}

// Stats 返回累计计数。
func (k *KeyframeAck) Stats() LedgerStats {
	return LedgerStats{}
}

// SetLimits 重设在飞票据上限与去重窗口。
func (k *KeyframeAck) SetLimits(maxInflight, dedupWindow int) error {
	return errNotImplemented
}

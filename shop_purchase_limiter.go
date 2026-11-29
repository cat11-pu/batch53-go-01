package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidInput      = errors.New("invalid input")
	ErrUnknownSKU        = errors.New("unknown sku")
	ErrInsufficientLimit = errors.New("insufficient purchase limit")
	ErrTooManyPending    = errors.New("too many pending quotes")
	ErrQuoteNotFound     = errors.New("quote not found")
	ErrQuoteExpired      = errors.New("quote expired")
	ErrReceiptNotFound   = errors.New("receipt not found")
	ErrAlreadyRefunded   = errors.New("receipt already refunded")
	ErrInvalidSnapshot   = errors.New("invalid snapshot")
)

// PlayerID 同时携带账号与角色，限购在账号层与角色层各记一份。
type PlayerID struct {
	Account string
	Role    string
}

// SKU 是商店商品编号。
type SKU string

// QuoteID 是预占单编号。
type QuoteID string

// ReceiptID 是收据编号。
type ReceiptID string

// PeriodKey 是限购周期键的文本形式。
type PeriodKey string

// PeriodKind 指定周期粒度。
type PeriodKind string

const (
	PeriodDay   PeriodKind = "day"
	PeriodWeek  PeriodKind = "week"
	PeriodMonth PeriodKind = "month"
)

// ShopConfig 给出两限额表、单价表与预占相关上限。
type ShopConfig struct {
	PeriodKind    PeriodKind
	AccountLimits map[SKU]int
	RoleLimits    map[SKU]int
	Prices        map[SKU]int64
	QuoteTTL      int64
	MaxPending    int
	MaxRecords    int
}

// Quote 是一次未提交的预占。
type Quote struct {
	ID        QuoteID
	Player    PlayerID
	SKU       SKU
	Qty       int
	Period    PeriodKey
	UnitPrice int64
	Total     int64
	CreatedAt int64
	ExpireAt  int64
}

// Receipt 是提交成功后写下的购买凭据。
type Receipt struct {
	ID       ReceiptID
	QuoteID  QuoteID
	Player   PlayerID
	SKU      SKU
	Qty      int
	Total    int64
	Period   PeriodKey
	At       int64
	Refunded bool
}

// PurchaseRecord 是审计视图里的一条购买记录。
type PurchaseRecord struct {
	Receipt  ReceiptID
	SKU      SKU
	Qty      int
	Total    int64
	Period   PeriodKey
	At       int64
	Refunded bool
}

// ShopSnapshot 是限购器的完整状态快照。
type ShopSnapshot struct {
	PeriodKind  PeriodKind
	AccountUsed map[string]int
	RoleUsed    map[string]int
	Pending     []Quote
	Receipts    []Receipt
	Cursor      int
}

// PurchaseLimit 负责商店限购的预占、提交、退款与周期重置。
type PurchaseLimit struct {
	cfg ShopConfig
	mu  sync.Mutex
}

// NewPurchaseLimiter 用给定配置构造限购器。
func NewPurchaseLimiter(cfg ShopConfig) *PurchaseLimit {
	return &PurchaseLimit{cfg: cfg}
}

// PeriodFor 把时间点换算成指定粒度的周期键。
func PeriodFor(kind PeriodKind, at int64) PeriodKey {
	return PeriodKey("")
}

// Quote 预占一批商品，不写购买记录。
func (l *PurchaseLimit) Quote(player PlayerID, sku SKU, qty int, now int64) (Quote, error) {
	return Quote{}, errNotImplemented
}

// Commit 把预占落成收据并扣减两层用量。
func (l *PurchaseLimit) Commit(id QuoteID, now int64) (Receipt, error) {
	return Receipt{}, errNotImplemented
}

// Refund 按收据回补两层用量。
func (l *PurchaseLimit) Refund(id ReceiptID) error {
	return errNotImplemented
}

// Remaining 返回当前周期下的可用件数。
func (l *PurchaseLimit) Remaining(player PlayerID, sku SKU, now int64) int {
	return 0
}

// Reset 清除指定周期的用量记录与预占。
func (l *PurchaseLimit) Reset(period PeriodKey) int {
	return 0
}

// Audit 返回该玩家已提交的购买记录。
func (l *PurchaseLimit) Audit(player PlayerID) []PurchaseRecord {
	return nil
}

// Limit 返回账号层与角色层配置的限购上限。
func (l *PurchaseLimit) Limit(player PlayerID, sku SKU) (account int, role int) {
	return 0, 0
}

// Expire 回收已经过期的预占。
func (l *PurchaseLimit) Expire(now int64) int {
	return 0
}

// Snapshot 导出当前状态快照。
func (l *PurchaseLimit) Snapshot() ShopSnapshot {
	return ShopSnapshot{}
}

// Restore 用快照整体替换当前状态。
func (l *PurchaseLimit) Restore(s ShopSnapshot) error {
	return errNotImplemented
}

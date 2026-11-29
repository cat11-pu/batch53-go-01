package task

import (
	"errors"
	"fmt"
	"sync"
	"time"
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

	accountUsed    map[string]int
	roleUsed       map[string]int
	pending        map[QuoteID]Quote
	receipts       map[ReceiptID]*Receipt
	receiptOrder   []ReceiptID
	quoteToReceipt map[QuoteID]ReceiptID
	cursor         int
}

// NewPurchaseLimiter 用给定配置构造限购器。
func NewPurchaseLimiter(cfg ShopConfig) *PurchaseLimit {
	return &PurchaseLimit{
		cfg:            cfg,
		accountUsed:    make(map[string]int),
		roleUsed:       make(map[string]int),
		pending:        make(map[QuoteID]Quote),
		receipts:       make(map[ReceiptID]*Receipt),
		quoteToReceipt: make(map[QuoteID]ReceiptID),
	}
}

// PeriodFor 把时间点换算成指定粒度的周期键。
func PeriodFor(kind PeriodKind, at int64) PeriodKey {
	t := time.UnixMilli(at).UTC()
	switch kind {
	case PeriodDay:
		return PeriodKey(t.Format("2006-01-02"))
	case PeriodMonth:
		return PeriodKey(t.Format("2006-01"))
	case PeriodWeek:
		year, week := t.ISOWeek()
		return PeriodKey(fmt.Sprintf("%04d-W%02d", year, week))
	default:
		return PeriodKey("")
	}
}

const keySep = "\x1f"

func accountUsageKey(account string, sku SKU, period PeriodKey) string {
	return account + keySep + string(sku) + keySep + string(period)
}

func roleUsageKey(account, role string, sku SKU, period PeriodKey) string {
	return account + keySep + role + keySep + string(sku) + keySep + string(period)
}

func clampNonNegative(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

// pendingLocked 汇总指定周期下待提交预占占用的数量。
func (l *PurchaseLimit) pendingLocked(account, role string, sku SKU, period PeriodKey) (accountQty, roleQty int) {
	for _, q := range l.pending {
		if q.Period != period || q.SKU != sku || q.Player.Account != account {
			continue
		}
		accountQty += q.Qty
		if role == "" || q.Player.Role == role {
			roleQty += q.Qty
		}
	}
	return accountQty, roleQty
}

func (l *PurchaseLimit) remainingLocked(player PlayerID, sku SKU, now int64) int {
	period := PeriodFor(l.cfg.PeriodKind, now)
	accPending, rolePending := l.pendingLocked(player.Account, player.Role, sku, period)
	accAvail := clampNonNegative(l.cfg.AccountLimits[sku] - l.accountUsed[accountUsageKey(player.Account, sku, period)] - accPending)
	roleAvail := clampNonNegative(l.cfg.RoleLimits[sku] - l.roleUsed[roleUsageKey(player.Account, player.Role, sku, period)] - rolePending)
	if accAvail < roleAvail {
		return accAvail
	}
	return roleAvail
}

// Quote 预占一批商品，不写购买记录。
func (l *PurchaseLimit) Quote(player PlayerID, sku SKU, qty int, now int64) (Quote, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if qty <= 0 || player.Account == "" || player.Role == "" {
		return Quote{}, ErrInvalidInput
	}
	if _, ok := l.cfg.AccountLimits[sku]; !ok {
		return Quote{}, ErrUnknownSKU
	}
	if _, ok := l.cfg.RoleLimits[sku]; !ok {
		return Quote{}, ErrUnknownSKU
	}
	price, ok := l.cfg.Prices[sku]
	if !ok {
		return Quote{}, ErrUnknownSKU
	}
	if l.cfg.MaxPending > 0 && len(l.pending) >= l.cfg.MaxPending {
		return Quote{}, ErrTooManyPending
	}
	if l.remainingLocked(player, sku, now) < qty {
		return Quote{}, ErrInsufficientLimit
	}

	l.cursor++
	q := Quote{
		ID:        QuoteID(fmt.Sprintf("q-%d", l.cursor)),
		Player:    player,
		SKU:       sku,
		Qty:       qty,
		Period:    PeriodFor(l.cfg.PeriodKind, now),
		UnitPrice: price,
		Total:     price * int64(qty),
		CreatedAt: now,
		ExpireAt:  now + l.cfg.QuoteTTL,
	}
	l.pending[q.ID] = q
	return q, nil
}

// Commit 把预占落成收据并扣减两层用量。
func (l *PurchaseLimit) Commit(id QuoteID, now int64) (Receipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if rid, ok := l.quoteToReceipt[id]; ok {
		return *l.receipts[rid], nil
	}
	q, ok := l.pending[id]
	if !ok {
		return Receipt{}, ErrQuoteNotFound
	}
	if now > q.ExpireAt {
		delete(l.pending, id)
		return Receipt{}, ErrQuoteExpired
	}

	delete(l.pending, id)
	l.accountUsed[accountUsageKey(q.Player.Account, q.SKU, q.Period)] += q.Qty
	l.roleUsed[roleUsageKey(q.Player.Account, q.Player.Role, q.SKU, q.Period)] += q.Qty

	l.cursor++
	rc := &Receipt{
		ID:      ReceiptID(fmt.Sprintf("rc-%d", l.cursor)),
		QuoteID: q.ID,
		Player:  q.Player,
		SKU:     q.SKU,
		Qty:     q.Qty,
		Total:   q.Total,
		Period:  q.Period,
		At:      now,
	}
	l.receipts[rc.ID] = rc
	l.receiptOrder = append(l.receiptOrder, rc.ID)
	l.quoteToReceipt[q.ID] = rc.ID
	return *rc, nil
}

// Refund 按收据回补两层用量。
func (l *PurchaseLimit) Refund(id ReceiptID) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	rc, ok := l.receipts[id]
	if !ok {
		return ErrReceiptNotFound
	}
	if rc.Refunded {
		return ErrAlreadyRefunded
	}
	rc.Refunded = true

	accKey := accountUsageKey(rc.Player.Account, rc.SKU, rc.Period)
	if used, ok := l.accountUsed[accKey]; ok {
		l.accountUsed[accKey] = clampNonNegative(used - rc.Qty)
	}
	roleKey := roleUsageKey(rc.Player.Account, rc.Player.Role, rc.SKU, rc.Period)
	if used, ok := l.roleUsed[roleKey]; ok {
		l.roleUsed[roleKey] = clampNonNegative(used - rc.Qty)
	}
	return nil
}

// Remaining 返回当前周期下的可用件数。
func (l *PurchaseLimit) Remaining(player PlayerID, sku SKU, now int64) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.remainingLocked(player, sku, now)
}

// Reset 清除指定周期的用量记录与预占。
func (l *PurchaseLimit) Reset(period PeriodKey) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	suffix := keySep + string(period)
	cleared := 0
	for key := range l.accountUsed {
		if len(key) >= len(suffix) && key[len(key)-len(suffix):] == suffix {
			delete(l.accountUsed, key)
			cleared++
		}
	}
	for key := range l.roleUsed {
		if len(key) >= len(suffix) && key[len(key)-len(suffix):] == suffix {
			delete(l.roleUsed, key)
			cleared++
		}
	}
	for id, q := range l.pending {
		if q.Period == period {
			delete(l.pending, id)
		}
	}
	return cleared
}

// Audit 返回该玩家已提交的购买记录。
func (l *PurchaseLimit) Audit(player PlayerID) []PurchaseRecord {
	l.mu.Lock()
	defer l.mu.Unlock()

	var records []PurchaseRecord
	for _, id := range l.receiptOrder {
		rc := l.receipts[id]
		if rc.Player != player {
			continue
		}
		records = append(records, PurchaseRecord{
			Receipt:  rc.ID,
			SKU:      rc.SKU,
			Qty:      rc.Qty,
			Total:    rc.Total,
			Period:   rc.Period,
			At:       rc.At,
			Refunded: rc.Refunded,
		})
	}
	return records
}

// Limit 返回账号层与角色层配置的限购上限。
func (l *PurchaseLimit) Limit(player PlayerID, sku SKU) (account int, role int) {
	return l.cfg.AccountLimits[sku], l.cfg.RoleLimits[sku]
}

// Expire 回收已经过期的预占。
func (l *PurchaseLimit) Expire(now int64) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	expired := 0
	for id, q := range l.pending {
		if q.ExpireAt < now {
			delete(l.pending, id)
			expired++
		}
	}
	return expired
}

// Snapshot 导出当前状态快照。
func (l *PurchaseLimit) Snapshot() ShopSnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()

	snap := ShopSnapshot{
		PeriodKind:  l.cfg.PeriodKind,
		AccountUsed: make(map[string]int, len(l.accountUsed)),
		RoleUsed:    make(map[string]int, len(l.roleUsed)),
		Pending:     make([]Quote, 0, len(l.pending)),
		Receipts:    make([]Receipt, 0, len(l.receiptOrder)),
		Cursor:      l.cursor,
	}
	for key, used := range l.accountUsed {
		snap.AccountUsed[key] = used
	}
	for key, used := range l.roleUsed {
		snap.RoleUsed[key] = used
	}
	for _, q := range l.pending {
		snap.Pending = append(snap.Pending, q)
	}
	for _, id := range l.receiptOrder {
		snap.Receipts = append(snap.Receipts, *l.receipts[id])
	}
	return snap
}

// Restore 用快照整体替换当前状态。
func (l *PurchaseLimit) Restore(s ShopSnapshot) error {
	if s.PeriodKind == "" || s.AccountUsed == nil || s.RoleUsed == nil || s.Pending == nil || s.Receipts == nil {
		return ErrInvalidSnapshot
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.cfg.PeriodKind = s.PeriodKind
	l.accountUsed = make(map[string]int, len(s.AccountUsed))
	for key, used := range s.AccountUsed {
		l.accountUsed[key] = used
	}
	l.roleUsed = make(map[string]int, len(s.RoleUsed))
	for key, used := range s.RoleUsed {
		l.roleUsed[key] = used
	}
	l.pending = make(map[QuoteID]Quote, len(s.Pending))
	for _, q := range s.Pending {
		l.pending[q.ID] = q
	}
	l.receipts = make(map[ReceiptID]*Receipt, len(s.Receipts))
	l.receiptOrder = make([]ReceiptID, 0, len(s.Receipts))
	l.quoteToReceipt = make(map[QuoteID]ReceiptID, len(s.Receipts))
	for _, rc := range s.Receipts {
		copied := rc
		l.receipts[rc.ID] = &copied
		l.receiptOrder = append(l.receiptOrder, rc.ID)
		l.quoteToReceipt[rc.QuoteID] = rc.ID
	}
	l.cursor = s.Cursor
	return nil
}

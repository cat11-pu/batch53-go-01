package task

import (
	"errors"
	"sort"
	"sync"
	"time"
)

var (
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

	// 以下字段保留补发队列、覆盖状态和去重窗口，使恢复后的行为
	// 与快照时完全一致。旧版快照未填写时，Restore 会按 LastIDR 推导。
	Covered      []uint64
	Pending      []uint64
	AckedTickets []Ticket
	IDRCount     uint64
	SessionIDR   map[string]uint64
}

// LedgerStats 是台账的累计计数。
type LedgerStats struct {
	Requested int
	Covered   int
	Acked     int
	Expired   int
	Resends   int
}

type ticketRecord struct {
	ticket  Ticket
	covered bool
	acked   bool
}

// KeyframeAck 是请求与应答的关键帧台账。
type KeyframeAck struct {
	mu sync.Mutex

	cfg    LedgerConfig
	nextID uint64

	tickets map[uint64]*ticketRecord
	acked   map[uint64]bool

	// resend 是按会话维护的补发队列；queued 是队列成员索引。
	resend map[string][]uint64
	queued map[uint64]bool

	// idrCount 统计已到达的 IDR 次数，用于会话级去重窗口。
	idrCount       uint64
	lastIDR        uint32
	hasIDR         bool
	sessionLastIDR map[string]uint64

	inflight int
	stats    LedgerStats
}

// NewKeyframeAck 按配置构造台账。
func NewKeyframeAck(cfg LedgerConfig) (*KeyframeAck, error) {
	if cfg.MaxInflight <= 0 || cfg.DedupWindow <= 0 || cfg.TicketTTL <= 0 {
		return nil, ErrInvalidConfig
	}
	return &KeyframeAck{
		cfg:            cfg,
		nextID:         1,
		tickets:        make(map[uint64]*ticketRecord),
		acked:          make(map[uint64]bool),
		resend:         make(map[string][]uint64),
		queued:         make(map[uint64]bool),
		sessionLastIDR: make(map[string]uint64),
	}, nil
}

// Request 为会话登记一次关键帧请求并返回票据。
func (k *KeyframeAck) Request(session string, atSeq uint32) (Ticket, error) {
	if session == "" {
		return Ticket{}, ErrInvalidConfig
	}

	k.mu.Lock()
	defer k.mu.Unlock()

	if last, ok := k.sessionLastIDR[session]; ok {
		if last > k.idrCount {
			last = k.idrCount
		}
		if k.idrCount-last < uint64(k.cfg.DedupWindow) {
			return Ticket{}, ErrDuplicateRequest
		}
	}
	if k.inflight >= k.cfg.MaxInflight {
		return Ticket{}, ErrSessionLimit
	}

	ticket := Ticket{
		ID:      k.allocateIDLocked(),
		Session: session,
		AtSeq:   atSeq,
		Created: time.Now(),
	}
	k.tickets[ticket.ID] = &ticketRecord{ticket: ticket}
	k.enqueueLocked(ticket)
	k.inflight++
	k.sessionLastIDR[session] = k.idrCount
	k.stats.Requested++
	return ticket, nil
}

// OnIDR 登记一个到达的 IDR，返回本次新覆盖的票据数。
func (k *KeyframeAck) OnIDR(seq uint32, ts uint32) int {
	k.mu.Lock()
	defer k.mu.Unlock()

	k.idrCount++
	k.lastIDR = seq
	k.hasIDR = true

	newlyCovered := 0
	for id, rec := range k.tickets {
		if !seqGE(seq, rec.ticket.AtSeq) {
			continue
		}

		if rec.acked {
			// ReportLoss 可能把已确认票据重新放回补发队列；新的 IDR
			// 只负责清掉这次补发需求，不重复计入覆盖数。
			if k.queued[id] {
				k.dequeueLocked(id, rec.ticket.Session)
			}
			continue
		}
		if rec.covered {
			if k.queued[id] {
				k.dequeueLocked(id, rec.ticket.Session)
			}
			continue
		}

		rec.covered = true
		newlyCovered++
		k.stats.Covered++
		if k.queued[id] {
			k.dequeueLocked(id, rec.ticket.Session)
		}
	}
	return newlyCovered
}

// Ack 确认一张票据。
func (k *KeyframeAck) Ack(t Ticket) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if t.ID == 0 {
		return ErrUnknownTicket
	}
	rec, ok := k.tickets[t.ID]
	if !ok {
		if k.acked[t.ID] {
			return ErrAlreadyAcked
		}
		return ErrUnknownTicket
	}
	if rec.acked || k.acked[t.ID] {
		return ErrAlreadyAcked
	}

	rec.acked = true
	k.acked[t.ID] = true
	if k.queued[t.ID] {
		k.dequeueLocked(t.ID, rec.ticket.Session)
	}
	k.inflight--
	k.stats.Acked++
	return nil
}

// PendingFor 返回该会话仍在补发队列中的票据。
func (k *KeyframeAck) PendingFor(session string) []Ticket {
	k.mu.Lock()
	defer k.mu.Unlock()

	ids := k.resend[session]
	if len(ids) == 0 {
		return nil
	}
	out := make([]Ticket, 0, len(ids))
	for _, id := range ids {
		if rec := k.tickets[id]; rec != nil {
			out = append(out, rec.ticket)
		}
	}
	return out
}

// PendingCount 返回未确认票据总数。
func (k *KeyframeAck) PendingCount() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.inflight
}

// ReportLoss 把该会话从序号缺口起受影响的票据重新放入补发队列。
func (k *KeyframeAck) ReportLoss(session string, fromSeq uint32) int {
	if session == "" {
		return 0
	}

	k.mu.Lock()
	defer k.mu.Unlock()

	ids := make([]uint64, 0)
	for id, rec := range k.tickets {
		if rec.ticket.Session == session && seqGE(rec.ticket.AtSeq, fromSeq) {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	_, knownSession := k.sessionLastIDR[session]
	if knownSession || len(ids) > 0 {
		// 一次补发会消耗当前会话的去重窗口，避免紧接着再次请求。
		k.sessionLastIDR[session] = k.idrCount
	}

	reenqueued := 0
	for _, id := range ids {
		if k.queued[id] {
			continue
		}
		k.enqueueLocked(k.tickets[id].ticket)
		reenqueued++
	}
	k.stats.Resends += reenqueued
	return reenqueued
}

// Expire 清理超过有效期的未确认票据，返回清理数量。
func (k *KeyframeAck) Expire(now time.Time) int {
	k.mu.Lock()
	defer k.mu.Unlock()

	removed := 0
	for id, rec := range k.tickets {
		if rec.acked {
			continue
		}
		if now.Sub(rec.ticket.Created) <= k.cfg.TicketTTL {
			continue
		}
		delete(k.tickets, id)
		if k.queued[id] {
			k.dequeueLocked(id, rec.ticket.Session)
		}
		if k.inflight > 0 {
			k.inflight--
		}
		k.stats.Expired++
		removed++
	}
	return removed
}

// Snapshot 导出台账状态。
func (k *KeyframeAck) Snapshot() LedgerSnapshot {
	k.mu.Lock()
	defer k.mu.Unlock()

	activeIDs := make([]uint64, 0, k.inflight)
	ackedIDs := make([]uint64, 0, len(k.acked))
	coveredIDs := make([]uint64, 0)
	pendingIDs := make([]uint64, 0, len(k.queued))
	ackedTickets := make([]Ticket, 0)
	for id, rec := range k.tickets {
		if rec.acked {
			ackedTickets = append(ackedTickets, rec.ticket)
		} else {
			activeIDs = append(activeIDs, id)
			if rec.covered {
				coveredIDs = append(coveredIDs, id)
			}
		}
	}
	for id := range k.acked {
		ackedIDs = append(ackedIDs, id)
	}
	for id := range k.queued {
		pendingIDs = append(pendingIDs, id)
	}
	sort.Slice(activeIDs, func(i, j int) bool { return activeIDs[i] < activeIDs[j] })
	sort.Slice(ackedIDs, func(i, j int) bool { return ackedIDs[i] < ackedIDs[j] })
	sort.Slice(coveredIDs, func(i, j int) bool { return coveredIDs[i] < coveredIDs[j] })
	sort.Slice(pendingIDs, func(i, j int) bool { return pendingIDs[i] < pendingIDs[j] })
	sort.Slice(ackedTickets, func(i, j int) bool { return ackedTickets[i].ID < ackedTickets[j].ID })

	tickets := make([]Ticket, 0, len(activeIDs))
	for _, id := range activeIDs {
		tickets = append(tickets, k.tickets[id].ticket)
	}

	sessionIDR := make(map[string]uint64, len(k.sessionLastIDR))
	for session, count := range k.sessionLastIDR {
		sessionIDR[session] = count
	}

	return LedgerSnapshot{
		NextID:       k.nextID,
		Tickets:      tickets,
		Acked:        ackedIDs,
		LastIDR:      k.lastIDR,
		HasIDR:       k.hasIDR,
		Covered:      coveredIDs,
		Pending:      pendingIDs,
		AckedTickets: ackedTickets,
		IDRCount:     k.idrCount,
		SessionIDR:   sessionIDR,
	}
}

// Restore 用快照覆盖台账状态。
func (k *KeyframeAck) Restore(s LedgerSnapshot) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if len(s.Tickets) > k.cfg.MaxInflight {
		return ErrSessionLimit
	}

	tickets := make(map[uint64]*ticketRecord, len(s.Tickets)+len(s.AckedTickets))
	acked := make(map[uint64]bool, len(s.Acked))
	var maxID uint64

	put := func(t Ticket, isAcked bool) {
		if t.ID == 0 {
			return
		}
		if existing := tickets[t.ID]; existing != nil {
			if isAcked {
				existing.acked = true
			}
			if t.ID > maxID {
				maxID = t.ID
			}
			return
		}
		tickets[t.ID] = &ticketRecord{ticket: t, acked: isAcked}
		if t.ID > maxID {
			maxID = t.ID
		}
	}

	for _, t := range s.AckedTickets {
		put(t, true)
	}
	for _, t := range s.Tickets {
		put(t, false)
	}
	for _, id := range s.Acked {
		if id == 0 {
			continue
		}
		acked[id] = true
		if rec := tickets[id]; rec != nil {
			rec.acked = true
		}
		if id > maxID {
			maxID = id
		}
	}

	inflight := 0
	for _, rec := range tickets {
		if !rec.acked {
			inflight++
		}
	}
	if inflight > k.cfg.MaxInflight {
		return ErrSessionLimit
	}

	covered := make(map[uint64]bool, len(s.Covered))
	if s.Covered != nil {
		for _, id := range s.Covered {
			covered[id] = true
		}
	} else if s.HasIDR {
		explicitQueue := make(map[uint64]bool, len(s.Pending))
		for _, id := range s.Pending {
			explicitQueue[id] = true
		}
		for id, rec := range tickets {
			if rec.acked || explicitQueue[id] {
				continue
			}
			if seqGE(s.LastIDR, rec.ticket.AtSeq) {
				covered[id] = true
			}
		}
	}
	for id := range covered {
		if rec := tickets[id]; rec != nil && !rec.acked {
			rec.covered = true
		}
	}

	resend := make(map[string][]uint64)
	queued := make(map[uint64]bool)
	addPending := func(id uint64) {
		rec := tickets[id]
		if rec == nil || queued[id] {
			return
		}
		queued[id] = true
		q := resend[rec.ticket.Session]
		q = append(q, id)
		sort.Slice(q, func(i, j int) bool { return q[i] < q[j] })
		resend[rec.ticket.Session] = q
	}

	if s.Pending != nil {
		for _, id := range s.Pending {
			addPending(id)
		}
	} else {
		for id, rec := range tickets {
			if !rec.acked && !rec.covered {
				addPending(id)
			}
		}
	}

	sessionIDR := make(map[string]uint64, len(s.SessionIDR))
	for session, count := range s.SessionIDR {
		if count > s.IDRCount {
			count = s.IDRCount
		}
		sessionIDR[session] = count
	}

	nextID := s.NextID
	if nextID == 0 {
		nextID = 1
	}
	if nextID <= maxID {
		nextID = maxID + 1
	}
	for nextID == 0 || tickets[nextID] != nil || acked[nextID] {
		nextID++
	}

	k.nextID = nextID
	k.tickets = tickets
	k.acked = acked
	k.resend = resend
	k.queued = queued
	k.inflight = inflight
	k.idrCount = s.IDRCount
	k.lastIDR = s.LastIDR
	k.hasIDR = s.HasIDR
	k.sessionLastIDR = sessionIDR
	k.stats = LedgerStats{}
	return nil
}

// Stats 返回累计计数。
func (k *KeyframeAck) Stats() LedgerStats {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.stats
}

// SetLimits 重设在飞票据上限与去重窗口。
func (k *KeyframeAck) SetLimits(maxInflight, dedupWindow int) error {
	if maxInflight <= 0 || dedupWindow <= 0 {
		return ErrInvalidConfig
	}

	k.mu.Lock()
	defer k.mu.Unlock()

	if maxInflight < k.inflight {
		return ErrSessionLimit
	}
	k.cfg.MaxInflight = maxInflight
	k.cfg.DedupWindow = dedupWindow
	return nil
}

func (k *KeyframeAck) allocateIDLocked() uint64 {
	if k.nextID == 0 {
		k.nextID = 1
	}
	for {
		id := k.nextID
		k.nextID++
		if id == 0 {
			continue
		}
		if _, exists := k.tickets[id]; exists {
			continue
		}
		if k.acked[id] {
			continue
		}
		return id
	}
}

func (k *KeyframeAck) enqueueLocked(t Ticket) {
	if k.queued[t.ID] {
		return
	}
	k.queued[t.ID] = true
	q := append(k.resend[t.Session], t.ID)
	sort.Slice(q, func(i, j int) bool { return q[i] < q[j] })
	k.resend[t.Session] = q
}

func (k *KeyframeAck) dequeueLocked(id uint64, session string) {
	if !k.queued[id] {
		return
	}
	delete(k.queued, id)

	q := k.resend[session]
	for i, queuedID := range q {
		if queuedID != id {
			continue
		}
		q = append(q[:i], q[i+1:]...)
		break
	}
	if len(q) == 0 {
		delete(k.resend, session)
		return
	}
	k.resend[session] = q
}

// seqGE 使用 32 位序列号算术比较先后，能正确处理 uint32 回绕。
func seqGE(a, b uint32) bool {
	return int32(a-b) >= 0
}

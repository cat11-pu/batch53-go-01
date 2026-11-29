package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	ErrInvalidInput    = errors.New("invalid input")
	ErrTicketExists    = errors.New("ticket already queued")
	ErrTicketNotFound  = errors.New("ticket not found")
	ErrAlreadyMatched  = errors.New("ticket already matched")
	ErrTicketTimedOut  = errors.New("ticket timed out")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
)

// TicketID 是排队票据编号。
type TicketID string

// Ticket 是一张待撮合的票据。
type Ticket struct {
	ID         TicketID
	MMR        int
	Region     string
	Latency    int
	EnqueuedAt int64
}

// Ring 描述某一圈层的放宽幅度。
type Ring struct {
	Level       int
	MMRWindow   int
	RegionScope string
	LatencyCap  int
}

// RingConfig 给出三档放宽步长与每轮候选上限。
type RingConfig struct {
	MMRSteps      []int
	LatencySteps  []int
	StepInterval  int64
	MaxLevel      int
	MaxCandidates int
}

// TicketStatus 是票据在本对象中的状态。
type TicketStatus string

const (
	StatusPending  TicketStatus = "pending"
	StatusMatched  TicketStatus = "matched"
	StatusTimedOut TicketStatus = "timedout"
)

// RingState 是扩圈器的完整状态快照。
type RingState struct {
	Tickets  []Ticket
	Levels   map[TicketID]int
	Matched  []TicketID
	TimedOut []TicketID
	Queue    []TicketID
}

// PoolRing 负责等待驱动的扩圈、候选挑选与撮合落定。
type PoolRing struct {
	cfg      RingConfig
	mu       sync.Mutex
	tickets  map[TicketID]Ticket
	levels   map[TicketID]int
	matched  map[TicketID]bool
	timedOut map[TicketID]bool
	queue    []TicketID
}

// NewRingWidener 用给定配置构造扩圈器。
func NewRingWidener(cfg RingConfig) *PoolRing {
	return &PoolRing{
		cfg:      cfg,
		tickets:  make(map[TicketID]Ticket),
		levels:   make(map[TicketID]int),
		matched:  make(map[TicketID]bool),
		timedOut: make(map[TicketID]bool),
	}
}

const wildcardScope = "*"

func clampIndex(level, length int) int {
	if length <= 0 {
		return -1
	}
	if level < 0 {
		return 0
	}
	if level >= length {
		return length - 1
	}
	return level
}

func stepAt(steps []int, level int) int {
	idx := clampIndex(level, len(steps))
	if idx < 0 {
		return 0
	}
	return steps[idx]
}

// ringFor 构造指定层号的圈层；第 0 层区域范围是票据自身区域，往上为通配。
func (w *PoolRing) ringFor(level int, region string) Ring {
	scope := wildcardScope
	if level <= 0 {
		scope = region
	}
	return Ring{
		Level:       level,
		MMRWindow:   stepAt(w.cfg.MMRSteps, level),
		RegionScope: scope,
		LatencyCap:  stepAt(w.cfg.LatencySteps, level),
	}
}

// targetLevel 按等待时长计算目标层，封顶 MaxLevel。
func (w *PoolRing) targetLevel(t Ticket, now int64) int {
	if w.cfg.StepInterval <= 0 {
		return w.cfg.MaxLevel
	}
	elapsed := now - t.EnqueuedAt
	if elapsed < 0 {
		elapsed = 0
	}
	level := int(elapsed / w.cfg.StepInterval)
	if level > w.cfg.MaxLevel {
		level = w.cfg.MaxLevel
	}
	return level
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// Offer 把票据放入池子，返回第 0 层圈层。
func (w *PoolRing) Offer(t Ticket, now int64) (Ring, error) {
	if t.ID == "" || t.Region == "" {
		return Ring{}, ErrInvalidInput
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.tickets[t.ID]; ok {
		return Ring{}, ErrTicketExists
	}
	t.EnqueuedAt = now
	w.tickets[t.ID] = t
	w.levels[t.ID] = 0
	w.queue = append(w.queue, t.ID)
	return w.ringFor(0, t.Region), nil
}

// Escalate 按等待时长推进圈层，返回当前圈层与是否发生变化。
func (w *PoolRing) Escalate(tid TicketID, now int64) (Ring, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	t, ok := w.tickets[tid]
	if !ok {
		return Ring{}, false
	}
	current := w.levels[tid]
	if w.matched[tid] || w.timedOut[tid] {
		return w.ringFor(current, t.Region), false
	}
	target := w.targetLevel(t, now)
	if target > current {
		w.levels[tid] = target
		return w.ringFor(target, t.Region), true
	}
	return w.ringFor(current, t.Region), false
}

// Candidate 从池子里挑出当前票据的候选。
func (w *PoolRing) Candidate(tid TicketID, pool []Ticket) []Ticket {
	w.mu.Lock()
	defer w.mu.Unlock()
	self, ok := w.tickets[tid]
	if !ok || w.matched[tid] || w.timedOut[tid] {
		return nil
	}
	selfLevel := w.levels[tid]
	var picked []Ticket
	for _, other := range pool {
		if other.ID == tid {
			continue
		}
		if w.matched[other.ID] || w.timedOut[other.ID] {
			continue
		}
		level := selfLevel
		if _, known := w.tickets[other.ID]; known && w.levels[other.ID] > level {
			level = w.levels[other.ID]
		}
		if w.Accepts(self, other, w.ringFor(level, self.Region)) {
			picked = append(picked, other)
		}
	}
	sort.Slice(picked, func(i, j int) bool {
		di := absInt(picked[i].MMR - self.MMR)
		dj := absInt(picked[j].MMR - self.MMR)
		if di != dj {
			return di < dj
		}
		return picked[i].ID < picked[j].ID
	})
	if w.cfg.MaxCandidates >= 0 && len(picked) > w.cfg.MaxCandidates {
		picked = picked[:w.cfg.MaxCandidates]
	}
	return picked
}

// Accepts 判断两张票据是否落在同一圈层内。
func (w *PoolRing) Accepts(a, b Ticket, ring Ring) bool {
	if absInt(a.MMR-b.MMR) > ring.MMRWindow {
		return false
	}
	if ring.RegionScope != wildcardScope && a.Region != b.Region {
		return false
	}
	if absInt(a.Latency-b.Latency) > ring.LatencyCap {
		return false
	}
	return true
}

// MarkMatched 把一整组票据置为已撮合。
func (w *PoolRing) MarkMatched(tids []TicketID) error {
	if len(tids) == 0 {
		return ErrInvalidInput
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, tid := range tids {
		if _, ok := w.tickets[tid]; !ok {
			return ErrTicketNotFound
		}
		if w.matched[tid] {
			return ErrAlreadyMatched
		}
		if w.timedOut[tid] {
			return ErrTicketTimedOut
		}
	}
	for _, tid := range tids {
		w.matched[tid] = true
	}
	return nil
}

// Reset 把票据移出池子并清除撮合状态。
func (w *PoolRing) Reset(tid TicketID) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.tickets[tid]; !ok {
		return ErrTicketNotFound
	}
	if w.matched[tid] {
		return ErrAlreadyMatched
	}
	delete(w.tickets, tid)
	delete(w.levels, tid)
	delete(w.matched, tid)
	delete(w.timedOut, tid)
	for i, id := range w.queue {
		if id == tid {
			w.queue = append(w.queue[:i], w.queue[i+1:]...)
			break
		}
	}
	return nil
}

// RingOf 返回票据当前圈层。
func (w *PoolRing) RingOf(tid TicketID) (Ring, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	t, ok := w.tickets[tid]
	if !ok {
		return Ring{}, false
	}
	return w.ringFor(w.levels[tid], t.Region), true
}

// Waiting 返回票据已经等待的时长。
func (w *PoolRing) Waiting(tid TicketID, now int64) int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	t, ok := w.tickets[tid]
	if !ok {
		return 0
	}
	wait := now - t.EnqueuedAt
	if wait < 0 {
		return 0
	}
	return wait
}

// Status 返回票据当前状态。
func (w *PoolRing) Status(tid TicketID) (TicketStatus, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.tickets[tid]; !ok {
		return "", false
	}
	switch {
	case w.matched[tid]:
		return StatusMatched, true
	case w.timedOut[tid]:
		return StatusTimedOut, true
	default:
		return StatusPending, true
	}
}

// Expire 把放宽到上限层仍无人撮合的票据标记为超时。
func (w *PoolRing) Expire(now int64) []TicketID {
	w.mu.Lock()
	defer w.mu.Unlock()
	var expired []TicketID
	for _, tid := range w.queue {
		if w.matched[tid] || w.timedOut[tid] {
			continue
		}
		t := w.tickets[tid]
		if w.targetLevel(t, now) >= w.cfg.MaxLevel {
			w.timedOut[tid] = true
			w.levels[tid] = w.cfg.MaxLevel
			expired = append(expired, tid)
		}
	}
	sort.Slice(expired, func(i, j int) bool { return expired[i] < expired[j] })
	return expired
}

// Snapshot 导出当前状态快照。
func (w *PoolRing) Snapshot() RingState {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := RingState{
		Levels: make(map[TicketID]int, len(w.levels)),
		Queue:  append([]TicketID(nil), w.queue...),
	}
	for _, tid := range w.queue {
		s.Tickets = append(s.Tickets, w.tickets[tid])
		if w.matched[tid] {
			s.Matched = append(s.Matched, tid)
		}
		if w.timedOut[tid] {
			s.TimedOut = append(s.TimedOut, tid)
		}
	}
	for tid, level := range w.levels {
		s.Levels[tid] = level
	}
	return s
}

// Restore 用快照整体替换当前状态。
func (w *PoolRing) Restore(s RingState) error {
	for _, t := range s.Tickets {
		if t.ID == "" || t.Region == "" {
			return ErrInvalidSnapshot
		}
	}
	for _, level := range s.Levels {
		if level < 0 {
			return ErrInvalidSnapshot
		}
	}
	tickets := make(map[TicketID]Ticket, len(s.Tickets))
	levels := make(map[TicketID]int, len(s.Tickets))
	for _, t := range s.Tickets {
		tickets[t.ID] = t
		levels[t.ID] = 0
	}
	for tid, level := range s.Levels {
		if _, ok := tickets[tid]; ok {
			levels[tid] = level
		}
	}
	matched := make(map[TicketID]bool, len(s.Matched))
	for _, tid := range s.Matched {
		matched[tid] = true
	}
	timedOut := make(map[TicketID]bool, len(s.TimedOut))
	for _, tid := range s.TimedOut {
		timedOut[tid] = true
	}
	queue := make([]TicketID, 0, len(tickets))
	seen := make(map[TicketID]bool, len(tickets))
	for _, tid := range s.Queue {
		if _, ok := tickets[tid]; ok && !seen[tid] {
			seen[tid] = true
			queue = append(queue, tid)
		}
	}
	for _, t := range s.Tickets {
		if !seen[t.ID] {
			seen[t.ID] = true
			queue = append(queue, t.ID)
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tickets = tickets
	w.levels = levels
	w.matched = matched
	w.timedOut = timedOut
	w.queue = queue
	return nil
}

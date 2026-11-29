package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	ErrInvalidApp           = errors.New("invalid application")
	ErrQueueFull            = errors.New("application queue full")
	ErrDuplicateApplication = errors.New("application already pending")
	ErrNoSlot               = errors.New("no member slot available")
	ErrStaleApp             = errors.New("application no longer pending")
	ErrAppExpired           = errors.New("application expired")
	ErrForbidden            = errors.New("not application owner")
	ErrAppUnknown           = errors.New("application unknown")
)

// UnixMilli 是毫秒级时间戳。
type UnixMilli int64

// GuildID 是公会编号。
type GuildID int64

// PlayerID 是玩家编号。
type PlayerID int64

// AppID 是入会申请编号，从 1 起递增。
type AppID uint64

// AppState 是申请状态。
type AppState int

const (
	StatePending AppState = iota + 1
	StateApproved
	StateRejected
	StateExpired
	StateWithdrawn
)

// Application 是一条入会申请。
type Application struct {
	ID      AppID
	Guild   GuildID
	Player  PlayerID
	At      UnixMilli
	State   AppState
	Officer PlayerID
	Reason  string
}

// MemberSlot 是审批通过后占用的成员位。
type MemberSlot struct {
	Guild  GuildID
	Player PlayerID
	App    AppID
	Index  int
}

// QueueConfig 是每公会队列容量、申请存活时长与成员位数。
type QueueConfig struct {
	Capacity int
	TTL      UnixMilli
	Slots    int
}

// GuildApplication 维护跨公会的待审唯一性、FIFO 队列与成员位。
type GuildApplication struct {
	cfg QueueConfig

	mu              sync.Mutex
	nextID          AppID
	apps            map[AppID]*Application
	order           []AppID
	pendingByPlayer map[PlayerID]AppID
	pendingByGuild  map[GuildID]int
	slotsUsed       map[GuildID]int
	dissolved       map[GuildID]bool
}

// ApplicationQueue 是对外暴露的申请队列类型别名。
type ApplicationQueue = GuildApplication

// NewApplicationQueue 建立入会申请队列。
func NewApplicationQueue(cfg QueueConfig) *ApplicationQueue {
	return &ApplicationQueue{
		cfg:             cfg,
		nextID:          1,
		apps:            make(map[AppID]*Application),
		pendingByPlayer: make(map[PlayerID]AppID),
		pendingByGuild:  make(map[GuildID]int),
		slotsUsed:       make(map[GuildID]int),
		dissolved:       make(map[GuildID]bool),
	}
}

// Apply 新建一条待审申请。
func (q *GuildApplication) Apply(guild GuildID, player PlayerID, now UnixMilli) (AppID, error) {
	if guild <= 0 || player <= 0 {
		return 0, ErrInvalidApp
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if id, ok := q.pendingByPlayer[player]; ok {
		return id, ErrDuplicateApplication
	}
	if q.pendingByGuild[guild] >= q.cfg.Capacity {
		return 0, ErrQueueFull
	}
	id := q.nextID
	q.nextID++
	q.apps[id] = &Application{
		ID:     id,
		Guild:  guild,
		Player: player,
		At:     now,
		State:  StatePending,
	}
	q.order = append(q.order, id)
	q.pendingByPlayer[player] = id
	q.pendingByGuild[guild]++
	return id, nil
}

// Withdraw 由申请人撤回自己的申请。
func (q *GuildApplication) Withdraw(app AppID, player PlayerID) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	a, ok := q.apps[app]
	if !ok {
		return ErrAppUnknown
	}
	if a.Player != player {
		return ErrForbidden
	}
	if a.State != StatePending {
		return ErrStaleApp
	}
	q.settleLocked(a, StateWithdrawn)
	return nil
}

// Approve 审批通过并占用一个成员位。
func (q *GuildApplication) Approve(app AppID, officer PlayerID) (MemberSlot, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	a, ok := q.apps[app]
	if !ok {
		return MemberSlot{}, ErrAppUnknown
	}
	if a.State == StateExpired {
		return MemberSlot{}, ErrAppExpired
	}
	if a.State != StatePending {
		return MemberSlot{}, ErrStaleApp
	}
	if q.dissolved[a.Guild] {
		return MemberSlot{}, ErrStaleApp
	}
	if q.slotsUsed[a.Guild] >= q.cfg.Slots {
		return MemberSlot{}, ErrNoSlot
	}
	idx := q.slotsUsed[a.Guild]
	q.slotsUsed[a.Guild]++
	a.Officer = officer
	q.settleLocked(a, StateApproved)
	return MemberSlot{
		Guild:  a.Guild,
		Player: a.Player,
		App:    a.ID,
		Index:  idx,
	}, nil
}

// Reject 拒绝一条申请并记录原因。
func (q *GuildApplication) Reject(app AppID, reason string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	a, ok := q.apps[app]
	if !ok {
		return ErrAppUnknown
	}
	if a.State != StatePending {
		return ErrStaleApp
	}
	a.Reason = reason
	q.settleLocked(a, StateRejected)
	return nil
}

// Expire 把超时未审的申请置为过期并返回条数。
func (q *GuildApplication) Expire(now UnixMilli) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := 0
	for _, id := range q.order {
		a := q.apps[id]
		if a.State != StatePending {
			continue
		}
		if now >= a.At+q.cfg.TTL {
			q.settleLocked(a, StateExpired)
			n++
		}
	}
	return n
}

// List 按申请顺序返回某公会的全部申请。
func (q *GuildApplication) List(guild GuildID) []Application {
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []Application
	for _, id := range q.order {
		a := q.apps[id]
		if a.Guild == guild {
			out = append(out, *a)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].At != out[j].At {
			return out[i].At < out[j].At
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// State 返回申请状态。
func (q *GuildApplication) State(app AppID) (AppState, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	a, ok := q.apps[app]
	if !ok {
		return 0, false
	}
	return a.State, true
}

// Pending 返回玩家当前唯一的待审申请。
func (q *GuildApplication) Pending(player PlayerID) (AppID, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	id, ok := q.pendingByPlayer[player]
	return id, ok
}

// SlotsLeft 返回公会剩余成员位。
func (q *GuildApplication) SlotsLeft(guild GuildID) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	left := q.cfg.Slots - q.slotsUsed[guild]
	if left < 0 {
		return 0
	}
	return left
}

// Reason 返回拒绝原因。
func (q *GuildApplication) Reason(app AppID) (string, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	a, ok := q.apps[app]
	if !ok || a.State != StateRejected {
		return "", false
	}
	return a.Reason, true
}

// PendingCount 返回公会待审申请数。
func (q *GuildApplication) PendingCount(guild GuildID) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.pendingByGuild[guild]
}

// Dissolve 解散公会并作废其队列内申请。
func (q *GuildApplication) Dissolve(guild GuildID) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.dissolved[guild] = true
	n := 0
	for _, id := range q.order {
		a := q.apps[id]
		if a.Guild == guild && a.State == StatePending {
			q.settleLocked(a, StateWithdrawn)
			n++
		}
	}
	return n
}

// settleLocked 把待审申请迁移到终态，并释放玩家互斥与公会待审计数。
// 调用方必须持有 q.mu，且 a 必须处于待审状态。
func (q *GuildApplication) settleLocked(a *Application, state AppState) {
	a.State = state
	if id, ok := q.pendingByPlayer[a.Player]; ok && id == a.ID {
		delete(q.pendingByPlayer, a.Player)
	}
	if q.pendingByGuild[a.Guild] > 0 {
		q.pendingByGuild[a.Guild]--
	}
}

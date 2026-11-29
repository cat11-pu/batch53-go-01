package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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
}

// ApplicationQueue 是对外暴露的申请队列类型别名。
type ApplicationQueue = GuildApplication

// NewApplicationQueue 建立入会申请队列。
func NewApplicationQueue(cfg QueueConfig) *ApplicationQueue {
	return &ApplicationQueue{cfg: cfg}
}

// Apply 新建一条待审申请。
func (q *GuildApplication) Apply(guild GuildID, player PlayerID, now UnixMilli) (AppID, error) {
	return 0, errNotImplemented
}

// Withdraw 由申请人撤回自己的申请。
func (q *GuildApplication) Withdraw(app AppID, player PlayerID) error {
	return errNotImplemented
}

// Approve 审批通过并占用一个成员位。
func (q *GuildApplication) Approve(app AppID, officer PlayerID) (MemberSlot, error) {
	return MemberSlot{}, errNotImplemented
}

// Reject 拒绝一条申请并记录原因。
func (q *GuildApplication) Reject(app AppID, reason string) error {
	return errNotImplemented
}

// Expire 把超时未审的申请置为过期并返回条数。
func (q *GuildApplication) Expire(now UnixMilli) int {
	return 0
}

// List 按申请顺序返回某公会的全部申请。
func (q *GuildApplication) List(guild GuildID) []Application {
	return nil
}

// State 返回申请状态。
func (q *GuildApplication) State(app AppID) (AppState, bool) {
	return 0, false
}

// Pending 返回玩家当前唯一的待审申请。
func (q *GuildApplication) Pending(player PlayerID) (AppID, bool) {
	return 0, false
}

// SlotsLeft 返回公会剩余成员位。
func (q *GuildApplication) SlotsLeft(guild GuildID) int {
	return 0
}

// Reason 返回拒绝原因。
func (q *GuildApplication) Reason(app AppID) (string, bool) {
	return "", false
}

// PendingCount 返回公会待审申请数。
func (q *GuildApplication) PendingCount(guild GuildID) int {
	return 0
}

// Dissolve 解散公会并作废其队列内申请。
func (q *GuildApplication) Dissolve(guild GuildID) int {
	return 0
}

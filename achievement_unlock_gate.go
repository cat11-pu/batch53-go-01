package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrUnknownAchievement = errors.New("unknown achievement")
	ErrNotEligible        = errors.New("achievement not yet eligible")
	ErrNotUnlocked        = errors.New("achievement not unlocked")
)

// MaxUnlocksPerRound 是单轮求值允许解锁的成就数上限。
const MaxUnlocksPerRound = 2

// PlayerID 标识一名玩家。
type PlayerID string

// AchievementID 标识一个成就。
type AchievementID string

// EventID 标识一次进度事件。
type EventID string

// UnixMilli 是毫秒时间戳。
type UnixMilli int64

// AchievementDef 是一个成就定义。
type AchievementDef struct {
	ID        AchievementID
	Metric    string
	Threshold int64
	Parent    AchievementID
	Hidden    bool
	Points    int64
}

// ProgressEvent 是一次进度事件。
type ProgressEvent struct {
	ID     EventID
	Player PlayerID
	Metric string
	Delta  int64
	At     UnixMilli
}

// UnlockCandidate 是一个待发放的解锁结果。
type UnlockCandidate struct {
	Player PlayerID
	Ach    AchievementID
	At     UnixMilli
}

// Progress 是一个成就的进度视图。
type Progress struct {
	Player    PlayerID
	Ach       AchievementID
	Current   int64
	Threshold int64
	Unlocked  bool
}

// UnlockResult 是一次解锁调用的结果。
type UnlockResult struct {
	Player        PlayerID
	Ach           AchievementID
	NewlyUnlocked bool
	At            UnixMilli
}

// AchievementUnlock 是一条已登记的解锁记录。
type AchievementUnlock struct {
	Player PlayerID
	Ach    AchievementID
	At     UnixMilli
	Points int64
}

// Reward 是一次领奖结果。
type Reward struct {
	Player  PlayerID
	Ach     AchievementID
	Points  int64
	Granted bool
}

// UnlockState 是状态查询里的一条成就记录。
type UnlockState struct {
	Ach      AchievementID
	Progress int64
	Unlocked bool
	Claimed  bool
	At       UnixMilli
}

// UnlockGate 是成就条件求值与发放的入口。
type UnlockGate struct {
	defs []AchievementDef
}

// NewUnlockGate 用一组成就定义建立求值入口。
func NewUnlockGate(defs []AchievementDef) *UnlockGate {
	return &UnlockGate{defs: defs}
}

// Observe 累计一次进度事件并返回本轮新解锁的候选。
func (g *UnlockGate) Observe(ev ProgressEvent) []UnlockCandidate {
	return nil
}

// Unlock 对玩家执行一次解锁。
func (g *UnlockGate) Unlock(player PlayerID, ach AchievementID, now UnixMilli) (UnlockResult, error) {
	return UnlockResult{}, errNotImplemented
}

// Progress 返回某玩家在某成就上的进度。
func (g *UnlockGate) Progress(player PlayerID, ach AchievementID) Progress {
	return Progress{}
}

// Claim 领取已解锁成就的奖励。
func (g *UnlockGate) Claim(player PlayerID, ach AchievementID) (Reward, error) {
	return Reward{}, errNotImplemented
}

// Revoke 撤销一次解锁及其领取状态。
func (g *UnlockGate) Revoke(player PlayerID, ach AchievementID, reason string) error {
	return errNotImplemented
}

// State 返回某玩家的成就状态。
func (g *UnlockGate) State(player PlayerID) []UnlockState {
	return nil
}

// Drain 取回排队中的解锁候选并继续解锁。
func (g *UnlockGate) Drain() []UnlockCandidate {
	return nil
}

// Pending 返回排队等待解锁的候选数。
func (g *UnlockGate) Pending() int {
	return 0
}

// Snapshot 导出全部进度与解锁记录。
func (g *UnlockGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore 从导出内容恢复进度与解锁记录。
func (g *UnlockGate) Restore(data []byte) error {
	return errNotImplemented
}

// Defs 返回成就定义。
func (g *UnlockGate) Defs() []AchievementDef {
	return g.defs
}

// UnlockRecord 返回某玩家某成就的解锁记录。
func (g *UnlockGate) UnlockRecord(player PlayerID, ach AchievementID) (AchievementUnlock, bool) {
	return AchievementUnlock{}, false
}

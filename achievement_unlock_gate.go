package task

import (
	"encoding/json"
	"errors"
	"sync"
)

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
	defs    []AchievementDef
	defByID map[AchievementID]AchievementDef

	mu       sync.Mutex
	progress map[PlayerID]map[AchievementID]int64
	seen     map[PlayerID]map[EventID]struct{}
	unlocks  map[PlayerID]map[AchievementID]AchievementUnlock
	claims   map[PlayerID]map[AchievementID]struct{}
	queue    []UnlockCandidate
	queued   map[PlayerID]map[AchievementID]struct{}
}

// NewUnlockGate 用一组成就定义建立求值入口。
func NewUnlockGate(defs []AchievementDef) *UnlockGate {
	g := &UnlockGate{
		defs:    append([]AchievementDef(nil), defs...),
		defByID: make(map[AchievementID]AchievementDef, len(defs)),

		progress: make(map[PlayerID]map[AchievementID]int64),
		seen:     make(map[PlayerID]map[EventID]struct{}),
		unlocks:  make(map[PlayerID]map[AchievementID]AchievementUnlock),
		claims:   make(map[PlayerID]map[AchievementID]struct{}),
		queued:   make(map[PlayerID]map[AchievementID]struct{}),
	}
	for _, def := range defs {
		g.defByID[def.ID] = def
	}
	return g
}

// Observe 累计一次进度事件并返回本轮新解锁的候选。
func (g *UnlockGate) Observe(ev ProgressEvent) []UnlockCandidate {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.seen[ev.Player][ev.ID]; ok {
		return nil
	}
	if g.seen[ev.Player] == nil {
		g.seen[ev.Player] = make(map[EventID]struct{})
	}
	g.seen[ev.Player][ev.ID] = struct{}{}

	for _, def := range g.defs {
		if def.Metric != ev.Metric {
			continue
		}
		if g.progress[ev.Player] == nil {
			g.progress[ev.Player] = make(map[AchievementID]int64)
		}
		g.progress[ev.Player][def.ID] += ev.Delta
	}

	return g.processRoundLocked(ev.Player, ev.At, MaxUnlocksPerRound)
}

// processRoundLocked 按定义顺序扫描达成条件的成就：父先子后，
// 预算内的立即解锁，超出的排队等待 Drain。
func (g *UnlockGate) processRoundLocked(player PlayerID, at UnixMilli, budget int) []UnlockCandidate {
	var out []UnlockCandidate
	for {
		def, ok := g.firstEligibleLocked(player)
		if !ok {
			return out
		}
		cand := UnlockCandidate{Player: player, Ach: def.ID, At: at}
		if len(out) < budget {
			g.doUnlockLocked(player, def, at)
			out = append(out, cand)
		} else {
			g.queue = append(g.queue, cand)
			if g.queued[player] == nil {
				g.queued[player] = make(map[AchievementID]struct{})
			}
			g.queued[player][def.ID] = struct{}{}
		}
	}
}

// firstEligibleLocked 返回定义序上第一个已达成、父成就已解锁、
// 既未解锁也未排队的成就。
func (g *UnlockGate) firstEligibleLocked(player PlayerID) (AchievementDef, bool) {
	for _, def := range g.defs {
		if _, ok := g.unlocks[player][def.ID]; ok {
			continue
		}
		if _, ok := g.queued[player][def.ID]; ok {
			continue
		}
		if !g.eligibleLocked(player, def) {
			continue
		}
		return def, true
	}
	return AchievementDef{}, false
}

// eligibleLocked 判断成就是否达成且父成就已解锁。
func (g *UnlockGate) eligibleLocked(player PlayerID, def AchievementDef) bool {
	if g.progress[player][def.ID] < def.Threshold {
		return false
	}
	if def.Parent != "" {
		if _, ok := g.unlocks[player][def.Parent]; !ok {
			return false
		}
	}
	return true
}

func (g *UnlockGate) doUnlockLocked(player PlayerID, def AchievementDef, at UnixMilli) {
	if g.unlocks[player] == nil {
		g.unlocks[player] = make(map[AchievementID]AchievementUnlock)
	}
	g.unlocks[player][def.ID] = AchievementUnlock{
		Player: player,
		Ach:    def.ID,
		At:     at,
		Points: def.Points,
	}
}

// Unlock 对玩家执行一次解锁。
func (g *UnlockGate) Unlock(player PlayerID, ach AchievementID, now UnixMilli) (UnlockResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	def, ok := g.defByID[ach]
	if !ok {
		return UnlockResult{}, ErrUnknownAchievement
	}
	if rec, ok := g.unlocks[player][ach]; ok {
		return UnlockResult{Player: player, Ach: ach, NewlyUnlocked: false, At: rec.At}, nil
	}
	if !g.eligibleLocked(player, def) {
		return UnlockResult{}, ErrNotEligible
	}
	g.doUnlockLocked(player, def, now)
	return UnlockResult{Player: player, Ach: ach, NewlyUnlocked: true, At: now}, nil
}

// Progress 返回某玩家在某成就上的进度。
func (g *UnlockGate) Progress(player PlayerID, ach AchievementID) Progress {
	g.mu.Lock()
	defer g.mu.Unlock()

	def, ok := g.defByID[ach]
	if !ok {
		return Progress{}
	}
	_, unlocked := g.unlocks[player][ach]
	return Progress{
		Player:    player,
		Ach:       ach,
		Current:   g.progress[player][ach],
		Threshold: def.Threshold,
		Unlocked:  unlocked,
	}
}

// Claim 领取已解锁成就的奖励。
func (g *UnlockGate) Claim(player PlayerID, ach AchievementID) (Reward, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	def, ok := g.defByID[ach]
	if !ok {
		return Reward{}, ErrUnknownAchievement
	}
	if _, ok := g.unlocks[player][ach]; !ok {
		return Reward{}, ErrNotUnlocked
	}
	reward := Reward{Player: player, Ach: ach, Points: def.Points}
	if _, ok := g.claims[player][ach]; ok {
		return reward, nil
	}
	if g.claims[player] == nil {
		g.claims[player] = make(map[AchievementID]struct{})
	}
	g.claims[player][ach] = struct{}{}
	reward.Granted = true
	return reward, nil
}

// Revoke 撤销一次解锁及其领取状态。进度与事件去重记录保留，
// 成就重新变为待解锁：下一次 Observe 求值或显式 Unlock 会再次解锁，
// 之后 Claim 可重新领取一次奖励，整体行为幂等。
func (g *UnlockGate) Revoke(player PlayerID, ach AchievementID, reason string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.defByID[ach]; !ok {
		return ErrUnknownAchievement
	}
	delete(g.unlocks[player], ach)
	delete(g.claims[player], ach)
	return nil
}

// State 返回某玩家的成就状态。只包含已解锁的成就（隐藏成就解锁后
// 才会出现），按定义顺序排列。
func (g *UnlockGate) State(player PlayerID) []UnlockState {
	g.mu.Lock()
	defer g.mu.Unlock()

	var out []UnlockState
	for _, def := range g.defs {
		rec, ok := g.unlocks[player][def.ID]
		if !ok {
			continue
		}
		_, claimed := g.claims[player][def.ID]
		out = append(out, UnlockState{
			Ach:      def.ID,
			Progress: g.progress[player][def.ID],
			Unlocked: true,
			Claimed:  claimed,
			At:       rec.At,
		})
	}
	return out
}

// Drain 取回排队中的解锁候选并继续解锁。
func (g *UnlockGate) Drain() []UnlockCandidate {
	g.mu.Lock()
	defer g.mu.Unlock()

	var out []UnlockCandidate
	remaining := g.queue[:0]
	for _, cand := range g.queue {
		if _, ok := g.unlocks[cand.Player][cand.Ach]; ok {
			delete(g.queued[cand.Player], cand.Ach)
			continue
		}
		def, ok := g.defByID[cand.Ach]
		if ok && len(out) < MaxUnlocksPerRound && g.eligibleLocked(cand.Player, def) {
			g.doUnlockLocked(cand.Player, def, cand.At)
			delete(g.queued[cand.Player], cand.Ach)
			out = append(out, cand)
			continue
		}
		remaining = append(remaining, cand)
	}
	g.queue = remaining
	return out
}

// Pending 返回排队等待解锁的候选数。
func (g *UnlockGate) Pending() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.queue)
}

type snapshotClaim struct {
	Player PlayerID
	Ach    AchievementID
}

type snapshotV1 struct {
	Progress map[PlayerID]map[AchievementID]int64 `json:"progress"`
	Events   map[PlayerID][]EventID               `json:"events"`
	Unlocks  []AchievementUnlock                  `json:"unlocks"`
	Claims   []snapshotClaim                      `json:"claims"`
	Queue    []UnlockCandidate                    `json:"queue"`
}

// Snapshot 导出全部进度与解锁记录。
func (g *UnlockGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := snapshotV1{
		Progress: make(map[PlayerID]map[AchievementID]int64, len(g.progress)),
		Events:   make(map[PlayerID][]EventID, len(g.seen)),
		Queue:    append([]UnlockCandidate(nil), g.queue...),
	}
	for player, progress := range g.progress {
		row := make(map[AchievementID]int64, len(progress))
		for ach, current := range progress {
			row[ach] = current
		}
		snap.Progress[player] = row
	}
	for player, events := range g.seen {
		ids := make([]EventID, 0, len(events))
		for id := range events {
			ids = append(ids, id)
		}
		snap.Events[player] = ids
	}
	for _, unlocks := range g.unlocks {
		for _, rec := range unlocks {
			snap.Unlocks = append(snap.Unlocks, rec)
		}
	}
	for player, claims := range g.claims {
		for ach := range claims {
			snap.Claims = append(snap.Claims, snapshotClaim{Player: player, Ach: ach})
		}
	}
	return json.Marshal(snap)
}

// Restore 从导出内容恢复进度与解锁记录。
func (g *UnlockGate) Restore(data []byte) error {
	var snap snapshotV1
	if err := json.Unmarshal(data, &snap); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.progress = make(map[PlayerID]map[AchievementID]int64, len(snap.Progress))
	for player, progress := range snap.Progress {
		row := make(map[AchievementID]int64, len(progress))
		for ach, current := range progress {
			row[ach] = current
		}
		g.progress[player] = row
	}
	g.seen = make(map[PlayerID]map[EventID]struct{}, len(snap.Events))
	for player, ids := range snap.Events {
		if g.seen[player] == nil {
			g.seen[player] = make(map[EventID]struct{}, len(ids))
		}
		for _, id := range ids {
			g.seen[player][id] = struct{}{}
		}
	}
	g.unlocks = make(map[PlayerID]map[AchievementID]AchievementUnlock)
	for _, rec := range snap.Unlocks {
		if g.unlocks[rec.Player] == nil {
			g.unlocks[rec.Player] = make(map[AchievementID]AchievementUnlock)
		}
		g.unlocks[rec.Player][rec.Ach] = rec
	}
	g.claims = make(map[PlayerID]map[AchievementID]struct{})
	for _, claim := range snap.Claims {
		if g.claims[claim.Player] == nil {
			g.claims[claim.Player] = make(map[AchievementID]struct{})
		}
		g.claims[claim.Player][claim.Ach] = struct{}{}
	}
	g.queue = append([]UnlockCandidate(nil), snap.Queue...)
	g.queued = make(map[PlayerID]map[AchievementID]struct{})
	for _, cand := range g.queue {
		if g.queued[cand.Player] == nil {
			g.queued[cand.Player] = make(map[AchievementID]struct{})
		}
		g.queued[cand.Player][cand.Ach] = struct{}{}
	}
	return nil
}

// Defs 返回成就定义。
func (g *UnlockGate) Defs() []AchievementDef {
	return g.defs
}

// UnlockRecord 返回某玩家某成就的解锁记录。
func (g *UnlockGate) UnlockRecord(player PlayerID, ach AchievementID) (AchievementUnlock, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	rec, ok := g.unlocks[player][ach]
	return rec, ok
}

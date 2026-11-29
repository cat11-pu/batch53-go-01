package task

import (
	"errors"
	"fmt"
	"sort"
	"sync"
)

var (
	ErrInvalidConfig = errors.New("invalid config")
	ErrInvalidMatch  = errors.New("invalid match")
	ErrUnknownPlayer = errors.New("unknown player")
	ErrSeasonSettled = errors.New("season already settled")
	ErrSeasonOpen    = errors.New("season not settled")
	ErrTierBoundary  = errors.New("tier boundary")
)

// PlayerID 是玩家编号。
type PlayerID string

// SeasonID 是赛季编号。
type SeasonID string

// MatchID 是对局编号。
type MatchID string

// SeasonRating 是玩家在赛季内的积分值。
type SeasonRating int

// Rating 是 SeasonRating 的别名。
type Rating = SeasonRating

// Tier 是段位序号，0 为最低段。
type Tier int

// SeasonConfig 是赛季积分规则。
type SeasonConfig struct {
	Season     SeasonID
	WinPoints  int
	LossPoints int
	Protection int
	Tiers      []int
}

// MatchResult 是一局对局的结果。
type MatchResult struct {
	MatchID MatchID
	Player  PlayerID
	Win     bool
	At      int64
}

// RatingDelta 是一局对局引起的积分变化。
type RatingDelta struct {
	MatchID    MatchID
	Player     PlayerID
	Before     SeasonRating
	After      SeasonRating
	TierBefore Tier
	TierAfter  Tier
	Applied    bool
}

// SeasonAward 是一个玩家在赛季结算时得到的记录。
type SeasonAward struct {
	Player   PlayerID
	Season   SeasonID
	Points   SeasonRating
	Tier     Tier
	BestTier Tier
}

// SeasonLedger 负责赛季积分、段位、结算与重置。
type SeasonLedger struct {
	mu sync.Mutex

	cfg          SeasonConfig
	players      map[PlayerID]*playerState
	matches      map[MatchID]RatingDelta
	seasons      map[SeasonID]*seasonState
	activeSeason SeasonID
	seasonSeq    int
}

// playerState 是单个玩家的可变账本状态，所有访问都必须在 ledger 互斥锁内进行。
type playerState struct {
	player     PlayerID
	season     SeasonID
	rating     SeasonRating
	tier       Tier
	best       Tier
	protection int
	matches    int
}

// seasonState 是一个赛季的不可回退快照与结算结果。
type seasonState struct {
	id      SeasonID
	settled bool
	reset   bool
	awards  []SeasonAward
}

func NewSeasonLedger(cfg SeasonConfig) *SeasonLedger {
	ledger := &SeasonLedger{
		cfg:          cfg,
		players:      make(map[PlayerID]*playerState),
		matches:      make(map[MatchID]RatingDelta),
		seasons:      make(map[SeasonID]*seasonState),
		activeSeason: cfg.Season,
	}
	ledger.seasons[cfg.Season] = &seasonState{id: cfg.Season}
	return ledger
}

func (l *SeasonLedger) ApplyMatch(res MatchResult) (RatingDelta, error) {
	if res.MatchID == "" || res.Player == "" {
		return RatingDelta{}, ErrInvalidMatch
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	// 同一对局编号全局只生效一次；重复提交原样回放首次的积分增量。
	if first, ok := l.matches[res.MatchID]; ok {
		first.Applied = false
		return first, nil
	}

	// 结算快照一旦生成，迟到对局只能归属下一个赛季，不得改写已结算数据。
	if season, ok := l.seasons[l.activeSeason]; ok && season.settled {
		l.rolloverSeasonLocked()
	}

	state := l.ensurePlayerLocked(res.Player)
	tierBefore := state.tier
	ratingBefore := state.rating

	coefficient := int(tierBefore) + 1
	var next SeasonRating
	if res.Win {
		next = ratingBefore + SeasonRating(l.cfg.WinPoints*coefficient)
	} else {
		next = ratingBefore - SeasonRating(-l.cfg.LossPoints*coefficient)
	}
	if next < 0 {
		next = 0
	}
	state.rating = next
	state.matches++

	l.applyProtectionLocked(state)
	if state.tier > state.best {
		state.best = state.tier
	}

	delta := RatingDelta{
		MatchID:    res.MatchID,
		Player:     res.Player,
		Before:     ratingBefore,
		After:      state.rating,
		TierBefore: tierBefore,
		TierAfter:  state.tier,
		Applied:    true,
	}
	l.matches[res.MatchID] = delta
	return delta, nil
}

func (l *SeasonLedger) Rating(player PlayerID) SeasonRating {
	l.mu.Lock()
	defer l.mu.Unlock()
	if state := l.players[player]; state != nil {
		return state.rating
	}
	return 0
}

func (l *SeasonLedger) Tier(player PlayerID) Tier {
	l.mu.Lock()
	defer l.mu.Unlock()
	if state := l.players[player]; state != nil {
		return state.tier
	}
	return 0
}

func (l *SeasonLedger) Promote(player PlayerID, now int64) (bool, error) {
	_ = now

	l.mu.Lock()
	defer l.mu.Unlock()

	state := l.ensurePlayerLocked(player)
	if int(state.tier) >= len(l.cfg.Tiers)-1 {
		return false, ErrTierBoundary
	}
	if state.protection != 0 {
		return false, nil
	}
	threshold := l.cfg.Tiers[state.tier+1]
	if int(state.rating) < threshold {
		return false, nil
	}

	// 每次只晋升一级，跨多级必须逐级调用、逐级按系数结算。
	state.tier++
	if state.tier > state.best {
		state.best = state.tier
	}
	return true, nil
}

func (l *SeasonLedger) Settle(season SeasonID) ([]SeasonAward, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	seasonData := l.seasons[season]
	if seasonData == nil {
		seasonData = &seasonState{id: season}
		l.seasons[season] = seasonData
	}
	if seasonData.settled {
		return nil, ErrSeasonSettled
	}

	// 在锁内一次性生成完整快照，读者只能看到结算前或结算后的完整状态。
	awards := make([]SeasonAward, 0)
	for _, state := range l.players {
		if state.season != season {
			continue
		}
		awards = append(awards, SeasonAward{
			Player:   state.player,
			Season:   season,
			Points:   state.rating,
			Tier:     state.tier,
			BestTier: state.best,
		})
	}
	sort.Slice(awards, func(i, j int) bool {
		return awards[i].Player < awards[j].Player
	})

	seasonData.settled = true
	seasonData.awards = awards
	return append([]SeasonAward(nil), awards...), nil
}

func (l *SeasonLedger) Reset(season SeasonID) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	seasonData := l.seasons[season]
	if seasonData == nil || !seasonData.settled {
		return ErrSeasonOpen
	}
	if seasonData.reset {
		return nil
	}

	// 清空当前积分与段位，历史最好段位快照保留。
	for _, state := range l.players {
		if state.season != season {
			continue
		}
		state.rating = 0
		state.tier = 0
		state.protection = 0
		state.matches = 0
	}
	seasonData.reset = true
	return nil
}

func (l *SeasonLedger) Best(player PlayerID) Tier {
	l.mu.Lock()
	defer l.mu.Unlock()
	if state := l.players[player]; state != nil {
		return state.best
	}
	return 0
}

func (l *SeasonLedger) Matches(player PlayerID) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if state := l.players[player]; state != nil {
		return state.matches
	}
	return 0
}

func (l *SeasonLedger) Season(player PlayerID) SeasonID {
	l.mu.Lock()
	defer l.mu.Unlock()
	if state := l.players[player]; state != nil {
		return state.season
	}
	return ""
}

func (l *SeasonLedger) Awards(season SeasonID) []SeasonAward {
	l.mu.Lock()
	defer l.mu.Unlock()
	seasonData := l.seasons[season]
	if seasonData == nil {
		return []SeasonAward{}
	}
	return append([]SeasonAward(nil), seasonData.awards...)
}

func (l *SeasonLedger) Protection(player PlayerID) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if state := l.players[player]; state != nil {
		return state.protection
	}
	return 0
}

// ensurePlayerLocked 在当前活跃赛季下取得玩家状态；已结束赛季的玩家开启下赛季的新账本。
func (l *SeasonLedger) ensurePlayerLocked(player PlayerID) *playerState {
	state := l.players[player]
	if state == nil {
		state = &playerState{
			player: player,
			season: l.activeSeason,
		}
		l.players[player] = state
		return state
	}

	if current := l.seasons[state.season]; current != nil && current.settled {
		if l.activeSeason == state.season {
			l.rolloverSeasonLocked()
		}
		state.season = l.activeSeason
		state.rating = 0
		state.tier = 0
		state.protection = 0
		state.matches = 0
	}
	return state
}

// rolloverSeasonLocked 开启下一个赛季；结算结果作为独立快照保留，不可回退。
func (l *SeasonLedger) rolloverSeasonLocked() {
	l.seasonSeq++
	next := SeasonID(fmt.Sprintf("%s:r%d", l.cfg.Season, l.seasonSeq))
	l.activeSeason = next
	l.seasons[next] = &seasonState{id: next}
}

// applyProtectionLocked 实现掉段三局保护：保护局按局消耗，保护期结束后仍跌破阈值则掉段并重新计满三局。
func (l *SeasonLedger) applyProtectionLocked(state *playerState) {
	if state.tier == 0 {
		state.protection = 0
		return
	}

	threshold := l.cfg.Tiers[state.tier]
	if int(state.rating) >= threshold {
		state.protection = 0
		return
	}

	if state.protection == 0 {
		state.protection = l.cfg.Protection
		return
	}

	state.protection--
	if state.protection == 0 {
		state.tier--
		if state.tier > 0 && int(state.rating) < l.cfg.Tiers[state.tier] {
			state.protection = l.cfg.Protection
		}
	}
}

package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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
	cfg SeasonConfig
}

func NewSeasonLedger(cfg SeasonConfig) *SeasonLedger {
	return &SeasonLedger{cfg: cfg}
}

func (l *SeasonLedger) ApplyMatch(res MatchResult) (RatingDelta, error) {
	return RatingDelta{}, errNotImplemented
}

func (l *SeasonLedger) Rating(player PlayerID) SeasonRating {
	return 0
}

func (l *SeasonLedger) Tier(player PlayerID) Tier {
	return 0
}

func (l *SeasonLedger) Promote(player PlayerID, now int64) (bool, error) {
	return false, errNotImplemented
}

func (l *SeasonLedger) Settle(season SeasonID) ([]SeasonAward, error) {
	return nil, errNotImplemented
}

func (l *SeasonLedger) Reset(season SeasonID) error {
	return errNotImplemented
}

func (l *SeasonLedger) Best(player PlayerID) Tier {
	return 0
}

func (l *SeasonLedger) Matches(player PlayerID) int {
	return 0
}

func (l *SeasonLedger) Season(player PlayerID) SeasonID {
	return ""
}

func (l *SeasonLedger) Awards(season SeasonID) []SeasonAward {
	return nil
}

func (l *SeasonLedger) Protection(player PlayerID) int {
	return 0
}

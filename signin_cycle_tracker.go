package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidDay       = errors.New("invalid day index")
	ErrMakeUpLimit      = errors.New("make-up limit reached")
	ErrMakeUpOutOfCycle = errors.New("make-up day outside current cycle")
	ErrInvalidConfig    = errors.New("invalid sign-in configuration")
)

// PlayerID 标识一名玩家。
type PlayerID string

// UnixMilli 是毫秒时间戳。
type UnixMilli int64

// DayIndex 是服务器时区切分后的日键。
type DayIndex int

// SignInConfig 控制周期长度、补签规则与日界。
type SignInConfig struct {
	CycleDays         int
	MakeUpLimit       int
	MakeUpBaseCost    int
	MakeUpCostStep    int
	CutoffMinutes     int
	ZoneOffsetMinutes int
}

// SignInResult 是一次签到的结果。
type SignInResult struct {
	Player        PlayerID
	Day           DayIndex
	Streak        int
	Tier          int
	Reward        int
	AlreadySigned bool
}

// CycleView 是一个签到周期的视图。
type CycleView struct {
	Player         PlayerID
	CycleStart     DayIndex
	DayOfCycle     int
	SignedDays     int
	Streak         int
	Tier           int
	MakeUpUsed     int
	MakeUpCostNext int
}

// SignInRecord 是一条签到记录。
type SignInRecord struct {
	Player PlayerID
	Day    DayIndex
	At     UnixMilli
	MakeUp bool
}

// SignInCycle 推进玩家的签到周期。
type SignInCycle struct {
	cfg SignInConfig
}

// NewSignInCycle 建立签到周期管理器。
func NewSignInCycle(cfg SignInConfig) *SignInCycle {
	return &SignInCycle{cfg: cfg}
}

// SignIn 处理一次签到。
func (s *SignInCycle) SignIn(player PlayerID, now UnixMilli) (SignInResult, error) {
	return SignInResult{}, errNotImplemented
}

// MakeUp 补签一个周期内的历史日。
func (s *SignInCycle) MakeUp(player PlayerID, day DayIndex, now UnixMilli) error {
	return errNotImplemented
}

// Cycle 返回玩家在当前时刻的周期视图。
func (s *SignInCycle) Cycle(player PlayerID, now UnixMilli) CycleView {
	return CycleView{}
}

// Reset 清空玩家的签到数据。
func (s *SignInCycle) Reset(player PlayerID) error {
	return errNotImplemented
}

// Deadline 返回玩家下一个日界时刻。
func (s *SignInCycle) Deadline(player PlayerID) UnixMilli {
	return 0
}

// History 按日键升序返回签到记录。
func (s *SignInCycle) History(player PlayerID) []SignInRecord {
	return nil
}

// DayOf 把毫秒时刻折算成服务器时区的日键。
func (s *SignInCycle) DayOf(now UnixMilli) DayIndex {
	return 0
}

// Signed 报告某个日键是否已经签到或补签。
func (s *SignInCycle) Signed(player PlayerID, day DayIndex) bool {
	return false
}

// Streak 返回玩家当前连签天数。
func (s *SignInCycle) Streak(player PlayerID) int {
	return 0
}

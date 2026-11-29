package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	ErrInvalidDay       = errors.New("invalid day index")
	ErrMakeUpLimit      = errors.New("make-up limit reached")
	ErrMakeUpOutOfCycle = errors.New("make-up day outside current cycle")
	ErrInvalidConfig    = errors.New("invalid sign-in configuration")
)

const dayMillis = int64(86400000)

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

	mu      sync.Mutex
	players map[PlayerID]*playerState
}

// playerState 保存一名玩家当前周期内的全部签到状态。
type playerState struct {
	started      bool
	cycleStart   DayIndex
	records      map[DayIndex]SignInRecord
	lastDay      DayIndex
	hasRecord    bool
	tier         int
	makeUpUsed   int
	lastActivity UnixMilli
	hasActivity  bool
}

// NewSignInCycle 建立签到周期管理器。
func NewSignInCycle(cfg SignInConfig) *SignInCycle {
	return &SignInCycle{cfg: cfg, players: make(map[PlayerID]*playerState)}
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// SignIn 处理一次签到。
func (s *SignInCycle) SignIn(player PlayerID, now UnixMilli) (SignInResult, error) {
	if s.cfg.CycleDays <= 0 {
		return SignInResult{}, ErrInvalidConfig
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	today := s.DayOf(now)
	state := s.stateLocked(player, today)

	result := SignInResult{Player: player, Day: today}
	if _, ok := state.records[today]; ok {
		result.AlreadySigned = true
		result.Streak = state.currentStreak(today)
		result.Tier = state.tier
		return result, nil
	}

	streak := 1
	if state.hasRecord {
		if _, ok := state.records[today-1]; ok {
			streak = state.streakOn(today-1) + 1
		}
	}
	if streak > state.tier {
		state.tier = streak
	}
	state.records[today] = SignInRecord{Player: player, Day: today, At: now}
	state.touch(today, now)

	result.Streak = streak
	result.Tier = state.tier
	result.Reward = state.tier * 10
	return result, nil
}

// MakeUp 补签一个周期内的历史日。
func (s *SignInCycle) MakeUp(player PlayerID, day DayIndex, now UnixMilli) error {
	if s.cfg.CycleDays <= 0 {
		return ErrInvalidConfig
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	today := s.DayOf(now)
	state := s.stateLocked(player, today)

	if day >= today {
		return ErrInvalidDay
	}
	if day < state.cycleStart || day >= state.cycleStart+DayIndex(s.cfg.CycleDays) {
		return ErrMakeUpOutOfCycle
	}
	if _, ok := state.records[day]; ok {
		return nil
	}
	if state.makeUpUsed >= s.cfg.MakeUpLimit {
		return ErrMakeUpLimit
	}

	state.records[day] = SignInRecord{Player: player, Day: day, At: now, MakeUp: true}
	state.makeUpUsed++
	state.touch(day, now)
	if streak := state.currentStreak(today); streak > state.tier {
		state.tier = streak
	}
	return nil
}

// Cycle 返回玩家在当前时刻的周期视图。
func (s *SignInCycle) Cycle(player PlayerID, now UnixMilli) CycleView {
	s.mu.Lock()
	defer s.mu.Unlock()

	today := s.DayOf(now)
	view := CycleView{Player: player, CycleStart: today, DayOfCycle: 1,
		MakeUpCostNext: s.cfg.MakeUpBaseCost}
	if s.cfg.CycleDays <= 0 {
		return view
	}
	state := s.stateLocked(player, today)
	view.CycleStart = state.cycleStart
	view.DayOfCycle = int(today-state.cycleStart) + 1
	view.SignedDays = len(state.records)
	view.Streak = state.currentStreak(today)
	view.Tier = state.tier
	view.MakeUpUsed = state.makeUpUsed
	view.MakeUpCostNext = s.cfg.MakeUpBaseCost + state.makeUpUsed*s.cfg.MakeUpCostStep
	return view
}

// Reset 清空玩家的签到数据。
func (s *SignInCycle) Reset(player PlayerID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.players, player)
	return nil
}

// Deadline 返回玩家下一个日界时刻。
func (s *SignInCycle) Deadline(player PlayerID) UnixMilli {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.players[player]
	if !ok || !state.hasActivity {
		return 0
	}
	day := s.DayOf(state.lastActivity)
	offset := int64(s.cfg.ZoneOffsetMinutes-s.cfg.CutoffMinutes) * 60000
	return UnixMilli((int64(day)+1)*dayMillis - offset)
}

// History 按日键升序返回签到记录。
func (s *SignInCycle) History(player PlayerID) []SignInRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.players[player]
	if !ok || len(state.records) == 0 {
		return nil
	}
	records := make([]SignInRecord, 0, len(state.records))
	for _, record := range state.records {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Day < records[j].Day })
	return records
}

// DayOf 把毫秒时刻折算成服务器时区的日键。
func (s *SignInCycle) DayOf(now UnixMilli) DayIndex {
	shifted := int64(now) + int64(s.cfg.ZoneOffsetMinutes-s.cfg.CutoffMinutes)*60000
	return DayIndex(floorDiv(shifted, dayMillis))
}

// Signed 报告某个日键是否已经签到或补签。
func (s *SignInCycle) Signed(player PlayerID, day DayIndex) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.players[player]
	if !ok {
		return false
	}
	_, ok = state.records[day]
	return ok
}

// Streak 返回玩家当前连签天数。
func (s *SignInCycle) Streak(player PlayerID) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.players[player]
	if !ok || !state.hasRecord {
		return 0
	}
	return state.streakOn(state.lastDay)
}

// stateLocked 返回玩家状态，必要时建立或滚动周期。调用方必须持有锁。
func (s *SignInCycle) stateLocked(player PlayerID, today DayIndex) *playerState {
	state, ok := s.players[player]
	if !ok {
		state = &playerState{records: make(map[DayIndex]SignInRecord)}
		s.players[player] = state
	}
	if !state.started || today >= state.cycleStart+DayIndex(s.cfg.CycleDays) {
		state.started = true
		state.cycleStart = today
		state.records = make(map[DayIndex]SignInRecord)
		state.lastDay = 0
		state.hasRecord = false
		state.tier = 0
		state.makeUpUsed = 0
	}
	return state
}

// touch 在写入一条记录后维护最近签到日与最近活动时间。
func (p *playerState) touch(day DayIndex, now UnixMilli) {
	if !p.hasRecord || day > p.lastDay {
		p.lastDay = day
	}
	p.hasRecord = true
	if !p.hasActivity || now > p.lastActivity {
		p.lastActivity = now
	}
	p.hasActivity = true
}

// streakOn 返回以 day 结尾的连续签到天数，day 必须已有记录。
func (p *playerState) streakOn(day DayIndex) int {
	streak := 0
	for d := day; ; d-- {
		if _, ok := p.records[d]; !ok {
			break
		}
		streak++
	}
	return streak
}

// currentStreak 返回相对 today 仍然存活的连签天数。
func (p *playerState) currentStreak(today DayIndex) int {
	if !p.hasRecord || p.lastDay < today-1 {
		return 0
	}
	return p.streakOn(p.lastDay)
}

package task

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidInput        = errors.New("invalid input")
	ErrAlreadyDisconnected = errors.New("player already disconnected")
	ErrSessionUnknown      = errors.New("session unknown")
	ErrBelowThreshold      = errors.New("offline duration below threshold")
	ErrTooManySessions     = errors.New("too many live sessions")
	ErrInvalidSnapshot     = errors.New("invalid snapshot")
)

// PlayerID 是玩家编号。
type PlayerID string

// SessionID 是一次断线会话的编号。
type SessionID string

// GrantID 是一笔补偿的编号。
type GrantID string

// MatchID 是对局编号。
type MatchID string

// DayKey 是 UTC 日期键。
type DayKey string

// SessionStatus 描述断线会话的状态。
type SessionStatus string

const (
	SessionOpen    SessionStatus = "open"
	SessionClosed  SessionStatus = "closed"
	SessionExpired SessionStatus = "expired"
)

// CompConfig 给出折算与上限参数。
type CompConfig struct {
	MinOfflineMs  int64
	PerMinuteRate int
	DailyCap      int
	SessionTTL    int64
	MaxSessions   int
}

// Session 是一次断线到重连的区间。
type Session struct {
	ID        SessionID
	Player    PlayerID
	OpenedAt  int64
	ClosedAt  int64
	ExpiresAt int64
	Status    SessionStatus
}

// CompGrant 是一笔补偿的完整信息。
type CompGrant struct {
	ID      GrantID
	Player  PlayerID
	Session SessionID
	From    int64
	To      int64
	Minutes int
	Amount  int
	Days    []DayKey
	At      int64
}

// LedgerState 是补偿账本的完整状态快照。
type LedgerState struct {
	Sessions []Session
	Caps     map[string]int
	Grants   []CompGrant
	Cursor   int
}

// ReconnectGrant 负责断线会话与补偿额度的核算。
type ReconnectGrant struct {
	cfg CompConfig
	mu  sync.Mutex

	sessions     map[SessionID]Session
	sessionOrder []SessionID
	latest       map[PlayerID]SessionID
	caps         map[string]int
	grants       []CompGrant
	events       map[string]GrantID
	settlements  map[PlayerID]map[MatchID]GrantID
	cursor       int
}

// NewCompensationLedger 用给定配置构造补偿账本。
func NewCompensationLedger(cfg CompConfig) *ReconnectGrant {
	l := &ReconnectGrant{cfg: cfg}
	l.ensureMapsLocked()
	return l
}

// DayOf 把毫秒时间戳换算成 UTC 日期键。
func DayOf(at int64) DayKey {
	return DayKey(time.UnixMilli(at).UTC().Format("2006-01-02"))
}

// OnDisconnect 记录一次断线并开启会话。
func (l *ReconnectGrant) OnDisconnect(player PlayerID, at int64) (SessionID, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureMapsLocked()

	if id, ok := l.latest[player]; ok {
		sess, exists := l.sessions[id]
		if exists && sess.Status == SessionOpen {
			if at <= sess.ExpiresAt {
				return "", ErrAlreadyDisconnected
			}
			sess.Status = SessionExpired
			l.sessions[id] = sess
		}
	}

	active := 0
	for _, sess := range l.sessions {
		if sess.Status == SessionOpen && at <= sess.ExpiresAt {
			active++
		}
	}
	if active >= l.cfg.MaxSessions {
		return "", ErrTooManySessions
	}

	id := SessionID(l.nextIDLocked("s"))
	sess := Session{
		ID:        id,
		Player:    player,
		OpenedAt:  at,
		ExpiresAt: at + l.cfg.SessionTTL,
		Status:    SessionOpen,
	}
	l.sessions[id] = sess
	l.sessionOrder = append(l.sessionOrder, id)
	l.latest[player] = id
	return id, nil
}

// OnReconnect 结束会话并结算本次补偿。
func (l *ReconnectGrant) OnReconnect(player PlayerID, at int64) (CompGrant, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureMapsLocked()

	id, ok := l.latest[player]
	if !ok {
		return CompGrant{}, ErrSessionUnknown
	}
	sess, ok := l.sessions[id]
	if !ok {
		return CompGrant{}, ErrSessionUnknown
	}

	switch sess.Status {
	case SessionClosed:
		if grant, found := l.durationGrantLocked(player, sess); found {
			return cloneGrant(grant), nil
		}
		if grant, found := l.settlementDuringLocked(player, sess.OpenedAt, sess.ClosedAt); found {
			return cloneGrant(grant), nil
		}
		return CompGrant{}, ErrBelowThreshold
	case SessionExpired:
		if sess.ClosedAt == 0 {
			sess.ClosedAt = at
			l.sessions[id] = sess
		}
		until := at
		if sess.ClosedAt != 0 {
			until = sess.ClosedAt
		}
		if grant, found := l.settlementDuringLocked(player, sess.OpenedAt, until); found {
			return cloneGrant(grant), nil
		}
		return CompGrant{}, nil
	case SessionOpen:
	default:
		return CompGrant{}, ErrSessionUnknown
	}

	if at < sess.OpenedAt {
		sess.Status = SessionClosed
		sess.ClosedAt = at
		l.sessions[id] = sess
		return CompGrant{}, ErrBelowThreshold
	}

	if grant, found := l.settlementDuringLocked(player, sess.OpenedAt, at); found {
		sess.Status = SessionClosed
		sess.ClosedAt = at
		l.sessions[id] = sess
		return cloneGrant(grant), nil
	}

	// ExpiresAt 本身仍在补发窗口内，超过该时刻才按过期处理。
	if at > sess.ExpiresAt {
		sess.Status = SessionExpired
		sess.ClosedAt = at
		l.sessions[id] = sess
		return CompGrant{}, nil
	}

	if at-sess.OpenedAt < l.cfg.MinOfflineMs {
		sess.Status = SessionClosed
		sess.ClosedAt = at
		l.sessions[id] = sess
		return CompGrant{}, ErrBelowThreshold
	}

	grant := l.buildDurationGrantLocked(player, sess, at)
	sess.Status = SessionClosed
	sess.ClosedAt = at
	l.sessions[id] = sess
	l.addGrantLocked(grant, durationEventKey(player, grant.Session, grant.From, grant.To))
	return cloneGrant(grant), nil
}

// Estimate 只做折算，不写账也不受每日上限裁剪。
func (l *ReconnectGrant) Estimate(player PlayerID, from, to int64) CompGrant {
	if to <= from {
		return CompGrant{}
	}

	parts := splitDayParts(from, to)
	minutes := int64(0)
	amount := 0
	days := make([]DayKey, 0, len(parts))
	for _, part := range parts {
		minutes += part.minutes
		days = append(days, part.day)
		partAmount := part.minutes * int64(l.cfg.PerMinuteRate)
		if partAmount > 0 {
			amount += int(partAmount)
		}
	}
	return CompGrant{
		Player:  player,
		From:    from,
		To:      to,
		Minutes: int(minutes),
		Amount:  amount,
		Days:    days,
		At:      to,
	}
}

// Grant 按给定补偿记账。
func (l *ReconnectGrant) Grant(player PlayerID, g CompGrant) (GrantID, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureMapsLocked()

	if g.Amount <= 0 {
		return "", ErrInvalidInput
	}

	// 对局结算与时长补偿使用同一套事件去重规则：调用方若用对局编号作为
	// 会话键再次发放，直接返回该对局首次结算的编号。
	if g.Session != "" {
		if byMatch, ok := l.settlements[player]; ok {
			if id, exists := byMatch[MatchID(g.Session)]; exists {
				return id, nil
			}
		}
	}

	key := durationEventKey(player, g.Session, g.From, g.To)
	if id, ok := l.events[key]; ok {
		return id, nil
	}

	days := grantDays(g)
	paid := l.consumeAmountLocked(player, g.Amount, days)
	id := GrantID(l.nextIDLocked("g"))
	record := g
	record.ID = id
	record.Player = player
	record.Amount = paid
	record.Days = append([]DayKey(nil), days...)
	l.addGrantLocked(record, key)
	return id, nil
}

// Cap 返回某玩家某天已经用掉的额度。
func (l *ReconnectGrant) Cap(player PlayerID, day DayKey) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	key := capKey(player, day)
	if used, ok := l.caps[key]; ok {
		return used
	}
	// 兼容手工构造快照时使用其他分隔符写入的每日额度键。
	for raw, used := range l.caps {
		p, d, ok := decodeCapKey(raw)
		if ok && p == player && d == day {
			return used
		}
	}
	return 0
}

// Reconcile 回收过期会话并返回回收条数。
func (l *ReconnectGrant) Reconcile(player PlayerID, now int64) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureMapsLocked()

	reclaimed := 0
	for id, sess := range l.sessions {
		if sess.Player != player || sess.Status != SessionOpen {
			continue
		}
		if now <= sess.ExpiresAt {
			continue
		}
		delete(l.sessions, id)
		if l.latest[player] == id {
			delete(l.latest, player)
		}
		reclaimed++
	}
	return reclaimed
}

// Settle 按对局结算差额发放补偿。
func (l *ReconnectGrant) Settle(player PlayerID, match MatchID, amount int, at int64) (GrantID, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureMapsLocked()

	if amount < 0 {
		return "", ErrInvalidInput
	}
	if byMatch, ok := l.settlements[player]; ok {
		if id, exists := byMatch[match]; exists {
			return id, nil
		}
	}

	// 若同一事件键已经被时长补偿占用，则不再叠加结算差额。
	if grant, found := l.grantBySessionLocked(player, SessionID(match)); found {
		return grant.ID, nil
	}
	if grant, found := l.durationForLatestSessionLocked(player, at); found {
		return grant.ID, nil
	}

	day := DayOf(at)
	paid := l.consumeDayLocked(player, day, amount)
	id := GrantID(l.nextIDLocked("m"))
	record := CompGrant{
		ID:      id,
		Player:  player,
		Session: SessionID(match),
		From:    at,
		To:      at,
		Minutes: 0,
		Amount:  paid,
		Days:    []DayKey{day},
		At:      at,
	}
	l.addGrantLocked(record, settleEventKey(player, match))
	if l.settlements[player] == nil {
		l.settlements[player] = make(map[MatchID]GrantID)
	}
	l.settlements[player][match] = id
	return id, nil
}

// SessionOf 返回玩家当前会话。
func (l *ReconnectGrant) SessionOf(player PlayerID) (Session, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	id, ok := l.latest[player]
	if !ok {
		return Session{}, false
	}
	sess, ok := l.sessions[id]
	if !ok || sess.Status != SessionOpen {
		return Session{}, false
	}
	return sess, true
}

// Snapshot 导出当前状态快照。
func (l *ReconnectGrant) Snapshot() LedgerState {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureMapsLocked()

	state := LedgerState{
		Sessions: make([]Session, 0, len(l.sessions)),
		Caps:     make(map[string]int, len(l.caps)),
		Grants:   make([]CompGrant, 0, len(l.grants)),
		Cursor:   l.cursor,
	}

	seen := make(map[SessionID]bool, len(l.sessions))
	for _, id := range l.sessionOrder {
		sess, ok := l.sessions[id]
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		state.Sessions = append(state.Sessions, sess)
	}
	if len(seen) != len(l.sessions) {
		rest := make([]Session, 0, len(l.sessions)-len(seen))
		for id, sess := range l.sessions {
			if !seen[id] {
				rest = append(rest, sess)
			}
		}
		sort.Slice(rest, func(i, j int) bool {
			if rest[i].OpenedAt != rest[j].OpenedAt {
				return rest[i].OpenedAt < rest[j].OpenedAt
			}
			return rest[i].ID < rest[j].ID
		})
		state.Sessions = append(state.Sessions, rest...)
	}

	for key, used := range l.caps {
		state.Caps[key] = used
	}
	for _, grant := range l.grants {
		state.Grants = append(state.Grants, cloneGrant(grant))
	}
	return state
}

// Restore 用快照整体替换当前状态。
func (l *ReconnectGrant) Restore(s LedgerState) error {
	if s.Caps == nil {
		return ErrInvalidSnapshot
	}

	sessions := make(map[SessionID]Session, len(s.Sessions))
	order := make([]SessionID, 0, len(s.Sessions))
	latest := make(map[PlayerID]SessionID)
	latestAt := make(map[PlayerID]int64)
	for _, sess := range s.Sessions {
		copied := sess
		sessions[copied.ID] = copied
		order = append(order, copied.ID)
		if previous, ok := latestAt[copied.Player]; !ok || copied.OpenedAt >= previous {
			latest[copied.Player] = copied.ID
			latestAt[copied.Player] = copied.OpenedAt
		}
	}

	grants := make([]CompGrant, 0, len(s.Grants))
	events := make(map[string]GrantID, len(s.Grants))
	settlements := make(map[PlayerID]map[MatchID]GrantID)
	for _, grant := range s.Grants {
		copied := cloneGrant(grant)
		grants = append(grants, copied)

		var key string
		if isSettlementGrant(copied) {
			key = settleEventKey(copied.Player, MatchID(copied.Session))
			if settlements[copied.Player] == nil {
				settlements[copied.Player] = make(map[MatchID]GrantID)
			}
			if _, exists := settlements[copied.Player][MatchID(copied.Session)]; !exists {
				settlements[copied.Player][MatchID(copied.Session)] = copied.ID
			}
		} else {
			key = durationEventKey(copied.Player, copied.Session, copied.From, copied.To)
		}
		if _, exists := events[key]; !exists {
			events[key] = copied.ID
		}
	}

	caps := make(map[string]int, len(s.Caps))
	for raw, used := range s.Caps {
		if player, day, ok := decodeCapKey(raw); ok {
			caps[capKey(player, day)] = used
		} else {
			caps[raw] = used
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.sessions = sessions
	l.sessionOrder = order
	l.latest = latest
	l.caps = caps
	l.grants = grants
	l.events = events
	l.settlements = settlements
	l.cursor = s.Cursor
	return nil
}

const (
	keySep          = "\x1f"
	millisPerMinute = int64(60000)
	sessionIDPrefix = "s-"
	grantIDPrefix   = "g-"
	settleIDPrefix  = "m-"
	dateKeyFormat   = "2006-01-02"
)

type dayPart struct {
	day     DayKey
	start   int64
	end     int64
	ms      int64
	minutes int64
	frac    int64
}

func (l *ReconnectGrant) ensureMapsLocked() {
	if l.sessions == nil {
		l.sessions = make(map[SessionID]Session)
	}
	if l.latest == nil {
		l.latest = make(map[PlayerID]SessionID)
	}
	if l.caps == nil {
		l.caps = make(map[string]int)
	}
	if l.events == nil {
		l.events = make(map[string]GrantID)
	}
	if l.settlements == nil {
		l.settlements = make(map[PlayerID]map[MatchID]GrantID)
	}
}

func (l *ReconnectGrant) nextIDLocked(prefix string) string {
	for {
		l.cursor++
		id := fmt.Sprintf("%s%d", prefix, l.cursor)
		if _, exists := l.sessions[SessionID(id)]; exists {
			continue
		}
		used := false
		for _, grant := range l.grants {
			if string(grant.ID) == id {
				used = true
				break
			}
		}
		if !used {
			return id
		}
	}
}

func (l *ReconnectGrant) addGrantLocked(grant CompGrant, eventKey string) {
	l.grants = append(l.grants, cloneGrant(grant))
	if _, exists := l.events[eventKey]; !exists {
		l.events[eventKey] = grant.ID
	}
}

func (l *ReconnectGrant) buildDurationGrantLocked(player PlayerID, sess Session, at int64) CompGrant {
	parts := splitDayParts(sess.OpenedAt, at)
	minutes := int64(0)
	amount := 0
	days := make([]DayKey, 0, len(parts))
	for _, part := range parts {
		minutes += part.minutes
		days = append(days, part.day)
		raw := part.minutes * int64(l.cfg.PerMinuteRate)
		if raw <= 0 {
			continue
		}
		amount += l.consumeDayLocked(player, part.day, int(raw))
	}

	return CompGrant{
		ID:      GrantID(l.nextIDLocked(grantIDPrefix)),
		Player:  player,
		Session: sess.ID,
		From:    sess.OpenedAt,
		To:      at,
		Minutes: int(minutes),
		Amount:  amount,
		Days:    days,
		At:      at,
	}
}

func (l *ReconnectGrant) consumeAmountLocked(player PlayerID, amount int, days []DayKey) int {
	if amount <= 0 {
		return 0
	}
	remaining := amount
	paid := 0
	for _, day := range days {
		if remaining <= 0 {
			break
		}
		got := l.consumeDayLocked(player, day, remaining)
		paid += got
		remaining -= got
	}
	return paid
}

func (l *ReconnectGrant) consumeDayLocked(player PlayerID, day DayKey, requested int) int {
	if requested <= 0 || l.cfg.DailyCap <= 0 {
		return 0
	}
	key := capKey(player, day)
	used := l.caps[key]
	remaining := l.cfg.DailyCap - used
	if remaining <= 0 {
		return 0
	}
	if requested > remaining {
		requested = remaining
	}
	l.caps[key] = used + requested
	return requested
}

func (l *ReconnectGrant) durationGrantLocked(player PlayerID, sess Session) (CompGrant, bool) {
	key := durationEventKey(player, sess.ID, sess.OpenedAt, sess.ClosedAt)
	id, ok := l.events[key]
	if !ok {
		return CompGrant{}, false
	}
	for _, grant := range l.grants {
		if grant.ID == id {
			return grant, true
		}
	}
	return CompGrant{}, false
}

func (l *ReconnectGrant) settlementDuringLocked(player PlayerID, from, to int64) (CompGrant, bool) {
	for _, grant := range l.grants {
		if grant.Player != player || !isSettlementGrant(grant) {
			continue
		}
		if grant.At >= from && grant.At <= to {
			return grant, true
		}
	}
	return CompGrant{}, false
}

func (l *ReconnectGrant) grantBySessionLocked(player PlayerID, session SessionID) (CompGrant, bool) {
	if session == "" {
		return CompGrant{}, false
	}
	for _, grant := range l.grants {
		if grant.Player == player && grant.Session == session {
			return grant, true
		}
	}
	return CompGrant{}, false
}

func (l *ReconnectGrant) durationForLatestSessionLocked(player PlayerID, at int64) (CompGrant, bool) {
	id, ok := l.latest[player]
	if !ok {
		return CompGrant{}, false
	}
	sess, ok := l.sessions[id]
	if !ok || sess.Status == SessionExpired || at < sess.OpenedAt {
		return CompGrant{}, false
	}
	if sess.ClosedAt != 0 && at > sess.ClosedAt {
		return CompGrant{}, false
	}
	for _, grant := range l.grants {
		if grant.Player == player && grant.Session == sess.ID && !isSettlementGrant(grant) {
			return grant, true
		}
	}
	return CompGrant{}, false
}

func grantDays(g CompGrant) []DayKey {
	if len(g.Days) != 0 {
		days := make([]DayKey, 0, len(g.Days))
		seen := make(map[DayKey]bool, len(g.Days))
		for _, day := range g.Days {
			if seen[day] {
				continue
			}
			seen[day] = true
			days = append(days, day)
		}
		return days
	}
	if g.To > g.From {
		parts := splitDayParts(g.From, g.To)
		days := make([]DayKey, 0, len(parts))
		for _, part := range parts {
			days = append(days, part.day)
		}
		return days
	}
	return []DayKey{DayOf(g.At)}
}

func splitDayParts(from, to int64) []dayPart {
	if to <= from {
		return nil
	}

	parts := make([]dayPart, 0, 1)
	cursor := from
	for cursor < to {
		next := nextUTCMidnight(cursor)
		if next <= cursor {
			break
		}
		end := to
		if next < end {
			end = next
		}
		ms := end - cursor
		parts = append(parts, dayPart{
			day:   DayOf(cursor),
			start: cursor,
			end:   end,
			ms:    ms,
			frac:  ms % millisPerMinute,
		})
		cursor = end
	}
	if len(parts) == 0 {
		return nil
	}

	// 先按整段时长取整，再把整段合计产生的余分钟补给小数部分最大的
	// 日期，保证总额只按总断线时长取整一次。
	totalMinutes := (to - from) / millisPerMinute
	base := int64(0)
	for i := range parts {
		parts[i].minutes = parts[i].ms / millisPerMinute
		base += parts[i].minutes
	}
	left := totalMinutes - base
	if left > 0 {
		order := make([]int, len(parts))
		for i := range order {
			order[i] = i
		}
		sort.SliceStable(order, func(i, j int) bool {
			if parts[order[i]].frac != parts[order[j]].frac {
				return parts[order[i]].frac > parts[order[j]].frac
			}
			return parts[order[i]].start < parts[order[j]].start
		})
		for i := 0; i < len(order) && left > 0; i++ {
			parts[order[i]].minutes++
			left--
		}
	}
	return parts
}

func nextUTCMidnight(at int64) int64 {
	t := time.UnixMilli(at).UTC()
	return time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, time.UTC).UnixMilli()
}

func durationEventKey(player PlayerID, session SessionID, from, to int64) string {
	return "d" + keySep + string(player) + keySep + string(session) + keySep +
		strconv.FormatInt(from, 10) + keySep + strconv.FormatInt(to, 10)
}

func settleEventKey(player PlayerID, match MatchID) string {
	return "m" + keySep + string(player) + keySep + string(match)
}

func isSettlementGrant(grant CompGrant) bool {
	if strings.HasPrefix(string(grant.ID), settleIDPrefix) {
		return true
	}
	if strings.HasPrefix(string(grant.ID), grantIDPrefix) || strings.HasPrefix(string(grant.ID), sessionIDPrefix) {
		return false
	}
	return grant.Minutes == 0 && grant.From == grant.To
}

func capKey(player PlayerID, day DayKey) string {
	return string(player) + keySep + string(day)
}

func decodeCapKey(raw string) (PlayerID, DayKey, bool) {
	separators := []string{keySep, "|", ":", "/"}
	for _, sep := range separators {
		index := strings.LastIndex(raw, sep)
		if index < 0 {
			continue
		}
		player := PlayerID(raw[:index])
		day := DayKey(raw[index+len(sep):])
		if validDayKey(day) {
			return player, day, true
		}
	}
	if validDayKey(DayKey(raw)) {
		return "", DayKey(raw), true
	}
	return "", "", false
}

func validDayKey(day DayKey) bool {
	if len(day) != len(dateKeyFormat) {
		return false
	}
	parsed, err := time.Parse(dateKeyFormat, string(day))
	if err != nil {
		return false
	}
	return parsed.UTC().Format(dateKeyFormat) == string(day)
}

func cloneGrant(grant CompGrant) CompGrant {
	grant.Days = append([]DayKey(nil), grant.Days...)
	return grant
}

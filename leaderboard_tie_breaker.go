package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	ErrInvalidPageSize = errors.New("invalid page size")
	ErrSnapshotExpired = errors.New("snapshot generation expired")
)

// PlayerID 标识一名玩家。
type PlayerID string

// Rank 是名次，0 表示未上榜。
type Rank int

// Gen 是榜单快照代号。
type Gen uint64

// UnixMilli 是毫秒时间戳。
type UnixMilli int64

// Score 是一次成绩提交。
type Score struct {
	Player PlayerID
	Value  int64
	At     UnixMilli
}

// BoardConfig 控制榜单容量与快照保留份数。
type BoardConfig struct {
	Capacity     int
	MaxSnapshots int
}

// RankChange 描述一次提交后的名次变化。
type RankChange struct {
	Player   PlayerID
	Best     int64
	Previous Rank
	Current  Rank
	Entered  bool
}

// LeaderboardRow 是榜单上的一行。
type LeaderboardRow struct {
	Rank       Rank
	Player     PlayerID
	Best       int64
	AchievedAt UnixMilli
}

// Cursor 是分页游标。
type Cursor struct {
	Gen    Gen
	Offset int
}

// PageResult 是一页榜单。
type PageResult struct {
	Gen     Gen
	Rows    []LeaderboardRow
	Next    Cursor
	HasMore bool
}

// BoardSnapshot 是某个代号下的榜单快照。
type BoardSnapshot struct {
	Gen  Gen
	Rows []LeaderboardRow
}

// Board 是赛季排行榜。
type Board struct {
	mu sync.RWMutex

	cfg      BoardConfig
	capacity int
	gen      Gen

	bests map[PlayerID]Score
	rows  []LeaderboardRow

	snapshots     map[Gen]BoardSnapshot
	snapshotOrder []Gen
}

// NewLeaderboard 建立一块榜单。
func NewLeaderboard(cfg BoardConfig) *Board {
	capacity := cfg.Capacity
	if capacity < 0 {
		capacity = 0
	}
	return &Board{
		cfg:       cfg,
		capacity:  capacity,
		bests:     make(map[PlayerID]Score),
		snapshots: make(map[Gen]BoardSnapshot),
	}
}

// Submit 提交一次成绩。
func (b *Board) Submit(score Score) (RankChange, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	previous, wasRanked := b.rankLocked(score.Player)
	best, known := b.bests[score.Player]
	if !known || score.Value > best.Value {
		best = score
		b.bests[score.Player] = best
	}

	rows := make([]LeaderboardRow, 0, len(b.rows)+1)
	for _, row := range b.rows {
		if row.Player != score.Player {
			rows = append(rows, row)
		}
	}
	if b.capacity > 0 {
		rows = append(rows, LeaderboardRow{
			Player:     score.Player,
			Best:       best.Value,
			AchievedAt: best.At,
		})
		sort.Slice(rows, func(i, j int) bool {
			return rowLess(rows[i], rows[j])
		})
		if len(rows) > b.capacity {
			rows = rows[:b.capacity]
		}
		assignRanks(rows)
	}

	if !rowsEqual(rows, b.rows) {
		b.rows = rows
		b.gen++
	}

	current, isRanked := b.rankLocked(score.Player)
	return RankChange{
		Player:   score.Player,
		Best:     best.Value,
		Previous: previous,
		Current:  current,
		Entered:  !wasRanked && isRanked,
	}, nil
}

// RankOf 查询玩家当前名次。
func (b *Board) RankOf(player PlayerID) (Rank, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.rankLocked(player)
}

// Top 返回前 n 行。
func (b *Board) Top(n int) []LeaderboardRow {
	b.mu.RLock()
	defer b.mu.RUnlock()

	if n <= 0 || len(b.rows) == 0 {
		return []LeaderboardRow{}
	}
	if n > len(b.rows) {
		n = len(b.rows)
	}
	rows := make([]LeaderboardRow, n)
	copy(rows, b.rows[:n])
	return rows
}

// Page 按游标翻页。
func (b *Board) Page(cursor Cursor, size int) (PageResult, error) {
	if size <= 0 {
		return PageResult{}, ErrInvalidPageSize
	}

	b.mu.RLock()
	defer b.mu.RUnlock()

	snapshot, ok := b.snapshots[cursor.Gen]
	if !ok {
		return PageResult{}, ErrSnapshotExpired
	}

	start := cursor.Offset
	if start < 0 {
		start = 0
	}
	if start > len(snapshot.Rows) {
		start = len(snapshot.Rows)
	}

	count := size
	if remaining := len(snapshot.Rows) - start; count > remaining {
		count = remaining
	}
	rows := make([]LeaderboardRow, count)
	copy(rows, snapshot.Rows[start:start+count])

	end := start + count
	return PageResult{
		Gen:     cursor.Gen,
		Rows:    rows,
		Next:    Cursor{Gen: cursor.Gen, Offset: end},
		HasMore: end < len(snapshot.Rows),
	}, nil
}

// Trim 把榜单裁剪到前 keep 名并返回移除人数。
func (b *Board) Trim(keep int) int {
	b.mu.Lock()
	defer b.mu.Unlock()

	if keep < 0 {
		keep = 0
	}
	if keep >= len(b.rows) {
		return 0
	}

	removed := len(b.rows) - keep
	rows := make([]LeaderboardRow, keep)
	copy(rows, b.rows[:keep])
	b.rows = rows
	b.gen++
	return removed
}

// Snapshot 在给定代号下登记一份榜单快照。
func (b *Board) Snapshot(gen Gen) BoardSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()

	rows := make([]LeaderboardRow, len(b.rows))
	copy(rows, b.rows)
	b.snapshots[gen] = BoardSnapshot{Gen: gen, Rows: rows}
	b.touchSnapshotLocked(gen)

	resultRows := make([]LeaderboardRow, len(rows))
	copy(resultRows, rows)
	return BoardSnapshot{Gen: gen, Rows: resultRows}
}

// Size 返回榜单当前人数。
func (b *Board) Size() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.rows)
}

// Gen 返回当前榜单代号。
func (b *Board) Gen() Gen {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.gen
}

// Best 返回玩家个人最好成绩。
func (b *Board) Best(player PlayerID) (int64, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	best, ok := b.bests[player]
	return best.Value, ok
}

// Row 返回玩家当前的榜内行。
func (b *Board) Row(player PlayerID) (LeaderboardRow, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, row := range b.rows {
		if row.Player == player {
			return row, true
		}
	}
	return LeaderboardRow{}, false
}

func (b *Board) rankLocked(player PlayerID) (Rank, bool) {
	for _, row := range b.rows {
		if row.Player == player {
			return row.Rank, true
		}
	}
	return 0, false
}

func (b *Board) touchSnapshotLocked(gen Gen) {
	for i, existing := range b.snapshotOrder {
		if existing == gen {
			b.snapshotOrder = append(b.snapshotOrder[:i], b.snapshotOrder[i+1:]...)
			break
		}
	}
	b.snapshotOrder = append(b.snapshotOrder, gen)

	if b.cfg.MaxSnapshots <= 0 {
		return
	}
	for len(b.snapshotOrder) > b.cfg.MaxSnapshots {
		oldest := b.snapshotOrder[0]
		b.snapshotOrder = b.snapshotOrder[1:]
		delete(b.snapshots, oldest)
	}
}

func rowLess(left, right LeaderboardRow) bool {
	if left.Best != right.Best {
		return left.Best > right.Best
	}
	if left.AchievedAt != right.AchievedAt {
		return left.AchievedAt < right.AchievedAt
	}
	return left.Player < right.Player
}

func assignRanks(rows []LeaderboardRow) {
	rank := Rank(1)
	for i := range rows {
		if i > 0 && rows[i].Best != rows[i-1].Best {
			rank = Rank(i + 1)
		}
		rows[i].Rank = rank
	}
}

func rowsEqual(left, right []LeaderboardRow) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

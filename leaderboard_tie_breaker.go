package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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
	cfg BoardConfig
}

// NewLeaderboard 建立一块榜单。
func NewLeaderboard(cfg BoardConfig) *Board {
	return &Board{cfg: cfg}
}

// Submit 提交一次成绩。
func (b *Board) Submit(score Score) (RankChange, error) {
	return RankChange{}, errNotImplemented
}

// RankOf 查询玩家当前名次。
func (b *Board) RankOf(player PlayerID) (Rank, bool) {
	return 0, false
}

// Top 返回前 n 行。
func (b *Board) Top(n int) []LeaderboardRow {
	return nil
}

// Page 按游标翻页。
func (b *Board) Page(cursor Cursor, size int) (PageResult, error) {
	return PageResult{}, errNotImplemented
}

// Trim 把榜单裁剪到前 keep 名并返回移除人数。
func (b *Board) Trim(keep int) int {
	return 0
}

// Snapshot 在给定代号下登记一份榜单快照。
func (b *Board) Snapshot(gen Gen) BoardSnapshot {
	return BoardSnapshot{}
}

// Size 返回榜单当前人数。
func (b *Board) Size() int {
	return 0
}

// Gen 返回当前榜单代号。
func (b *Board) Gen() Gen {
	return 0
}

// Best 返回玩家个人最好成绩。
func (b *Board) Best(player PlayerID) (int64, bool) {
	return 0, false
}

// Row 返回玩家当前的榜内行。
func (b *Board) Row(player PlayerID) (LeaderboardRow, bool) {
	return LeaderboardRow{}, false
}

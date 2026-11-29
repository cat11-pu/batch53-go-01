package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrPathInvalid   = errors.New("path invalid")
	ErrDuplicateCell = errors.New("duplicate cell in path")
	ErrCellOccupied  = errors.New("cell occupied")
	ErrTableFull     = errors.New("cell table full")
	ErrUnitLimit     = errors.New("unit limit reached")
	ErrNoReservation = errors.New("reservation not found")
	ErrPathDone      = errors.New("path already finished")
)

// UnixMilli 是毫秒级时间戳。
type UnixMilli int64

// UnitID 是寻路单位编号。
type UnitID int64

// ReservationID 是预约编号。
type ReservationID uint64

// Cell 是网格坐标。
type Cell struct {
	X int32
	Y int32
}

// ReserveConfig 是预约表的双向容量与停留格存活时长。
type ReserveConfig struct {
	MaxCells int
	MaxUnits int
	StayTTL  UnixMilli
}

// Reservation 是一条已登记的路径预约。
type Reservation struct {
	ID     ReservationID
	Unit   UnitID
	Prio   int
	Cells  []Cell
	Head   int
	Expire UnixMilli
}

// PathReservation 维护格子归属、预约到期时刻与待重算队列。
type PathReservation struct {
	cfg ReserveConfig
}

// ReserveTable 是对外暴露的预约表类型别名。
type ReserveTable = PathReservation

// NewReserveTable 建立格子预约表。
func NewReserveTable(cfg ReserveConfig) *ReserveTable {
	return &ReserveTable{cfg: cfg}
}

// Reserve 为一条路径一次性占格。
func (t *PathReservation) Reserve(unit UnitID, path []Cell, prio int, now UnixMilli) (ReservationID, error) {
	return 0, errNotImplemented
}

// Release 释放一条预约并返回释放格数。
func (t *PathReservation) Release(rid ReservationID) int {
	return 0
}

// Conflict 返回路径上已被占用的格子。
func (t *PathReservation) Conflict(path []Cell) []Cell {
	return nil
}

// Preempt 按更高优先级抢占一条预约。
func (t *PathReservation) Preempt(rid ReservationID, by int) bool {
	return false
}

// Sweep 回收已到期的预约。
func (t *PathReservation) Sweep(now UnixMilli) int {
	return 0
}

// Owner 返回格子的归属单位。
func (t *PathReservation) Owner(cell Cell) (UnitID, bool) {
	return 0, false
}

// Advance 把预约推进到路径的下一格。
func (t *PathReservation) Advance(rid ReservationID, now UnixMilli) error {
	return errNotImplemented
}

// Held 返回单位当前持有的预约。
func (t *PathReservation) Held(unit UnitID) (ReservationID, bool) {
	return 0, false
}

// Deadline 返回预约的到期时刻。
func (t *PathReservation) Deadline(rid ReservationID) (UnixMilli, bool) {
	return 0, false
}

// PendingRecalc 返回被抢占后待重算的单位队列。
func (t *PathReservation) PendingRecalc() []UnitID {
	return nil
}

// Cells 返回当前已占格数。
func (t *PathReservation) Cells() int {
	return 0
}

// Units 返回当前活跃预约数。
func (t *PathReservation) Units() int {
	return 0
}

package task

import (
	"errors"
	"sort"
	"sync"
)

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
	mu sync.Mutex

	cfg      ReserveConfig
	nextID   ReservationID
	nextSeq  uint64
	byID     map[ReservationID]*reservationRecord
	byUnit   map[UnitID]ReservationID
	owner    map[Cell]ReservationID
	pending  []UnitID
	pendingU map[UnitID]struct{}
}

// ReserveTable 是对外暴露的预约表类型别名。
type ReserveTable = PathReservation

// NewReserveTable 建立格子预约表。
func NewReserveTable(cfg ReserveConfig) *ReserveTable {
	return &ReserveTable{
		cfg:      cfg,
		byID:     make(map[ReservationID]*reservationRecord),
		byUnit:   make(map[UnitID]ReservationID),
		owner:    make(map[Cell]ReservationID),
		pendingU: make(map[UnitID]struct{}),
	}
}

// Reserve 为一条路径一次性占格。
func (t *PathReservation) Reserve(unit UnitID, path []Cell, prio int, now UnixMilli) (ReservationID, error) {
	if len(path) == 0 {
		return 0, ErrPathInvalid
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.initLocked()

	seen := make(map[Cell]struct{}, len(path))
	for _, cell := range path {
		if _, exists := seen[cell]; exists {
			return 0, ErrDuplicateCell
		}
		seen[cell] = struct{}{}
	}

	oldID, replacing := t.byUnit[unit]
	oldHeld := 0
	if replacing {
		oldHeld = t.heldCellsLocked(oldID)
	} else if len(t.byID) >= t.cfg.MaxUnits {
		return 0, ErrUnitLimit
	}

	if len(t.owner)-oldHeld+len(path) > t.cfg.MaxCells {
		return 0, ErrTableFull
	}

	for _, cell := range path {
		if holder, occupied := t.owner[cell]; occupied && (!replacing || holder != oldID) {
			return 0, ErrCellOccupied
		}
	}

	if replacing {
		t.releaseLocked(oldID)
	}

	rid := t.allocIDLocked()
	rec := &reservationRecord{
		Reservation: Reservation{
			ID:     rid,
			Unit:   unit,
			Prio:   prio,
			Cells:  append([]Cell(nil), path...),
			Head:   0,
			Expire: now + t.cfg.StayTTL,
		},
		seq: t.nextSeq,
	}
	t.nextSeq++

	for _, cell := range path {
		t.owner[cell] = rid
	}
	t.byID[rid] = rec
	t.byUnit[unit] = rid
	return rid, nil
}

// Release 释放一条预约并返回释放格数。
func (t *PathReservation) Release(rid ReservationID) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.initLocked()
	return t.releaseLocked(rid)
}

// Conflict 返回路径上已被占用的格子。
func (t *PathReservation) Conflict(path []Cell) []Cell {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.initLocked()

	var blocked []Cell
	seen := make(map[Cell]struct{})
	for _, cell := range path {
		if _, exists := seen[cell]; exists {
			continue
		}
		seen[cell] = struct{}{}
		if _, occupied := t.owner[cell]; occupied {
			blocked = append(blocked, cell)
		}
	}
	return blocked
}

// Preempt 按更高优先级抢占一条预约。
func (t *PathReservation) Preempt(rid ReservationID, by int) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.initLocked()

	rec, ok := t.byID[rid]
	if !ok || by <= rec.Prio {
		return false
	}

	unit := rec.Unit
	t.releaseLocked(rid)
	if _, exists := t.pendingU[unit]; !exists {
		t.pendingU[unit] = struct{}{}
		t.pending = append(t.pending, unit)
	}
	return true
}

// Sweep 回收已到期的预约。
func (t *PathReservation) Sweep(now UnixMilli) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.initLocked()

	expired := make([]*reservationRecord, 0)
	for _, rec := range t.byID {
		if now >= rec.Expire {
			expired = append(expired, rec)
		}
	}
	sort.Slice(expired, func(i, j int) bool {
		if expired[i].Expire != expired[j].Expire {
			return expired[i].Expire < expired[j].Expire
		}
		return sequenceBefore(expired[i].seq, expired[j].seq)
	})
	for _, rec := range expired {
		t.releaseLocked(rec.ID)
	}
	return len(expired)
}

// Owner 返回格子的归属单位。
func (t *PathReservation) Owner(cell Cell) (UnitID, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.initLocked()

	rid, ok := t.owner[cell]
	if !ok {
		return 0, false
	}
	rec, ok := t.byID[rid]
	if !ok {
		return 0, false
	}
	return rec.Unit, true
}

// Advance 把预约推进到路径的下一格。
func (t *PathReservation) Advance(rid ReservationID, now UnixMilli) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.initLocked()

	rec, ok := t.byID[rid]
	if !ok {
		return ErrNoReservation
	}
	if rec.Head+1 >= len(rec.Cells) {
		return ErrPathDone
	}

	cell := rec.Cells[rec.Head]
	if holder, held := t.owner[cell]; held && holder == rid {
		delete(t.owner, cell)
	}
	rec.Head++
	rec.Expire = now + t.cfg.StayTTL
	return nil
}

// Held 返回单位当前持有的预约。
func (t *PathReservation) Held(unit UnitID) (ReservationID, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.initLocked()

	rid, ok := t.byUnit[unit]
	if !ok {
		return 0, false
	}
	if _, exists := t.byID[rid]; !exists {
		return 0, false
	}
	return rid, true
}

// Deadline 返回预约的到期时刻。
func (t *PathReservation) Deadline(rid ReservationID) (UnixMilli, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.initLocked()

	rec, ok := t.byID[rid]
	if !ok {
		return 0, false
	}
	return rec.Expire, true
}

// PendingRecalc 返回被抢占后待重算的单位队列。
func (t *PathReservation) PendingRecalc() []UnitID {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.initLocked()
	return append([]UnitID(nil), t.pending...)
}

// Cells 返回当前已占格数。
func (t *PathReservation) Cells() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.initLocked()
	return len(t.owner)
}

// Units 返回当前活跃预约数。
func (t *PathReservation) Units() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.initLocked()
	return len(t.byID)
}

type reservationRecord struct {
	Reservation
	seq uint64
}

func (t *PathReservation) initLocked() {
	if t.byID == nil {
		t.byID = make(map[ReservationID]*reservationRecord)
	}
	if t.byUnit == nil {
		t.byUnit = make(map[UnitID]ReservationID)
	}
	if t.owner == nil {
		t.owner = make(map[Cell]ReservationID)
	}
	if t.pendingU == nil {
		t.pendingU = make(map[UnitID]struct{})
	}
}

func (t *PathReservation) heldCellsLocked(rid ReservationID) int {
	rec, ok := t.byID[rid]
	if !ok {
		return 0
	}
	held := 0
	for _, cell := range rec.Cells {
		if t.owner[cell] == rid {
			held++
		}
	}
	return held
}

func (t *PathReservation) releaseLocked(rid ReservationID) int {
	rec, ok := t.byID[rid]
	if !ok {
		return 0
	}

	delete(t.byID, rid)
	if t.byUnit[rec.Unit] == rid {
		delete(t.byUnit, rec.Unit)
	}

	freed := 0
	for _, cell := range rec.Cells {
		if t.owner[cell] == rid {
			delete(t.owner, cell)
			freed++
		}
	}
	return freed
}

func (t *PathReservation) allocIDLocked() ReservationID {
	for {
		t.nextID++
		if t.nextID == 0 {
			continue
		}
		if _, exists := t.byID[t.nextID]; !exists {
			return t.nextID
		}
	}
}

func sequenceBefore(a, b uint64) bool {
	return int64(a-b) < 0
}

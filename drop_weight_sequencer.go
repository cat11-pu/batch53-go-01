// Package task rolls loot from weighted drop tables with a deterministic
// random stream, exclusive groups and idempotent batch replay.
package task

import "errors"

// errNotImplemented marks behaviour that is still missing.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the drop roller.
var (
	ErrBadTable       = errors.New("drop table is invalid")
	ErrUnknownTable   = errors.New("unknown drop table")
	ErrBadRequest     = errors.New("roll request is invalid")
	ErrRollIDConflict = errors.New("roll id is bound to another request")
	ErrBatchTooLarge  = errors.New("roll batch exceeds the limit")
	ErrVerifyFailed   = errors.New("roll result does not match its trace")
	ErrUnknownRoll    = errors.New("unknown roll id")
)

// MaxBatchSize is the hard limit on one RollBatch call.
const MaxBatchSize = 64

// ScopeAll addresses every scope in Reset.
const ScopeAll ScopeID = "*"

// GroupID identifies one mutually exclusive drop group.
type GroupID string

// RollID identifies one loot roll.
type RollID string

// ScopeID groups rolls for resets, for example one encounter.
type ScopeID string

// ItemID identifies one droppable item.
type ItemID string

// DropEntry is one weighted row of a drop table.
type DropEntry struct {
	Item   ItemID
	Weight int64
	Group  GroupID
}

// DropTable is one named loot table.
type DropTable struct {
	ID      string
	Entries []DropEntry
}

// RollRequest asks for Count items from one table.
type RollRequest struct {
	RollID  RollID
	TableID string
	Scope   ScopeID
	Count   int
}

// RollResult is the rolled outcome of one request.
type RollResult struct {
	RollID  RollID
	TableID string
	Scope   ScopeID
	Items   []ItemID
	Seq     uint64
}

// RollTrace explains how one roll was produced.
type RollTrace struct {
	RollID        RollID
	Seq           uint64
	Items         []ItemID
	SkippedGroups []GroupID
	Rolled        bool
}

// DropRoll rolls from a fixed set of drop tables.
type DropRoll struct {
	seed uint64
}

// DropRoller is the exported name DropRoll is published under.
type DropRoller = DropRoll

// NewDropRoller indexes the given tables and seeds the random stream.
func NewDropRoller(tables []DropTable, seed uint64) *DropRoller {
	return &DropRoller{seed: seed}
}

// Roll draws one request from its table.
func (r *DropRoller) Roll(req RollRequest) (RollResult, error) {
	return RollResult{}, errNotImplemented
}

// RollBatch draws every request in order or rejects the whole batch.
func (r *DropRoller) RollBatch(reqs []RollRequest) ([]RollResult, error) {
	return nil, errNotImplemented
}

// Explain returns the trace of one stored roll.
func (r *DropRoller) Explain(rollID RollID) RollTrace {
	return RollTrace{}
}

// ApplyGuarantee moves the guarantee counter of one group and returns it.
func (r *DropRoller) ApplyGuarantee(group GroupID, counter int) int {
	return 0
}

// Verify checks one result against its stored trace.
func (r *DropRoller) Verify(result RollResult) error {
	return errNotImplemented
}

// Reset drops the stored rolls of one scope.
func (r *DropRoller) Reset(scope ScopeID) error {
	return errNotImplemented
}

// Tables lists the table ids in registration order.
func (r *DropRoller) Tables() []string {
	return nil
}

// Seq returns the number of random stream steps already consumed.
func (r *DropRoller) Seq() uint64 {
	return 0
}

// ScopeCount returns how many rolls are stored for one scope.
func (r *DropRoller) ScopeCount(scope ScopeID) int {
	return 0
}

// Guarantee reads the guarantee counter of one group.
func (r *DropRoller) Guarantee(group GroupID) int {
	return 0
}

// Entries returns a copy of one table.
func (r *DropRoller) Entries(table string) ([]DropEntry, error) {
	return nil, errNotImplemented
}

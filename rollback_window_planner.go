// Package task plans and replays rollbacks for a frame-synchronised combat
// session: input confirmation, rollback decisions, digest and snapshots.
package task

import "errors"

// errNotImplemented marks behaviour that is still missing.
var errNotImplemented = errors.New("not implemented")

// Errors reported by a rollback window session.
var (
	ErrBadConfig      = errors.New("window config is invalid")
	ErrFrameConfirmed = errors.New("frame is already confirmed")
	ErrInputConflict  = errors.New("input conflicts with the stored record")
	ErrFrameFull      = errors.New("frame input capacity is exhausted")
	ErrBadRange       = errors.New("replay range is invalid")
	ErrBadSnapshot    = errors.New("session snapshot is invalid")
)

// SessionID identifies one frame-synchronised combat session.
type SessionID string

// FrameNo is a logical frame number inside one session.
type FrameNo uint64

// PlayerID identifies one player inside a session.
type PlayerID string

// Command is one player command applied on one frame.
type Command struct {
	Op    string
	Value int
}

// WindowConfig configures one rollback window session.
type WindowConfig struct {
	MaxRollback       int
	MaxInputsPerFrame int
	Quota             int
	SnapshotEvery     int
}

// SessionState is the lifecycle state of one session.
type SessionState string

// Session lifecycle states.
const (
	StateCollecting  SessionState = "collecting"
	StateConfirmed   SessionState = "confirmed"
	StateRollingBack SessionState = "rolling_back"
)

// Reasons reported by RollbackPlan when no rollback is scheduled.
const (
	ReasonZeroLength        = "zero-length"
	ReasonAlreadyRolledBack = "already-rolled-back"
	ReasonQuotaExhausted    = "quota-exhausted"
)

// InputRecord is one stored player input.
type InputRecord struct {
	Frame  FrameNo
	Player PlayerID
	Cmd    Command
}

// RollbackPlan describes the frame range a rollback has to replay.
type RollbackPlan struct {
	From     FrameNo
	To       FrameNo
	Radius   int
	Degraded bool
	Reason   string
}

// Snapshot is the serialisable state of one session.
type Snapshot struct {
	Session   SessionID
	Frame     FrameNo
	Digest    uint64
	State     SessionState
	Inputs    []InputRecord
	QuotaLeft int
}

// RollbackWindow holds the input log and rollback bookkeeping of one session.
type RollbackWindow struct {
	cfg WindowConfig
}

// Session is the exported name RollbackWindow is published under.
type Session = RollbackWindow

// OpenSession validates the configuration and opens one session.
func OpenSession(id SessionID, cfg WindowConfig) (*Session, error) {
	return &Session{cfg: cfg}, errNotImplemented
}

// PushInput records one player command on one frame.
func (s *Session) PushInput(frame FrameNo, player PlayerID, cmd Command) error {
	return errNotImplemented
}

// Confirm marks every frame up to frame as confirmed and returns the newly
// confirmed frame count.
func (s *Session) Confirm(frame FrameNo) int {
	return 0
}

// PlanRollback decides which frame range a late input forces to replay.
func (s *Session) PlanRollback(recvFrame FrameNo) (RollbackPlan, bool) {
	return RollbackPlan{}, false
}

// Replay walks from..to in ascending order and calls apply on every frame.
func (s *Session) Replay(from, to FrameNo, apply func(FrameNo) error) error {
	return errNotImplemented
}

// Digest returns the input digest of one frame.
func (s *Session) Digest(frame FrameNo) uint64 {
	return 0
}

// QuotaLeft returns the rollback budget still available.
func (s *Session) QuotaLeft() int {
	return 0
}

// State returns the current session state.
func (s *Session) State() SessionState {
	return ""
}

// InputCount returns how many inputs are stored for one frame.
func (s *Session) InputCount(frame FrameNo) int {
	return 0
}

// Confirmed returns the highest confirmed frame.
func (s *Session) Confirmed() FrameNo {
	return 0
}

// Snapshot captures the confirmed state of the session.
func (s *Session) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore loads a snapshot into the session.
func (s *Session) Restore(snap Snapshot) error {
	return errNotImplemented
}

// ID returns the session id.
func (s *Session) ID() SessionID {
	return ""
}

// Package task judges the liveness of tunnel peers from the heartbeats they
// send and grades their state into live, suspect and dead.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that is still missing.
var errNotImplemented = errors.New("not implemented")

// Errors reported by Judge.
var (
	ErrBadPeer     = errors.New("peer id is empty")
	ErrPeerExists  = errors.New("peer is already registered")
	ErrUnknownPeer = errors.New("peer is not registered")
	ErrStaleSeq    = errors.New("heartbeat sequence is not newer")
	ErrBadSnapshot = errors.New("liveness snapshot is invalid")
)

// LivenessState grades how alive one peer is.
type LivenessState string

// States a peer can sit in.
const (
	StateLive    LivenessState = "live"
	StateSuspect LivenessState = "suspect"
	StateDead    LivenessState = "dead"
)

// Valid reports whether the value is one of the known states.
func (s LivenessState) Valid() bool {
	return false
}

// PeerID identifies one tunnel peer.
type PeerID string

// JudgeLimits configures one liveness judge.
type JudgeLimits struct {
	Interval     time.Duration `json:"interval"`
	SuspectAfter int           `json:"suspect_after"`
	FailAfter    int           `json:"fail_after"`
	RecoverBeats int           `json:"recover_beats"`
	MaxPeers     int           `json:"max_peers"`
}

// PeerLiveness is the restorable state of one peer.
type PeerLiveness struct {
	Peer        PeerID        `json:"peer"`
	State       LivenessState `json:"state"`
	LastSeq     uint64        `json:"last_seq"`
	LastBeat    int64         `json:"last_beat"`
	OKStreak    int           `json:"ok_streak"`
	MissedBeats int           `json:"missed_beats"`
}

// Judge tracks the liveness of every registered peer.
type Judge struct {
	cfg JudgeLimits
}

// NewJudge builds a judge with the given limits.
func NewJudge(cfg JudgeLimits) *Judge {
	return &Judge{cfg: cfg}
}

// Register adds one peer to the table.
func (j *Judge) Register(peer PeerID) error {
	return errNotImplemented
}

// Beat folds one heartbeat into the state of a peer.
func (j *Judge) Beat(peer PeerID, seq uint64, now time.Time) (LivenessState, error) {
	return "", errNotImplemented
}

// Evaluate grades the liveness of a peer at the given instant.
func (j *Judge) Evaluate(peer PeerID, now time.Time) LivenessState {
	return ""
}

// Suspect reports whether the peer sits in the suspect state.
func (j *Judge) Suspect(peer PeerID) bool {
	return false
}

// Fail reports whether the peer sits in the dead state.
func (j *Judge) Fail(peer PeerID) bool {
	return false
}

// Recover reports whether the peer is live again after the recovery streak.
func (j *Judge) Recover(peer PeerID) bool {
	return false
}

// State reads the current state of a peer.
func (j *Judge) State(peer PeerID) LivenessState {
	return ""
}

// IntervalSince reports how long ago the last heartbeat of a peer arrived.
func (j *Judge) IntervalSince(peer PeerID, now time.Time) time.Duration {
	return 0
}

// Peers lists the registered peers.
func (j *Judge) Peers() []PeerID {
	return nil
}

// Drop removes one peer from the table.
func (j *Judge) Drop(peer PeerID) bool {
	return false
}

// Evicted reports how many peers were pushed out by the table cap.
func (j *Judge) Evicted() int {
	return 0
}

// Snapshot copies the state of every peer.
func (j *Judge) Snapshot() ([]PeerLiveness, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole table with a snapshot, all or nothing.
func (j *Judge) Restore(states []PeerLiveness) error {
	return errNotImplemented
}

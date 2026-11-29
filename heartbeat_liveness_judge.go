// Package task judges the liveness of tunnel peers from the heartbeats they
// send and grades their state into live, suspect and dead.
package task

import (
	"errors"
	"sort"
	"sync"
	"time"
)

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
	switch s {
	case StateLive, StateSuspect, StateDead:
		return true
	default:
		return false
	}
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
	mu      sync.RWMutex
	cfg     JudgeLimits
	peers   map[PeerID]*peerEntry
	evicted int
}

// peerEntry holds the whole runtime state of one peer. Every field is only
// read or replaced while Judge.mu is held, so a peer never publishes a mix of
// generations.
type peerEntry struct {
	state     LivenessState
	lastSeq   uint64
	lastBeat  int64
	okStreak  int
	missed    int
	beatSeen  bool
	recovered bool
}

// NewJudge builds a judge with the given limits.
func NewJudge(cfg JudgeLimits) *Judge {
	return &Judge{
		cfg:   cfg,
		peers: make(map[PeerID]*peerEntry),
	}
}

// Register adds one peer to the table.
func (j *Judge) Register(peer PeerID) error {
	if peer == "" {
		return ErrBadPeer
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if _, ok := j.peers[peer]; ok {
		return ErrPeerExists
	}
	if j.cfg.MaxPeers > 0 && len(j.peers) >= j.cfg.MaxPeers {
		j.evictOldestLocked()
	}
	j.peers[peer] = &peerEntry{state: StateSuspect}
	return nil
}

// Beat folds one heartbeat into the state of a peer.
func (j *Judge) Beat(peer PeerID, seq uint64, now time.Time) (LivenessState, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	entry, ok := j.peers[peer]
	if !ok {
		return "", ErrUnknownPeer
	}
	if entry.beatSeen && !seqNewer(seq, entry.lastSeq) {
		return entry.state, ErrStaleSeq
	}
	entry.beatSeen = true
	entry.lastSeq = seq
	entry.lastBeat = now.UnixNano()
	entry.okStreak++
	entry.missed = 0
	if entry.state == StateDead {
		if entry.okStreak >= j.cfg.RecoverBeats {
			entry.state = StateLive
			entry.recovered = true
		}
	} else {
		entry.state = StateLive
	}
	return entry.state, nil
}

// Evaluate grades the liveness of a peer at the given instant.
func (j *Judge) Evaluate(peer PeerID, now time.Time) LivenessState {
	j.mu.Lock()
	defer j.mu.Unlock()
	entry, ok := j.peers[peer]
	if !ok {
		return StateDead
	}
	if !entry.beatSeen || j.cfg.Interval <= 0 {
		return entry.state
	}
	elapsed := now.UnixNano() - entry.lastBeat
	if elapsed < 0 {
		elapsed = 0
	}
	missed := int(elapsed / int64(j.cfg.Interval))
	entry.missed = missed
	switch {
	case missed >= j.cfg.FailAfter:
		entry.state = StateDead
		entry.recovered = false
		entry.okStreak = 0
	case missed >= j.cfg.SuspectAfter:
		if entry.state != StateDead {
			entry.state = StateSuspect
		}
		entry.okStreak = 0
	}
	return entry.state
}

// Suspect reports whether the peer sits in the suspect state.
func (j *Judge) Suspect(peer PeerID) bool {
	j.mu.RLock()
	defer j.mu.RUnlock()
	entry, ok := j.peers[peer]
	return ok && entry.state == StateSuspect
}

// Fail reports whether the peer sits in the dead state.
func (j *Judge) Fail(peer PeerID) bool {
	j.mu.RLock()
	defer j.mu.RUnlock()
	entry, ok := j.peers[peer]
	return !ok || entry.state == StateDead
}

// Recover reports whether the peer is live again after the recovery streak.
func (j *Judge) Recover(peer PeerID) bool {
	j.mu.RLock()
	defer j.mu.RUnlock()
	entry, ok := j.peers[peer]
	return ok && entry.recovered
}

// State reads the current state of a peer.
func (j *Judge) State(peer PeerID) LivenessState {
	j.mu.RLock()
	defer j.mu.RUnlock()
	entry, ok := j.peers[peer]
	if !ok {
		return StateDead
	}
	return entry.state
}

// IntervalSince reports how long ago the last heartbeat of a peer arrived.
func (j *Judge) IntervalSince(peer PeerID, now time.Time) time.Duration {
	j.mu.RLock()
	defer j.mu.RUnlock()
	entry, ok := j.peers[peer]
	if !ok || !entry.beatSeen {
		return 0
	}
	return time.Duration(now.UnixNano() - entry.lastBeat)
}

// Peers lists the registered peers.
func (j *Judge) Peers() []PeerID {
	j.mu.RLock()
	defer j.mu.RUnlock()
	peers := make([]PeerID, 0, len(j.peers))
	for peer := range j.peers {
		peers = append(peers, peer)
	}
	sort.Slice(peers, func(i, k int) bool { return peers[i] < peers[k] })
	return peers
}

// Drop removes one peer from the table.
func (j *Judge) Drop(peer PeerID) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if _, ok := j.peers[peer]; !ok {
		return false
	}
	delete(j.peers, peer)
	return true
}

// Evicted reports how many peers were pushed out by the table cap.
func (j *Judge) Evicted() int {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.evicted
}

// Snapshot copies the state of every peer.
func (j *Judge) Snapshot() ([]PeerLiveness, error) {
	j.mu.RLock()
	defer j.mu.RUnlock()
	snap := make([]PeerLiveness, 0, len(j.peers))
	for peer, entry := range j.peers {
		snap = append(snap, PeerLiveness{
			Peer:        peer,
			State:       entry.state,
			LastSeq:     entry.lastSeq,
			LastBeat:    entry.lastBeat,
			OKStreak:    entry.okStreak,
			MissedBeats: entry.missed,
		})
	}
	sort.Slice(snap, func(i, k int) bool { return snap[i].Peer < snap[k].Peer })
	return snap, nil
}

// Restore replaces the whole table with a snapshot, all or nothing.
func (j *Judge) Restore(states []PeerLiveness) error {
	next := make(map[PeerID]*peerEntry, len(states))
	for _, item := range states {
		if item.Peer == "" || !item.State.Valid() || item.OKStreak < 0 || item.MissedBeats < 0 {
			return ErrBadSnapshot
		}
		if _, dup := next[item.Peer]; dup {
			return ErrBadSnapshot
		}
		next[item.Peer] = &peerEntry{
			state:    item.State,
			lastSeq:  item.LastSeq,
			lastBeat: item.LastBeat,
			okStreak: item.OKStreak,
			missed:   item.MissedBeats,
			beatSeen: item.LastBeat != 0,
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.peers = next
	return nil
}

// seqNewer reports whether seq is strictly newer than last using modular
// unsigned arithmetic, so a counter that wraps back to 0 keeps advancing.
func seqNewer(seq, last uint64) bool {
	return int64(seq-last) > 0
}

// evictOldestLocked removes the peer whose last heartbeat is furthest in the
// past. Peers that never sent a heartbeat keep a zero timestamp and lose first;
// ties break on the peer id so the choice is deterministic.
func (j *Judge) evictOldestLocked() {
	var victim PeerID
	var oldest int64
	for peer, entry := range j.peers {
		if victim == "" || entry.lastBeat < oldest ||
			(entry.lastBeat == oldest && peer < victim) {
			victim = peer
			oldest = entry.lastBeat
		}
	}
	if victim != "" {
		delete(j.peers, victim)
		j.evicted++
	}
}

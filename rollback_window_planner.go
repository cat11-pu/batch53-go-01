// Package task plans and replays rollbacks for a frame-synchronised combat
// session: input confirmation, rollback decisions, digest and snapshots.
package task

import (
	"encoding/binary"
	"errors"
	"sort"
	"sync"
)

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

const (
	fnvOffset64 = uint64(14695981039346656037)
	fnvPrime64  = uint64(1099511628211)
)

// RollbackWindow holds the input log and rollback bookkeeping of one session.
type RollbackWindow struct {
	mu sync.Mutex

	id    SessionID
	cfg   WindowConfig
	state SessionState

	confirmed FrameNo
	quota     int

	inputs      map[FrameNo][]InputRecord
	pending     []InputRecord
	rolledBack  map[FrameNo]struct{}
	keyframes   map[FrameNo]uint64
	replaying   bool
	snapshotAt  FrameNo
	snapshotSum uint64
	hasSnapSum  bool
}

// Session is the exported name RollbackWindow is published under.
type Session = RollbackWindow

// OpenSession validates the configuration and opens one session.
func OpenSession(id SessionID, cfg WindowConfig) (*Session, error) {
	if id == "" || cfg.MaxRollback <= 0 || cfg.MaxInputsPerFrame <= 0 ||
		cfg.Quota < 0 || cfg.SnapshotEvery < 0 {
		return nil, ErrBadConfig
	}

	s := &Session{
		id:         id,
		cfg:        cfg,
		state:      StateCollecting,
		quota:      cfg.Quota,
		inputs:     make(map[FrameNo][]InputRecord),
		rolledBack: make(map[FrameNo]struct{}),
		keyframes:  make(map[FrameNo]uint64),
	}
	if cfg.SnapshotEvery > 0 {
		s.addKeyframeLocked(0)
	}
	return s, nil
}

// PushInput records one player command on one frame.
func (s *Session) PushInput(frame FrameNo, player PlayerID, cmd Command) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if frame <= s.confirmed {
		return ErrFrameConfirmed
	}

	records := s.inputs[frame]
	if stored, ok := findInput(records, player); ok {
		if stored.Cmd == cmd {
			return nil
		}
		return ErrInputConflict
	}
	if stored, ok := findPendingInput(s.pending, frame, player); ok {
		if stored.Cmd == cmd {
			return nil
		}
		return ErrInputConflict
	}

	count := len(records)
	if s.replaying {
		count += countPendingFrame(s.pending, frame)
	}
	if count >= s.cfg.MaxInputsPerFrame {
		return ErrFrameFull
	}

	record := InputRecord{Frame: frame, Player: player, Cmd: cmd}
	if s.replaying {
		s.pending = append(s.pending, record)
		return nil
	}
	s.inputs[frame] = append(records, record)
	return nil
}

// Confirm marks every frame up to frame as confirmed and returns the newly
// confirmed frame count.
func (s *Session) Confirm(frame FrameNo) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	if frame <= s.confirmed {
		return 0
	}

	old := s.confirmed
	s.confirmed = frame
	if s.state == StateCollecting {
		s.state = StateConfirmed
	}
	if s.cfg.SnapshotEvery > 0 {
		s.addKeyframesLocked(old, frame)
		s.evictKeyframesLocked()
	}
	return frameCountToInt(uint64(frame) - uint64(old))
}

// PlanRollback decides which frame range a late input forces to replay.
func (s *Session) PlanRollback(recvFrame FrameNo) (RollbackPlan, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if recvFrame == s.confirmed {
		return RollbackPlan{
			From:   recvFrame,
			To:     s.confirmed,
			Radius: 0,
			Reason: ReasonZeroLength,
		}, false
	}
	if recvFrame > s.confirmed {
		return RollbackPlan{From: recvFrame, To: s.confirmed}, false
	}

	radius := frameCountToInt(uint64(s.confirmed) - uint64(recvFrame))
	if _, rolled := s.rolledBack[recvFrame]; rolled {
		return RollbackPlan{
			From:   recvFrame,
			To:     s.confirmed,
			Radius: radius,
			Reason: ReasonAlreadyRolledBack,
		}, false
	}
	if s.state == StateRollingBack {
		return RollbackPlan{From: recvFrame, To: s.confirmed, Radius: radius}, false
	}
	if s.quota <= 0 {
		return RollbackPlan{
			From:   recvFrame,
			To:     s.confirmed,
			Radius: radius,
			Reason: ReasonQuotaExhausted,
		}, false
	}

	degraded := radius > s.cfg.MaxRollback
	if !degraded && s.cfg.SnapshotEvery > 0 && !s.hasKeyframeAtOrBeforeLocked(recvFrame) {
		degraded = true
	}

	to := s.confirmed
	if degraded {
		limit := uint64(recvFrame) + uint64(s.cfg.MaxRollback)
		if limit < uint64(recvFrame) || limit > uint64(s.confirmed) {
			to = s.confirmed
		} else {
			to = FrameNo(limit)
		}
	}

	plan := RollbackPlan{
		From:     recvFrame,
		To:       to,
		Radius:   radius,
		Degraded: degraded,
	}
	s.rolledBack[recvFrame] = struct{}{}
	s.quota--
	s.state = StateRollingBack
	return plan, true
}

// Replay walks from..to in ascending order and calls apply on every frame.
func (s *Session) Replay(from, to FrameNo, apply func(FrameNo) error) error {
	if apply == nil {
		return ErrBadRange
	}

	s.mu.Lock()
	if s.state != StateRollingBack || s.replaying || from > to || to > s.confirmed {
		s.mu.Unlock()
		return ErrBadRange
	}
	s.replaying = true
	s.mu.Unlock()

	defer s.finishReplay()

	for frame := from; ; frame++ {
		if err := apply(frame); err != nil {
			return err
		}
		if frame == to {
			break
		}
	}
	return nil
}

// Digest returns the input digest of one frame.
func (s *Session) Digest(frame FrameNo) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.digestLocked(frame)
}

// QuotaLeft returns the rollback budget still available.
func (s *Session) QuotaLeft() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.quota
}

// State returns the current session state.
func (s *Session) State() SessionState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// InputCount returns how many inputs are stored for one frame.
func (s *Session) InputCount(frame FrameNo) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.inputs[frame])
}

// Confirmed returns the highest confirmed frame.
func (s *Session) Confirmed() FrameNo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.confirmed
}

// Snapshot captures the confirmed state of the session.
func (s *Session) Snapshot() (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	digest := s.digestLocked(s.confirmed)
	s.snapshotAt = s.confirmed
	s.snapshotSum = digest
	s.hasSnapSum = true

	return Snapshot{
		Session:   s.id,
		Frame:     s.confirmed,
		Digest:    digest,
		State:     s.state,
		Inputs:    s.inputsThroughLocked(s.confirmed),
		QuotaLeft: s.quota,
	}, nil
}

// Restore loads a snapshot into the session.
func (s *Session) Restore(snap Snapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.replaying || !s.validSnapshotLocked(snap) {
		return ErrBadSnapshot
	}

	inputs := make(map[FrameNo][]InputRecord)
	for _, record := range snap.Inputs {
		inputs[record.Frame] = append(inputs[record.Frame], record)
	}

	s.state = snap.State
	s.confirmed = snap.Frame
	s.quota = snap.QuotaLeft
	s.inputs = inputs
	s.pending = nil
	s.rolledBack = make(map[FrameNo]struct{})
	s.replaying = false
	s.snapshotAt = snap.Frame
	s.snapshotSum = snap.Digest
	s.hasSnapSum = true
	s.rebuildKeyframesLocked()
	return nil
}

// ID returns the session id.
func (s *Session) ID() SessionID {
	return s.id
}

func findInput(records []InputRecord, player PlayerID) (InputRecord, bool) {
	for _, record := range records {
		if record.Player == player {
			return record, true
		}
	}
	return InputRecord{}, false
}

func findPendingInput(records []InputRecord, frame FrameNo, player PlayerID) (InputRecord, bool) {
	for _, record := range records {
		if record.Frame == frame && record.Player == player {
			return record, true
		}
	}
	return InputRecord{}, false
}

func countPendingFrame(records []InputRecord, frame FrameNo) int {
	count := 0
	for _, record := range records {
		if record.Frame == frame {
			count++
		}
	}
	return count
}

func frameCountToInt(count uint64) int {
	maxInt := uint64(^uint(0) >> 1)
	if count > maxInt {
		return int(maxInt)
	}
	return int(count)
}

func digestBytes(sum uint64, data []byte) uint64 {
	for _, b := range data {
		sum ^= uint64(b)
		sum *= fnvPrime64
	}
	return sum
}

func digestUint64(sum uint64, value uint64) uint64 {
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], value)
	return digestBytes(sum, buf[:])
}

func digestString(sum uint64, value string) uint64 {
	sum = digestUint64(sum, uint64(len(value)))
	return digestBytes(sum, []byte(value))
}

func digestRecord(sum uint64, record InputRecord) uint64 {
	sum = digestUint64(sum, uint64(record.Frame))
	sum = digestString(sum, string(record.Player))
	sum = digestString(sum, record.Cmd.Op)
	return digestUint64(sum, uint64(int64(record.Cmd.Value)))
}

func (s *Session) digestLocked(frame FrameNo) uint64 {
	anchor, sum, ok := s.digestAnchorLocked(frame)
	if !ok {
		anchor = 0
		sum = fnvOffset64
	}

	for _, record := range s.inputsThroughLocked(frame) {
		if ok && record.Frame <= anchor {
			continue
		}
		sum = digestRecord(sum, record)
	}
	return sum
}

func (s *Session) digestAnchorLocked(frame FrameNo) (FrameNo, uint64, bool) {
	var anchor FrameNo
	var sum uint64
	found := false
	if s.hasSnapSum && s.snapshotAt <= frame {
		anchor = s.snapshotAt
		sum = s.snapshotSum
		found = true
	}
	for keyframe, digest := range s.keyframes {
		if keyframe > frame || (found && keyframe <= anchor) {
			continue
		}
		anchor = keyframe
		sum = digest
		found = true
	}
	return anchor, sum, found
}

func (s *Session) inputsThroughLocked(frame FrameNo) []InputRecord {
	records := make([]InputRecord, 0)
	for storedFrame, frameRecords := range s.inputs {
		if storedFrame > frame {
			continue
		}
		records = append(records, frameRecords...)
	}
	sort.SliceStable(records, func(i, j int) bool {
		return records[i].Frame < records[j].Frame
	})
	return records
}

func (s *Session) addKeyframeLocked(frame FrameNo) {
	if _, exists := s.keyframes[frame]; exists {
		return
	}
	s.keyframes[frame] = s.digestLocked(frame)
}

func (s *Session) addKeyframesLocked(old, current FrameNo) {
	every := FrameNo(s.cfg.SnapshotEvery)
	if every == 0 {
		return
	}

	first := old - old%every + every
	if first < old {
		return
	}
	if current > FrameNo(s.cfg.MaxRollback) {
		cutoff := current - FrameNo(s.cfg.MaxRollback)
		if first < cutoff {
			first = cutoff
			if remainder := cutoff % every; remainder != 0 {
				first += every - remainder
			}
			if first < cutoff {
				return
			}
		}
	}
	for keyframe := first; keyframe <= current; {
		s.addKeyframeLocked(keyframe)
		if current-keyframe < every {
			break
		}
		keyframe += every
	}
}

func (s *Session) rebuildKeyframesLocked() {
	s.keyframes = make(map[FrameNo]uint64)
	if s.cfg.SnapshotEvery <= 0 {
		return
	}

	every := FrameNo(s.cfg.SnapshotEvery)
	start := FrameNo(0)
	if s.confirmed > FrameNo(s.cfg.MaxRollback) {
		start = s.confirmed - FrameNo(s.cfg.MaxRollback)
		if remainder := start % every; remainder != 0 {
			start += every - remainder
		}
		if start < s.confirmed-FrameNo(s.cfg.MaxRollback) {
			return
		}
	} else {
		s.addKeyframeLocked(0)
		start = every
	}
	for keyframe := start; keyframe <= s.confirmed; {
		s.addKeyframeLocked(keyframe)
		if s.confirmed-keyframe < every {
			break
		}
		keyframe += every
	}
	s.evictKeyframesLocked()
}

func (s *Session) evictKeyframesLocked() {
	if uint64(s.confirmed) <= uint64(s.cfg.MaxRollback) {
		return
	}
	cutoff := s.confirmed - FrameNo(s.cfg.MaxRollback)
	for keyframe := range s.keyframes {
		if keyframe < cutoff {
			delete(s.keyframes, keyframe)
		}
	}
}

func (s *Session) hasKeyframeAtOrBeforeLocked(frame FrameNo) bool {
	for keyframe := range s.keyframes {
		if keyframe <= frame {
			return true
		}
	}
	return false
}

func (s *Session) finishReplay() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.replaying {
		return
	}
	s.mergePendingLocked()
	s.replaying = false
	s.state = StateConfirmed
}

func (s *Session) mergePendingLocked() {
	if len(s.pending) == 0 {
		return
	}
	sort.SliceStable(s.pending, func(i, j int) bool {
		return s.pending[i].Frame < s.pending[j].Frame
	})

	for _, record := range s.pending {
		if record.Frame <= s.confirmed {
			continue
		}
		records := s.inputs[record.Frame]
		if _, exists := findInput(records, record.Player); exists {
			continue
		}
		if len(records) >= s.cfg.MaxInputsPerFrame {
			continue
		}
		s.inputs[record.Frame] = append(records, record)
	}
	s.pending = nil
}

func (s *Session) validSnapshotLocked(snap Snapshot) bool {
	if snap.Session != s.id {
		return false
	}
	switch snap.State {
	case StateCollecting, StateConfirmed, StateRollingBack:
	default:
		return false
	}
	if snap.Frame == 0 && (snap.State != StateCollecting || len(snap.Inputs) > 0) {
		return false
	}
	if snap.QuotaLeft < 0 || snap.QuotaLeft > s.cfg.Quota {
		return false
	}

	var previousFrame FrameNo
	for i, record := range snap.Inputs {
		if record.Frame == 0 || record.Frame > snap.Frame {
			return false
		}
		if i > 0 && record.Frame < previousFrame {
			return false
		}

		count := 1
		for j := i - 1; j >= 0 && snap.Inputs[j].Frame == record.Frame; j-- {
			if snap.Inputs[j].Player == record.Player {
				return false
			}
			count++
		}
		if count > s.cfg.MaxInputsPerFrame {
			return false
		}
		previousFrame = record.Frame
	}
	return true
}

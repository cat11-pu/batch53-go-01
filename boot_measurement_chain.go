// Package task advances a boot measurement chain stage by stage: events are
// folded into platform configuration registers in sequence order, every stage
// gate replays the matching register, and the event log survives a restart
// through a snapshot.
package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

// Errors reported by the chain.
var (
	ErrBadPCR              = errors.New("pcr index is out of range")
	ErrBadSeq              = errors.New("event sequence is not usable")
	ErrSeqGap              = errors.New("event sequence has a gap")
	ErrSeqConflict         = errors.New("event sequence was already used")
	ErrOutOfOrder          = errors.New("event sequence is behind the log")
	ErrBadDigest           = errors.New("digest is not a sha256 hex string")
	ErrLogFull             = errors.New("measurement log is full")
	ErrUntrusted           = errors.New("measurement chain is not trustworthy")
	ErrBadStage            = errors.New("stage name is not usable")
	ErrDuplicateExpect     = errors.New("stage already has an expectation")
	ErrUnknownStage        = errors.New("stage has no expectation")
	ErrMeasurementMismatch = errors.New("stage measurement does not match")
	ErrStageBlocked        = errors.New("an earlier stage has not passed")
	ErrNotGated            = errors.New("stage has not passed its gate")
	ErrSnapshotCorrupt     = errors.New("measurement snapshot is corrupt")
	ErrClosed              = errors.New("chain is closed")
)

const (
	zeroDigestHex = "0000000000000000000000000000000000000000000000000000000000000000"
	snapshotMagic = "BMC1"
)

// Digest is a sha256 value in lowercase hex.
type Digest string

// PcrEvent is one measurement event.
type PcrEvent struct {
	Seq    uint64
	PCR    int
	Stage  string
	Type   string
	Digest Digest
	At     time.Time
}

// Config bounds the registers and the event log.
type Config struct {
	PCRs      int
	MaxEvents int
}

// Report is the attestation of one gated stage.
type Report struct {
	Stage    string
	PCR      int
	Value    Digest
	Events   int
	Verified bool
}

// Status is the observable state of the chain.
type Status struct {
	Events    int
	Stages    int
	Gated     string
	FirstBad  uint64
	Blocked   bool
	Untrusted bool
}

type stageExpectation struct {
	Stage  string `json:"stage"`
	Digest Digest `json:"digest"`
}

type snapshotData struct {
	Config    Config             `json:"config"`
	PCRs      []Digest           `json:"pcrs"`
	Events    []PcrEvent         `json:"events"`
	Stages    []stageExpectation `json:"stages"`
	Gates     []Report           `json:"gates"`
	FirstBad  uint64             `json:"first_bad"`
	Blocked   bool               `json:"blocked"`
	Untrusted bool               `json:"untrusted"`
}

// Chain owns the registers, the event log and the stage expectations.
type Chain struct {
	mu sync.RWMutex

	cfg      Config
	regs     []Digest
	events   []PcrEvent
	stages   []stageExpectation
	gates    []Report
	firstBad uint64
	blocked  bool

	untrusted bool
	closed    bool
}

// NewChain builds an empty chain with the given bounds.
func NewChain(cfg Config) *Chain {
	if cfg.PCRs < 0 {
		cfg.PCRs = 0
	}
	if cfg.MaxEvents < 0 {
		cfg.MaxEvents = 0
	}
	regs := make([]Digest, cfg.PCRs)
	for i := range regs {
		regs[i] = Digest(zeroDigestHex)
	}
	return &Chain{cfg: cfg, regs: regs}
}

// Extend folds one event into one register.
func (c *Chain) Extend(pcr int, ev PcrEvent) (Digest, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return "", ErrClosed
	}
	if c.untrusted {
		return "", ErrUntrusted
	}
	if pcr < 0 || pcr >= len(c.regs) {
		return "", ErrBadPCR
	}

	digest, err := normalizeDigest(ev.Digest)
	if err != nil {
		return "", err
	}

	// The argument is authoritative for the register and is also recorded in
	// the event so Events can filter it without trusting a second copy.
	ev.PCR = pcr
	ev.Digest = digest

	maxSeq := uint64(len(c.events))
	if ev.Seq == 0 {
		return "", ErrOutOfOrder
	}
	if ev.Seq <= maxSeq {
		stored := c.events[ev.Seq-1]
		if sameEvent(stored, ev) {
			return c.regs[pcr], nil
		}
		return "", ErrSeqConflict
	}
	if ev.Seq != maxSeq+1 {
		return "", ErrSeqGap
	}
	if len(c.events) >= c.cfg.MaxEvents {
		c.untrusted = true
		return "", ErrLogFull
	}

	next := extendDigest(c.regs[pcr], digest)
	c.regs[pcr] = next
	c.events = append(c.events, ev)
	return next, nil
}

// Expect registers the expected replay value of one stage.
func (c *Chain) Expect(stage string, d Digest) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return ErrClosed
	}
	if strings.TrimSpace(stage) == "" {
		return ErrBadStage
	}
	for _, expectation := range c.stages {
		if expectation.Stage == stage {
			return ErrDuplicateExpect
		}
	}
	digest, err := normalizeDigest(d)
	if err != nil {
		return err
	}
	c.stages = append(c.stages, stageExpectation{Stage: stage, Digest: digest})
	return nil
}

// Gate checks one stage and opens the next one.
func (c *Chain) Gate(stage string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return ErrClosed
	}
	if c.untrusted {
		return ErrUntrusted
	}

	index := c.stageIndex(stage)
	if index < 0 {
		return ErrUnknownStage
	}
	if index < len(c.gates) {
		return nil
	}
	if index > len(c.gates) {
		c.blocked = true
		return ErrStageBlocked
	}

	pcr, events, lastSeq, err := c.stageStats(stage)
	if err != nil {
		c.blocked = true
		return err
	}
	if c.regs[pcr] != c.stages[index].Digest {
		if c.firstBad == 0 {
			c.firstBad = lastSeq
		}
		c.blocked = true
		return ErrMeasurementMismatch
	}

	c.gates = append(c.gates, Report{
		Stage:    stage,
		PCR:      pcr,
		Value:    c.regs[pcr],
		Events:   events,
		Verified: true,
	})
	// A transient ordering block is cleared by a successful gate. A real
	// mismatch remains visible in FirstBad and keeps the chain blocked.
	c.blocked = c.firstBad != 0
	return nil
}

// Replay folds all events after one sequence number into one digest.
func (c *Chain) Replay(from uint64) (Digest, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.untrusted {
		return "", ErrUntrusted
	}
	if from > uint64(len(c.events)) {
		return "", ErrBadSeq
	}

	current := Digest(zeroDigestHex)
	for _, ev := range c.events {
		if ev.Seq > from {
			current = extendDigest(current, ev.Digest)
		}
	}
	return current, nil
}

// Attest reports the value of one gated stage.
func (c *Chain) Attest(stage string) (Report, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.untrusted {
		return Report{}, ErrUntrusted
	}
	index := c.stageIndex(stage)
	if index < 0 {
		return Report{}, ErrUnknownStage
	}
	if index >= len(c.gates) {
		return Report{}, ErrNotGated
	}
	return c.gates[index], nil
}

// Events returns the last n events of one register, oldest first.
func (c *Chain) Events(pcr int, n int) ([]PcrEvent, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if pcr < 0 || pcr >= len(c.regs) {
		return nil, ErrBadPCR
	}
	if n <= 0 {
		return []PcrEvent{}, nil
	}

	result := make([]PcrEvent, 0, min(n, len(c.events)))
	for i := len(c.events) - 1; i >= 0 && len(result) < n; i-- {
		if c.events[i].PCR == pcr {
			result = append(result, c.events[i])
		}
	}
	for left, right := 0, len(result)-1; left < right; left, right = left+1, right-1 {
		result[left], result[right] = result[right], result[left]
	}
	return result, nil
}

// PCRValue returns the current value of one register.
func (c *Chain) PCRValue(pcr int) Digest {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if pcr < 0 || pcr >= len(c.regs) {
		return Digest(zeroDigestHex)
	}
	return c.regs[pcr]
}

// Status reports the chain state.
func (c *Chain) Status() Status {
	c.mu.RLock()
	defer c.mu.RUnlock()

	gated := ""
	if len(c.gates) > 0 {
		gated = c.gates[len(c.gates)-1].Stage
	}
	return Status{
		Events:    len(c.events),
		Stages:    len(c.stages),
		Gated:     gated,
		FirstBad:  c.firstBad,
		Blocked:   c.blocked,
		Untrusted: c.untrusted,
	}
}

// Untrusted reports whether the log overflowed.
func (c *Chain) Untrusted() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.untrusted
}

// Snapshot serialises the registers, the log and the expectations.
func (c *Chain) Snapshot() ([]byte, error) {
	c.mu.RLock()
	state := snapshotData{
		Config:    c.cfg,
		PCRs:      append([]Digest(nil), c.regs...),
		Events:    append([]PcrEvent(nil), c.events...),
		Stages:    append([]stageExpectation(nil), c.stages...),
		Gates:     append([]Report(nil), c.gates...),
		FirstBad:  c.firstBad,
		Blocked:   c.blocked,
		Untrusted: c.untrusted,
	}
	c.mu.RUnlock()

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}

	data := make([]byte, 0, len(snapshotMagic)+4+len(payload)+sha256.Size)
	data = append(data, snapshotMagic...)
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(payload)))
	data = append(data, length[:]...)
	data = append(data, payload...)
	sum := sha256.Sum256(payload)
	data = append(data, sum[:]...)
	return data, nil
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (c *Chain) Restore(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return ErrClosed
	}

	snap, err := decodeSnapshot(data)
	if err != nil {
		return ErrSnapshotCorrupt
	}
	if snap.Config.PCRs < 0 || snap.Config.MaxEvents < 0 ||
		len(snap.PCRs) != snap.Config.PCRs ||
		len(snap.Events) > snap.Config.MaxEvents {
		return ErrSnapshotCorrupt
	}

	regs := make([]Digest, len(snap.PCRs))
	for i, value := range snap.PCRs {
		digest, err := normalizeDigest(value)
		if err != nil {
			return ErrSnapshotCorrupt
		}
		regs[i] = digest
	}

	events := make([]PcrEvent, len(snap.Events))
	for i, ev := range snap.Events {
		if ev.Seq != uint64(i+1) || ev.PCR < 0 || ev.PCR >= len(regs) {
			return ErrSnapshotCorrupt
		}
		digest, err := normalizeDigest(ev.Digest)
		if err != nil {
			return ErrSnapshotCorrupt
		}
		ev.Digest = digest
		events[i] = ev
	}

	stages := make([]stageExpectation, len(snap.Stages))
	seen := make(map[string]struct{}, len(snap.Stages))
	for i, expectation := range snap.Stages {
		if strings.TrimSpace(expectation.Stage) == "" {
			return ErrSnapshotCorrupt
		}
		if _, exists := seen[expectation.Stage]; exists {
			return ErrSnapshotCorrupt
		}
		digest, err := normalizeDigest(expectation.Digest)
		if err != nil {
			return ErrSnapshotCorrupt
		}
		expectation.Digest = digest
		stages[i] = expectation
		seen[expectation.Stage] = struct{}{}
	}

	if len(snap.Gates) > len(stages) {
		return ErrSnapshotCorrupt
	}
	gates := make([]Report, len(snap.Gates))
	for i, report := range snap.Gates {
		if report.Stage != stages[i].Stage ||
			report.PCR < 0 || report.PCR >= len(regs) ||
			report.Events < 0 || !report.Verified {
			return ErrSnapshotCorrupt
		}
		digest, err := normalizeDigest(report.Value)
		if err != nil {
			return ErrSnapshotCorrupt
		}
		report.Value = digest
		gates[i] = report
	}

	// A checksum-valid snapshot can still describe the crash window where an
	// event was persisted but its register update was not. Never repair that
	// silently: preserve the stored values and poison the restored chain.
	replayed := make([]Digest, len(regs))
	for i := range replayed {
		replayed[i] = Digest(zeroDigestHex)
	}
	for _, ev := range events {
		replayed[ev.PCR] = extendDigest(replayed[ev.PCR], ev.Digest)
	}
	inconsistent := false
	for i := range regs {
		if regs[i] != replayed[i] {
			inconsistent = true
			break
		}
	}

	c.cfg = snap.Config
	c.regs = regs
	c.events = events
	c.stages = stages
	c.gates = gates
	c.firstBad = snap.FirstBad
	c.blocked = snap.Blocked
	c.untrusted = snap.Untrusted || inconsistent
	return nil
}

// Reset clears registers, log and expectations.
func (c *Chain) Reset() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return ErrClosed
	}
	for i := range c.regs {
		c.regs[i] = Digest(zeroDigestHex)
	}
	c.events = nil
	c.stages = nil
	c.gates = nil
	c.firstBad = 0
	c.blocked = false
	c.untrusted = false
	return nil
}

// Close seals the chain against further work.
func (c *Chain) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.closed = true
	return nil
}

func (c *Chain) stageIndex(stage string) int {
	for i := range c.stages {
		if c.stages[i].Stage == stage {
			return i
		}
	}
	return -1
}

func (c *Chain) stageStats(stage string) (int, int, uint64, error) {
	pcr := -1
	events := 0
	var lastSeq uint64
	for _, ev := range c.events {
		if ev.Stage != stage {
			continue
		}
		if pcr < 0 {
			pcr = ev.PCR
		} else if pcr != ev.PCR {
			return 0, 0, 0, ErrBadStage
		}
		events++
		lastSeq = ev.Seq
	}
	if pcr < 0 {
		return 0, 0, 0, ErrBadStage
	}
	return pcr, events, lastSeq, nil
}

func normalizeDigest(d Digest) (Digest, error) {
	s := string(d)
	if len(s) != sha256.Size*2 {
		return "", ErrBadDigest
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') && (ch < 'A' || ch > 'F') {
			return "", ErrBadDigest
		}
	}
	return Digest(strings.ToLower(s)), nil
}

func extendDigest(current, measured Digest) Digest {
	var input [sha256.Size * 2]byte
	_, _ = hex.Decode(input[:sha256.Size], []byte(current))
	_, _ = hex.Decode(input[sha256.Size:], []byte(measured))
	sum := sha256.Sum256(input[:])
	return Digest(hex.EncodeToString(sum[:]))
}

func sameEvent(left, right PcrEvent) bool {
	return left.Seq == right.Seq &&
		left.PCR == right.PCR &&
		left.Stage == right.Stage &&
		left.Type == right.Type &&
		left.Digest == right.Digest &&
		left.At.Equal(right.At)
}

func decodeSnapshot(data []byte) (snapshotData, error) {
	var snap snapshotData
	headerSize := len(snapshotMagic) + 4
	if len(data) < headerSize+sha256.Size {
		return snap, ErrSnapshotCorrupt
	}
	if string(data[:len(snapshotMagic)]) != snapshotMagic {
		return snap, ErrSnapshotCorrupt
	}

	payloadLen := uint64(binary.BigEndian.Uint32(data[len(snapshotMagic):headerSize]))
	expectedLen := uint64(headerSize) + payloadLen + sha256.Size
	if uint64(len(data)) != expectedLen {
		return snap, ErrSnapshotCorrupt
	}

	payload := data[headerSize : headerSize+int(payloadLen)]
	wantSum := data[len(data)-sha256.Size:]
	gotSum := sha256.Sum256(payload)
	if !bytes.Equal(wantSum, gotSum[:]) {
		return snap, ErrSnapshotCorrupt
	}
	if err := json.Unmarshal(payload, &snap); err != nil {
		return snap, ErrSnapshotCorrupt
	}
	return snap, nil
}

// Package task advances a boot measurement chain stage by stage: events are
// folded into platform configuration registers in sequence order, every stage
// gate replays the matching register, and the event log survives a restart
// through a snapshot.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that still needs to be written.
var errNotImplemented = errors.New("not implemented")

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

// Chain owns the registers, the event log and the stage expectations.
type Chain struct {
	cfg Config
}

// NewChain builds an empty chain with the given bounds.
func NewChain(cfg Config) *Chain { return &Chain{cfg: cfg} }

// Extend folds one event into one register.
func (c *Chain) Extend(pcr int, ev PcrEvent) (Digest, error) { return "", errNotImplemented }

// Expect registers the expected replay value of one stage.
func (c *Chain) Expect(stage string, d Digest) error { return errNotImplemented }

// Gate checks one stage and opens the next one.
func (c *Chain) Gate(stage string) error { return errNotImplemented }

// Replay folds all events after one sequence number into one digest.
func (c *Chain) Replay(from uint64) (Digest, error) { return "", errNotImplemented }

// Attest reports the value of one gated stage.
func (c *Chain) Attest(stage string) (Report, error) { return Report{}, errNotImplemented }

// Events returns the last n events of one register, oldest first.
func (c *Chain) Events(pcr int, n int) ([]PcrEvent, error) { return nil, errNotImplemented }

// PCRValue returns the current value of one register.
func (c *Chain) PCRValue(pcr int) Digest { return "" }

// Status reports the chain state.
func (c *Chain) Status() Status { return Status{} }

// Untrusted reports whether the log overflowed.
func (c *Chain) Untrusted() bool { return false }

// Snapshot serialises the registers, the log and the expectations.
func (c *Chain) Snapshot() ([]byte, error) { return nil, errNotImplemented }

// Restore replaces the whole state with a snapshot, all or nothing.
func (c *Chain) Restore(data []byte) error { return errNotImplemented }

// Reset clears registers, log and expectations.
func (c *Chain) Reset() error { return errNotImplemented }

// Close seals the chain against further work.
func (c *Chain) Close() error { return errNotImplemented }

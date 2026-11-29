package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the ledger.
var (
	ErrInvalidGeneration  = errors.New("generation number is invalid")
	ErrGenerationExists   = errors.New("generation already begun")
	ErrGenerationUnknown  = errors.New("generation unknown")
	ErrGenerationSealed   = errors.New("generation already sealed")
	ErrGenerationEvicted  = errors.New("generation evicted")
	ErrGenerationStale    = errors.New("generation is not promotable")
	ErrNoShards           = errors.New("no shards declared")
	ErrShardDuplicate     = errors.New("duplicate or empty shard name")
	ErrShardLimit         = errors.New("shard limit exceeded")
	ErrShardUnknown       = errors.New("shard unknown")
	ErrShardFilesMissing  = errors.New("shard file stamps missing")
	ErrShardsIncomplete   = errors.New("shard digests incomplete")
	ErrBadDigest          = errors.New("shard digest is empty")
	ErrWatermarkRegress   = errors.New("watermark regressed")
	ErrWatermarkShort     = errors.New("watermark below shard count")
	ErrRootMissing        = errors.New("generation root missing")
	ErrTicketInvalid      = errors.New("change ticket invalid")
	ErrTicketMismatch     = errors.New("change ticket generation mismatch")
	ErrDriftUnknown       = errors.New("drift unknown")
	ErrAckDeadline        = errors.New("acknowledge deadline is not in the future")
	ErrDuplicateFileStamp = errors.New("duplicate file stamp in shard")
	ErrFileOutsideShard   = errors.New("file stamp outside shard prefix")
)

// Drift kinds reported by DiffShard.
const (
	DriftAdded   = "added"
	DriftRemoved = "removed"
	DriftChanged = "changed"
)

// Digest is one shard digest as reported by a rescan worker.
type Digest string

// ShardSpec declares one directory shard of a generation.
type ShardSpec struct {
	Name   string
	Prefix string
}

// Root is the sealed root of one generation.
type Root struct {
	Gen      uint64
	Hex      string
	Shards   int
	SealedAt time.Time
}

// FileStamp is the per-file fingerprint recorded for a shard.
type FileStamp struct {
	Path   string
	Size   int64
	Digest Digest
}

// Drift is one difference between a sealed shard and a fresh scan.
type Drift struct {
	ID       string
	Path     string
	Kind     string
	Expected Digest
	Observed Digest
}

// ChangeTicket is the approval document required to promote a generation.
type ChangeTicket struct {
	ID       string
	Gen      uint64
	Operator string
}

// Config bounds the ledger.
type Config struct {
	MaxGenerations int
	ShardLimit     int
	Now            func() time.Time
}

// Ledger publishes file integrity baselines generation by generation.
type Ledger struct {
	cfg Config
	mu  sync.Mutex
}

// BaselineGeneration is the generation-owning handle of the ledger.
type BaselineGeneration = Ledger

// NewLedger creates an empty ledger.
func NewLedger(cfg Config) *Ledger { return &Ledger{cfg: cfg} }

// BeginGeneration opens a generation with the given shard layout.
func (l *Ledger) BeginGeneration(gen uint64, shards []ShardSpec) error {
	return errNotImplemented
}

// PutShardDigest records the digest of one shard of a generation.
func (l *Ledger) PutShardDigest(gen uint64, shard string, d Digest) error {
	return errNotImplemented
}

// PutShardFiles records the per-file stamps of one shard of a generation.
func (l *Ledger) PutShardFiles(gen uint64, shard string, files []FileStamp) error {
	return errNotImplemented
}

// Watermark reports how many shards a rescan worker has finished.
func (l *Ledger) Watermark(gen uint64, done int) error { return errNotImplemented }

// SealGeneration computes and stores the generation root.
func (l *Ledger) SealGeneration(gen uint64) (Root, error) {
	return Root{}, errNotImplemented
}

// Promote makes a sealed generation the current baseline.
func (l *Ledger) Promote(gen uint64, ticket ChangeTicket) error { return errNotImplemented }

// DiffShard compares a fresh file list against a sealed shard.
func (l *Ledger) DiffShard(gen uint64, shard string, files []FileStamp) ([]Drift, error) {
	return nil, errNotImplemented
}

// PendingDrifts lists the drifts of a generation that still need action.
func (l *Ledger) PendingDrifts(gen uint64) []Drift { return nil }

// Acknowledge suppresses one drift until the given deadline.
func (l *Ledger) Acknowledge(driftID string, until time.Time) error {
	return errNotImplemented
}

// RollbackTo makes an older sealed generation current again.
func (l *Ledger) RollbackTo(gen uint64) error { return errNotImplemented }

// Current reports the current baseline generation.
func (l *Ledger) Current() (uint64, bool) { return 0, false }

// Generations lists the retained generations in ascending order.
func (l *Ledger) Generations() []uint64 { return nil }

// Shards lists the shard names of a generation in declaration order.
func (l *Ledger) Shards(gen uint64) []string { return nil }

// ShardDigest reads back the digest recorded for one shard.
func (l *Ledger) ShardDigest(gen uint64, shard string) (Digest, bool) { return "", false }

// Dropped lists the evicted generations in ascending order.
func (l *Ledger) Dropped() []uint64 { return nil }

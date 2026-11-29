// Package task stores revocation entries in time buckets, compacts old entries
// into range revocations, publishes shard manifests and merges shards without
// losing unexpired revocations.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that still has to be written.
var errNotImplemented = errors.New("not implemented")

// Errors returned by the compactor.
var (
	ErrBadEntry     = errors.New("revocation entry is invalid")
	ErrShardFull    = errors.New("shard entry limit reached")
	ErrUnknownShard = errors.New("revocation shard is unknown")
	ErrBadShardList = errors.New("shard list is invalid")
	ErrBadCutoff    = errors.New("compaction cutoff is invalid")
	ErrBadSnapshot  = errors.New("snapshot payload is invalid")
)

// RevocationEntry is one revoked token as reported by an issuer.
type RevocationEntry struct {
	TokenID   string    `json:"token_id"`
	Issuer    string    `json:"issuer"`
	IssuedAt  time.Time `json:"issued_at"`
	RevokedAt time.Time `json:"revoked_at"`
	Reason    string    `json:"reason"`
}

// ShardRef points at one shard generation.
type ShardRef struct {
	ShardID    string `json:"shard_id"`
	Bucket     string `json:"bucket"`
	Count      int    `json:"count"`
	Generation int    `json:"generation"`
}

// ShardRange is one collapsed revocation interval.
type ShardRange struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// ShardStat reports what one compaction changed.
type ShardStat struct {
	ShardID    string `json:"shard_id"`
	Entries    int    `json:"entries"`
	Ranges     int    `json:"ranges"`
	Dropped    int    `json:"dropped"`
	Generation int    `json:"generation"`
}

// Manifest is one published view over a set of shards.
type Manifest struct {
	Version     int        `json:"version"`
	Shards      []ShardRef `json:"shards"`
	Total       int        `json:"total"`
	GeneratedAt time.Time  `json:"generated_at"`
}

// CompactorConfig tunes bucket width and shard capacity.
type CompactorConfig struct {
	ShardCapacity int           `json:"shard_capacity"`
	Bucket        time.Duration `json:"bucket"`
}

// RevocationShardCompactor owns shards, ranges and published manifests.
type RevocationShardCompactor struct {
	cfg CompactorConfig
}

// NewRevocationShardCompactor builds a compactor with the given layout.
func NewRevocationShardCompactor(cfg CompactorConfig) *RevocationShardCompactor {
	return &RevocationShardCompactor{cfg: cfg}
}

// Add stores one revocation entry in the shard of its issue time.
func (c *RevocationShardCompactor) Add(entry RevocationEntry) (ShardRef, error) {
	return ShardRef{}, errNotImplemented
}

// Contains reports whether a token issued at the given time is revoked.
func (c *RevocationShardCompactor) Contains(tokenID string, issuedAt time.Time) (bool, error) {
	return false, errNotImplemented
}

// Compact folds entries issued before the cutoff into one range revocation.
func (c *RevocationShardCompactor) Compact(shardID string, cutoff time.Time) (ShardStat, error) {
	return ShardStat{}, errNotImplemented
}

// Publish stamps a manifest over the listed shards.
func (c *RevocationShardCompactor) Publish(shardIDs []string) (Manifest, error) {
	return Manifest{}, errNotImplemented
}

// Merge folds several shards into one new generation.
func (c *RevocationShardCompactor) Merge(shardIDs []string) (ShardRef, error) {
	return ShardRef{}, errNotImplemented
}

// Shard reads one shard reference.
func (c *RevocationShardCompactor) Shard(shardID string) (ShardRef, bool) {
	return ShardRef{}, false
}

// Shards lists every live shard.
func (c *RevocationShardCompactor) Shards() []ShardRef {
	return nil
}

// Generation reports the current generation of one shard.
func (c *RevocationShardCompactor) Generation(shardID string) (int, error) {
	return 0, errNotImplemented
}

// Total counts the distinct revoked tokens across live shards.
func (c *RevocationShardCompactor) Total() int {
	return 0
}

// Published reads one published manifest.
func (c *RevocationShardCompactor) Published(version int) (Manifest, bool) {
	return Manifest{}, false
}

// Snapshot serialises shards, ranges and published manifests.
func (c *RevocationShardCompactor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (c *RevocationShardCompactor) Restore(data []byte) error {
	return errNotImplemented
}

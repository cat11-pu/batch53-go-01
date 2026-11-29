// Package task stores revocation entries in time buckets, compacts old entries
// into range revocations, publishes shard manifests and merges shards without
// losing unexpired revocations.
package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors returned by the compactor.
var (
	ErrBadEntry     = errors.New("revocation entry is invalid")
	ErrShardFull    = errors.New("shard entry limit reached")
	ErrUnknownShard = errors.New("revocation shard is unknown")
	ErrBadShardList = errors.New("shard list is invalid")
	ErrBadCutoff    = errors.New("compaction cutoff is invalid")
	ErrBadSnapshot  = errors.New("snapshot payload is invalid")
)

const (
	snapshotMagic  = "revocation-shard-compactor"
	snapshotFormat = 1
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

type shardState struct {
	id         string
	generation int
	buckets    map[string]time.Time
	entries    map[string]RevocationEntry
	compacted  map[string]time.Time
	ranges     []ShardRange
	cutoff     time.Time
}

// RevocationShardCompactor owns shards, ranges and published manifests.
type RevocationShardCompactor struct {
	mu            sync.RWMutex
	cfg           CompactorConfig
	shards        map[string]*shardState
	bucketToShard map[string]string
	tokens        map[string]string
	published     map[int]Manifest
	nextVersion   int
	nextMerge     int
}

// NewRevocationShardCompactor builds a compactor with the given layout.
func NewRevocationShardCompactor(cfg CompactorConfig) *RevocationShardCompactor {
	if cfg.Bucket <= 0 {
		cfg.Bucket = 24 * time.Hour
	}
	if cfg.ShardCapacity < 0 {
		cfg.ShardCapacity = 0
	}
	return &RevocationShardCompactor{
		cfg:           cfg,
		shards:        make(map[string]*shardState),
		bucketToShard: make(map[string]string),
		tokens:        make(map[string]string),
		published:     make(map[int]Manifest),
		nextVersion:   1,
		nextMerge:     1,
	}
}

func normalizeToken(token string) string {
	return strings.ToLower(strings.TrimSpace(token))
}

func (c *RevocationShardCompactor) bucketStart(t time.Time) time.Time {
	return t.UTC().Truncate(c.cfg.Bucket)
}

func bucketKey(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func bucketLabel(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func newShard(id string, generation int, bucket time.Time) *shardState {
	key := bucketKey(bucket)
	return &shardState{
		id:         id,
		generation: generation,
		buckets:    map[string]time.Time{key: bucket.UTC()},
		entries:    make(map[string]RevocationEntry),
		compacted:  make(map[string]time.Time),
	}
}

func (s *shardState) minBucket() time.Time {
	var first bool
	var minimum time.Time
	for _, bucket := range s.buckets {
		if !first || bucket.Before(minimum) {
			minimum = bucket
			first = true
		}
	}
	return minimum
}

func (s *shardState) ref() ShardRef {
	return ShardRef{
		ShardID:    s.id,
		Bucket:     bucketLabel(s.minBucket()),
		Count:      len(s.entries),
		Generation: s.generation,
	}
}

// collapseRange keeps the compacted interval exactly as wide as the entries
// that were folded into it. In particular, it never extends to the cutoff, so
// tokens issued after the collapsed entries cannot be revoked by accident.
func (s *shardState) collapseRange() {
	if len(s.compacted) == 0 {
		s.ranges = nil
		return
	}
	var from, to time.Time
	first := true
	for _, issuedAt := range s.compacted {
		if first || issuedAt.Before(from) {
			from = issuedAt
		}
		if first || issuedAt.After(to) {
			to = issuedAt
		}
		first = false
	}
	s.ranges = []ShardRange{{From: from, To: to}}
}

func cloneManifest(m Manifest) Manifest {
	out := m
	out.Shards = append([]ShardRef(nil), m.Shards...)
	return out
}

func (c *RevocationShardCompactor) addToShard(s *shardState, entry RevocationEntry, bucket time.Time) (ShardRef, error) {
	token := entry.TokenID
	if _, ok := s.entries[token]; ok {
		return s.ref(), nil
	}
	if _, ok := s.compacted[token]; ok {
		return s.ref(), nil
	}

	key := bucketKey(bucket)

	if !s.cutoff.IsZero() && entry.IssuedAt.Before(s.cutoff) {
		s.buckets[key] = bucket.UTC()
		c.bucketToShard[key] = s.id
		s.compacted[token] = entry.IssuedAt
		s.collapseRange()
		c.tokens[token] = s.id
		return s.ref(), nil
	}

	if len(s.entries) >= c.cfg.ShardCapacity {
		return ShardRef{}, ErrShardFull
	}
	s.buckets[key] = bucket.UTC()
	c.bucketToShard[key] = s.id
	s.entries[token] = entry
	c.tokens[token] = s.id
	return s.ref(), nil
}

func (c *RevocationShardCompactor) findCompactedShard(issuedAt time.Time) (*shardState, bool) {
	var selected *shardState
	for _, s := range c.shards {
		if s.cutoff.IsZero() || !issuedAt.Before(s.cutoff) {
			continue
		}
		if selected == nil || s.cutoff.Before(selected.cutoff) ||
			(s.cutoff.Equal(selected.cutoff) && s.id < selected.id) {
			selected = s
		}
	}
	return selected, selected != nil
}

// Add stores one revocation entry in the shard of its issue time.
func (c *RevocationShardCompactor) Add(entry RevocationEntry) (ShardRef, error) {
	token := normalizeToken(entry.TokenID)
	if token == "" || entry.IssuedAt.IsZero() || entry.RevokedAt.IsZero() {
		return ShardRef{}, ErrBadEntry
	}
	entry.TokenID = token

	c.mu.Lock()
	defer c.mu.Unlock()

	if shardID, ok := c.tokens[token]; ok {
		if s, exists := c.shards[shardID]; exists {
			return s.ref(), nil
		}
		delete(c.tokens, token)
	}

	bucket := c.bucketStart(entry.IssuedAt)
	key := bucketKey(bucket)
	if shardID, ok := c.bucketToShard[key]; ok {
		if s, exists := c.shards[shardID]; exists {
			return c.addToShard(s, entry, bucket)
		}
		delete(c.bucketToShard, key)
	}

	// A late revocation for a bucket that no longer has a live mapping must
	// still be folded into the existing compacted view rather than hidden in a
	// brand-new shard.
	if s, ok := c.findCompactedShard(entry.IssuedAt); ok {
		return c.addToShard(s, entry, bucket)
	}

	shardID := "shard-" + key
	if c.cfg.ShardCapacity <= 0 {
		return ShardRef{}, ErrShardFull
	}
	s := newShard(shardID, 1, bucket)
	c.shards[shardID] = s
	c.bucketToShard[key] = shardID
	return c.addToShard(s, entry, bucket)
}

// Contains reports whether a token issued at the given time is revoked.
func (c *RevocationShardCompactor) Contains(tokenID string, issuedAt time.Time) (bool, error) {
	token := normalizeToken(tokenID)
	if token == "" {
		return false, ErrBadEntry
	}

	bucket := c.bucketStart(issuedAt)
	c.mu.RLock()
	defer c.mu.RUnlock()

	shardID, ok := c.bucketToShard[bucketKey(bucket)]
	if !ok {
		return false, nil
	}
	s, ok := c.shards[shardID]
	if !ok {
		return false, nil
	}
	if _, ok := s.entries[token]; ok {
		return true, nil
	}
	if _, ok := s.compacted[token]; ok {
		return true, nil
	}
	for _, interval := range s.ranges {
		if !issuedAt.Before(interval.From) && !issuedAt.After(interval.To) {
			return true, nil
		}
	}
	return false, nil
}

// Compact folds entries issued before the cutoff into one range revocation.
func (c *RevocationShardCompactor) Compact(shardID string, cutoff time.Time) (ShardStat, error) {
	if cutoff.IsZero() {
		return ShardStat{}, ErrBadCutoff
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	s, ok := c.shards[shardID]
	if !ok {
		return ShardStat{}, ErrUnknownShard
	}
	if s.cutoff.IsZero() || cutoff.After(s.cutoff) {
		s.cutoff = cutoff
	}
	for token, entry := range s.entries {
		if entry.IssuedAt.Before(cutoff) {
			delete(s.entries, token)
			s.compacted[token] = entry.IssuedAt
		}
	}
	s.collapseRange()
	return ShardStat{
		ShardID:    s.id,
		Entries:    len(s.entries),
		Ranges:     len(s.ranges),
		Dropped:    0,
		Generation: s.generation,
	}, nil
}

// Publish stamps a manifest over the listed shards.
func (c *RevocationShardCompactor) Publish(shardIDs []string) (Manifest, error) {
	if len(shardIDs) == 0 {
		return Manifest{}, ErrBadShardList
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	selected := make(map[string]bool, len(shardIDs))
	refs := make([]ShardRef, 0, len(shardIDs))
	for _, shardID := range shardIDs {
		s, ok := c.shards[shardID]
		if !ok {
			return Manifest{}, ErrUnknownShard
		}
		if selected[shardID] {
			continue
		}
		selected[shardID] = true
		refs = append(refs, s.ref())
	}

	distinct := make(map[string]struct{})
	for shardID := range selected {
		s := c.shards[shardID]
		for token := range s.entries {
			distinct[token] = struct{}{}
		}
		for token := range s.compacted {
			distinct[token] = struct{}{}
		}
	}

	manifest := Manifest{
		Version:     c.nextVersion,
		Shards:      refs,
		Total:       len(distinct),
		GeneratedAt: time.Now().UTC(),
	}
	c.nextVersion++
	c.published[manifest.Version] = cloneManifest(manifest)
	return cloneManifest(manifest), nil
}

// Merge folds several shards into one new generation.
func (c *RevocationShardCompactor) Merge(shardIDs []string) (ShardRef, error) {
	if len(shardIDs) < 2 {
		return ShardRef{}, ErrBadShardList
	}
	seen := make(map[string]bool, len(shardIDs))
	for _, shardID := range shardIDs {
		if seen[shardID] {
			return ShardRef{}, ErrBadShardList
		}
		seen[shardID] = true
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	inputs := make([]*shardState, 0, len(shardIDs))
	for _, shardID := range shardIDs {
		s, ok := c.shards[shardID]
		if !ok {
			return ShardRef{}, ErrUnknownShard
		}
		inputs = append(inputs, s)
	}

	generation := 0
	merged := &shardState{
		generation: 1,
		buckets:    make(map[string]time.Time),
		entries:    make(map[string]RevocationEntry),
		compacted:  make(map[string]time.Time),
	}
	for _, s := range inputs {
		if s.generation > generation {
			generation = s.generation
		}
		for key, bucket := range s.buckets {
			merged.buckets[key] = bucket
		}
		for token, entry := range s.entries {
			if _, exists := merged.entries[token]; !exists {
				merged.entries[token] = entry
			}
		}
		for token, issuedAt := range s.compacted {
			if _, exists := merged.compacted[token]; !exists {
				merged.compacted[token] = issuedAt
			}
		}
		if s.cutoff.After(merged.cutoff) {
			merged.cutoff = s.cutoff
		}
	}
	merged.generation = generation + 1

	// An individual entry is the authoritative record when a token also
	// appears in a compacted range. This keeps one record per token and makes
	// the range/entry overlap idempotent for both Contains and Total.
	for token := range merged.entries {
		delete(merged.compacted, token)
	}
	merged.collapseRange()

	if len(merged.entries) > c.cfg.ShardCapacity {
		return ShardRef{}, ErrShardFull
	}

	merged.id = fmt.Sprintf("shard-merge-%d-g%d", c.nextMerge, merged.generation)
	c.nextMerge++

	for _, s := range inputs {
		delete(c.shards, s.id)
	}
	c.shards[merged.id] = merged
	for key := range merged.buckets {
		c.bucketToShard[key] = merged.id
	}
	for token := range merged.entries {
		c.tokens[token] = merged.id
	}
	for token := range merged.compacted {
		c.tokens[token] = merged.id
	}
	return merged.ref(), nil
}

// Shard reads one shard reference.
func (c *RevocationShardCompactor) Shard(shardID string) (ShardRef, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	s, ok := c.shards[shardID]
	if !ok {
		return ShardRef{}, false
	}
	return s.ref(), true
}

// Shards lists every live shard.
func (c *RevocationShardCompactor) Shards() []ShardRef {
	c.mu.RLock()
	defer c.mu.RUnlock()
	refs := make([]ShardRef, 0, len(c.shards))
	for _, s := range c.shards {
		refs = append(refs, s.ref())
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].ShardID < refs[j].ShardID })
	return refs
}

// Generation reports the current generation of one shard.
func (c *RevocationShardCompactor) Generation(shardID string) (int, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	s, ok := c.shards[shardID]
	if !ok {
		return 0, ErrUnknownShard
	}
	return s.generation, nil
}

// Total counts the distinct revoked tokens across live shards.
func (c *RevocationShardCompactor) Total() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.tokens)
}

// Published reads one published manifest.
func (c *RevocationShardCompactor) Published(version int) (Manifest, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	manifest, ok := c.published[version]
	if !ok {
		return Manifest{}, false
	}
	return cloneManifest(manifest), true
}

type snapshotCompactedToken struct {
	TokenID  string    `json:"token_id"`
	IssuedAt time.Time `json:"issued_at"`
}

type snapshotShard struct {
	ID         string                   `json:"id"`
	Generation int                      `json:"generation"`
	Buckets    []time.Time              `json:"buckets"`
	Entries    []RevocationEntry        `json:"entries"`
	Compacted  []snapshotCompactedToken `json:"compacted"`
	Ranges     []ShardRange             `json:"ranges"`
	Cutoff     time.Time                `json:"cutoff"`
}

type snapshotData struct {
	NextVersion int             `json:"next_version"`
	NextMerge   int             `json:"next_merge"`
	Shards      []snapshotShard `json:"shards"`
	Published   []Manifest      `json:"published"`
}

type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Format   int             `json:"format"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

// Snapshot serialises shards, ranges and published manifests.
func (c *RevocationShardCompactor) Snapshot() ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	shardIDs := make([]string, 0, len(c.shards))
	for shardID := range c.shards {
		shardIDs = append(shardIDs, shardID)
	}
	sort.Strings(shardIDs)

	data := snapshotData{
		NextVersion: c.nextVersion,
		NextMerge:   c.nextMerge,
		Shards:      make([]snapshotShard, 0, len(shardIDs)),
	}
	for _, shardID := range shardIDs {
		s := c.shards[shardID]
		ss := snapshotShard{
			ID:         s.id,
			Generation: s.generation,
			Buckets:    make([]time.Time, 0, len(s.buckets)),
			Entries:    make([]RevocationEntry, 0, len(s.entries)),
			Compacted:  make([]snapshotCompactedToken, 0, len(s.compacted)),
			Ranges:     append([]ShardRange(nil), s.ranges...),
			Cutoff:     s.cutoff,
		}
		for _, bucket := range s.buckets {
			ss.Buckets = append(ss.Buckets, bucket)
		}
		sort.Slice(ss.Buckets, func(i, j int) bool { return ss.Buckets[i].Before(ss.Buckets[j]) })
		for _, entry := range s.entries {
			ss.Entries = append(ss.Entries, entry)
		}
		sort.Slice(ss.Entries, func(i, j int) bool { return ss.Entries[i].TokenID < ss.Entries[j].TokenID })
		for token, issuedAt := range s.compacted {
			ss.Compacted = append(ss.Compacted, snapshotCompactedToken{TokenID: token, IssuedAt: issuedAt})
		}
		sort.Slice(ss.Compacted, func(i, j int) bool { return ss.Compacted[i].TokenID < ss.Compacted[j].TokenID })
		data.Shards = append(data.Shards, ss)
	}

	versions := make([]int, 0, len(c.published))
	for version := range c.published {
		versions = append(versions, version)
	}
	sort.Ints(versions)
	data.Published = make([]Manifest, 0, len(versions))
	for _, version := range versions {
		data.Published = append(data.Published, cloneManifest(c.published[version]))
	}

	payload, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Format:   snapshotFormat,
		Checksum: hex.EncodeToString(sum[:]),
		Payload:  json.RawMessage(payload),
	}
	return json.Marshal(envelope)
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (c *RevocationShardCompactor) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Format != snapshotFormat || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	if envelope.Checksum != hex.EncodeToString(sum[:]) {
		return ErrBadSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(envelope.Payload, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.NextVersion < 1 || snapshot.NextMerge < 1 {
		return ErrBadSnapshot
	}

	shards := make(map[string]*shardState, len(snapshot.Shards))
	manifests := make(map[int]Manifest, len(snapshot.Published))
	maxVersion := 0

	for _, ss := range snapshot.Shards {
		if ss.ID == "" || ss.Generation < 1 || len(ss.Buckets) == 0 {
			return ErrBadSnapshot
		}
		if _, exists := shards[ss.ID]; exists {
			return ErrBadSnapshot
		}
		s := &shardState{
			id:         ss.ID,
			generation: ss.Generation,
			buckets:    make(map[string]time.Time, len(ss.Buckets)),
			entries:    make(map[string]RevocationEntry, len(ss.Entries)),
			compacted:  make(map[string]time.Time, len(ss.Compacted)),
			ranges:     append([]ShardRange(nil), ss.Ranges...),
			cutoff:     ss.Cutoff,
		}
		for _, bucket := range ss.Buckets {
			if bucket.IsZero() {
				return ErrBadSnapshot
			}
			s.buckets[bucketKey(bucket)] = bucket.UTC()
		}
		for _, entry := range ss.Entries {
			token := normalizeToken(entry.TokenID)
			if token == "" || entry.IssuedAt.IsZero() || entry.RevokedAt.IsZero() {
				return ErrBadSnapshot
			}
			if _, exists := s.entries[token]; exists {
				return ErrBadSnapshot
			}
			entry.TokenID = token
			s.entries[token] = entry
		}
		for _, compacted := range ss.Compacted {
			token := normalizeToken(compacted.TokenID)
			if token == "" || compacted.IssuedAt.IsZero() {
				return ErrBadSnapshot
			}
			if _, exists := s.compacted[token]; exists {
				return ErrBadSnapshot
			}
			s.compacted[token] = compacted.IssuedAt
		}
		shards[s.id] = s
	}

	for _, manifest := range snapshot.Published {
		if manifest.Version < 1 || manifest.Total < 0 {
			return ErrBadSnapshot
		}
		if _, exists := manifests[manifest.Version]; exists {
			return ErrBadSnapshot
		}
		if manifest.Version > maxVersion {
			maxVersion = manifest.Version
		}
		manifests[manifest.Version] = cloneManifest(manifest)
	}
	if snapshot.NextVersion <= maxVersion {
		return ErrBadSnapshot
	}

	tokens := make(map[string]string)
	bucketToShard := make(map[string]string)
	for shardID, s := range shards {
		for token := range s.entries {
			if existing, exists := tokens[token]; exists && existing != shardID {
				return ErrBadSnapshot
			}
			tokens[token] = shardID
		}
		for token := range s.compacted {
			if _, exists := s.entries[token]; exists {
				return ErrBadSnapshot
			}
			if existing, exists := tokens[token]; exists && existing != shardID {
				return ErrBadSnapshot
			}
			tokens[token] = shardID
		}
		for key := range s.buckets {
			if existing, exists := bucketToShard[key]; exists && existing != shardID {
				return ErrBadSnapshot
			}
			bucketToShard[key] = shardID
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.shards = shards
	c.bucketToShard = bucketToShard
	c.tokens = tokens
	c.published = manifests
	c.nextVersion = snapshot.NextVersion
	c.nextMerge = snapshot.NextMerge
	return nil
}

package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
)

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

type generation struct {
	shards      []ShardSpec
	shardIndex  map[string]int
	digests     map[string]Digest
	files       map[string][]FileStamp
	filesSeen   map[string]bool
	watermark   int
	sealed      bool
	root        Root
	pendingBySh map[string][]Drift
}

// Ledger publishes file integrity baselines generation by generation.
type Ledger struct {
	cfg Config
	mu  sync.Mutex

	generations map[uint64]*generation
	dropped     map[uint64]struct{}
	current     uint64
	hasCurrent  bool

	drifts map[string]Drift
	acks   map[string]time.Time
}

// BaselineGeneration is the generation-owning handle of the ledger.
type BaselineGeneration = Ledger

// NewLedger creates an empty ledger.
func NewLedger(cfg Config) *Ledger {
	return &Ledger{
		cfg:         cfg,
		generations: make(map[uint64]*generation),
		dropped:     make(map[uint64]struct{}),
		drifts:      make(map[string]Drift),
		acks:        make(map[string]time.Time),
	}
}

// BeginGeneration opens a generation with the given shard layout.
func (l *Ledger) BeginGeneration(gen uint64, shards []ShardSpec) error {
	if gen == 0 {
		return ErrInvalidGeneration
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if _, ok := l.generations[gen]; ok {
		return ErrGenerationExists
	}
	if _, ok := l.dropped[gen]; ok {
		return ErrGenerationExists
	}
	if len(shards) == 0 {
		return ErrNoShards
	}

	cloned := make([]ShardSpec, len(shards))
	index := make(map[string]int, len(shards))
	for i, shard := range shards {
		if shard.Name == "" {
			return ErrShardDuplicate
		}
		if _, exists := index[shard.Name]; exists {
			return ErrShardDuplicate
		}
		cloned[i] = shard
		index[shard.Name] = i
	}
	if l.cfg.ShardLimit <= 0 || len(cloned) > l.cfg.ShardLimit {
		return ErrShardLimit
	}

	l.generations[gen] = &generation{
		shards:      cloned,
		shardIndex:  index,
		digests:     make(map[string]Digest, len(cloned)),
		files:       make(map[string][]FileStamp, len(cloned)),
		filesSeen:   make(map[string]bool, len(cloned)),
		pendingBySh: make(map[string][]Drift, len(cloned)),
	}
	l.enforceRetentionLocked(gen)
	return nil
}

// PutShardDigest records the digest of one shard of a generation.
func (l *Ledger) PutShardDigest(gen uint64, shard string, d Digest) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	g, err := l.generationLocked(gen)
	if err != nil {
		return err
	}
	if g.sealed {
		return ErrGenerationSealed
	}
	if _, ok := g.shardIndex[shard]; !ok {
		return ErrShardUnknown
	}
	if d == "" {
		return ErrBadDigest
	}
	g.digests[shard] = d
	return nil
}

// PutShardFiles records the per-file stamps of one shard of a generation.
func (l *Ledger) PutShardFiles(gen uint64, shard string, files []FileStamp) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	g, err := l.generationLocked(gen)
	if err != nil {
		return err
	}
	if g.sealed {
		return ErrGenerationSealed
	}
	idx, ok := g.shardIndex[shard]
	if !ok {
		return ErrShardUnknown
	}
	stamps, err := normalizeFileStamps(g.shards[idx], files)
	if err != nil {
		return err
	}
	g.files[shard] = stamps
	g.filesSeen[shard] = true
	return nil
}

// Watermark reports how many shards a rescan worker has finished.
func (l *Ledger) Watermark(gen uint64, done int) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	g, err := l.generationLocked(gen)
	if err != nil {
		return err
	}
	if g.sealed {
		return ErrGenerationSealed
	}
	if done < g.watermark {
		return ErrWatermarkRegress
	}
	if done > len(g.shards) {
		done = len(g.shards)
	}
	g.watermark = done
	return nil
}

// SealGeneration computes and stores the generation root.
func (l *Ledger) SealGeneration(gen uint64) (Root, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	g, err := l.generationLocked(gen)
	if err != nil {
		return Root{}, err
	}
	if g.sealed {
		return g.root, nil
	}
	for _, shard := range g.shards {
		if g.digests[shard.Name] == "" {
			return Root{}, ErrShardsIncomplete
		}
	}
	if g.watermark < len(g.shards) {
		return Root{}, ErrWatermarkShort
	}

	root := Root{
		Gen:      gen,
		Hex:      rootHex(g),
		Shards:   len(g.shards),
		SealedAt: l.nowLocked(),
	}
	g.root = root
	g.sealed = true
	return root, nil
}

// Promote makes a sealed generation the current baseline.
func (l *Ledger) Promote(gen uint64, ticket ChangeTicket) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	g, ok := l.generations[gen]
	if !ok {
		if _, dropped := l.dropped[gen]; dropped {
			return ErrGenerationEvicted
		}
		return ErrGenerationUnknown
	}
	if !g.sealed {
		return ErrRootMissing
	}
	if ticket.Gen != gen {
		return ErrTicketMismatch
	}
	if ticket.ID == "" {
		return ErrTicketInvalid
	}
	if l.hasCurrent && gen <= l.current {
		return ErrGenerationStale
	}

	l.current = gen
	l.hasCurrent = true
	l.enforceRetentionLocked(0)
	return nil
}

// DiffShard compares a fresh file list against a sealed shard.
func (l *Ledger) DiffShard(gen uint64, shard string, files []FileStamp) ([]Drift, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	g, err := l.generationLocked(gen)
	if err != nil {
		return nil, err
	}
	if !g.sealed {
		return nil, ErrRootMissing
	}
	idx, ok := g.shardIndex[shard]
	if !ok {
		return nil, ErrShardUnknown
	}
	if !g.filesSeen[shard] {
		return nil, ErrShardFilesMissing
	}

	fresh, err := normalizeFileStamps(g.shards[idx], files)
	if err != nil {
		return nil, err
	}
	baseline := g.files[shard]
	baseByPath := make(map[string]FileStamp, len(baseline))
	for _, stamp := range baseline {
		baseByPath[stamp.Path] = stamp
	}
	freshByPath := make(map[string]FileStamp, len(fresh))
	for _, stamp := range fresh {
		freshByPath[stamp.Path] = stamp
	}

	drifts := make([]Drift, 0)
	for _, old := range baseline {
		current, exists := freshByPath[old.Path]
		switch {
		case !exists:
			drifts = append(drifts, newDrift(gen, shard, old.Path, DriftRemoved, old.Digest, "", old.Size, 0))
		case old.Size != current.Size || old.Digest != current.Digest:
			drifts = append(drifts, newDrift(gen, shard, old.Path, DriftChanged, old.Digest, current.Digest, old.Size, current.Size))
		}
	}
	for _, current := range fresh {
		if _, exists := baseByPath[current.Path]; !exists {
			drifts = append(drifts, newDrift(gen, shard, current.Path, DriftAdded, "", current.Digest, 0, current.Size))
		}
	}
	sort.Slice(drifts, func(i, j int) bool {
		if drifts[i].Path != drifts[j].Path {
			return drifts[i].Path < drifts[j].Path
		}
		return drifts[i].ID < drifts[j].ID
	})

	g.pendingBySh[shard] = drifts
	for _, drift := range drifts {
		l.drifts[drift.ID] = drift
	}
	return cloneDrifts(drifts), nil
}

// PendingDrifts lists the drifts of a generation that still need action.
func (l *Ledger) PendingDrifts(gen uint64) []Drift {
	l.mu.Lock()
	defer l.mu.Unlock()

	g, ok := l.generations[gen]
	if !ok {
		return nil
	}
	now := l.nowLocked()
	pending := make([]Drift, 0)
	for _, drifts := range g.pendingBySh {
		for _, drift := range drifts {
			until, acked := l.acks[drift.ID]
			if !acked || !until.After(now) {
				pending = append(pending, drift)
			}
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		if pending[i].Path != pending[j].Path {
			return pending[i].Path < pending[j].Path
		}
		return pending[i].ID < pending[j].ID
	})
	return pending
}

// Acknowledge suppresses one drift until the given deadline.
func (l *Ledger) Acknowledge(driftID string, until time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if _, ok := l.drifts[driftID]; !ok {
		return ErrDriftUnknown
	}
	if !until.After(l.nowLocked()) {
		return ErrAckDeadline
	}
	l.acks[driftID] = until
	return nil
}

// RollbackTo makes an older sealed generation current again.
func (l *Ledger) RollbackTo(gen uint64) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	g, ok := l.generations[gen]
	if !ok {
		if _, dropped := l.dropped[gen]; dropped {
			return ErrGenerationEvicted
		}
		return ErrGenerationUnknown
	}
	if !g.sealed {
		return ErrRootMissing
	}
	if !l.hasCurrent || gen >= l.current {
		return ErrGenerationStale
	}

	l.current = gen
	l.enforceRetentionLocked(0)
	return nil
}

// Current reports the current baseline generation.
func (l *Ledger) Current() (uint64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.current, l.hasCurrent
}

// Generations lists the retained generations in ascending order.
func (l *Ledger) Generations() []uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()

	gens := make([]uint64, 0, len(l.generations))
	for gen := range l.generations {
		gens = append(gens, gen)
	}
	sort.Slice(gens, func(i, j int) bool { return gens[i] < gens[j] })
	return gens
}

// Shards lists the shard names of a generation in declaration order.
func (l *Ledger) Shards(gen uint64) []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	g, ok := l.generations[gen]
	if !ok {
		return nil
	}
	names := make([]string, len(g.shards))
	for i, shard := range g.shards {
		names[i] = shard.Name
	}
	return names
}

// ShardDigest reads back the digest recorded for one shard.
func (l *Ledger) ShardDigest(gen uint64, shard string) (Digest, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	g, ok := l.generations[gen]
	if !ok {
		return "", false
	}
	if _, ok := g.shardIndex[shard]; !ok {
		return "", false
	}
	digest, ok := g.digests[shard]
	return digest, ok
}

// Dropped lists the evicted generations in ascending order.
func (l *Ledger) Dropped() []uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()

	gens := make([]uint64, 0, len(l.dropped))
	for gen := range l.dropped {
		gens = append(gens, gen)
	}
	sort.Slice(gens, func(i, j int) bool { return gens[i] < gens[j] })
	return gens
}

func (l *Ledger) generationLocked(gen uint64) (*generation, error) {
	g, ok := l.generations[gen]
	if !ok {
		return nil, ErrGenerationUnknown
	}
	return g, nil
}

func (l *Ledger) nowLocked() time.Time {
	if l.cfg.Now != nil {
		return l.cfg.Now()
	}
	return time.Now()
}

func (l *Ledger) enforceRetentionLocked(protected uint64) {
	if l.cfg.MaxGenerations <= 0 {
		return
	}
	for len(l.generations) > l.cfg.MaxGenerations {
		gens := make([]uint64, 0, len(l.generations))
		for gen := range l.generations {
			gens = append(gens, gen)
		}
		sort.Slice(gens, func(i, j int) bool { return gens[i] < gens[j] })

		evicted := false
		for _, gen := range gens {
			if l.hasCurrent && gen == l.current {
				continue
			}
			if gen == protected {
				continue
			}
			delete(l.generations, gen)
			l.dropped[gen] = struct{}{}
			evicted = true
			break
		}
		if !evicted {
			return
		}
	}
}

func normalizeFileStamps(spec ShardSpec, files []FileStamp) ([]FileStamp, error) {
	stamps := make([]FileStamp, len(files))
	seen := make(map[string]struct{}, len(files))
	for i, stamp := range files {
		if _, exists := seen[stamp.Path]; exists {
			return nil, ErrDuplicateFileStamp
		}
		seen[stamp.Path] = struct{}{}
		stamps[i] = stamp
	}
	for _, stamp := range stamps {
		if !pathInsidePrefix(stamp.Path, spec.Prefix) {
			return nil, ErrFileOutsideShard
		}
	}
	return stamps, nil
}

func pathInsidePrefix(filePath, prefix string) bool {
	if prefix == "" {
		return true
	}
	cleanPath := path.Clean(filePath)
	cleanPrefix := path.Clean(prefix)
	if cleanPath == cleanPrefix {
		return true
	}
	if cleanPrefix == "/" {
		return strings.HasPrefix(cleanPath, "/")
	}
	return strings.HasPrefix(cleanPath, cleanPrefix+"/")
}

func rootHex(g *generation) string {
	names := make([]string, 0, len(g.shards))
	for _, shard := range g.shards {
		names = append(names, shard.Name)
	}
	sort.Strings(names)

	h := sha256.New()
	for _, name := range names {
		writeHashField(h, name)
		writeHashField(h, string(g.digests[name]))
	}
	sum := h.Sum(nil)
	return hex.EncodeToString(sum[:8])
}

func newDrift(gen uint64, shard, filePath, kind string, expected, observed Digest, expectedSize, observedSize int64) Drift {
	h := sha256.New()
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], gen)
	h.Write(buf[:])
	writeHashField(h, shard)
	writeHashField(h, filePath)
	writeHashField(h, kind)
	writeHashField(h, string(expected))
	writeHashField(h, string(observed))
	binary.BigEndian.PutUint64(buf[:], uint64(expectedSize))
	h.Write(buf[:])
	binary.BigEndian.PutUint64(buf[:], uint64(observedSize))
	h.Write(buf[:])
	sum := h.Sum(nil)
	return Drift{
		ID:       hex.EncodeToString(sum[:8]),
		Path:     filePath,
		Kind:     kind,
		Expected: expected,
		Observed: observed,
	}
}

func writeHashField(h interface{ Write([]byte) (int, error) }, value string) {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(len(value)))
	_, _ = h.Write(buf[:])
	_, _ = h.Write([]byte(value))
}

func cloneDrifts(drifts []Drift) []Drift {
	if len(drifts) == 0 {
		return nil
	}
	out := make([]Drift, len(drifts))
	copy(out, drifts)
	return out
}

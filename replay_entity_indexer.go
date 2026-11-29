package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	ErrInvalidSegment = errors.New("invalid segment")
	ErrEmptyEvents    = errors.New("empty events")
	ErrInvalidEvent   = errors.New("invalid event")
	ErrOutOfRange     = errors.New("tick out of range")
	ErrIndexStale     = errors.New("index stale")
)

// EntityID 是回放中的实体编号。
type EntityID string

// EventKind 是回放事件类型。
type EventKind string

// Tick 是回放时间刻。
type Tick int64

// ReplayEvent 是一条待索引的回放事件。
type ReplayEvent struct {
	Entity EntityID
	Kind   EventKind
	Tick   Tick
	Seq    int
	Body   []byte
}

// EventRef 是指向原始事件体的引用。
type EventRef struct {
	Off    int64
	Len    int
	Tick   Tick
	Seq    int
	Entity EntityID
	Kind   EventKind
}

// SegmentRef 描述一个回放分段及其索引预算。
type SegmentRef struct {
	ID       string
	Version  int
	From     Tick
	To       Tick
	MaxShard int
	MaxBytes int
}

// IndexStats 是索引规模与降级状态。
type IndexStats struct {
	Events   int
	Entities int
	Kinds    int
	Bytes    int
	Shards   int
	Degraded bool
	Version  int
}

// ReplayIndex 负责回放事件的二级索引与区间查询。
type ReplayIndex struct {
	mu         sync.RWMutex
	seg        SegmentRef
	generation uint64
	stale      bool
	snapshot   *replaySnapshot
}

func NewReplayIndex(seg SegmentRef) *ReplayIndex {
	return &ReplayIndex{seg: seg}
}

func (r *ReplayIndex) Build(events []ReplayEvent) error {
	if len(events) == 0 {
		return ErrEmptyEvents
	}

	r.mu.RLock()
	seg := r.seg
	generation := r.generation
	r.mu.RUnlock()

	if err := validateSegment(seg); err != nil {
		return err
	}
	for _, event := range events {
		if event.Entity == "" || event.Kind == "" {
			return ErrInvalidEvent
		}
		if event.Tick < seg.From || event.Tick > seg.To {
			return ErrOutOfRange
		}
	}

	snapshot := buildReplaySnapshot(seg, events)

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.generation != generation || r.seg != seg {
		return ErrIndexStale
	}
	r.snapshot = snapshot
	r.stale = false
	return nil
}

func (r *ReplayIndex) ByEntity(ent EntityID, from, to Tick) []EventRef {
	if from > to {
		return []EventRef{}
	}
	snapshot := r.loadSnapshot()
	if snapshot == nil {
		return []EventRef{}
	}
	if snapshot.degraded {
		return dedupeRefs(filterRefs(snapshot.refs, func(ref EventRef) bool {
			return ref.Entity == ent && ref.Tick >= from && ref.Tick <= to
		}))
	}

	indices := snapshot.entityIndex[ent]
	if len(indices) == 0 {
		return []EventRef{}
	}
	refs := make([]EventRef, 0)
	for _, shard := range snapshot.entityShards[ent] {
		if shard.hi < from || shard.lo > to {
			continue
		}
		for _, index := range shard.indices {
			ref := snapshot.refs[index]
			if ref.Tick >= from && ref.Tick <= to {
				refs = append(refs, ref)
			}
		}
	}
	sortRefs(refs)
	return dedupeRefs(refs)
}

func (r *ReplayIndex) ByKind(kind EventKind, from, to Tick) []EventRef {
	if from > to {
		return []EventRef{}
	}
	snapshot := r.loadSnapshot()
	if snapshot == nil {
		return []EventRef{}
	}
	if snapshot.degraded {
		return dedupeRefs(filterRefs(snapshot.refs, func(ref EventRef) bool {
			return ref.Kind == kind && ref.Tick >= from && ref.Tick <= to
		}))
	}

	indices := snapshot.kindIndex[kind]
	refs := make([]EventRef, 0, len(indices))
	for _, index := range indices {
		ref := snapshot.refs[index]
		if ref.Tick >= from && ref.Tick <= to {
			refs = append(refs, ref)
		}
	}
	return dedupeRefs(refs)
}

func (r *ReplayIndex) Window(t0, t1 Tick) []EventRef {
	if t0 > t1 {
		return []EventRef{}
	}
	snapshot := r.loadSnapshot()
	if snapshot == nil {
		return []EventRef{}
	}
	return dedupeRefs(filterRefs(snapshot.refs, func(ref EventRef) bool {
		return ref.Tick >= t0 && ref.Tick <= t1
	}))
}

func (r *ReplayIndex) Rebuild(seg SegmentRef) error {
	if err := validateSegment(seg); err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.seg = seg
	r.generation++
	r.snapshot = nil
	r.stale = true
	return nil
}

func (r *ReplayIndex) Stats() IndexStats {
	r.mu.RLock()
	snapshot := r.snapshot
	seg := r.seg
	r.mu.RUnlock()

	stats := IndexStats{Version: seg.Version}
	if snapshot == nil {
		return stats
	}
	stats.Events = snapshot.events
	stats.Entities = len(snapshot.entities)
	stats.Kinds = len(snapshot.kinds)
	stats.Bytes = snapshot.bytes
	stats.Shards = snapshot.shards
	stats.Degraded = snapshot.degraded
	stats.Version = snapshot.version
	return stats
}

func (r *ReplayIndex) Segment() SegmentRef {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.seg
}

func (r *ReplayIndex) Entities() []EntityID {
	snapshot := r.loadSnapshot()
	if snapshot == nil {
		return []EntityID{}
	}
	entities := make([]EntityID, len(snapshot.entities))
	copy(entities, snapshot.entities)
	return entities
}

func (r *ReplayIndex) Kinds() []EventKind {
	snapshot := r.loadSnapshot()
	if snapshot == nil {
		return []EventKind{}
	}
	kinds := make([]EventKind, len(snapshot.kinds))
	copy(kinds, snapshot.kinds)
	return kinds
}

func (r *ReplayIndex) Len() int {
	snapshot := r.loadSnapshot()
	if snapshot == nil {
		return 0
	}
	return snapshot.events
}

func (r *ReplayIndex) Stale() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.stale
}

type entityShard struct {
	lo      Tick
	hi      Tick
	indices []int
}

type replaySnapshot struct {
	refs         []EventRef
	entityIndex  map[EntityID][]int
	kindIndex    map[EventKind][]int
	entityShards map[EntityID][]entityShard
	entities     []EntityID
	kinds        []EventKind
	events       int
	bytes        int
	shards       int
	degraded     bool
	version      int
}

func validateSegment(seg SegmentRef) error {
	if seg.From > seg.To || seg.MaxShard < 0 || seg.MaxBytes < 0 {
		return ErrInvalidSegment
	}
	return nil
}

func buildReplaySnapshot(seg SegmentRef, events []ReplayEvent) *replaySnapshot {
	refs := make([]EventRef, len(events))
	var offset int64
	var totalBytes int
	for i, event := range events {
		refs[i] = EventRef{
			Off:    offset,
			Len:    len(event.Body),
			Tick:   event.Tick,
			Seq:    event.Seq,
			Entity: event.Entity,
			Kind:   event.Kind,
		}
		offset += int64(len(event.Body))
		totalBytes += len(event.Body)
	}
	sortRefs(refs)

	entitySet := make(map[EntityID]struct{})
	kindSet := make(map[EventKind]struct{})
	for _, ref := range refs {
		entitySet[ref.Entity] = struct{}{}
		kindSet[ref.Kind] = struct{}{}
	}
	entities := make([]EntityID, 0, len(entitySet))
	for entity := range entitySet {
		entities = append(entities, entity)
	}
	sort.Slice(entities, func(i, j int) bool { return entities[i] < entities[j] })
	kinds := make([]EventKind, 0, len(kindSet))
	for kind := range kindSet {
		kinds = append(kinds, kind)
	}
	sort.Slice(kinds, func(i, j int) bool { return kinds[i] < kinds[j] })

	snapshot := &replaySnapshot{
		refs:     refs,
		entities: entities,
		kinds:    kinds,
		events:   len(refs),
		bytes:    totalBytes,
		version:  seg.Version,
		degraded: seg.MaxBytes > 0 && totalBytes > seg.MaxBytes,
	}
	if snapshot.degraded {
		return snapshot
	}

	snapshot.entityIndex = make(map[EntityID][]int, len(entities))
	snapshot.kindIndex = make(map[EventKind][]int, len(kinds))
	for index, ref := range refs {
		snapshot.entityIndex[ref.Entity] = append(snapshot.entityIndex[ref.Entity], index)
		snapshot.kindIndex[ref.Kind] = append(snapshot.kindIndex[ref.Kind], index)
	}

	snapshot.entityShards = make(map[EntityID][]entityShard, len(entities))
	for _, entity := range entities {
		indices := snapshot.entityIndex[entity]
		snapshot.entityShards[entity] = makeEntityShards(refs, indices, seg.MaxShard)
		snapshot.shards += len(snapshot.entityShards[entity])
	}
	return snapshot
}

func makeEntityShards(refs []EventRef, indices []int, maxShard int) []entityShard {
	if maxShard <= 0 || len(indices) <= maxShard {
		return []entityShard{{
			lo:      refs[indices[0]].Tick,
			hi:      refs[indices[len(indices)-1]].Tick,
			indices: indices,
		}}
	}

	shards := make([]entityShard, 0, (len(indices)+maxShard-1)/maxShard)
	for start := 0; start < len(indices); start += maxShard {
		end := start + maxShard
		if end > len(indices) {
			end = len(indices)
		}
		shardIndices := indices[start:end]
		shards = append(shards, entityShard{
			lo:      refs[shardIndices[0]].Tick,
			hi:      refs[shardIndices[len(shardIndices)-1]].Tick,
			indices: shardIndices,
		})
	}
	return shards
}

func sortRefs(refs []EventRef) {
	sort.SliceStable(refs, func(i, j int) bool {
		if refs[i].Tick != refs[j].Tick {
			return refs[i].Tick < refs[j].Tick
		}
		return refs[i].Seq < refs[j].Seq
	})
}

func filterRefs(refs []EventRef, keep func(EventRef) bool) []EventRef {
	filtered := make([]EventRef, 0)
	for _, ref := range refs {
		if keep(ref) {
			filtered = append(filtered, ref)
		}
	}
	return filtered
}

type refIdentity struct {
	entity EntityID
	kind   EventKind
	tick   Tick
	seq    int
}

func dedupeRefs(refs []EventRef) []EventRef {
	if len(refs) < 2 {
		return refs
	}
	seen := make(map[refIdentity]struct{}, len(refs))
	out := refs[:0]
	for _, ref := range refs {
		identity := refIdentity{
			entity: ref.Entity,
			kind:   ref.Kind,
			tick:   ref.Tick,
			seq:    ref.Seq,
		}
		if _, ok := seen[identity]; ok {
			continue
		}
		seen[identity] = struct{}{}
		out = append(out, ref)
	}
	return out
}

func (r *ReplayIndex) loadSnapshot() *replaySnapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.stale {
		return nil
	}
	return r.snapshot
}

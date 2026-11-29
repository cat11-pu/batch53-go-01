package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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
	seg SegmentRef
}

func NewReplayIndex(seg SegmentRef) *ReplayIndex {
	return &ReplayIndex{seg: seg}
}

func (r *ReplayIndex) Build(events []ReplayEvent) error {
	return errNotImplemented
}

func (r *ReplayIndex) ByEntity(ent EntityID, from, to Tick) []EventRef {
	return nil
}

func (r *ReplayIndex) ByKind(kind EventKind, from, to Tick) []EventRef {
	return nil
}

func (r *ReplayIndex) Window(t0, t1 Tick) []EventRef {
	return nil
}

func (r *ReplayIndex) Rebuild(seg SegmentRef) error {
	return errNotImplemented
}

func (r *ReplayIndex) Stats() IndexStats {
	return IndexStats{}
}

func (r *ReplayIndex) Segment() SegmentRef {
	return SegmentRef{}
}

func (r *ReplayIndex) Entities() []EntityID {
	return nil
}

func (r *ReplayIndex) Kinds() []EventKind {
	return nil
}

func (r *ReplayIndex) Len() int {
	return 0
}

func (r *ReplayIndex) Stale() bool {
	return false
}

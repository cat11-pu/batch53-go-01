package task

import (
	"errors"
	"math"
	"sort"
	"sync"
)

var (
	ErrInvalidConfig = errors.New("invalid aoi config")
	ErrEntityExists  = errors.New("entity already entered")
	ErrEntityUnknown = errors.New("entity unknown")
	ErrShardFull     = errors.New("shard entity cap reached")
	ErrNotSubscribed = errors.New("viewer not subscribed to shard")
)

// UnixMilli 是毫秒级时间戳。
type UnixMilli int64

// EntityID 是被观察实体的编号。
type EntityID int64

// ViewerID 是观察者编号。
type ViewerID int64

// Vec2 是世界坐标。
type Vec2 struct {
	X float64
	Y float64
}

// ShardKey 是一个视野分片的格坐标。
type ShardKey struct {
	X int32
	Y int32
}

// OpKind 区分差分广播的三种动作。
type OpKind int

const (
	OpEnter OpKind = iota + 1
	OpLeave
	OpMove
)

// Broadcast 是排队等待发出的单条差分广播。
type Broadcast struct {
	Op      OpKind
	Ent     EntityID
	From    ShardKey
	To      ShardKey
	Version uint64
	Merged  int
}

// MoveDelta 是一次移动调用的结算结果。
type MoveDelta struct {
	Ent      EntityID
	From     ShardKey
	To       ShardKey
	Changed  bool
	Teleport bool
	Merged   int
}

// AoiConfig 是分片尺寸、每 tick 广播预算与瞬移阈值的配置。
type AoiConfig struct {
	CellSize          float64
	Budget            int
	MaxEntitiesPerKey int
	TeleportCells     int32
}

// AoiShard 维护实体归属分片、观察者订阅关系与待发差分队列。
type AoiShard struct {
	mu  sync.Mutex
	cfg AoiConfig

	entities      map[EntityID]ShardKey
	shardEntities map[ShardKey]map[EntityID]struct{}
	subs          map[ShardKey]map[ViewerID]struct{}
	viewerSubs    map[ViewerID]map[ShardKey]struct{}
	versions      map[ShardKey]uint64
	queue         []Broadcast
}

// NewAoiShard 建立视野分片。
func NewAoiShard(cfg AoiConfig) *AoiShard {
	return &AoiShard{
		cfg:           cfg,
		entities:      make(map[EntityID]ShardKey),
		shardEntities: make(map[ShardKey]map[EntityID]struct{}),
		subs:          make(map[ShardKey]map[ViewerID]struct{}),
		viewerSubs:    make(map[ViewerID]map[ShardKey]struct{}),
		versions:      make(map[ShardKey]uint64),
	}
}

func (s *AoiShard) validConfig() bool {
	return s.cfg.CellSize > 0 && s.cfg.Budget > 0
}

// KeyOf 把世界坐标换算成分片格坐标。
func (s *AoiShard) KeyOf(pos Vec2) ShardKey {
	if s.cfg.CellSize <= 0 {
		return ShardKey{}
	}
	return ShardKey{
		X: int32(math.Floor(pos.X / s.cfg.CellSize)),
		Y: int32(math.Floor(pos.Y / s.cfg.CellSize)),
	}
}

// Enter 登记实体并生成进入广播。
func (s *AoiShard) Enter(ent EntityID, pos Vec2) (ShardKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.validConfig() {
		return ShardKey{}, ErrInvalidConfig
	}
	if _, ok := s.entities[ent]; ok {
		return ShardKey{}, ErrEntityExists
	}
	key := s.KeyOf(pos)
	if s.cfg.MaxEntitiesPerKey > 0 && len(s.shardEntities[key]) >= s.cfg.MaxEntitiesPerKey {
		return ShardKey{}, ErrShardFull
	}
	s.entities[ent] = key
	addToSet(s.shardEntities, key, ent)
	s.queue = append(s.queue, Broadcast{
		Op:      OpEnter,
		Ent:     ent,
		From:    ShardKey{},
		To:      key,
		Version: s.versions[key],
		Merged:  1,
	})
	return key, nil
}

// Move 更新实体位置并结算同 tick 合并后的差分。
func (s *AoiShard) Move(ent EntityID, pos Vec2) (MoveDelta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.validConfig() {
		return MoveDelta{}, ErrInvalidConfig
	}
	from, ok := s.entities[ent]
	if !ok {
		return MoveDelta{}, ErrEntityUnknown
	}
	to := s.KeyOf(pos)
	if to == from {
		return MoveDelta{Ent: ent, From: from, To: to, Merged: 1}, nil
	}
	dist := abs32(to.X-from.X) + abs32(to.Y-from.Y)
	if s.cfg.TeleportCells > 0 && dist >= s.cfg.TeleportCells {
		s.removeQueued(ent, true)
		s.relocate(ent, from, to)
		s.queue = append(s.queue,
			Broadcast{Op: OpLeave, Ent: ent, From: from, To: to, Version: s.versions[from], Merged: 1},
			Broadcast{Op: OpEnter, Ent: ent, From: from, To: to, Version: s.versions[to], Merged: 1},
		)
		return MoveDelta{Ent: ent, From: from, To: to, Changed: true, Teleport: true, Merged: 1}, nil
	}
	s.relocate(ent, from, to)
	idx := s.findQueuedMove(ent)
	if idx < 0 {
		s.queue = append(s.queue, Broadcast{
			Op:      OpMove,
			Ent:     ent,
			From:    from,
			To:      to,
			Version: s.versions[to],
			Merged:  1,
		})
		return MoveDelta{Ent: ent, From: from, To: to, Changed: true, Merged: 1}, nil
	}
	merged := s.queue[idx]
	merged.To = to
	merged.Merged++
	merged.Version = s.versions[to]
	if merged.To == merged.From {
		s.queue = append(s.queue[:idx], s.queue[idx+1:]...)
		return MoveDelta{Ent: ent, From: to, To: to, Merged: merged.Merged}, nil
	}
	s.queue[idx] = merged
	return MoveDelta{Ent: ent, From: merged.From, To: to, Changed: true, Merged: merged.Merged}, nil
}

// Leave 摘除实体并返回该分片的订阅者。
func (s *AoiShard) Leave(ent EntityID) []ViewerID {
	s.mu.Lock()
	defer s.mu.Unlock()
	key, ok := s.entities[ent]
	if !ok {
		return nil
	}
	viewers := s.sortedViewers(key)
	delete(s.entities, ent)
	if set := s.shardEntities[key]; set != nil {
		delete(set, ent)
		if len(set) == 0 {
			delete(s.shardEntities, key)
		}
	}
	s.removeQueued(ent, false)
	s.queue = append(s.queue, Broadcast{
		Op:      OpLeave,
		Ent:     ent,
		From:    key,
		Version: s.versions[key],
		Merged:  1,
	})
	return viewers
}

// Subscribers 返回某分片的订阅者列表。
func (s *AoiShard) Subscribers(key ShardKey) []ViewerID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sortedViewers(key)
}

// Flush 按预算发出一批差分广播。
func (s *AoiShard) Flush(now UnixMilli) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	sent := 0
	kept := s.queue[:0]
	for _, b := range s.queue {
		if sent < s.cfg.Budget {
			if s.versions[versionKey(b)] == b.Version {
				sent++
			}
			continue
		}
		kept = append(kept, b)
	}
	for i := len(kept); i < len(s.queue); i++ {
		s.queue[i] = Broadcast{}
	}
	s.queue = kept
	return sent
}

// VisibleTo 返回观察者当前可见的实体集合。
func (s *AoiShard) VisibleTo(viewer ViewerID) []EntityID {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := make(map[EntityID]struct{})
	var out []EntityID
	for key := range s.viewerSubs[viewer] {
		for ent := range s.shardEntities[key] {
			if _, dup := seen[ent]; dup {
				continue
			}
			seen[ent] = struct{}{}
			out = append(out, ent)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Subscribe 让观察者订阅一个分片。
func (s *AoiShard) Subscribe(viewer ViewerID, key ShardKey) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.subs[key][viewer]; ok {
		return nil
	}
	addToSet(s.subs, key, viewer)
	addToSet(s.viewerSubs, viewer, key)
	s.versions[key]++
	return nil
}

// Unsubscribe 取消观察者对某分片的订阅。
func (s *AoiShard) Unsubscribe(viewer ViewerID, key ShardKey) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.subs[key][viewer]; !ok {
		return ErrNotSubscribed
	}
	delete(s.subs[key], viewer)
	if len(s.subs[key]) == 0 {
		delete(s.subs, key)
	}
	delete(s.viewerSubs[viewer], key)
	if len(s.viewerSubs[viewer]) == 0 {
		delete(s.viewerSubs, viewer)
	}
	s.versions[key]++
	return nil
}

// ShardOf 查询实体所在分片。
func (s *AoiShard) ShardOf(ent EntityID) (ShardKey, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key, ok := s.entities[ent]
	return key, ok
}

// Pending 返回当前待发差分队列的副本。
func (s *AoiShard) Pending() []Broadcast {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Broadcast, len(s.queue))
	copy(out, s.queue)
	return out
}

// Lagged 报告实体是否存在因预算而滞后的广播。
func (s *AoiShard) Lagged(ent EntityID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.queue {
		if b.Ent == ent {
			return true
		}
	}
	return false
}

// Version 返回分片订阅者列表的版本号。
func (s *AoiShard) Version(key ShardKey) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.versions[key]
}

func (s *AoiShard) sortedViewers(key ShardKey) []ViewerID {
	set := s.subs[key]
	if len(set) == 0 {
		return nil
	}
	out := make([]ViewerID, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (s *AoiShard) relocate(ent EntityID, from, to ShardKey) {
	if set := s.shardEntities[from]; set != nil {
		delete(set, ent)
		if len(set) == 0 {
			delete(s.shardEntities, from)
		}
	}
	addToSet(s.shardEntities, to, ent)
	s.entities[ent] = to
}

func (s *AoiShard) findQueuedMove(ent EntityID) int {
	for i, b := range s.queue {
		if b.Op == OpMove && b.Ent == ent {
			return i
		}
	}
	return -1
}

// removeQueued 丢弃队列中属于 ent 的条目；movesOnly 为 true 时只丢弃移动广播。
func (s *AoiShard) removeQueued(ent EntityID, movesOnly bool) {
	kept := s.queue[:0]
	for _, b := range s.queue {
		if b.Ent == ent && (!movesOnly || b.Op == OpMove) {
			continue
		}
		kept = append(kept, b)
	}
	for i := len(kept); i < len(s.queue); i++ {
		s.queue[i] = Broadcast{}
	}
	s.queue = kept
}

func versionKey(b Broadcast) ShardKey {
	if b.Op == OpLeave {
		return b.From
	}
	return b.To
}

func addToSet[K, V comparable](m map[K]map[V]struct{}, k K, v V) {
	set := m[k]
	if set == nil {
		set = make(map[V]struct{})
		m[k] = set
	}
	set[v] = struct{}{}
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

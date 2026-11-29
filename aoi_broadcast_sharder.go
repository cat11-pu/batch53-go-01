package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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
	cfg AoiConfig
}

// NewAoiShard 建立视野分片。
func NewAoiShard(cfg AoiConfig) *AoiShard {
	return &AoiShard{cfg: cfg}
}

// KeyOf 把世界坐标换算成分片格坐标。
func (s *AoiShard) KeyOf(pos Vec2) ShardKey {
	return ShardKey{}
}

// Enter 登记实体并生成进入广播。
func (s *AoiShard) Enter(ent EntityID, pos Vec2) (ShardKey, error) {
	return ShardKey{}, errNotImplemented
}

// Move 更新实体位置并结算同 tick 合并后的差分。
func (s *AoiShard) Move(ent EntityID, pos Vec2) (MoveDelta, error) {
	return MoveDelta{}, errNotImplemented
}

// Leave 摘除实体并返回该分片的订阅者。
func (s *AoiShard) Leave(ent EntityID) []ViewerID {
	return nil
}

// Subscribers 返回某分片的订阅者列表。
func (s *AoiShard) Subscribers(key ShardKey) []ViewerID {
	return nil
}

// Flush 按预算发出一批差分广播。
func (s *AoiShard) Flush(now UnixMilli) int {
	return 0
}

// VisibleTo 返回观察者当前可见的实体集合。
func (s *AoiShard) VisibleTo(viewer ViewerID) []EntityID {
	return nil
}

// Subscribe 让观察者订阅一个分片。
func (s *AoiShard) Subscribe(viewer ViewerID, key ShardKey) error {
	return errNotImplemented
}

// Unsubscribe 取消观察者对某分片的订阅。
func (s *AoiShard) Unsubscribe(viewer ViewerID, key ShardKey) error {
	return errNotImplemented
}

// ShardOf 查询实体所在分片。
func (s *AoiShard) ShardOf(ent EntityID) (ShardKey, bool) {
	return ShardKey{}, false
}

// Pending 返回当前待发差分队列的副本。
func (s *AoiShard) Pending() []Broadcast {
	return nil
}

// Lagged 报告实体是否存在因预算而滞后的广播。
func (s *AoiShard) Lagged(ent EntityID) bool {
	return false
}

// Version 返回分片订阅者列表的版本号。
func (s *AoiShard) Version(key ShardKey) uint64 {
	return 0
}

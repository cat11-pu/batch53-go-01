# AOI 分片跨格差分、同 tick 合并与广播预算

## 题面

公会攻城战上线后，视野同步在三个副本里连续出问题：攻城车撞开城门换格时，观察者画面里的车还停在上一个格子的位置；同一个突进单位在一帧里被连下三段位移指令，周围的玩家收到三条互相矛盾的广播，角色在屏幕上反复横跳；跨服传送的守关首领落地那一刻，围观人群里同时出现本体和残影，直到下一次全量刷新才恢复。值班同学把现象归成三类：同一帧内多次移动没有合并、跨格差分与实际格位对不上、每帧广播条目没有上限。问题定位到 `gsb/batch53-go-game-a-11` 的 `aoi_broadcast_sharder.go`，核心类型 `AoiShard`，包名 `task`，调用方按下面的签名接入：`NewAoiShard(cfg AoiConfig) *AoiShard`、`KeyOf(pos Vec2) ShardKey`、`Enter(ent EntityID, pos Vec2) (ShardKey, error)`、`Move(ent EntityID, pos Vec2) (MoveDelta, error)`、`Leave(ent EntityID) []ViewerID`、`Subscribers(key ShardKey) []ViewerID`、`Subscribe(viewer ViewerID, key ShardKey) error`、`Unsubscribe(viewer ViewerID, key ShardKey) error`、`Flush(now UnixMilli) int`、`VisibleTo(viewer ViewerID) []EntityID`、`Pending() []Broadcast`、`Lagged(ent EntityID) bool`、`Version(key ShardKey) uint64`。

需要落实的行为：

1）`KeyOf` 把世界坐标除以 `CellSize` 后向下取整得到格坐标，负坐标同样向下取整落到负格，坐标恰好落在格边界时归入坐标较大的一侧；`CellSize` 或 `Budget` 非正时 `Enter` 与 `Move` 一律返回 `ErrInvalidConfig`，不得登记实体。
2）`Enter` 登记实体并生成一条进入广播，广播的 `From` 为零格、`To` 为实体所在格、`Version` 取目标分片当前的订阅版本；同一实体重复进入返回 `ErrEntityExists`，原格位保持不变。
3）同一分片内的实体数达到 `MaxEntitiesPerKey` 后，新的 `Enter` 返回 `ErrShardFull`，失败实体不得出现在任何分片里。
4）`Move` 对未登记实体返回 `ErrEntityUnknown`；同一格内的位移不产生广播，返回的 `MoveDelta` 中 `Changed` 为 false、`Merged` 为 1。
5）跨格位移生成一条差分广播，`From` 为原格、`To` 为新格；同一 tick 内同一实体的多次跨格位移合并为一条，`From` 保留第一次的原格、`To` 取最后一次的落格、`Merged` 累加，中间落格不得出现在待发队列里。
6）同一 tick 内实体跨过两格后又回到原格，视为本 tick 没有变化，不产生任何广播。
7）位移的格差（横纵绝对值之和）达到 `TeleportCells` 时按瞬移处理：丢弃该实体已排队的移动广播，改为先离开后进入两条广播，`MoveDelta` 的 `Teleport` 为 true。
8）`Flush(now)` 按先进先出最多发出 `Budget` 条广播并返回实际条数；没发出的条目留在队列里，对应实体的 `Lagged` 为 true，后续 `Flush` 发出后恢复 false。
9）每个分片的订阅者列表带版本号：`Subscribe` 与 `Unsubscribe` 只有真正改变列表时才把版本加一；重复订阅同一分片不重复记录也不加版本；退订未订阅的分片返回 `ErrNotSubscribed`。
10）`Subscribers` 按观察者编号升序去重；`VisibleTo` 返回观察者订阅的全部分片内实体的并集，按实体编号升序去重；观察者切换所看分片时，可见集按本 tick 结束时的订阅关系重算，重算不占用当帧广播预算。
11）`Leave` 摘除实体、生成离开广播并返回该分片当前的订阅者（升序）；未登记实体的 `Leave` 不报错也不产生广播；实体离开后若下一 tick 的差分队列里仍有它的残留条目，必须随同一次清理丢弃，不得再占预算发出。
12）`Flush` 发出前核对每条广播携带的版本号与目标分片当前版本，不一致的条目直接丢弃且不计入发出条数，离开广播按来源分片核对。

硬约束：并发与原子性上，同一实体的合并、预算截断与队列清理必须在同一临界区内完成，`Flush` 期间到达的 `Move` 不能让调用方读到半条广播；容量上每 tick 的 `Budget` 与每分片的实体上限都必须严格守住；幂等上重复订阅、重复离开不得产生第二条记录。

验收要求：`go test ./...` 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发合并与预算截断自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-a-11`
- 实现文件：`aoi_broadcast_sharder.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`AoiShard`

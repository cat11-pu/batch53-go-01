# 战斗回放事件的二级索引、按实体与时间窗检索以及分段版本一致性

## 题面

回放检索服务上线第三天，运营反馈按角色查一场团战只返回三段事件，点开回放明显缺了开头；换用事件类型查询，结果里又混进了别的分段的记录；同一场回放重建索引之后，页面刷出来的还是上一版数据；分段体积大的场次在构建阶段直接失败，回放页面白屏；还有客服拿到跨越两个分段的窗口查询，同一条事件重复出现了两次。开发把原始事件流和索引结果做了逐条比对，确认事件体本身完整，问题出在索引构建和区间查询这一段。

需要处理的是模块 gsb/batch53-go-game-a-10 下的 replay_entity_indexer.go，包名 task，核心类型 ReplayIndex，事件引用是 EventRef，分段描述是 SegmentRef。对外契约如下，签名不得改动：

```go
func NewReplayIndex(seg SegmentRef) *ReplayIndex
func (r *ReplayIndex) Build(events []ReplayEvent) error
func (r *ReplayIndex) ByEntity(ent EntityID, from, to Tick) []EventRef
func (r *ReplayIndex) ByKind(kind EventKind, from, to Tick) []EventRef
func (r *ReplayIndex) Window(t0, t1 Tick) []EventRef
func (r *ReplayIndex) Rebuild(seg SegmentRef) error
func (r *ReplayIndex) Stats() IndexStats
func (r *ReplayIndex) Segment() SegmentRef
func (r *ReplayIndex) Entities() []EntityID
func (r *ReplayIndex) Kinds() []EventKind
func (r *ReplayIndex) Len() int
func (r *ReplayIndex) Stale() bool
```

需要落地的行为与边界共十二条：

一、Build 拒绝空事件列表并返回 ErrEmptyEvents；实体或类型为空返回 ErrInvalidEvent，Tick 超出分段区间返回 ErrOutOfRange。
二、同一分段重复 Build 必须幂等，事件数、字节数与分片数不叠加，旧索引被整体替换。
三、索引按实体和事件类型两路倒排，EventRef 只保留事件体在原始流中的偏移与长度，不回读事件内容。
四、偏移按事件传入顺序累加，Len 为事件体字节数；查询结果按 Tick 升序，Tick 相同时按原始事件序号稳定排序。
五、ByEntity 与 ByKind 的区间两端都是闭区间，未知实体或未知类型返回空切片而不是报错。
六、Window 返回区间内的全部事件，t0 大于 t1 时返回空；Stats 如实反映事件数、实体数、类型数、字节数、分片数与版本号，Entities 与 Kinds 去重升序。
七、单实体事件数超过 MaxShard 时按 Tick 区间二次分片，分片只影响存储，不影响查询结果。
八、索引内存超过 MaxBytes 时降级为线性扫描，Stats 的降级标记置真，查询仍然返回正确结果，不允许整体构建失败。
九、Rebuild 切换分段后旧索引立即失效：Stale 为真、Len 归零、查询返回空，直到新分段 Build 成功才恢复。
十、时间窗跨越分段边界时，首段尾部和次段头部的同一条事件必须拼接后去重，不能返回两条引用。
十一、同一 Tick 内同一实体的多条事件，必须按原始事件序号稳定排序，不能按写入顺序或名称排序。
十二、构建失败时旧索引保留可用，Stale 不得被置真，查询继续返回上一份完整结果。

硬约束：索引构建与查询允许并发进行，Build 与 Rebuild 期间查询看到的要么是旧索引要么是新索引，不得读到半成品；索引内存有硬上限，超限只允许降级不允许抛错；分段版本一旦变化，旧版本索引必须立即失效。验收以 go test ./... 为准，十五条用例必须全过；不得改动、跳过或按固定输入写死；并发查询与重建场景自行验证；只做本地实现，不引入外部依赖。

## 运行方式

在任务包根目录执行：

```bash
go build ./...
go vet ./...
go test ./... -count=1
```

测试文件位于 `tests/test_replay_entity_indexer_test.go`，与实现同属 `task` 包。

## 模块信息

- 模块路径：`gsb/batch53-go-game-a-10`
- 包名：`task`
- 实现文件：`replay_entity_indexer.go`
- 测试文件：`tests/test_replay_entity_indexer_test.go`

# 令牌撤销列表的分片压缩与区间撤销

## 题面

签发方的撤销列表在月初做压缩之后出了一串问题：压缩前的三条逐条撤销被折成了一个时间区间，可区间之后的令牌跟着一起被判撤销，客服接到大量误伤投诉；运维在压缩进行时补录的一条迟到撤销直接丢失，直到重新上线才被发现；同一个令牌号带着大小写差异被重复撤销了两次，统计报表上的撤销量比真实多出一截。请到 gsb/batch53-go-safety-a-14 的 revocation_shard_compactor.go 里把 RevocationShardCompactor 改到位，调用方按下面的签名使用：NewRevocationShardCompactor(cfg CompactorConfig) *RevocationShardCompactor、Add(entry RevocationEntry) (ShardRef, error)、Contains(tokenID string, issuedAt time.Time) (bool, error)、Compact(shardID string, cutoff time.Time) (ShardStat, error)、Publish(shardIDs []string) (Manifest, error)、Merge(shardIDs []string) (ShardRef, error)、Shards() []ShardRef、Generation(shardID string) (int, error)、Published(version int) (Manifest, bool)、Snapshot() ([]byte, error)、Restore([]byte) error。

需要落实的行为：
1) Add 拒绝无效条目：tokenID 为空、签发时间为零或撤销时间为零都返回 ErrBadEntry；条目按签发时间所在的固定周期分片，返回分片号、桶起始时间、条数和代际。
2) 同一 tokenID 重复撤销是幂等的：第二次返回同一个分片、条数不变、错误为空。
3) 分片条目数不超过 ShardCapacity，满时 Add 返回 ErrShardFull，不得静默丢弃，也不得挤掉已有条目。
4) tokenID 在入库前先归一：去掉首尾空白并统一为小写，再参与判重与计数。
5) Contains 按 tokenID 和签发时间定位分片，命中返回 true，未命中返回 false 且错误为空；tokenID 为空返回 ErrBadEntry。
6) Compact 把 cutoff 之前签发的条目折叠成区间撤销，cutoff 及之后签发的条目保留逐条记录；返回的统计包含保留条目数、区间数和丢弃数，未过期条目的丢弃数必须为零。
7) 压缩进行中到达的、签发时间早于 cutoff 的迟到撤销必须并入区间撤销，不能丢失，也不能另起一个分片把它藏起来。
8) 区间撤销和逐条撤销同时命中同一个令牌时结论一致，统计上也不能重复计数。
9) Publish 校验分片列表，未知分片返回 ErrUnknownShard，空列表返回 ErrBadShardList；清单版本从一递增，总数是去重后的撤销令牌数，按版本重复读取结果一致。
10) Merge 至少需要两个分片，生成代际加一的新分片并取代输入分片，单个分片返回 ErrBadShardList；被取代分片上的后续写入以当前代际为准，不得产生两条同 token 记录。
11) Compact 的 cutoff 为零值返回 ErrBadCutoff，未知分片返回 ErrUnknownShard；Compact 之后分片的内存视图与 Contains 的判定必须一致。
12) Snapshot 序列化分片、区间、代际与清单版本，Restore 整份替换；载荷损坏返回 ErrBadSnapshot 且不改变现有状态。

硬约束：并发与原子性方面，Merge 与 Add 冲突时以显式代际裁决，读取者看到的要么是合并前的一组分片，要么是合并后的新分片；容量方面，分片条目上限在并发写入下也必须严格守住；幂等方面，重复撤销同一令牌不得改变总数。快照与重启方面，恢复后区间撤销与逐条记录的判定结果必须和快照前一致。

验收要求：go test ./... 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发合并与重启恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-a-14`
- 实现文件：`revocation_shard_compactor.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`RevocationShard`

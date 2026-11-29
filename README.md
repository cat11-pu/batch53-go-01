# 文件完整性基线的代际发布

## 题面

凌晨的完整性审计连续报了三次互相矛盾的结论：同一批目录分片重扫两遍，代根一个变一个没变，台账却显示两次都成功；值班同学按变更单提升了某一代基线，第二天发现还有两片没汇报，报告里却写着全量覆盖；更离谱的是一台机器要回滚到上一代，直接报「代不存在」，可运维在保留列表里明明看得到它。追下去才发现，这套基线管理把「分片摘要到齐」「水位线到位」「代根已签发」当成三件互不相干的事，保留几代、淘汰的代能不能回滚，也从来没有定论。

问题落在 `gsb/batch53-go-safety-d-01` 的 `integrity_baseline_ledger.go`，包名 `task`，台账类型 `Ledger`，配置 `Config` 含 MaxGenerations、ShardLimit、Now（为空时取系统时钟）。分片规格 `ShardSpec` 有 Name、Prefix；分片摘要 `Digest` 为字符串；代根 `Root` 有 Gen、Hex、Shards、SealedAt；文件戳 `FileStamp` 有 Path、Size、Digest；漂移 `Drift` 有 ID、Path、Kind、Expected、Observed；变更单 `ChangeTicket` 有 ID、Gen、Operator。漂移种类常量 `DriftAdded`、`DriftRemoved`、`DriftChanged` 的取值分别是 added、removed、changed。

公开入口保持不变：

```go
func NewLedger(cfg Config) *Ledger
func (l *Ledger) BeginGeneration(gen uint64, shards []ShardSpec) error
func (l *Ledger) PutShardDigest(gen uint64, shard string, d Digest) error
func (l *Ledger) PutShardFiles(gen uint64, shard string, files []FileStamp) error
func (l *Ledger) Watermark(gen uint64, done int) error
func (l *Ledger) SealGeneration(gen uint64) (Root, error)
func (l *Ledger) Promote(gen uint64, ticket ChangeTicket) error
func (l *Ledger) DiffShard(gen uint64, shard string, files []FileStamp) ([]Drift, error)
func (l *Ledger) PendingDrifts(gen uint64) []Drift
func (l *Ledger) Acknowledge(driftID string, until time.Time) error
func (l *Ledger) RollbackTo(gen uint64) error
func (l *Ledger) Current() (uint64, bool)
func (l *Ledger) Generations() []uint64
func (l *Ledger) Shards(gen uint64) []string
func (l *Ledger) ShardDigest(gen uint64, shard string) (Digest, bool)
func (l *Ledger) Dropped() []uint64
```

需要落地的行为与边界：

① 代编号从 1 起，0 报 `ErrInvalidGeneration`；同一代重复开工报 `ErrGenerationExists`；分片列表为空报 `ErrNoShards`，名称为空或重复报 `ErrShardDuplicate`，数量超过 ShardLimit 报 `ErrShardLimit`；`Shards` 按开工时的登记顺序返回，`Generations` 升序。

② 摘要按 (gen, shard) 幂等覆盖：同值重复写入不改变任何计数，异值在封代前覆盖，封代后再写报 `ErrGenerationSealed`；未知代报 `ErrGenerationUnknown`，未登记分片报 `ErrShardUnknown`，空摘要报 `ErrBadDigest`。

③ 水位线单调不减，回退报 `ErrWatermarkRegress`；分片摘要缺任何一片时封代报 `ErrShardsIncomplete`，水位未到分片总数时报 `ErrWatermarkShort`，两个前提都满足才签发代根。

④ 代根 Hex 为 16 位小写十六进制，只由分片名称与摘要汇总而成，与摘要写入先后无关；同一代重复封代返回同一个 `Root`（含 SealedAt），不得产生新根。

⑤ `Promote` 要求该代已签发代根（否则 `ErrRootMissing`）、变更单 Gen 与目标代一致（否则 `ErrTicketMismatch`）、变更单 ID 非空（否则 `ErrTicketInvalid`）；提升只能向前，重复提升当前代报 `ErrGenerationStale`。

⑥ 同一文件同时落在两个分片的重叠区间时，代根与漂移都按分片边界各自归属，不做跨分片去重，两个分片各维护自己的文件戳表。

⑦ 分片重扫期间文件被删除又重建、inode 被复用时，只要尺寸与摘要一致就仍判为未漂移，台账不得凭 inode 变化单独判定篡改。

⑧ `DiffShard` 只在代根已签发后可用，否则 `ErrRootMissing`；该分片没有登记过文件戳报 `ErrShardFilesMissing`，同一分片内出现重复路径报 `ErrDuplicateFileStamp`，路径不在分片 Prefix 下报 `ErrFileOutsideShard`；输出按 Path 升序，Kind 取 `DriftAdded`、`DriftRemoved`、`DriftChanged`，同一输入重复比对得到同一批 Drift ID。

⑨ `PendingDrifts` 按 Path 升序返回未核销或核销已到期的漂移；`Acknowledge` 的截止时间必须晚于 Now，否则 `ErrAckDeadline`，未知漂移报 `ErrDriftUnknown`，重复核销以最后一次截止时间为准。

⑩ `RollbackTo` 只能回到已签发且未被淘汰的旧代：回到当前代报 `ErrGenerationStale`，目标已被淘汰报 `ErrGenerationEvicted`，从未存在报 `ErrGenerationUnknown`；回滚后 `Current` 立即反映旧代。

⑪ 只保留最近 MaxGenerations 代（含当前代），超出从最旧淘汰，`Dropped` 升序返回被淘汰代；被淘汰代不得再提升或回滚。

⑫ 并发：`PutShardDigest`、`PutShardFiles`、`Watermark`、`SealGeneration`、`DiffShard` 会被多个重扫 worker 同时调用，同一 (gen, shard) 的写入必须原子，封代与提升对读方要么全可见要么全不可见，任何时刻都不得观察到只到齐一半的分片集合，读路径必须看到完整校验过的状态。

硬约束：代数保留是有上限的资源约束，淘汰后的回滚必须显式失败而不是静默降级；摘要、文件戳与水位线三类写入必须共享同一本账，封代瞬间不得先对外宣布代根再补齐分片。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与代际恢复场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-d-01
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-d-01`，包名 `task`，实现文件 `integrity_baseline_ledger.go`，测试位于 `tests/test_integrity_baseline_ledger_test.go`。

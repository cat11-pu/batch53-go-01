# 权限位审计的分片聚合与报告定稿

## 题面

安全组在季度审计里被三份互相打架的报表卡住了：同一批目录扫了两轮，一轮把某个共享目录报成「世界可写且无粘滞位」，另一轮因为它带了粘滞位而漏报，两份报告的前缀统计却都显示计数为零；一台机器因为挂载点重叠被重复计数，汇总文件数多出四成；到了定稿环节，分片还没汇报完就有同学点了生成，报告落库时标记为完整，补扫结果再也进不去。审计追问「这一轮到底算不算违规」时，豁免单和补扫时间先后不同，说不清。

问题落在 `gsb/batch53-go-safety-d-03` 的 `mode_bit_auditor.go`，包名 `task`，审计器类型 `Auditor`，配置 `Config` 含 MaxFindings、MaxPrefixes、Now（为空时取系统时钟）。记录 `ModeRecord` 有 Path、Mode、Dev、Ino、IsDir；分片 `Shard` 有 Name、Records；结论 `Finding` 有 Path、Class、Severity；前缀统计 `PrefixStat` 有 Prefix、Files、Dirs、WorldWritable、Findings；差异 `Change` 有 Path、Kind、Prev、Cur；报告 `Report` 有 ScanID、GeneratedAt、Records、Shards、Findings、Top、Truncated、Complete；导出状态 `State` 承载扫描、报告、豁免与基线。模式位常量是 `ModeSetuid`、`ModeSetgid`、`ModeSticky`、`ModeGroupWrite`、`ModeWorldWrite`、`ModePermMask`；结论类别常量是 `ClassWorldWritableFile`、`ClassWorldWritableDir`、`ClassSetuidFile`、`ClassSetgidFile`、`ClassSetgidDir`；差异类别常量是 `ChangeAdded`、`ChangeRemoved`、`ChangeModeChanged`、`ChangeReplaced`。

公开入口保持不变：

```go
func NewAuditor(cfg Config) *Auditor
func (a *Auditor) Start(scanID string, shards []string) error
func (a *Auditor) Scan(root string, shards []Shard) ([]ModeRecord, error)
func (a *Auditor) Classify(rec ModeRecord) ([]Finding, error)
func (a *Auditor) Exempt(path string, until time.Time, reason string) error
func (a *Auditor) Exemption(path string) (time.Time, bool)
func (a *Auditor) Aggregate(prefix string) PrefixStat
func (a *Auditor) Finalize(scanID string) (Report, error)
func (a *Auditor) Drift(prev, cur []ModeRecord) []Change
func (a *Auditor) LoadBaseline(scanID string) error
func (a *Auditor) Baseline() []ModeRecord
func (a *Auditor) Fetch(scanID string) (Report, bool)
func (a *Auditor) Snapshot() State
func (a *Auditor) Restore(s State) error
```

需要落地的行为与边界：

① `Start` 要求 scanID 非空（否则 `ErrScanIDEmpty`）、分片非空（否则 `ErrNoShards`）、名称非空且不重复（否则 `ErrShardDuplicate`）；已有进行中的扫描或同一 ID 重复开工报 `ErrScanExists`。

② `Scan` 要求 root 非空（否则 `ErrNoRoot`）；输入分片的名称必须都在本次扫描声明过，否则 `ErrShardUnknown`；同一分片重复提交报 `ErrShardDuplicate`；记录的路径不在 root 之下（按路径段边界判断）报 `ErrPathOutsideRoot`。

③ 记录身份 Dev 或 Ino 为 0 报 `ErrBadIdentity`，Mode 超出 `ModePermMask` 报 `ErrBadMode`；跨分片按 (Dev, Ino) 去重，保留先声明分片里的那条；合并结果按 Path 升序返回，分片可以分批提交，未提交的分片留给后续调用。

④ `Classify` 只看权限位，不解释 ACL 与属主：世界可写的普通文件记 `ClassWorldWritableFile` 严重度 3；世界可写且无粘滞位的目录记 `ClassWorldWritableDir` 严重度 4；带粘滞位的世界可写目录不产生结论；setuid 普通文件记 `ClassSetuidFile` 严重度 4；setgid 普通文件记 `ClassSetgidFile` 严重度 2；setgid 目录记 `ClassSetgidDir` 严重度 2。

⑤ 同一记录命中多条时，结论按严重度降序、类别升序、路径升序返回；mode 为 0 的记录不产生任何结论。

⑥ `Exempt` 要求路径绝对（否则 `ErrBadPath`）、理由非空（否则 `ErrExemptInvalid`）、截止时间晚于 Now（否则 `ErrExemptExpired`）；`Exemption` 读回该路径的截止时间，重复豁免以最后一次为准。

⑦ `Aggregate` 按路径段边界统计：前缀 `/etc` 命中 `/etc/passwd`，不命中 `/etcetera/x`；Files、Dirs、WorldWritable、Findings 各自独立计数，结论数按该前缀下记录的 `Classify` 结果累计。

⑧ `Finalize` 要求全部声明分片都已汇报，否则 `ErrScanIncomplete`，未知或已关闭的 scanID 报 `ErrScanUnknown`；报告 Complete 置真、GeneratedAt 取 Now，Findings 超过 MaxFindings 时截断并置 Truncated，Top 按结论数降序、前缀升序截到 MaxPrefixes。

⑨ setgid 目录内新建文件自动继承组身份，下一轮扫描不得把这种正常文件报成漂移，漂移判定只比较 mode 位与 (Dev, Ino)。

⑩ 豁免到期与分片补扫完成的先后顺序，决定该轮报告里这条记录是否仍算违规，先到期后补扫与先补扫后到期必须给出不同结论。

⑪ `Drift` 按 Path 对齐两份记录：同一路径 (Dev, Ino) 变化记 `ChangeReplaced`，仅 mode 变化记 `ChangeModeChanged`，只出现在前一份记 `ChangeRemoved`，只出现在后一份记 `ChangeAdded`，按 Path 升序返回。

⑫ `LoadBaseline` 只接受已定稿的扫描，未定稿报 `ErrNotFinalized`，未知报 `ErrScanUnknown`；`Baseline` 返回按 Path 升序的副本；`Snapshot`/`Restore` 保留扫描进度、报告、豁免与基线，报告计数为负或分片名重复等不自洽状态报 `ErrStateInvalid`。

硬约束：定稿是有上限的资源约束，Findings 与 Top 的截断必须显式标记，不得静默丢弃；并发方面 `Scan`、`Finalize`、`Fetch`、`Snapshot` 会被多台扫描器同时调用，同一 scanID 的定稿只允许发生一次，重复与并发调用必须返回同一份报告，聚合计数不得出现半新半旧。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与补扫场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-d-03
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-d-03`，包名 `task`，实现文件 `mode_bit_auditor.go`，测试位于 `tests/test_mode_bit_auditor_test.go`。

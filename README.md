# 审计链同序号分叉的判定与隔离故障

## 题面

合规审计在月度核对时发现同一条租户事件链上出现了两套互相矛盾的历史：序号 4821 在两个副本里挂着不同的前序哈希，控制台上却只显示一条链，查询接口返回的证据也只覆盖其中一套；更糟的是分叉发生后该租户的写入没有被挡住，新记录继续挂到其中一支上，把两条链搅在一起。值班同学尝试手工隔离可疑段，却发现隔离只是改了个标记，回收任务照样把证据段删掉；指定胜出段之后，败方段还能被新的写入追加。另有一次租户从旧部署切到新部署、序号从头开始，系统直接报出分叉并拦掉了全部写入，事后确认是误判。

问题落在 `gsb/batch53-go-safety-d-08` 的 `audit_equivocation_guard.go`，包名 `task`；`ChainAnchor` 是链上某个位置的锚点，`Record` 是一条审计记录，`Guard` 为每个租户维护独立哈希链并承担分叉检测。现有行为与约定不符，请按下列接口修正：

```go
func NewGuard(cfg Config) *Guard
func (g *Guard) Append(rec Record) (ChainAnchor, error)
func (g *Guard) Observe(anchor ChainAnchor) error
func (g *Guard) VerifySegment(seg SegmentID) (Verdict, error)
func (g *Guard) Quarantine(seg SegmentID, reason string) error
func (g *Guard) Evidence(seg SegmentID) ([]Record, error)
func (g *Guard) ResolveFork(seq uint64, winner SegmentID) error
func (g *Guard) Head(tenant string) (ChainAnchor, bool)
func (g *Guard) Forked(tenant string) bool
func (g *Guard) Segments() []SegmentID
func (g *Guard) Collect(at time.Time) int
```

行为清单：

1. 每个租户一条独立哈希链：首条记录序号为 1、前序哈希为空串，之后序号逐条加一，哈希随租户、序号、前序哈希和载荷变化；`Head` 返回最新锚点，`Segments` 按创建顺序列出全部段；段按租户划分，不同租户的记录不会落进同一段。
2. `Append` 对租户为空的记录返回 `ErrInvalidRecord`；写入按租户串行，并发写入不得出现重复序号、断链或覆盖，其他租户不受影响。
3. 每 `SegmentSize` 条记录切一个新段（未配置时按 4），段总数受 `MaxSegments` 限制（未配置时按 8）；需要开新段但已达上限时返回 `ErrSegmentLimit`，链头不得前进。
4. `Observe` 对同租户、同序号且前序哈希相同的锚点视为重复心跳，幂等返回 nil，不改变链头。
5. 同租户、同序号出现两个不同前序哈希即判分叉：本地段与对端段同时进入隔离区，`Forked` 为真，该租户后续 `Append` 返回 `ErrTenantForked`，其他租户照常写入。
6. `VerifySegment` 对健康段返回 healthy、隔离段返回 quarantined、分叉败方返回 fork loser，未知段返回 `ErrUnknownSegment`。
7. `Quarantine` 幂等，重复隔离同段返回 nil；手工隔离不阻塞该租户写入，只影响回收与证据查询。
8. `Evidence` 按序号升序返回段内记录，最多 `MaxEvidence` 条（未配置时按 4，超出时保留最新），未知段返回 `ErrUnknownSegment`；对端段只有锚点、没有本地记录时返回空切片。
9. `Collect` 只回收健康、非活动、最后写入时间早于 at 减去 `Retention`（未配置时按 24 小时）的段并返回数量；隔离段与败方段不计入常规回收，证据必须继续可查。
10. `ResolveFork` 只能解析已登记的分叉，胜出段必须是分叉两段之一，否则返回 `ErrForkNotFound`；解析后解除写阻塞、胜出段恢复健康、败方段转为只读、该租户从新段继续写入。
11. 租户在两套部署之间切换写入、序号被重置时，不得仅凭序号回退判定分叉，必须结合前序哈希判断，避免把正常重放当成等价冲突。
12. 段被裁剪后锚点仍指向已不存在段的首哈希时，查询与校验必须给出确定结果而不是崩溃或死循环，证据缺口要有稳定返回。

硬约束：同一租户的写入必须串行提交，链头、段分配与哈希计算在并发下保持一致；隔离与回收的容量边界固定，证据保留不得被常规回收侵蚀。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与解析场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-d-08
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-d-08`，包名 `task`，实现文件 `audit_equivocation_guard.go`，测试位于 `tests/test_audit_equivocation_guard_test.go`。

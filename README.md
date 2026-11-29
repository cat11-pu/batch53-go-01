# NAT 映射老化与端口隔离故障

## 题面

某云骨干的 NAT 网关在晚高峰出现连接被莫名切断：一个已建立的 TCP 会话空闲不到十分钟就被回收，而另一批半开连接却挂了半小时仍占着公网端口；运维还发现端口释放后立刻被新连接复用，回程流量串到了别的租户，安全审计把这次事件定为会话隔离失效。更麻烦的是，表满以后回收顺序不可预期，活跃映射偶尔被清掉，早已关闭的记录却还占着位置。

问题落在 `gsb/batch53-go-safety-c-16` 的 `nat_mapping_aging_table.go`，包名 `task`，映射条目类型 `MappingEntry`，表 `Table`，配置 `AgingConfig`（PublicIP、TCPEstablishedIdle、TCPHalfOpenIdle、UDPIdle、Quarantine、MaxEntries、PublicPortMin、PublicPortMax），流键 `FlowKey`，协议 `Protocol`，状态 `TCPState`。请按下列约定修正行为：

func NewTable(cfg AgingConfig) *Table
func (t *Table) Lookup(key FlowKey) (MappingEntry, bool)
func (t *Table) Create(key FlowKey, now time.Time) (MappingEntry, error)
func (t *Table) Touch(key FlowKey, now time.Time) error
func (t *Table) Close(key FlowKey, now time.Time) int
func (t *Table) Age(now time.Time) int
func (t *Table) Snapshot() ([]MappingEntry, error)
func (t *Table) Restore(entries []MappingEntry) error
func (t *Table) MarkEstablished(key FlowKey, now time.Time) error
func (t *Table) Len() int
func (t *Table) PublicPort(key FlowKey) (uint16, error)
func (t *Table) QuarantineRemaining(port uint16, now time.Time) time.Duration

行为清单：

1. Create 校验流键：协议只允许 TCP 与 UDP，源目地址必须为同一地址族的有效地址，端口非零，否则返回 ErrInvalidFlow；同一流键重复登记返回 ErrDuplicateFlow。
2. 新映射分配公网端口时从端口池取最小可用值，跳过在用端口与隔离期内端口，池耗尽返回 ErrPortExhausted。
3. 老化阈值按协议与状态分档：TCP 已建立用 TCPEstablishedIdle，TCP 半开用 TCPHalfOpenIdle，UDP 用 UDPIdle，Age 一次扫描返回本次删除的条目数。
4. Touch 只刷新 LastSeen，不改 CreatedAt 与公网端口；未知流键返回 ErrKeyNotFound。
5. Close 立即把映射从活跃查找中摘除并启动端口隔离，返回本次关闭的条目数；被关闭的条目在隔离期内继续占住公网端口。
6. 同一内网地址端口在隔离期内发起新连接的判定必须明确：是拒绝新映射还是分配新端口，不能静默复用旧端口。
7. TCP RST 与 FIN 同时到达时的关闭计数必须确定，重复关闭同一映射不得重复计数。
8. 表容量达到 MaxEntries 时优先回收已关闭条目，其次回收最久未用的活跃条目，回收必须是原子删除。
9. 老化扫描与 Touch 并发时的存活判定必须确定：要么本轮按旧时间判定，要么看到刷新后的时间，不得删除刚被续期的映射。
10. Snapshot 按公网端口升序输出，包含隔离中的关闭条目；Restore 校验重复流键与非法端口，不自洽返回 ErrStateInvalid，恢复后隔离剩余时长为配置值减去已过去的关闭时间。
11. Len 只统计活跃映射，不包含隔离中的关闭条目；PublicPort 对未知或已关闭映射返回 ErrKeyNotFound。
12. 并发 Lookup、Create、Age 不得让查找读到已回收条目，同一端口不得在同一时刻分配给两条映射。

硬约束：映射回收与端口分配必须原子，查找路径不得观察到删除一半的状态；表容量与端口池是两条硬上限，回收顺序必须先关闭后最久未用；快照恢复后隔离期的剩余时长必须按关闭时刻延续，重启不得让隔离端口立即可用。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与恢复场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-c-16
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-c-16`，包名 `task`，实现文件 `nat_mapping_aging_table.go`，测试位于 `tests/test_nat_mapping_aging_table_test.go`。

# gsb/batch53-go-safety-c-10

- 模块路径：`gsb/batch53-go-safety-c-10`
- 包名：`task`
- 文件：`ip_reputation_table.go`
- 测试：`tests/test_ip_reputation_table_test.go`（15 条）

## 题面

风控同事在网关日志里看到同一批扫描源半小时内反复触发认证失败，信誉分表却没有把这些 IP 拉进拦截档，重启后分数还全部归零，几条白名单地址也被淘汰掉了。追查发现分数只做累加不做时间衰减，淘汰只按插入顺序，容量判断把白名单也算成普通条目，真正该拦的地址没有被拦，正常合作方的地址反而被误伤。现在把这张表落到 gsb/batch53-go-safety-c-10 的 ip_reputation_table.go，包名 task，核心类型叫 ReputationEntry，负责信誉分的记录、衰减、分级与容量控制。

对外接口按以下签名落地：

```go
func NewTable(cfg ReputationLimits) *Table
func (t *Table) Limits() ReputationLimits
func (t *Table) Observe(ip netip.Addr, ev Event, now time.Time) (ReputationEntry, error)
func (t *Table) Score(ip netip.Addr, now time.Time) (int, bool)
func (t *Table) Classify(ip netip.Addr, now time.Time) Tier
func (t *Table) Decay(now time.Time) int
func (t *Table) Size() int
func (t *Table) Whitelist(ip netip.Addr) error
func (t *Table) Drop(ip netip.Addr) bool
func (t *Table) Snapshot() ([]ReputationEntry, error)
func (t *Table) Restore(entries []ReputationEntry) error
```

行为要求：

1. Limits 返回构造时的 ReputationLimits，供调用方核对阈值。
2. Observe 对非法地址返回 ErrInvalidAddr；权重绝对值超过一千返回 ErrInvalidEvent；合法事件把权重叠加到衰减后的分数上，Hits 加一，Updated 推进到 now。
3. 分数更新必须是原子的读改写，同一 IP 的并发 Observe 不得丢事件，最终分数等于全部权重之和。
4. 单次衰减按半衰期闭式计算，经过一个完整半衰期分数整除二，经过多个半衰期连续折半；任意时刻的 Score 结果与 Decay 调用次数、调用顺序无关。
5. Score 返回指定时刻的衰减分数与是否存在，未知地址返回零值与 false；Classify 按分数落到 Neutral、Suspect、Blocked 三档，阈值为 SuspectBelow 与 BlockedBelow，分数正好等于阈值时按更高一档处理，不能因为取整在边界上来回抖动。
6. Decay 推进全表，分数衰减到零的普通条目被移除并计入返回值。
7. 白名单条目不参与衰减、不参与淘汰，Observe 只累计 Hits 不改变分数。
8. 表容量由 MaxEntries 硬约束；新地址写入时若已满，按分数升序、分数相同按 Updated 升序淘汰一条普通条目。
9. 容量已满且剩余条目全部是白名单时，新地址写入返回 ErrTableFull，不得淘汰白名单。
10. Drop 删除普通条目并返回 true，未知或白名单条目返回 false。
11. Snapshot 按地址字节序升序返回全部条目；Restore 遇到非法地址、负分数或重复地址返回 ErrSnapshotCorrupt，失败时不得改动现有表。
12. Restore 的条目数不得超过 MaxEntries，超出返回 ErrTableFull；IPv4-mapped IPv6 地址要按对应 IPv4 归一化，同一主机的两种写法必须落到同一条目。

硬约束：读改写与淘汰在同一临界区内完成，并发 Observe 与 Decay 不得让同一事件被计两次或丢失；衰减只依赖条目自身的 Updated 与传入时刻，不依赖后台定时器；快照恢复后，同一时刻查询得到的分数必须与原表一致。

验收方式：go test ./... 的 15 条必须全过；不得修改测试、跳过或用固定输入写死结果；并发与恢复场景自行压测；只做本地实现，不引第三方依赖。

## 运行方式

在任务包根目录执行：

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

# 命名空间逃逸的差分告警失灵

## 题面

凌晨一轮容器巡检上线后，值班同学发现告警与事实完全对不上：某个业务容器在两次巡检之间一度把 mnt 命名空间切到宿主一侧又切回来，事后翻记录却什么都没有；另一个容器持续把 pid 链接指向新的命名空间，签名相同的告警反复重发，抑制窗口形同虚设；还有同学手工登记了允许组合之后，逃逸仍然天天升级为告警，而巡检进程重启后同一容器的序号从零重来，历史里出现两条同号快照，排障时无法判断谁在前谁在后。

问题落在 `gsb/batch53-go-safety-d-11` 的 `ns_escape_diff_guard.go`，包名 `task`，单次采集结果结构 `NsSnapshot`，判定器 `Guard`，配置 `Config` 含 Root、HistoryLimit 与可注入时钟 Now。命名空间种类用 `NsKind`，取值为 init、mnt、pid、user；允许组合 `NsCombo` 与逃逸记录 `Escape` 都按容器归属。请按下列约定修正行为：

func NewGuard(cfg Config) *Guard
func (g *Guard) Capture(cid string) (NsSnapshot, error)
func (g *Guard) Profile(cid string, allowed NsCombo) error
func (g *Guard) Diff(prev, cur NsSnapshot) []Escape
func (g *Guard) Decide(esc Escape) (Verdict, error)
func (g *Guard) Suppress(cid string, sig string, until time.Time) error
func (g *Guard) History(cid string, n int) []NsSnapshot
func (g *Guard) Latest(cid string) (NsSnapshot, bool)
func (s NsSnapshot) Link(k NsKind) (string, bool)
func (g *Guard) Reconcile() (int, error)

行为清单：

1. 采集根目录由 Config.Root 指定，每个容器在 Root 下有自己的子目录，其 ns 子目录里以 init、mnt、pid、user 四个名字存放链接，Capture 读取链接目标；Root 为空或 HistoryLimit 非正时返回 ErrInvalidConfig。
2. 四类链接缺任意一类，Capture 返回 ErrSnapshotIncomplete；容器名为空时返回 ErrContainerUnknown。
3. 同一容器的快照序号从 1 开始逐次递增，进程重启后也不从零重来；采集时刻取配置里的时钟。
4. History 按从旧到新返回最近 n 条；n 超过保留数时返回全部；未知容器返回空。
5. 每个容器只保留 HistoryLimit 条快照，超出后淘汰最旧的一条，保留数不随调用次数增长。
6. Latest 返回该容器最近一条快照与是否存在标记。
7. Profile 登记或覆盖允许组合；Allowed 为空时返回 ErrProfileEmpty。
8. Diff 只报告目标发生变化或新出现的链接，不报告短暂变化后又回到基线的链接，结果按 init、mnt、pid、user 的固定顺序排列；签名格式为“容器/种类/新目标”。
9. Diff 的两个快照属于不同容器时返回空，不做跨容器比较。
10. Decide 在签名为空时返回 ErrSignatureEmpty，容器没有允许组合时返回 ErrProfileMissing；新目标落在允许组合内返回 VerdictAllow，落在组合外返回 VerdictAlert。
11. Suppress 的 until 不晚于当前时刻时返回 ErrSuppressExpired；抑制期内的同签名判定返回 VerdictSuppressed，不重复告警；抑制只按签名与截止时间生效，不依赖该容器快照是否还在保留窗口内。
12. Reconcile 清理到期抑制并返回清理条数。

硬约束：Capture、History、Latest、Decide、Reconcile 必须并发安全，多个采集协程并行时序号不得重号也不得丢号；每容器快照保留条数是固定上限，长时间运行后内存里只能留下最近 HistoryLimit 条；单次采集失败不得污染已有历史，失败调用也不推进序号。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与边界场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-d-11
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-d-11`，包名 `task`，实现文件 `ns_escape_diff_guard.go`，测试位于 `tests/test_ns_escape_diff_guard_test.go`。

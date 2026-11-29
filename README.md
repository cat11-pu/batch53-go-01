# DNS 应答归属校验与递归缓存准入

## 题面

一家公共解析服务在切流后接到告警：某个被劫持的域名只在上游应答里塞了一条别的区域的记录，缓存却把整包内容都写了进去，随后同网段的用户被解析到错误地址。复核又发现两类相反的现象：回显大小写对不上的应答被直接放行，而语义完全正确的回显却被误杀；授权区裁切与通配符组合时，越界的记录也能混进缓存，直到整区清空才恢复。请在 gsb/batch53-go-safety-c-04 的 dns_answer_bailiwick_guard.go 里把 CacheAdmission 与 Guard 补全，包名 task，调用方按以下签名接入：NewGuard(cfg BailiwickLimits) *Guard、Check(query Question, resp *Msg) (CacheAdmission, error)、Admit(adm CacheAdmission, now time.Time) error、Reject(reason RejectCode) int64、Purge(zone string) int、Lookup(name string, typ uint16) (CacheAdmission, bool)、Size() int、Zones() []string、Generation() uint64、Snapshot() (GuardStats, error)、Restore(stats GuardStats) error。

需要落实的行为：

1) 配置要求 MaxPerZone 至少为 1、MaxTTL 大于 0、MinTTL 不大于 MaxTTL；不满足时 Check、Admit、Snapshot 一律返回 ErrBadLimits。
2) Check 要求响应非空、问题区的名称与类型和查询一致、答案区至少一条记录，否则返回 ErrBadMsg，且不产生任何缓存结论。
3) 答案区与授权区的每条记录名必须等于问题名或落在问题名之下，越界返回 ErrBailiwick，整包拒绝，禁止只缓存其中合法的部分。
4) 记录 TTL 超过 MaxTTL 返回 ErrTTLExceeded；低于 MinTTL 时按 MinTTL 抬升，同一应答取抬升后的最小值作为准入 TTL。
5) 开启 0x20 回显校验时，应答回显串必须与问题名逐字符一致，否则返回 ErrCaseEcho；关闭该开关时不做这项检查。
6) CNAME 链跨多个授权域时，按链上每一跳的归属逐跳判定，只要有一跳跃出问题名所在授权域，整条链拒绝，不允许把链尾的合法记录单独留下。
7) 通配符记录与授权区裁切同时出现时，不得因为通配符本身合法就接受裁切点之外的记录，裁切点必须按最具体的授权区计算。
8) 通过校验的准入结果带规范化后的名称、按问题名归一化得到的所属区、TTL、按名称和类型排序的记录以及当前代际号，调用方不必再归一化。
9) Admit 拒绝代际号与当前不一致的准入并返回 ErrStaleAdmission；相同名称与类型的条目覆盖旧值，不增加条目计数；每区条目数达到 MaxPerZone 时淘汰该区最旧的未受保护条目；受保护条目始终保留，整区都受保护时返回 ErrZoneLimit，新条目不得挤掉它们。
10) Reject 按原因原子累加并返回累加后的计数，空原因不计数；不同原因的计数互不影响。
11) Purge 删除名称等于该区或位于该区之下的所有条目，返回删除数并让代际号加一；Snapshot 按名称排序输出条目、拒绝计数与代际号，Restore 校验重复键、空名称与缺少记录，非法内容返回 ErrBadStats 且不改动现有缓存。

硬约束：多个解析协程会同时调用 Check、Admit、Reject 与 Purge，拒绝计数必须原子累加，Purge 与 Admit 靠代际号让旧准入失效，任何时刻不得出现半份条目；快照与恢复要么全成要么全不成，恢复期间并发读取只能看到旧缓存或新缓存。每区条目数受配额约束，反复刷新同一名称不得让计数持续增长。

验收要求：go test ./... 的 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发准入与快照恢复自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-c-04`
- 实现文件：`dns_answer_bailiwick_guard.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`CacheAdmission`、`Guard`

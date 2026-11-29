# batch53-go-safety-d-22 / coredump_policy_router

模块路径 `gsb/batch53-go-safety-d-22`，包名 `task`，实现文件 `coredump_policy_router.go`，对外类型 `DumpRequest`（路由对象 `Router`）。

<!-- PROMPT-START -->
值班夜里有台网关进程连续段错误，三次崩溃只留下两个转储文件，另一个写成了零字节却照样占掉了配额；同一台机器上另一份来自特权守护进程的转储被当成普通请求写进了共享目录，事后被安全组判为敏感数据外泄；还有一次批量崩溃把转储盘写满，根分区跟着告警，规则里明明写了按 uid 分流却完全没生效。请把这条崩溃转储的路由与配额逻辑补齐，模块路径 gsb/batch53-go-safety-d-22，实现文件 coredump_policy_router.go，包名 task，核心类型 DumpRequest，路由对象 Router。

对外签名固定为：NewRouter(cfg Config) *Router、Policy(rules []Rule) error、Decide(req DumpRequest) (Route, error)、OpenWriter(route Route) (Writer, error)、Throttle(pid uint32, at time.Time) error、Dedupe(digest string, at time.Time) (bool, error)、Record(req DumpRequest, size int64) error、Explain(req DumpRequest) string、Usage(pid uint32) int64、Stats() Stats、Reset() error、Close() error。

要处理的具体故障与边界：

（1）Policy 整组替换规则：Kind 只认 file、pipe、none 三种，file 必须带路径，UID 与 Cgroup 都为空的规则不合法返回 ErrBadRule，选择器完全相同的两条规则返回 ErrDuplicateRule；调用失败时旧规则必须保持可用。

（2）Decide 先看特权位：请求来自特权进程时无条件返回 Kind 为 none 的路线，Reason 为 privileged process，不写任何配额也不加计数。

（3）其余请求先匹配 UID 完全相等的规则，再匹配 Cgroup 相等的规则，Reason 分别为 uid rule 与 cgroup rule；都没命中走 DefaultPath，Reason 为 default，DefaultPath 为空返回 ErrNoRoute。Explain 只做推演，说明里要带上 pid、信号和路线，特权请求含 privileged 字样，默认路线含目标路径，且不得扣配额或加计数。

（4）Throttle 对同一 pid 在 ThrottleWindow 内的第二次调用返回 ErrThrottled，间隔正好等于窗口时放行；窗口为正才生效；pid 为 0 返回 ErrBadRequest。

（5）Record 以 PID 与 StartTime 组成进程实例键：同一实例重复登记返回 ErrDuplicateRequest，用量与计数都不动。

（6）Record 的 size 必须为正，否则返回 ErrBadSize；pid 为 0 返回 ErrBadRequest，这两种情况都不许产生任何记账。

（7）单进程配额按 pid 累计，超过 MaxPerProcess 返回 ErrQuotaExceeded 且不扣任何字节；全局累计超过 MaxGlobal 返回 ErrGlobalQuota；两个配额都通过才同时记账，绝不允许只记一边。

（8）OpenWriter 对 Kind 为 none 的路线返回 ErrRouteDisabled，对不认识的 Kind 或没有路径的 file 路线返回 ErrBadRoute。

（9）写出的转储必须先落固定头：二十字节，依次是大端 pid 四字节、uid 四字节、信号四字节、Unix 纳秒时间戳八字节；没写头就写正文返回 ErrHeaderMissing，头只能写一次；Commit 之后再写正文、再写头、再 Abort 一律返回 ErrWriterClosed；Bytes 返回当前缓冲内容。

（10）Dedupe 按摘要统计窗口内保留的份数：未达 MaxCopies 返回 false 表示保留，达到上限返回 true 表示跳过，窗口过期的记录先淘汰再计数；空摘要返回 ErrBadDigest。

（11）崩溃瞬间 exec 了新二进制时，可执行路径与实际映射的映像可能对不上，去重必须按请求携带的映像摘要判定，不能只看可执行路径就把两份不同的转储当成同一份。

（12）写入中途磁盘满时，Abort 必须把半截文件视为未提交，已经扣掉的配额要按实际写入量回退，不能在配额里留下占位的残片。

硬约束有两类。其一是并发与原子性：Record 的实例去重与两条配额必须在一把锁内完成，多个协程同时登记不能超额、不能只记一边，也不能出现用量总和与全局计数不一致。其二是容量上限：单进程配额、全局配额与去重窗口份数都是硬上限，超限按规则拒绝或跳过，不能靠覆盖已有记录来腾地方。

验收：go test ./... 的 15 条用例必须全过，不得修改测试、跳过用例或按固定输入写死结果；并发与重启后的状态自行验证；只做本地实现，不依赖外部命令或第三方库。
<!-- PROMPT-END -->

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```

测试位于 `tests/test_coredump_policy_router_test.go`，通过模块路径导入被测包，只使用标准库。

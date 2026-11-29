# batch53-go-safety-a-07 / saml_assertion_replay_cache

模块路径 `gsb/batch53-go-safety-a-07`，包名 `task`，实现文件 `saml_assertion_replay_cache.go`，对外类型 `AssertionTicket`。

<!-- PROMPT-START -->
单点登录改造上线第二天，客服和值班同时接到报障。市场部一位同事早上点了登录，页面转了几圈直接进了昨天的旧会话，日志里同一条断言被两个浏览器窗口先后提交；安全组做演练时把一条还没到生效时间的断言改早几分钟重放，居然也换到了会话；还有一次 IdP 集群时间漂了半分钟，正常用户全被挡在门外，运维把偏移放宽以后，同一条断言又能被反复兑换。请把服务端的断言接收与去重逻辑补齐，模块路径 gsb/batch53-go-safety-a-07，实现文件 saml_assertion_replay_cache.go，包名 task，对外类型 AssertionTicket。

对外签名保持：NewAssertionTicket(cfg TicketConfig) *AssertionTicket、Begin(relayState string, ttl time.Duration) (PendingRequest, error)、Accept(resp Response) (Receipt, error)、CheckReplay(assertionID string, notOnOrAfter time.Time) (bool, error)、Complete(ticketID string) error、PurgeExpired(now time.Time) int、Pending(id string) (PendingRequest, bool)、PendingCount() int、Receipt(id string) (Receipt, bool)、Snapshot() ([]byte, error)、Restore(data []byte) error、Close() error。

要处理的具体故障与边界：

（1）Begin 把 relayState 去掉首尾空白后登记为一条待决请求，空白串返回 ErrEmptyRelayState，ttl 非正返回 ErrBadTTL，同一 relayState 已有在途请求返回 ErrDuplicateRelay，待决表到达 MaxPending 返回 ErrPendingFull。

（2）Accept 的 InResponseTo 必须命中一条待决请求，否则返回 ErrNoPendingRequest；Destination 与 Audience 必须分别等于配置值，不匹配返回 ErrDestinationMismatch 与 ErrAudienceMismatch。

（3）NotBefore 晚于当前时刻加 ClockSkew 返回 ErrNotYetValid，NotOnOrAfter 不晚于当前时刻减 ClockSkew 返回 ErrExpired，正好等于边界的按过期处理；时钟偏移只放宽时间比较，不放宽断言 ID 的一次性约束。

（4）AssertionID 为空返回 ErrEmptyAssertion，不得写入任何记录，也不得动待决表。

（5）已经兑换过的断言 ID 再次提交返回 ErrReplay；同一条请求已经有票据时，后续再来的断言即使 ID 不同也按重放拒绝。

（6）任何校验失败都不得消耗待决请求，也不得占用断言 ID：失败的请求继续可用，失败的 ID 后续仍可正常兑换。

（7）成功时返回票据，带上票据 ID、AssertionID、RequestID、Issuer、Subject 与到期时间，Completed 为假，同时把该待决请求移出待决表。

（8）CheckReplay 只读查询断言 ID 是否已被占用，不写入、不占位；notOnOrAfter 传零值返回 ErrBadExpiry。

（9）Complete 对未知票据返回 ErrUnknownTicket，对已完成的票据重复调用返回 nil 并保持 Completed 为真。

（10）PurgeExpired(now) 清掉到期时间不晚于 now 的断言记录，顺带清掉已过期的待决请求，返回值只统计被清掉的断言记录条数。

（11）一次性集合已满时拒绝新断言并返回 ErrCacheFull，不得淘汰仍在有效期内的旧记录；被拒绝的请求原样留在待决表里。

硬约束有两类。其一是并发与原子性：同一个 assertionID 的并发提交只能有一个建立票据，其余一律 ErrReplay；断言占位与待决请求的移除必须一次提交，失败时不能留下半完成请求或凭空出现的票据。其二是容量与恢复：一次性集合与待决表都有硬上限，超限拒绝而不是驱逐有效记录；快照要带出一次性集合、待决表与票据，恢复后重放判定与在途请求与原来一致，任意字节被改写或截断的快照返回 ErrSnapshotCorrupt 且不得改动当前状态。

验收：go test ./... 的 15 条用例必须全过，不得修改测试、跳过用例或按固定输入写死结果；并发与重启恢复自行验证；只做本地实现。
<!-- PROMPT-END -->

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```

测试位于 `tests/test_saml_assertion_replay_cache_test.go`，通过模块路径导入被测包；只使用标准库。

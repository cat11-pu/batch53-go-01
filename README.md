# batch53-go-safety-a-08 / policy_snapshot_evaluator

模块路径 `gsb/batch53-go-safety-a-08`，包名 `task`，实现文件 `policy_snapshot_evaluator.go`，对外类型 `PolicySet`。

<!-- PROMPT-START -->
权限中心切到属性策略的版本化发布以后，业务侧连着报了三类问题。财务共享盘的审批系统凌晨升级了一版策略，同一批请求里有人被放行有人被拒绝，复现时又恢复正常，审计日志里一条拒绝原因都没留下；风控同学想回滚到上一版救急，结果回滚后的版本号比回滚前还乱，新旧策略混在一起；还有一次策略影子比对跑了半天，线上命中统计莫名其妙涨了一截，值班只能把比对停掉。请把属性策略的发布与求值链路补齐，模块路径 gsb/batch53-go-safety-a-08，实现文件 policy_snapshot_evaluator.go，包名 task，对外类型 PolicySet。

对外签名保持：NewPolicySet(cfg EvalConfig) *PolicySet、Publish(bundle PolicyBundle) (Version, error)、Evaluate(req EvalRequest) (Decision, error)、Rollback(version Version) error、Shadow(candidate PolicyBundle, sample EvalRequest) (Diff, error)、Explain(req EvalRequest) []RuleHit、Snapshot() ([]byte, error)、Restore(data []byte) error、Current() Version、History() []Version、Hits(ruleID string) int、Close() error。

要处理的具体故障与边界：

（1）Publish 校验整批规则：规则 ID 去空白后为空或批内重复、effect 不是 allow 或 deny、Action 或 Resource 为空、规则数超过 MaxRulesPerBundle、批内一条规则都没有，分别返回 ErrInvalidRule、ErrTooManyRules、ErrEmptyBundle，整次发布不生效且版本号不前进。

（2）发布成功返回单调递增的版本号，History 按升序返回当前仍可回滚的版本；发布必须整批生效，不能出现半套规则。

（3）没有任何已发布版本时 Evaluate 返回 ErrNoPolicy，Explain 返回空明细。

（4）Action 与 Resource 逐字段匹配并支持星号通配；同一请求内命中的 deny 优先于 allow。

（5）规则声明的必需属性缺失或取值为空时，该规则不产生效果，整次判定落到 indeterminate，绝不能默认放行。

（6）没有任何规则匹配时同样是 indeterminate，而不是 allow。

（7）Explain 按 Priority 升序、同优先级按 ID 升序列出命中规则，标出是否属性齐备以及缺哪些属性；Explain 与 Shadow 都不计入命中统计。

（8）Rollback 切回仍在保留窗口内的历史版本，Current 变为该版本；从未发布过的版本号返回 ErrUnknownVersion；回滚到已被替代的版本号必须拒绝并返回 ErrVersionSuperseded，只能前滚发布新版本。

（9）Shadow 用候选策略对样例请求求值，返回 Before、After 与 Changed；不得切换线上版本、不得写决策缓存、不得污染线上版本的命中统计。

（10）多条 indeterminate 合并时既不得自动升级为 deny，也不能被 allow 覆盖。

（11）单次求值允许的属性取值次数受 MaxAttrLookups 限制，超出返回 ErrLookupBudget；决策缓存条目数受 CacheSize 限制，缓存只能影响耗时，不能影响判定结果。

（12）快照带出激活版本、各保留版本的规则集与发布序号；恢复后 Current 与求值结果和原来一致；任意字节被改写或截断的快照返回 ErrSnapshotCorrupt 且不得改动当前状态。

硬约束有三类。其一是原子发布与在途求值：发布瞬间已经开始的一次求值只能绑定单一版本，整个请求内不换版本，并发发布与求值不能读到半套规则。其二是版本单调与回滚窗口：版本号只增不复用，被回滚离开的版本立即标记为已替代，不再接受回滚。其三是容量与恢复：规则数、属性取值次数与缓存条目都有硬上限，超限报错而不是降级放行；快照恢复后判定与本进程内的计数口径保持一致。

验收：go test ./... 的 15 条用例必须全过，不得修改测试、跳过用例或按固定输入写死结果；并发与重启恢复自行验证；只做本地实现。
<!-- PROMPT-END -->

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```

测试位于 `tests/test_policy_snapshot_evaluator_test.go`，通过模块路径导入被测包；只使用标准库。

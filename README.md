# batch53-go-safety-d-27 / inode_exhaustion_guard

模块路径 `gsb/batch53-go-safety-d-27`，包名 `task`，实现文件 `inode_exhaustion_guard.go`，对外类型 `InodeBudget`。

<!-- PROMPT-START -->
构建集群的 inode 用完那天，值班只记得监控曲线在 99% 停了三分钟就跳到 100%，随后整台机器连日志都写不进去。追溯发现三件事：租户的构建目录里堆了几十万个小文件，子系统早就该在 95% 就拒绝创建，却一直放行；运维手工删掉临时目录之后，记账用量一点没降，预测接口始终给出零秒；后来接入周期性回读校准，因为同时有进程在删文件，回读值比记账还小，告警直接刷屏。请补齐这条子树 inode 记账与预测链路，模块路径 gsb/batch53-go-safety-d-27，实现文件 inode_exhaustion_guard.go，包名 task，对外类型 InodeBudget。

对外签名保持：NewGuard(cfg Config) *Guard、Budget(sub string, inodes uint64) error、BudgetOf(sub string) (InodeBudget, error)、Charge(sub, dir string, n int64) error、Calibrate(sub string, total, free uint64) error、Forecast(sub string) (time.Duration, error)、Verdict(sub string) (Level, error)、Reclaim(sub string, n int) (int, error)、Stats(sub string) (used, cap uint64)、RegisterTemp(sub, dir string, retain time.Duration) error、DeregisterTemp(sub, dir string) error、Dirs(sub string) []string、Drop(sub string) error。

要处理的具体故障与边界：

（一）Budget 登记子树容量，inodes 为零返回 ErrInvalidCount；BudgetOf 返回容量、已用量，以及按 WarnRatio、DenyRatio 折算出的预警线与拒绝线；Stats 与快照口径一致。

（二）Charge 按目录增量记账，同一子树内同一目录重复上报按覆盖计算而不是累加；n 非正返回 ErrInvalidCount；未登记子树返回 ErrUnknownSubtree。

（三）分级：用量越过预警线后 Verdict 返回 LevelWarn，此时仍允许继续记账；若本次记账会让用量达到或越过拒绝线，整笔拒绝并返回 ErrQuotaExhausted，已用量保持不动，属于前置拒绝而不是先记账再回滚。

（四）Calibrate 用 total 与 free 回读校准，把用量改写为 total 减 free；free 大于 total 的输入返回 ErrInvalidCount，校准后分级立即按新用量重算。

（五）Forecast 用最近窗口的创建速率做指数平滑，返回距离拒绝线的剩余时间；窗口内样本不足返回 ErrNoSamples，用量已经越过拒绝线时返回零。

（六）RegisterTemp 登记临时目录与保留期，未登记子树返回 ErrUnknownSubtree；Dirs 按字典序返回；DeregisterTemp 取消登记，未登记目录返回 ErrNotTemporary。

（七）Reclaim 只回收已登记且超过保留期的临时目录，最多 n 个，返回实际回收数并从用量里扣掉对应记账；没有可回收对象返回 ErrNoProgress，回收后要回读账本确认，不能凭调用方传参直接减数。

（八）硬链接会让同一个物理 inode 通过两条路径出现在两个子树里，两侧校准回读都会把它计入各自用量；处置口径是承认这份重复，Charge 对同一目录的重复上报只覆盖不累加，避免同一子树内的统计翻倍。

（九）校准回读与并发删除同时发生时，回读结果可能小于当前记账，产生的负增量一律夹到零并记为一次漂移，不返回错误，也不回退已经完成的回收结果。

（十）Drop 之后该子树的所有查询与新记账都返回 ErrUnknownSubtree；Verdict 未登记子树返回 ErrUnknownSubtree，未设置过容量时不得返回 LevelOK 冒充正常。

硬约束有两类。其一是并发与原子性：同一子树的记账、校准、回收扣减与分级判定共用一把锁，回读确认与扣减不可交错，任何失败都要让用量停在调用前的值。其二是容量与上限：拒绝线是前置硬边界，超过就拒绝新的创建；临时目录的保留期同样不可被绕过，未到期目录一律不回收。

验收：go test ./... 的 15 条用例必须全过，不得修改测试、跳过用例或按固定输入写死结果；并发校准与回收自行验证；只做本地实现。
<!-- PROMPT-END -->

## 运行方式

```bash
go build ./...
go vet ./...
go test ./... -count=1
```

测试位于 `tests/test_inode_exhaustion_guard_test.go`，通过模块路径导入被测包；只使用标准库。

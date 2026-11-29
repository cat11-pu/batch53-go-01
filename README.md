# 镜像出口采样率的自适应与每流公平份额

## 题面

夜间演练时镜像链路的采样率开始抽风：丢包一多，监控侧的采样比例从四成一路降到下限，降级状态却没有按配额收紧，同一批会话在调整瞬间被重复镜像了两次，审计对账时条数直接翻倍；另一边恢复后采样率没有回升，高优先的业务流被低优先的扫描流量挤掉了份额。要把 gsb/batch53-go-safety-c-20 里 mirror_sample_autoscaler.go 的 SampleRate 补齐，调用方按这些签名使用：NewAutoscaler(cfg AutoLimits) *Autoscaler、Decide(flow FlowKey, now time.Time) (bool, SampleRate, error)、OnLoss(now time.Time) SampleRate、OnDelivered(n int, now time.Time) SampleRate、SetCeiling(r SampleRate) error、Reset(now time.Time) error、Snapshot() (AutoState, error)、Restore(state AutoState) error，以及 SampleRate 上的 Fraction() float64、Permille() int、Valid() bool。

需要落地的行为：

1) 采样率是 [0,1] 里的比例，Fraction 返回比例本身，Permille 返回千分数（按比例乘以一千取整），Valid 只有在闭区间内才为真，越界的比例一律视为无效输入。
2) FlowKey 的 Src、Dst、Proto 任一为空都返回 ErrBadFlow，Decide 返回 false 和当前采样率，状态不变；Priority 不参与合法性校验。
3) 采样率不变时同一条流的判定必须稳定，由流键哈希决定；采样率一变，同一条流允许按新比例重新判定。
4) OnLoss 做乘性下调：新值取当前值乘 DecreaseFactor 与当前值减 MaxStep 中下降较缓的那个，且不低于 MinRate；系数取 1 表示这次不下调。
5) OnDelivered 做加性上调：每次加 IncreaseStep，增幅不超过 MaxStep，结果不超过 MaxRate 与当前 ceiling；n 不为正时完全不调整；上调只由送达报告驱动，不会随时间自动爬升。
6) 连续丢包达到 DegradeAfter 次进入降级态，预算重置为 DegradedTarget；降级态下采样命中还要再消耗一次预算，预算耗尽后 Decide 一律返回 false。
7) 退出降级态要求连续成功 OnDelivered 达到 RecoverWindow 次，中间出现一次 OnLoss 就把成功窗口清零，并重新累计丢包。
8) 降级态的预算收紧按优先级保留：高优先流先用份额，截断从最低优先级开始。
9) SetCeiling 只接受落在 MinRate 到 MaxRate 之间的值，否则返回 ErrBadCeiling 并保持原 ceiling；设置成功后当前采样率立即压到 ceiling 以下。
10) 哈希落点与阈值比较必须一致：落在阈值上的那一个千分位要么稳定算命中，要么稳定算不中，不能两次判定出两种结果。
11) Snapshot 带采样率、ceiling、丢包计数、成功窗口、降级标志与预算消耗；Restore 先校验范围和计数非负，越界返回 ErrBadSnapshot 且不改变现状；Reset 回到 InitialRate 并清空所有计数。

硬约束：Decide、OnLoss、OnDelivered 会被采集侧多个协程同时调用，采样率与预算必须在同一临界区内更新，不能丢更新也不能越界，并发下调后的值必须落在 MinRate 到 MaxRate 之间；快照必须是一致状态，回滚后采样率与预算要与快照完全一致。

验收：go test ./... 15 条必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发调整与回滚自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-c-20`
- 实现文件：`mirror_sample_autoscaler.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`SampleRate`

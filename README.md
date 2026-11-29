# 登录失败的三维滑动窗口计数与指数退避锁定

## 题面

客服在早高峰收到一批账号被锁的投诉，同一个账号在办公网和家里表现完全不同：办公网登录成功一次之后，网段侧的锁定被顺带解除，攻击者隔一分钟又能继续尝试；家用宽带在设备维度上的失败计数被账号维度覆盖，换一台设备也没有独立计数；巡检脚本连续调用两次查询接口，返回的计数每次都不一样，看板上同一个 key 的失败数凭空翻倍。请到 gsb/batch53-go-safety-a-12 的 login_throttle_counter.go 里把 LoginThrottleCounter 改到位，调用方按下面的签名使用：NewLoginThrottleCounter(cfg ThrottleConfig) *LoginThrottleCounter、RecordFailure(key FailureKey, now time.Time) (ThrottleState, error)、RecordSuccess(key FailureKey, now time.Time) error、Check(key FailureKey, now time.Time) (ThrottleState, error)、ResetDimension(dim, id string) int、Top(n int) []FailureWindow、Entry(dim, id string) (FailureWindow, bool)、Count(dim string) int、Snapshot() ([]byte, error)、Restore([]byte) error。

需要落实的行为：
1) FailureKey 的账号、网段、设备三项都必须非空，网段必须是合法 CIDR，否则 RecordFailure、RecordSuccess 与 Check 一律返回 ErrBadKey。
2) 一次失败按三个维度分别累计，返回的 ThrottleState 带三维计数和锁定概况，锁定字段取三维中最严格的一档。
3) 某个维度条目累计达到 Threshold 时进入锁定：等级从一算起，退避时长为 BaseBackoff 乘以二的（等级减一）次方并封顶 MaxBackoff，锁定截止时间为 now 加退避时长。
4) 锁定期间继续失败会把等级加一并把退避翻倍，仍然受 MaxBackoff 封顶，截止时间只能往后推，不能提前。
5) Check 只读不改：连续调用不改变任何计数和锁定状态，返回形态与 RecordFailure 一致；now 不早于截止时间时按未锁定返回。
6) RecordSuccess 只清账号维度的计数并返回 nil，不得借成功登录把已经生效的网段或设备锁定提前解除，也不得缩短任何锁定截止时间。
7) 同一账号从不同设备失败时，账号维度持续累计，设备维度各自独立计数，互不覆盖。
8) 计数只看窗口：距 now 超过 Window 的失败自然失效，不需要任何显式重置动作，窗口内的失败继续参与阈值判断。
9) 每个维度的条目数上限为 MaxEntriesPerDim，新增未知条目超限返回 ErrDimensionFull 并保持已有计数，已存在的条目仍然可以继续累计；不得为腾位置淘汰正在锁定中的条目。
10) ResetDimension(dim, id) 只删除指定维度的单条记录并返回删除条数，维度名不认识时返回零；Top(n) 汇总全部条目，按计数降序、同计数按维度名升序、再按 id 升序，最多返回 n 条。
11) 网段维度按前缀聚合：查询某个网段时取包含它的最具体已记录条目，精确匹配优先，前缀重叠时只取最具体的一档，不叠加求和。
12) 同一 key 的并发递增必须原子，六十四次并发失败之后三个维度都应精确等于六十四；Snapshot 序列化三维条目，Restore 整份替换，载荷损坏返回 ErrBadSnapshot 且不改变现有状态。

硬约束：并发与原子性方面，RecordFailure 与 Check 并发执行时不得读到半个维度更新；容量方面，每维度条目上限在并发新增时也必须严格守住；幂等与顺序方面，Check 重复调用不产生副作用，Top 的排序必须稳定。快照与重启同样不可省略，恢复后计数与锁定状态必须和快照时一致。

验收要求：go test ./... 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发递增与重启恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-a-12`
- 实现文件：`login_throttle_counter.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`FailureWindow`

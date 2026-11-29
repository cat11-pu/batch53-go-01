# 隧道序列号区间集合与乱序保留上限

## 题面

凌晨的对账里，隧道对端把同一批帧重放了两次，业务侧重复入账；抓包看是重放判定把窗口外的旧序列号当成了新帧，错序到达的几帧又把状态表撑成了几十个碎片区间，最后整台设备的会话都被拖慢。要把 gsb/batch53-go-safety-c-21 里 tunnel_replay_range_set.go 的 ReplayWindow 补齐，调用方按这些签名使用：NewWindow(cfg WindowLimits) *ReplayWindow、Accept(seq uint64, now time.Time) (bool, error)、Advance(seq uint64) int、GapBelow() uint64、Reset(epoch uint32) error、Snapshot() (WindowState, error)、Restore(state WindowState) error、Coverage() float64、Seen(seq uint64) bool、LowerEdge() uint64、Top() uint64、IntervalCount() int、Epoch() uint32。

需要落地的行为：

1) 首个序列号被接受后，Top 等于该序列号加一，下沿仍为 0，Coverage 是已收个数除以 Top 减下沿，空窗口的 Coverage 为 0。
2) 重复序列号一律拒绝：返回 false 与 nil 错误，不改变区间、计数与下沿，也不刷新 Top。
3) 落后超过保留跨度的序列号直接丢弃：Top 减 seq 大于 RetainSpan 就拒收，即使它还落在下沿之上。
4) 接受新序列号与合并相邻区间必须是一次原子操作；把洞补上之后相邻区间要合二为一，区间个数只减不增。
5) 区间用闭区间表示，任何时刻都按 Lo 升序排列且互不重叠；区间内任意序列号都必须能通过 Seen 查到。
6) Advance 把下沿推进到 seq 加一，返回本次被丢掉的已收序列号个数；传入低于下沿的值返回 0 且下沿不后退，推进点落在区间中间时要把区间切开。
7) GapBelow 返回窗口内还缺的序列号个数，等于 Top 减下沿再减已收个数；补洞或推进下沿后随之变化。
8) 区间个数达到 MaxIntervals 时推进下沿、丢掉最旧的区间，不能为了容纳新序列号无限扩表。
9) Reset 只在 epoch 严格大于当前值时才生效，生效后下沿与 Top 归零、区间与计数清空、Epoch 换成新值；否则返回 ErrStaleEpoch 且保持现状。
10) 序列号接近上界、按无符号比较会回绕时，区间合并与保留跨度判定要按同一套无符号口径处理，不能出现两个相邻区间该合并却没合并的情况。
11) Snapshot 深拷贝 epoch、下沿、Top、区间与已收计数，改快照不得影响窗口本身；Restore 校验区间升序且不重叠、已收计数与区间总长一致、下沿不高于 Top，任一不符返回 ErrBadSnapshot 并保留当前状态。

硬约束：Accept、Advance 与 Snapshot 会被收发两侧多个协程同时调用，接受判定、下沿推进与区间合并共用同一把锁，一次 Accept 只能看到推进前或推进后的整份区间集合，不允许出现判定通过却没有登记的情况；区间个数与保留跨度都是硬上限，长时间乱序不得让状态无限增长。

验收：go test ./... 15 条必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发接受与快照回滚自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-c-21`
- 实现文件：`tunnel_replay_range_set.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`ReplayWindow`

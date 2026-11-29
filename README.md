# 格子预约的整路径占用、优先级抢占与到期回收

## 题面

周四晚上的团队副本堵在一条走廊上：五个单位几乎同时点选同一段路，寻路服务给其中三个返回了成功，结果它们叠在同一个格子里互相推挤；另一个单位拿到一条与队友交叉的路线，走到一半突然停住，日志里没有任何释放记录；团长把一只高优先级的精英怪插进队列后，原本占着走廊的单位既没让路也没收到重算通知，整支队伍卡了二十秒。运维翻配置才发现，预约表跑满一小时之后格子数和单位数都超过了上限，只有重启才能清空。问题定位到 `gsb/batch53-go-game-a-12` 的 `path_reservation_table.go`，核心类型 `PathReservation`（构造入口 `NewReserveTable` 返回它的别名 `ReserveTable`），包名 `task`，调用方按下面的签名接入：`NewReserveTable(cfg ReserveConfig) *ReserveTable`、`Reserve(unit UnitID, path []Cell, prio int, now UnixMilli) (ReservationID, error)`、`Release(rid ReservationID) int`、`Conflict(path []Cell) []Cell`、`Preempt(rid ReservationID, by int) bool`、`Sweep(now UnixMilli) int`、`Owner(cell Cell) (UnitID, bool)`、`Advance(rid ReservationID, now UnixMilli) error`、`Held(unit UnitID) (ReservationID, bool)`、`Deadline(rid ReservationID) (UnixMilli, bool)`、`PendingRecalc() []UnitID`、`Cells() int`、`Units() int`。

需要落实的行为：

1）`Reserve` 先校验路径：空路径返回 `ErrPathInvalid`，路径内出现重复格返回 `ErrDuplicateCell`，两项都在占格之前判定，失败时不留下任何占用。
2）容量双向封顶：活跃预约数达到 `MaxUnits` 时返回 `ErrUnitLimit`；已占格数加本次路径长度超过 `MaxCells` 时返回 `ErrTableFull`；两种失败都不得留下部分占用。
3）冲突判定：路径中任意一格被其他单位占用即整条失败并返回 `ErrCellOccupied`，空闲格不得预先占下；占用者优先级更高或相同同样失败。
4）同一单位重复预约时先释放旧预约再登记新预约，旧编号此后 `Release` 返回零，新预约拿到更大的 `ReservationID`。
5）`Release` 只释放仍然持有的格并返回释放格数，未知编号返回零且不影响其他预约。
6）`Conflict` 按路径顺序返回被占用的格，结果去重且不含空闲格；即使两条路径的时间窗完全错开，只要格子当前仍被占用就判为冲突，预约表不做时间维度裁决。
7）`Owner` 返回格子的归属单位，预约被释放、被抢占或被回收之后不再查得到。
8）`Advance` 把预约推进到下一格：已走过的格立刻释放，到期时刻改为 `now` 加 `StayTTL`，走到路径尽头返回 `ErrPathDone`。
9）`Sweep(now)` 回收 `now` 不早于到期时刻的预约并返回回收条数，被回收预约的格全部释放；对没有显式释放的预约按到期时刻升序依次回收，顺序不得因遍历顺序改变。
10）`Preempt` 只在 `by` 严格大于持有者优先级时成功：被抢占者整条预约释放、单位进入待重算队列；优先级相同或更低返回 false；优先级相同时由请求序号稳定裁决，序号回绕后仍保持先后关系。
11）`PendingRecalc` 按被抢占先后返回待重算单位，同一单位重复被抢占只保留一条。
12）`Deadline` 返回预约的到期时刻；`Held`、`Cells`、`Units` 提供只读视图，数值随预约与释放实时变化。

硬约束：原子性上整条路径的占格必须一次提交，并发预订同一格只能有一个成功，抢占与 `Sweep` 同时发生时不得出现同一格被两个单位持有；容量上格数与单位数双向封顶，并发预约时也必须严格守住；幂等与顺序上重复释放返回零、同一单位的旧预约只能被替换一次。

验收要求：`go test ./...` 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发预订与抢占恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-a-12`
- 实现文件：`path_reservation_table.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`PathReservation`（别名 `ReserveTable`）

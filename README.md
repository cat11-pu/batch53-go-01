# 副本进度快照的代数增量、重放恢复与淘汰代数

## 题面

跨服副本的存档服务在版本更新后出现两类互相打脸的记录：一支队伍打完三层后集体下线，第二天恢复时回到了二层，队长的掉落列表是空的、队友的却还在；另一支队伍在结算瞬间掉线，重连后进度条停在一半，此后写入的记录全部丢失；运维按保留代数清理旧档，被清掉的代仍然能被恢复接口读出一份半新半旧的状态。值班同学把现象归成三类：全量与增量没有按代数对齐、重放没有保证幂等、淘汰代之后的恢复请求被静默处理。问题定位到 `gsb/batch53-go-game-a-13` 的 `dungeon_snapshot_ledger.go`，核心类型 `RunSnapshot`（构造入口 `NewSnapshotLedger` 返回它的别名 `SnapshotLedger`），包名 `task`，调用方按下面的签名接入：`NewSnapshotLedger(cfg SnapshotConfig) *SnapshotLedger`、`Checkpoint(run RunID, state RunState, now UnixMilli) (Gen, error)`、`Delta(run RunID, ev RunEvent) error`、`Restore(run RunID, gen Gen) (RunState, error)`、`Prune(keep int) int`、`Latest(run RunID) (Gen, bool)`、`Verify(run RunID, gen Gen) error`、`Seal(run RunID, gen Gen) error`、`Events(run RunID, gen Gen) ([]RunEvent, error)`、`Reset(run RunID) error`、`Gens(run RunID) []Gen`、`DeltaCount(run RunID) int`。

需要落实的行为：

1）`Checkpoint` 每调用一次代数加一，第一次为 1；返回的代数与该 run 的 `Latest` 一致；写入时复制队员与掉落列表，调用方事后改动自己的切片不影响已存快照。
2）`Delta` 只在 run 已有快照时可用，否则返回 `ErrRunUnknown`。
3）增量事件序号从 1 起严格递增：重复或倒退返回 `ErrSeqOrder` 并且不写入，`DeltaCount` 保持不变。
4）同一代最多接受 `MaxEvents` 条增量，超出返回 `ErrEventLimit` 且不写入。
5）`Restore` 先载入该代全量再按序号重放增量：`Floor` 取最后一个非零事件，`Member` 与 `Loot` 按序追加；重放不修改已存快照，连续两次 `Restore` 结果一致。
6）`Restore` 遇到不存在的代返回 `ErrGenUnknown`；遇到已被淘汰的代返回 `ErrGenGone`，不得静默返回最新代。
7）`Prune(keep)` 每个 run 只保留最新 `keep` 代并返回淘汰总数，`Latest` 与剩余 `Gens` 不受影响。
8）`Gens` 按代数升序返回现存代数；`Latest` 在没有快照时返回 false；`Reset` 清除该 run 的全部代数与增量，未知 run 返回 `ErrRunUnknown`。
9）`Verify` 在该代存在且增量序号连续时返回 nil。
10）`Seal` 把一代标记为不可再写，重复封存返回 `ErrAlreadySealed`；恢复到已封存的代只读可行，但已封存代之后迟到的 `Delta` 必须返回 `ErrSealed` 并保持该代内容不变。
11）`Events` 返回该代增量的副本并按序号升序，调用方修改返回值不影响账本。
12）增量序号出现跳跃时，整代拒写并把已接受的事件保留在原代，不得把后续事件顺延到新一代；同一 run 被两个协程同时 `Checkpoint` 时，两代必须拿到互不相同的代数，后提交的那一代内容完整，不能出现同一代被写两次。

硬约束：并发与原子性上，`Checkpoint` 的代数分配、`Delta` 的序号校验与 `Seal` 的封存标记必须各自在一个临界区内完成，`Restore` 读到的全量与增量组合不得是半代；容量上每代增量条数与每个 run 的保留代数都有硬上限；恢复与重放必须幂等，同一代反复恢复结果一致，且被淘汰的代不得静默降级成最新代。

验收要求：`go test ./...` 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发存档与恢复重放自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-a-13`
- 实现文件：`dungeon_snapshot_ledger.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`RunSnapshot`（别名 `SnapshotLedger`）

# 帧同步会话的回滚窗口、重放校验与快照恢复

## 题面

帧同步对战上线后，回放和实战对不上：客户端在第 40 帧补发的输入到得太晚，服务端把这条输入直接丢掉，随后整段战斗的校验摘要与客户端永远差一位；另一些房间在弱网下连续触发回滚，回滚次数没有上限，帧号越滚越乱，重启后接着算出来的摘要和崩溃前完全不是一份数据。问题定位到 gsb/batch53-go-game-a-02 的 rollback_window_planner.go，主类型 RollbackWindow（会话句柄以 Session 名字导出为它的别名），输入确认、回滚决策、重放与快照恢复都还没有落地。调用方按以下签名使用：OpenSession(id SessionID, cfg WindowConfig) (*Session, error)、PushInput(frame FrameNo, player PlayerID, cmd Command) error、Confirm(frame FrameNo) int、PlanRollback(recvFrame FrameNo) (RollbackPlan, bool)、Replay(from, to FrameNo, apply func(FrameNo) error) error、Digest(frame FrameNo) uint64、QuotaLeft() int、State() SessionState、InputCount(frame FrameNo) int、Confirmed() FrameNo、Snapshot() (Snapshot, error)、Restore(snap Snapshot) error、ID() SessionID。

需要落地的行为：

① OpenSession 对空会话号、MaxRollback 或 MaxInputsPerFrame 小于等于零、Quota 为负、SnapshotEvery 为负的配置返回 ErrBadConfig；会话建立后状态为 collecting，Confirmed 为零，QuotaLeft 等于配置值。
② PushInput 只接受帧号大于已确认帧的输入；落在已确认帧或更早的帧上返回 ErrFrameConfirmed，且不写入任何记录。
③ 同一帧同一玩家的重复输入按客户端重发处理，只保留第一条记录，不产生第二条写入；同一帧同一玩家但指令内容不同返回 ErrInputConflict，原记录保持不变。
④ 单帧输入条数达到 MaxInputsPerFrame 后再来新玩家返回 ErrFrameFull，计数不变；未知帧以外的新帧按需建槽。
⑤ Confirm 单调推进已确认帧，返回本次新确认的帧数；重复确认或回退确认返回零且不报错；确认之后状态切为 confirmed。
⑥ PlanRollback 以 recvFrame 为起点生成回滚计划：From 为 recvFrame、To 为当前已确认帧、Radius 为两者之差；同一 recvFrame 只允许回滚一次，第二次返回 false；接收帧恰好等于已确认帧时属于零长度回滚，返回 false 且不消耗配额。
⑦ 回滚半径超过 MaxRollback 时降级为跳帧计划：Degraded 置真，To 改为 recvFrame 加 MaxRollback，仍然消耗一次配额；关键帧按 SnapshotEvery 定期落地，窗口外的关键帧快照会被淘汰，回滚窗口跨过已淘汰关键帧时同样走跳帧降级，不得悄悄扩窗；配额耗尽后新计划返回 false，Reason 为配额耗尽，状态保持不变。
⑧ Replay 只接受处于 rolling_back 状态的会话，按帧号升序逐帧回调 apply，from 大于 to 或 to 超过已确认帧返回 ErrBadRange；apply 返回错误时原样返回并终止后续帧。
⑨ 重放期间到达的新输入进入待定缓冲，不打断重放；回滚结束后缓冲按帧号升序合并进输入日志，已确认帧仍然拒绝写入。
⑩ Digest 对同一会话的同一帧必须稳定：只要输入序列相同摘要就相同，指令内容不同则摘要不同，帧号越大摘要覆盖的输入越多。
⑪ Snapshot 在已确认帧上落快照，包含会话号、帧号、摘要、状态、输入记录与剩余配额；Restore 校验会话号、帧号与输入记录的连续性，任一不符返回 ErrBadSnapshot 并保持会话原样；恢复后断点帧的摘要沿用快照值，不重新计算。
⑫ 会话状态只在 collecting、confirmed、rolling_back 之间迁移，同一帧的重放不得重入，QuotaLeft 只由回滚消耗，确认与重放本身不扣配额。

硬约束：PushInput、Confirm、PlanRollback、Replay 会被网络协程与战斗协程同时调用，状态迁移与配额扣减必须在同一临界区内完成，不能出现配额已扣却没有生效的回滚；待定缓冲与已确认记录合并时必须保持帧号顺序；配额与回滚半径都是硬上限。验收：go test ./... 的 15 条测试必须全部通过，测试不得修改、跳过或按固定输入写死；并发与断点恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-a-02`
- 实现文件：`rollback_window_planner.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`RollbackWindow`

# batch53-go-safety-a-06 / scim_delta_cursor_sync

模块路径 `gsb/batch53-go-safety-a-06`，包名 `task`，实现文件 `scim_delta_cursor_sync.go`，对外类型 `DeltaCursor`。

<!-- PROMPT-START -->
集团统一身份目录改用 SCIM 增量同步后的第三周，故障单攒了一叠。行政反映新入职员工的账号在本地目录里查得到，可离职生效后第二天本人还能登进业务系统，权限组里也还挂着这个人；运维为了补数据手工重放了一份前一天的增量包，结果人员条目翻了一倍，月度审计报表里的变更总数对不上；更麻烦的是一次 IdP 侧做过全量重建，之后增量拉取始终停在同一水位，点多少次同步都不前进，只能重启服务。请把这条同步链路的裁决逻辑补齐，模块路径 gsb/batch53-go-safety-a-06，实现文件 scim_delta_cursor_sync.go，包名 task，对外类型 DeltaCursor。

对外签名保持：NewDeltaCursor(cfg CursorConfig) *DeltaCursor、Stage(changes []Change) error、Pull(after int64, limit int) (Batch, error)、Apply(batch Batch) (ApplyResult, error)、Ack(version int64) error、Reset(snapshot []Resource) error、Status() CursorStatus、Resource(id string) (Resource, bool)、Snapshot() ([]byte, error)、Restore(data []byte) error、Watermark() int64、Pending() int、Close() error。

要处理的具体故障与边界：

（1）Stage 把上游变更放进待处理队列；放入后总数超过 MaxPending 时整体拒绝并返回 ErrCacheFull，队列保持原样；单条变更版本号非正、资源 id 为空或操作类型不认识时返回 ErrInvalidChange，整批都不入队。

（2）Pull 按版本升序返回 Version 严格大于 after 的最多 limit 条，返回体 After 是本批最大版本；没有可取的条目时 After 等于传入的 after。limit 小于 1 或大于 MaxBatch 返回 ErrBadLimit。

（3）Pull 只移走被返回的条目，其余留在队列，下一次用上次的 After 继续；队列取空后再 Pull 返回空批而不报错，Pending 随之为零。

（4）Apply 按版本升序逐条处理，与传入切片的先后无关；create 与 update 都整体覆盖属性副本，delete 移除资源；批内实际应用的最大版本就是新的水位，不需要再调 Ack 补推。

（5）同一版本重复 Apply 幂等：Applied 为零、Stale 等于批内条数，目录与水位都不变；低于水位的变更一律计入 Stale，不写任何状态。

（6）同一资源收到比已存版本更旧的变更时计入 Stale，属性与资源版本保持不动，不允许用旧属性覆盖新属性，也不允许因此把资源删掉。

（7）Ack 只能单调前进：大于当前水位则推进，等于当前水位返回 nil，小于当前水位返回 ErrAckRegression 且水位不变。

（8）Reset 用全量快照重建目录，水位取快照内最大版本，待处理队列清空；快照里出现重复 id 返回 ErrSnapshotDup，整次重建不生效，原目录与原水位保持不变。

（9）Reset 与增量 Apply 互斥，重建进行中进来的 Apply 返回 ErrResetInProgress，不能出现一半旧数据一半新数据的中间态。

（10）同一批里同一资源既有 create 又有 delete 时，以版本大的一方为准落库，不能依赖属性表的遍历顺序，也不能依赖变更到达的先后。

（11）delete 在目录里留下的墓碑版本同样参加水位与版本比较，重建同名资源时不能被更早的 delete 记录抹掉。

（12）Reset 期间收到的版本号如果出现回绕或跳变，按显式全量重建处理，重建后不得继续沿用重建前的增量水位。

硬约束有两类。其一是并发与原子性：同一批变更被多个协程同时 Apply 只能生效一次，批次提交、水位推进与资源写入必须在同一把锁的保护下完成，失败时水位不得前进。其二是容量与恢复：待处理队列与单批条数都有硬上限，超限拒绝而不是丢弃已有条目；快照要带出水位数、目录内容与待处理队列，恢复后水位与队列与原状态一致，任意字节被改写或截断的快照报 ErrSnapshotCorrupt 且不得改动当前状态。

验收：go test ./... 的 15 条用例必须全过，不得修改测试、跳过用例或按固定输入写死结果；并发与重启恢复自行验证；只做本地实现。
<!-- PROMPT-END -->

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```

测试位于 `tests/test_scim_delta_cursor_sync_test.go`，通过模块路径导入被测包；只使用标准库。

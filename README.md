# batch53-go-game-c-05

车载直播的回传链路升级后，AAC 声音每隔几十秒断一下。回传用的传输层会把一帧切成两三片，同一个访问单元的分片分几次到达，序号跳了一个之后播放器就把后面整段静音；还有一路因为两个分片在重叠区内容不同，拼出来的帧直接爆音。请补完分片重组：模块路径 gsb/batch53-go-game-c-05，文件 aac_access_unit_joiner.go，包名 task，核心类型 AccessUnit。

接口如下：
NewAccessUnit(cfg JoinerConfig) (*AccessUnit, error)
(*AccessUnit) PushFragment(f Fragment) error
(*AccessUnit) NextAU() (AU, bool)
(*AccessUnit) SetFragmentTimeout(d time.Duration) error
(*AccessUnit) Tick(now time.Time) int
(*AccessUnit) DropUntil(auIndex uint32) int
(*AccessUnit) Pending() int
(*AccessUnit) Snapshot() JoinerSnapshot
(*AccessUnit) Restore(s JoinerSnapshot) error
(*AccessUnit) SetLimits(maxAUBytes, maxPending int) error
(*AccessUnit) Stats() JoinerStats
(*AccessUnit) Reset() error

JoinerConfig 含 MaxAUBytes、MaxPending、FragmentTimeout；Fragment 含 AUIndex、Offset、Size、Data；AU 含 Index、Data、Fragments；JoinerStats 至少含 Assembled、Dropped、Rejected、Pending。错误码用 ErrInvalidConfig、ErrInvalidFragment、ErrFragmentConflict、ErrAUSizeExceeded、ErrTooManyPending。

行为与边界：
① MaxAUBytes 或 MaxPending 非正时构造返回 ErrInvalidConfig；SetFragmentTimeout 收到非正值返回 ErrInvalidConfig。
② Offset 为负、Size 与 Data 长度不一致，或 Offset 加 Size 溢出时 PushFragment 返回 ErrInvalidFragment，不改变已有拼接结果。
③ 同一单元的分片按 Offset 与 Size 覆盖拼接，乱序到达也要拼出正确内容，Fragments 记录实际参与拼接的分片数；一个单元的分片可以分多次提交。
④ 覆盖区间不完整时 NextAU 返回 false，Pending 保持该单元。
⑤ 完全相同的分片重复提交按幂等处理，只计一次分片数，不产生冲突错误。
⑥ 重叠区字节与已收到内容不一致时拒绝该分片并返回 ErrFragmentConflict，已拼接内容保持不变。
⑦ 分片末端超过 MaxAUBytes 时返回 ErrAUSizeExceeded。
⑧ 同时在拼的单元数超过 MaxPending 时返回 ErrTooManyPending，已接受的单元不受影响。
⑨ 缺片挂起超过 FragmentTimeout 后，Tick 把该单元整单元丢弃、Dropped 加一并推进期望序号，之后到达的下一个序号可以正常输出，推进后的期望序号等于被丢弃单元的下一个序号。
⑩ DropUntil 丢弃序号小于给定值的待拼单元并返回丢弃数量，期望序号随之前进，对尚未出现的序号同样只前进不报错；Snapshot 与 Restore 要带上待拼分片与计数，恢复后继续拼接得到同样的内容，快照超出上限返回 ErrTooManyPending。
⑪ 两片长度相同但重叠区字节冲突时保留哪一份必须有确定结论，且不得污染已经拼好的内容；缺片超时与迟到补齐落在同一个 Tick 时只能有一种结果，要么整单元丢弃要么继续等待，不能两边都记账；AU 序号在 uint32 回绕之后仍然要满足严格加一的连续性判定。

硬约束：PushFragment、NextAU、Tick 可能被接收线程与播放线程同时调用，待拼表的新增、覆盖与删除必须原子完成，不能出现半覆盖的单元被输出；单元字节数与待拼单元数是硬上限，超限按上面的错误码拒绝，不允许把分片无限缓存。

验收：go test ./... 的 15 条用例必须全部通过，不允许改测试、跳过或按固定输入写死；并发与快照恢复需要自行验证；只做本地实现，不接外部服务。

## 运行方式

模块路径 `gsb/batch53-go-game-c-05`，包名 `task`，实现文件 `aac_access_unit_joiner.go`，测试目录 `tests/`。

```bash
go build ./...
go vet ./...
go test ./...
```

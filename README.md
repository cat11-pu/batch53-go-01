地形与植被混合场景上线后，运行组收到三张互相矛盾的工单：相机在坡道上匀速后退，远处一片灌木的级别在相邻两档之间每帧跳一次，画面边缘规律闪烁；同一批树在资源还没上传完时被反复提交切换请求，挂起队列里堆了几十条重复记录，配额被瞬间占满；关卡切换销毁挂起中的物体后，那一档的实例配额一直没有归还，后进来的物体被判定为超额。相关代码收在 gsb/batch53-go-game-b-05 的 lod_hysteresis_controller.go 里，包名 task，核心类型 LodSlot，调用方按下面的签名接入：NewController(levels []float32, limits LodLimits) *LodHysteresisController、SetReady(level int, ready bool) error、Update(objID uint32, coverage float32) (LodSlot, error)、Pending() []LodSlot、Commit(objID uint32, level int) error、CommitPending() ([]LodSlot, error)、Cancel(objID uint32) error、Forget(objID uint32) error、Level(objID uint32) (int, bool)、Snapshot() LodSnapshot、Restore(snap LodSnapshot) error、Stats() LodStats。

需要落实的行为：
1) 级别阈值必须落在零到一之间且严格递减，比例满足零小于降档比例小于升档比例小于一，每级配额为正；违反时 Update 返回 ErrInvalidLevels 或 ErrInvalidLimits，且不写入任何状态。
2) Update 的物体编号为零返回 ErrInvalidObject；覆盖率小于零、大于一或非有限值返回 ErrInvalidCoverage。
3) 首次评估直接按阈值定位级别，不做滞回；目标级别配额已满时退到更粗的可用级别并把拒绝次数加一，所有级别都满返回 ErrLevelFull。
4) 升档要求覆盖率不低于目标阈值乘以一加升档比例，没有达到就保持原级别，保持次数单独累计，不能算作切换。
5) 降档要求覆盖率低于分界阈值乘以一减降档比例，没有达到同样保持原级别并累计保持次数。
6) 覆盖率恰好等于降档分界阈值时保持当前级别，相等不得触发切换，避免边界上每帧抖动。
7) 目标级别资源未就绪时进入挂起态并继续使用旧级别，返回的结果里 Target 指向目标、Pending 为真；同一物体的重复请求合并成一条挂起记录，重复请求不重复占用配额也不重复计数。
8) 每级实例数量是硬上限；升档超过上限必须拒绝并回退到当前可用级别，降档撞上满级同样保持原级别。
9) Commit 只在挂起目标与传入级别一致时生效，不一致返回 ErrLevelMismatch，没有挂起返回 ErrNoPending；CommitPending 按物体编号升序依次应用，配额不足的继续留在挂起队列里。
10) Snapshot 导出级别阈值与全部物体状态，Restore 校验阈值递减、级别下标与每级配额，非法返回 ErrInvalidSnapshot 且不改变现有状态；Forget 销毁物体时归还它占用的级别配额，挂起中的物体在资源就绪前被销毁时，挂起占位与配额都必须一并收回。

硬约束：并发上，Update 的评估与配额占用、Commit 的级别迁移必须在同一临界区内完成，同一物体不能被两条并发请求同时迁到两级；容量上，每级实例数量是硬上限，挂起记录也受同一批配额约束；幂等与顺序上，重复请求只保留一条挂起记录，CommitPending 与 Pending 都按物体编号升序输出，同一批输入两次调用顺序一致；快照恢复不得让半份状态生效。

验收要求：go test ./... -count=1 十五条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发切换与重启恢复自行验证；只做本地实现。在模块目录 gsb/batch53-go-game-b-05 下执行 go test ./... 即可。

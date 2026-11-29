阴影组的联调记录里出现两类异常：相机拉远后，同一批接收体被塞进最粗的一级，第一级反而空着；相机缓慢回推时，边界附近的接收体每一帧都在两级之间来回跳，帧间权重抖动明显；还有一个体积很大的接收体横跨三段阴影范围，只在最近的那一段里被算进去，远端一半的投影整块丢失。相关代码收在 gsb/batch53-go-game-b-03 的 cascade_receiver_router.go 里，包名 task，核心类型 CascadePick，调用方按下面的签名接入：NewRouter(limits CascadeLimits) *CascadeReceiverRouter、SetSplits(splits []float32) error、SetHysteresis(ratio float32) error、BeginFrame(view ViewDesc) error、Assign(objID uint32, bounds Sphere) (CascadePick, error)、Picks(cascade int) []uint32、Pick(objID uint32) (CascadePick, bool)、CascadeCount() int、Snapshot() RouterSnapshot、Restore(snap RouterSnapshot) error、Stats() RouterStats。

需要落实的行为：
1) SetSplits 设置的深度划分必须全为正、严格递增，条数不超过 MaxCascades 减一，否则返回 ErrInvalidSplits；设置成功后级联数量等于划分条数加一。
2) SetHysteresis 的滞回比例必须落在零到零点五之间，越界或非有限值返回 ErrInvalidHysteresis。
3) BeginFrame 要求已经设置划分，否则返回 ErrNoSplits；远平面非正或非有限值返回 ErrInvalidView；成功后清空每级接收体计数并累加帧计数。
4) Assign 必须在 BeginFrame 之后调用，否则返回 ErrNoFrame；接收体编号为零返回 ErrInvalidObject；半径或中心深度为负、非有限值返回 ErrInvalidBounds。
5) 归属按包围球最近深度定位，最近深度等于中心深度减半径再减相机深度；落在最后一条划分之后归到最粗的一级。
6) 级联内的混合权重按最近深度在该级上下界之间的比例给出，越界按零或一截断，最后一层的上界取远平面。
7) 包围球跨越两条以上边界时，按覆盖深度最大的那一段决定归属，并用 Span 报出跨越的级联数量，只按最近深度归属会漏掉远端点的遮挡。
8) 同一接收体落在某条边界两侧的滞回带内时保持上一帧级联，只有超出带宽才切换，切换次数单独累计。
9) 划分变更后，上一帧的滞回记录只在新的边界附近继续生效，旧边界上的记录不得继续压制切换。
10) 某一级的接收体数量达到 PerCascadeCap 后，后来的接收体降级到更粗的一级，Degraded 置位并累计降级次数；所有级联都满时返回 ErrCascadeFull，且不得改动已有归属。
11) 同一帧内对同一接收体重复 Assign 按幂等处理：只保留最后一次归属，每级列表里只出现一次，已分配计数按接收体而不是按调用次数统计。
12) Picks 按接收体编号升序返回，越界级联返回空；快照导出帧号、划分与全部归属，恢复时校验划分与级联下标，非法返回 ErrInvalidSnapshot 且不改变现有状态。

硬约束：并发上，同一帧内并发 Assign 必须先原子地占住配额再写入归属，任何时刻每级数量都不能超过上限，读侧只能看到整条归属写入后的结果；容量上，每级接收体数量与级联总数都是硬上限，降级路径同样受约束；顺序上，Picks 与快照恢复后的遍历结果都按接收体编号升序，同一批输入必须给出相同顺序。

验收要求：go test ./... -count=1 十五条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发与恢复场景自行验证；只做本地实现。在模块目录 gsb/batch53-go-game-b-03 下执行 go test ./... 即可。

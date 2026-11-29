室外大场景在加载新地图后出现三处剔除异常：相机快速平移时，上一帧还完全可见的一整片建筑忽然整帧消失，下一帧又回来；贴着一个裁剪平面平行的长墙偶尔整块不渲染，墙面和平面刚好擦着；帧预算调小以后，某些子树每帧都在待访问清单里反复出现，而且顺序每次不同，帧耗时抖动。相关代码收在 gsb/batch53-go-game-b-04 的 frustum_traversal_budget.go 里，包名 task，核心类型 NodeVisit，调用方按下面的签名接入：NewFrustumTraversal() *FrustumTraversal、Build(root *BVHNode) error、BeginFrame(planes [6]Plane, budget int) error、Visit(nodeID uint32) (NodeVisit, error)、Visible() []uint32、Pending() []uint32、ReuseLastFrame() error、Snapshot() CullSnapshot、Restore(snap CullSnapshot) error、Stats() CullStats、BudgetLeft() int。

需要落实的行为：
1) Build 装载层次包围体：根为空返回 ErrInvalidTree；节点编号为零或重复返回 ErrDuplicateNode；包围盒任一轴的最小分量大于最大分量返回 ErrInvalidTree；层数超过十六层返回 ErrTreeTooDeep；装载成功整份替换旧树并清空遍历状态。
2) BeginFrame 要求已经装载树，否则返回 ErrNoTree；预算非正返回 ErrInvalidBudget；六个平面中任一法向三量全为零返回 ErrInvalidPlane；成功后清空本帧判定结果、待下探清单与可见集，并累加帧计数。Visit 必须在 BeginFrame 之后，否则返回 ErrNoFrame；节点不在已装载的树里返回 ErrUnknownNode。
3) 六个平面做保守判定：逐面取包围盒沿法向的最远顶点，只有某个面的最远顶点带符号距离仍小于零才判为剔除；所有面的最近顶点距离都不小于零才判为完全在内；其余为跨面。
4) 节点与某个裁剪平面恰好相切时按保守处理，最远顶点距离等于零不得判为剔除，贴边的长条几何不能整块消失。
5) 叶子节点的内、跨面、未判定都进入可见集；非叶子跨面节点的子节点进入待下探清单，子节点全部判定完成后父节点从清单移除；非叶子完全在内时整棵子树按可见处理，不再逐个子节点消耗预算。
6) 每个节点本帧首次判定消耗一格预算；预算耗尽时返回状态 VisitUnknown 与 ErrBudgetExhausted，该节点按可见处理，且这次调用不得写入判定缓存。
7) 同一帧内重复访问同一节点直接返回缓存结果，Spend 为零，不再扣减预算，统计里的节点数不重复累加。
8) Visible 与 Pending 都按节点编号升序去重返回，同一批输入两次调用的顺序完全一致。
9) ReuseLastFrame 复用上一帧可见集，但没有上一帧可见集时返回 ErrNoPreviousFrame；复用过程中必须逐级重新测试每个节点的祖先，祖先被剔除的节点本帧不得可见，复用的节点数单独累计。
10) 预算耗尽后没有下探完的子树在下一帧按父节点编号升序重新入队，先父后子，同一棵子树不得重复入队。
11) Snapshot 导出帧号、可见集、预算与剩余量；Restore 校验剩余量不超过预算、可见集升序去重，非法返回 ErrInvalidSnapshot 且不改变现有状态，恢复后预算余量与可见集必须和导出时一致。

硬约束：并发上，多个遍历任务领取节点时必须原子地扣减预算，任何时刻已访问节点数不能超过预算，读侧不能看到半棵子树已经判定、另一半还停留在旧状态的中间结果；容量上，每帧访问量、树深度都是硬上限；顺序上，可见集、待下探清单与下一帧重排队列都按节点编号升序；快照恢复不得让半份状态生效。

验收要求：go test ./... -count=1 十五条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发遍历与重启恢复自行验证；只做本地实现。在模块目录 gsb/batch53-go-game-b-04 下执行 go test ./... 即可。

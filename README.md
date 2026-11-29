# 进程血缘追踪的孤儿重挂与祖先闭包故障

## 题面

应急响应时安全组按进程血缘回溯一次提权事件，结果三条线索互相打架：巡检页面显示某进程的父进程已经退出，但它的子树仍挂在旧父节点下，重挂之后孙进程的深度没有跟着变，祖先链查询绕过了新父直接指回根；同一批 pid 复用频繁的机器上，两个启动时刻不同的进程被合并成同一个身份，前后两次查询返回了对方的子节点；清理任务按保留期回收墓碑时，把仍有存活后代的祖先一起删掉，导致存活进程的祖先链断在半路。另有采集侧反馈，父进程退出事件与子进程创建事件乱序到达时，子进程直接报未知父进程而被丢弃。

问题落在 `gsb/batch53-go-safety-d-09` 的 `process_lineage_tracker.go`，包名 `task`；`ProcNode` 是一个被追踪的进程节点，`ID` 由 pid 与启动时刻共同构成，`Tracker` 维护血缘图并回答祖先与子树查询。现有行为与约定不符，请按下列接口修正：

```go
func NewTracker(cfg Config) *Tracker
func (t *Tracker) Fork(parent ProcNode, child ID, at time.Time) error
func (t *Tracker) Exit(id ID, at time.Time) error
func (t *Tracker) Reparent(child, newParent ID) error
func (t *Tracker) Ancestry(id ID) ([]ProcNode, error)
func (t *Tracker) FromRoot(root ID, depth int) ([]ProcNode, error)
func (t *Tracker) Prune(before time.Time) (int, error)
func (t *Tracker) ExplainQuery(root, target ID) ([]Edge, error)
func (t *Tracker) Node(id ID) (ProcNode, bool)
func (t *Tracker) Children(id ID) ([]ProcNode, error)
func (t *Tracker) Rejected() int
func (t *Tracker) Live() int
```

行为清单：

1. `Fork` 的父节点身份为零值时把子进程登记为根，深度为 0、父身份为零；父身份非零时必须已登记，只按身份查找，快照里的其他字段不参与判断，查不到返回 `ErrParentUnknown`。
2. 进程身份是 pid 与启动时刻的二元组：pid 非正返回 `ErrUnknownProcess`，同一身份重复登记返回 `ErrDuplicateNode`。
3. 单节点子数上限取 `MaxChildren`（未配置时按 8），超限返回 `ErrFanoutLimit`；深度上限取 `MaxDepth`（未配置时按 16），超限返回 `ErrDepthLimit`；节点总量上限取 `MaxNodes`（未配置时按 1024），超限返回 `ErrNodeLimit`；每次被拒绝的请求都要计入 `Rejected`。
4. `Exit` 幂等：首次退出记录退出时刻，重复调用不得覆盖；`Live` 只统计尚未退出的节点。
5. `Reparent` 把子进程连同整棵子树挂到新父下，递归更新子树深度与父身份；新父未知返回 `ErrParentUnknown`，新父是自身或自身后代返回 `ErrCycle`，被拒绝时原图不得改变。
6. `Ancestry` 返回从根祖先到目标的完整链，根在前、目标在后，深度逐级递增；未知进程返回 `ErrUnknownProcess`。
7. `FromRoot` 按广度优先返回指定深度内的节点，同一层先按 pid 升序、pid 相同再按启动时刻升序；根未知返回 `ErrUnknownProcess`，depth 为负返回 `ErrDepthLimit`。
8. `ExplainQuery` 返回根到目标的边序列，边类型区分创建与重挂（`fork`、`reparent`）；目标不在根的子树内返回 `ErrNotReachable`，任一端未知返回 `ErrUnknownProcess`。
9. `Prune` 只回收墓碑：退出时刻加 `TombstoneTTL`（未配置时按 1 小时）早于 before 且没有任何存活后代的墓碑才可删除，返回删除数量；被存活节点引用为祖先的墓碑必须保留，删除后其父节点的子列表同步收缩。
10. 父进程退出事件先于子进程创建事件到达时，子进程挂到该墓碑下并标记为孤儿，等待后续重挂，不得以未知父进程为由丢弃。
11. pid 复用且启动时刻精度不足时，不得把两个不同进程合并成同一身份；同一 pid 下要保留多个启动时刻快照，查询按完整二元组区分。

硬约束：`Fork`、`Exit`、`Reparent` 与查询并发时不得出现半挂接的子树或环，`Children`、`Ancestry`、`FromRoot` 读到的必须是一致快照；节点数、单节点子数与深度上限固定，任何拒绝都不得留下部分写入。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与重挂场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-d-09
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-d-09`，包名 `task`，实现文件 `process_lineage_tracker.go`，测试位于 `tests/test_process_lineage_tracker_test.go`。

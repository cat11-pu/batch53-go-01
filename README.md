# 容器 capability 收敛的分批摘除与观察窗提交

## 题面

大促前平台组把一个支付容器的能力清单一次砍掉一半，凌晨回调集体超时；回滚脚本只改了配置，没恢复上一批快照，再推进时批次顺序全乱。另一台机器两批之间容器重启，观察窗计数被清零，提交时窗口被算成已满、零失败直接放行，审计看到的运行态和配置态对不上：配置里已经没有的能力，老进程还在用。安全评审要求把分批摘除、零提权失败才提交、失败回滚固定成可复算行为，并写清重启与继承两种情况。

问题落在 `gsb/batch53-go-safety-d-05` 的 `capability_convergence_planner.go`，包名 `task`，规划器类型 `Planner`，配置 `Config` 含 MaxDropPerBatch、ObserveWindow、MaxBatches、Locked、DependsOn。能力集合 `CapSet` 由 `NewCapSet` 构造，提供 Has、Names、Len；批次 `CapBatch` 有 ID、Index、Drop、Remaining；观察信号 `Signal` 有 At、PrivilegeFailure、Restart、Note；导出状态 `State` 有 Stage、Current、Batches、Active、Snapshot、Window、WindowStarted、Failures、Signals。阶段常量是 `StageIdle`、`StagePlanned`、`StageObserving`、`StageCommitted`、`StageRolledBack`。

公开入口保持不变：

```go
func NewCapSet(names ...string) CapSet
func (c CapSet) Has(name string) bool
func (c CapSet) Names() []string
func (c CapSet) Len() int
func NewPlanner(cfg Config) *Planner
func (p *Planner) Plan(cur, target CapSet) ([]CapBatch, error)
func (p *Planner) Begin(batchID string) error
func (p *Planner) Observe(batchID string, sig Signal) error
func (p *Planner) Commit(batchID string) (CapSet, error)
func (p *Planner) Rollback(batchID string) error
func (p *Planner) Window(batchID string) (time.Duration, bool)
func (p *Planner) Status() (Stage, CapSet)
func (p *Planner) Batches() []CapBatch
func (p *Planner) Signals(batchID string) []Signal
func (p *Planner) Snapshot() State
func (p *Planner) Restore(s State) error
```

需要落地的行为与边界：

① `Plan` 要求 cur 非空（否则 `ErrBadPlan`），target 必须是 cur 的子集（否则 `ErrCapUnknownTarget`），确实存在待摘除能力（否则 `ErrNothingToDo`），待摘除能力不在 Locked 里（否则 `ErrCapLocked`）；已有进行中批次时重新规划报 `ErrBatchActive`。

② DependsOn 表示「键需要值里的能力才能工作」：保留的能力依赖某个被摘除的能力时 `Plan` 报 `ErrDependencyConflict`，依赖图出现环报 `ErrDependencyCycle`。

③ 切批按依赖偏序，被依赖的能力后摘，同层按名称升序；每批不超过 MaxDropPerBatch（小于等于 0 时按 1 处理），批次 ID 依次为 b01、b02，Remaining 是该批之后还剩多少待摘能力，批次数超过 MaxBatches 报 `ErrBatchLimit`。

④ `Begin` 只能开始下一批：首批只能从 b01 开始，上一批提交后开始下一批，上一批回滚后重试该批；重复 `Begin` 当前批次按幂等返回 nil，同时只允许一个进行中批次，否则 `ErrBatchActive`；未知批次报 `ErrBatchUnknown`，未轮到的批次报 `ErrBatchOutOfOrder`。

⑤ `Observe` 只接受当前进行中的批次，未知报 `ErrBatchUnknown`、非活动批次报 `ErrBatchNotActive`；信号时间早于上一条报 `ErrSignalOutOfOrder`；第一条信号开启观察窗，带 PrivilegeFailure 的信号计入失败数。

⑥ 带 Restart 的信号表示两批之间容器重启：该批次的观察窗与失败计数必须清零并重新计时，不能沿用重启前累计，否则会被误判为窗口已满。

⑦ `Window` 在进行中且已开始计时时返回已观察跨度与 true，未开始或批次不活动时返回 0 与 false。

⑧ `Commit` 要求观察窗已满（否则 `ErrWindowShort`）、窗内零提权失败（否则 `ErrObservationFailed`）；通过后把本批 Drop 从当前集合移除并返回新集合，阶段置已提交；已提交批次重复提交返回同一集合与 nil，已回滚批次提交报 `ErrBatchClosed`。

⑨ `Rollback` 恢复 `Begin` 时记录的快照并把阶段置为已回滚；已提交批次回滚报 `ErrBatchClosed`，重复回滚返回 nil，尚未开始的批次报 `ErrBatchNotActive`。

⑩ 摘除只作用于配置层：容器内已在运行的进程会继续持有被摘除的能力，直到重启，`Status` 返回配置集合，不得据此宣称运行态已收敛。

⑪ `Snapshot` 复制阶段、当前集合、计划批次、活动批次、批次快照、观察窗跨度、失败计数与信号；`Restore` 校验阶段取值合法、活动批次在计划之内，否则报 `ErrStateInvalid`，合法快照恢复后窗口与失败计数原样延续。

⑫ 并发：`Begin`、`Observe`、`Commit`、`Rollback` 串行化，同一批次并发提交只有一次生效且返回一致集合，提交与回滚并发只能有一个成功。

硬约束：每批摘除数量与批次数都是有上限的资源约束，超过上限必须显式失败而不是合并批次；观察窗与失败计数是顺序敏感的账，重启或状态迁移之后必须重新计时，任何一批都不能带着上一批的窗口或计数提交。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与重启场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-d-05
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-d-05`，包名 `task`，实现文件 `capability_convergence_planner.go`，测试位于 `tests/test_capability_convergence_planner_test.go`。

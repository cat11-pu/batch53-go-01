# 只读根文件系统被悄悄改成可写

## 题面

周二凌晨完成内核升级后，合规巡检发现多台宿主机的根文件系统重新变成了可写：同事在挂载表里看到根挂载的选项从 ro 变回 rw，但没有任何人执行过重挂；临时开出的缓存盘白名单过了约定时间还在生效，巡检继续放行；抖动的 proc 挂载点每次扫描都报一条新违规，告警被刷屏；值班同学对同一个挂载点补了两次回滚，计数却涨成三条，事后无法解释到底重挂了几次。

问题落在 `gsb/batch53-go-safety-d-12` 的 `readonly_root_enforcer.go`，包名 `task`，挂载状态结构 `MountState`，执行器 `Enforcer`，配置 `Config` 含 MountsPath 与可注入时钟 Now，违规结构 `Violation`。请按下列约定修正行为：

func NewEnforcer(cfg Config) *Enforcer
func (e *Enforcer) Baseline(entries []MountState) error
func (e *Enforcer) BaselineState() []MountState
func (e *Enforcer) Inspect() ([]MountState, error)
func (e *Enforcer) Evaluate(cur []MountState) []Violation
func (e *Enforcer) Enforce(v Violation) error
func (e *Enforcer) Allow(path string, until time.Time, why string) error
func (e *Enforcer) AllowedAt(path string, at time.Time) bool
func (e *Enforcer) Fence(mountpoint string) error
func (e *Enforcer) Unfence(mountpoint string) bool
func (e *Enforcer) Drift() []MountState
func (e *Enforcer) Remounts(path string) int

行为清单：

1. Inspect 读取 MountsPath 指向的挂载表，每行取源、挂载点、类型、逗号选项，按挂载点字典序返回；路径为空返回 ErrConfigInvalid，文件读不了返回 ErrMountsUnreadable。
2. 选项里没有 ro 的挂载视为可写；同一挂载点有多行叠加记录时，以文件中最后一行的选项为准。
3. Baseline 只接受只读条目：空列表、挂载点为空、重复挂载点或任何带 rw 的条目都返回 ErrBaselineInvalid；BaselineState 返回按挂载点排序的副本。
4. Evaluate 把不在可写白名单、又未被隔离的可写挂载判为违规，Reason 固定写 "writable-mount"，结果按挂载点排序。
5. Allow 登记白名单：路径或原因取空返回 ErrAllowInvalid，截止时间不晚于当前时刻返回 ErrAllowExpired；AllowedAt 只回答某一时刻该路径是否仍在窗口内。
6. 白名单到期后，下一轮 Evaluate 必须立刻把该挂载点重新判为违规，不等人工撤销。
7. Enforce 对已经只读的挂载幂等返回成功，不增加重挂计数；v 的挂载点为空的返回 ErrViolationInvalid。
8. 回滚成功后该挂载点不再出现在 Drift 里；Remounts 只统计真正发生过的重挂次数。
9. 同一挂载点的 Enforce 必须串行：并发八次调用也只能真正重挂一次，其余按已满足返回。
10. 回滚过程中挂载点被外部卸载、已不在最近一次采样里时，Enforce 返回 ErrMountUnknown，不改计数。
11. Fence 后该挂载点从 Inspect 与 Evaluate 的结果里消失，用于压住抖动挂载点；重复 Fence 幂等，Unfence 返回此前是否被隔离。
12. Drift 返回基线声明为只读、当前采样却可写的挂载；还没有任何采样时为空。

硬约束：Inspect、Evaluate、Enforce、Fence 与计数查询必须并发安全，回滚同一挂载点不能出现两次真实重挂；白名单与隔离集合的容量不受调用次数影响，长时间运行不得累积过期条目；采样与回滚都要留下可复核的计数，任何一次失败不得改写已登记的白名单与基线。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与边界场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-d-12
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-d-12`，包名 `task`，实现文件 `readonly_root_enforcer.go`，测试位于 `tests/test_readonly_root_enforcer_test.go`。

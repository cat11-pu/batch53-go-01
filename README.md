# gsb/batch53-go-safety-d-r2

周三凌晨，某运营商的自研启动编排器在灰度发布时被一条伪造的依赖清单带偏：攻击者拿到了研发环境的配置推送权限，把一份混入恶意单元的清单发到生产，清单里既有互相指向的强依赖，也有大量重复登记和边界缠绕的弱依赖。编排器在环形依赖上反复重试，非关键单元还把核心审计单元反向拉进启动计划，整批实例的启动顺序错乱；停止阶段又先停掉仍被依赖的单元，审计日志断流近二十分钟。安全组要求把单元登记、边校验与启停排序做成可校验的防护组件，投毒的边必须被拒绝或被显式记录后断开。

落点是模块 gsb/batch53-go-safety-d-r2 的 unit_dependency_poison_guard.go，包名 task，核心类型 UnitDependencyGuard，配套公开类型有 UnitPolicy、UnitSpec、Edge、EdgeKind、Violation、ViolationKind 与 UnitStats。关键签名如下：

func NewUnitDependencyGuard(cfg UnitPolicy) *UnitDependencyGuard

func (g *UnitDependencyGuard) AddUnit(unit UnitSpec) error

func (g *UnitDependencyGuard) AddEdge(from, to string, kind EdgeKind) error

func (g *UnitDependencyGuard) Validate() ([]Violation, error)

func (g *UnitDependencyGuard) StartPlan() ([]string, error)

func (g *UnitDependencyGuard) StopPlan(unit string) ([]string, error)

func (g *UnitDependencyGuard) Units() []string

func (g *UnitDependencyGuard) Edges() []Edge

func (g *UnitDependencyGuard) Snapshot() ([]byte, error)

func (g *UnitDependencyGuard) Restore(data []byte) error

func (g *UnitDependencyGuard) Stats() UnitStats

行为与边界：

① AddUnit 的单元名只允许字母、数字以及 @、点、下划线、短横线，空名或含空白与其他符号返回 ErrInvalidUnit；名称重复返回 ErrDuplicateUnit；数量超过 MaxUnits 返回 ErrUnitLimit，失败不得留下半登记。

② AddEdge 的两端都必须已经登记，任一端未知返回 ErrUnknownUnit，不得留下悬空边；边总数超过 MaxEdges 返回 ErrEdgeLimit。

③ from 与 to 相同的边直接返回 ErrSelfDependency；同一对单元之间后登记的边若与已有边方向和类型完全一致，按幂等处理，不产生重复边，也不改变边计数。

④ 非关键单元指向关键单元的依赖视为反向拉入，返回 ErrCriticalDependency；关键单元指向非关键单元的边允许登记。

⑤ 强边成环时 Validate 返回至少一条 ViolationStrongCycle 违规项并返回 ErrStrongCycle，StartPlan 与 StopPlan 同样拒绝执行；强边不允许被静默断开。

⑥ 弱边成环时按登记顺序断开环中最后登记的一条弱边，记一条 ViolationWeakCycleBroken 并累加弱边断开计数；断开后这条弱边不能继续参与启动排序，剩余图仍要给出可用顺序。

⑦ Validate 返回的违规项按单元名升序排列，同一单元按违规类型升序排列；校验次数每次调用都累加，无违规时返回空列表与 nil。

⑧ StartPlan 输出依赖在前、被依赖者在后的拓扑序；多个可同时启动的单元按名称字典序确定，同一张图多次调用结果必须一致。

⑨ StopPlan 只考虑给定单元及其全部传递依赖者，按启动序的逆序输出，保证依赖者先停；未知单元返回 ErrUnknownUnit，强边成环时同样返回 ErrStrongCycle。

⑩ 重复登记完全相同的依赖必须幂等，边计数、启动序和统计都不能因为重复投递而漂移。

⑪ 并发登记必须串行化，同一单元名被并发登记时只能有一个成功，其余返回 ErrDuplicateUnit，单元计数不得重复累加。

⑫ Snapshot 与 Restore 保存单元、边、违规断开标记和全部计数，恢复后的实例重新计算启动序与停止序，结果与恢复前逐项一致。

硬约束：拓扑序与停止序必须稳定可复现，不能依赖遍历顺序；登记与计数在并发下必须原子完成；单元数、边数和断开的弱边数都有上限或计数约束，任何拒绝都要体现在统计里。

验收：go test ./... 的十五条用例必须全过，不得改动用例、跳调用例或按固定输入写死；并发与恢复场景自行验证；只做本地实现，只依赖标准库。

## 运行方式

模块路径 `gsb/batch53-go-safety-d-r2`，包名 `task`，实现文件 `unit_dependency_poison_guard.go`，用例位于 `tests/`。

```bash
go test ./... -count=1
```

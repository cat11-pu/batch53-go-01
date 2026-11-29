# gsb/batch53-go-safety-b-23

发版前的依赖审计里，安全组要求某个间接依赖必须升到修复版本，而业务方给出的兼容区间上限比修复版本还低；负责选版的脚本没有报出冲突，直接把版本钉在区间上限，结果构建通过、上线后漏洞依旧在。另一次是预发布标签被当成正式候选写进了锁文件，回滚时才发现解析顺序和预期完全不同。现在需要把安全下限、兼容区间与候选列表放在一起求解，冲突时给出可解释的最小集合，并把选版步数限制在预算之内，不允许为了凑出一个结果而悄悄降级。

落点是模块 gsb/batch53-go-safety-b-23 的 semver_floor_solver.go，包名 task，核心类型 VersionConstraint，配套公开类型有 Version、Solution、Lock、LockEntry、SolveState、Solver、SolverConfig、ConflictError 与 Option。关键签名如下：

func Parse(spec string) (VersionConstraint, error)

func ParseVersion(s string) (Version, error)

func Intersect(cs []VersionConstraint) (VersionConstraint, error)

func NewSolver(cfg SolverConfig, opts ...Option) *Solver

func (s *Solver) Solve(cs []VersionConstraint, cands []Version) (Solution, error)

func (s *Solver) Pin(sol Solution) (Lock, error)

func Explain(err error) ([]VersionConstraint, error)

func WithBacktrackBudget(n int) Option

func (s *Solver) Snapshot() (SolveState, error)

func (s *Solver) Restore(st SolveState) error

行为与边界：

① Parse 支持等号、大于等于、大于、小于等于、小于与裸版本号，也接受 floor 子句；版本号缺段返回 ErrBadSpec，带包名前缀时把名字一并解析出来。

② 同一包名的多个约束求交时取更紧的一侧，边界开闭按更严格的一方合并；约束列表为空返回 ErrEmptyConstraintSet，包名不一致返回 ErrNameMismatch。

③ 上下界交叉为空时返回 ErrEmptyRange；单点区间与空区间的表示必须稳定可比，不能拿零值冒充一个有效边界，也不能让两种写法在求交后互相混淆。

④ 预发布版本只有在区间边界自身带预发布标签时才允许进入候选，其余情况一律排除，不得按字符串顺序混入正式候选。

⑤ 构建元数据不参与大小比较与排序，只在输出字符串的尾部原样保留，比较两个仅构建元数据不同的版本必须判定相等。

⑥ Solve 从高到低逐个检查候选，每检查一个候选记一步，被上限或下限排除的候选同样计入步数。

⑦ 步数超过回溯预算立即返回 ErrBacktrackBudget，不允许悄悄挑一个更低版本的候选来凑出结果。

⑧ 安全下限高于区间上限或者高于全部候选时返回 ErrConflict，冲突里必须带上参与判定的约束集合。

⑨ Explain 按包名、下限、上限的稳定顺序返回最小冲突集；传入的不是冲突错误时返回 ErrNotConflict。

⑩ 候选数量超过 MaxCandidates 返回 ErrCandidateLimit；Pin 对同包同版本幂等，同包不同版本返回 ErrPinConflict。

⑪ Pin 写入的条目超过 MaxLockEntries 返回 ErrLockOverflow，此前已经写入的条目保持不变。

⑫ 同一约束集与同一候选列表的求解结果按摘要原子缓存，重复求解直接复用且步数为零；Snapshot 与 Restore 保存任务数、累计步数、缓存键与锁条目。

硬约束：并发求解同一摘要时必须原子登记并复用已完成的结果，不得重复累计任务数；候选数量、回溯步数与锁条目数是三处硬上限，任一超限立即失败而不是降级返回；状态恢复必须幂等，恢复后的计数、缓存键与锁条目要和快照逐个对应。

验收：go test ./... 的十五条用例必须全过，不得改动用例、跳调用例或按固定输入写死；并发与状态恢复自行验证；只做本地实现，只依赖标准库。

## 运行方式

模块路径 `gsb/batch53-go-safety-b-23`，包名 `task`，实现文件 `semver_floor_solver.go`，用例位于 `tests/`。

```bash
go test ./... -count=1
```

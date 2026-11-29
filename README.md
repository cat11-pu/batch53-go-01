# 内核模块加载策略的准入、依赖排序与策略版本切换

## 题面

安全运营周五下午更换一批加固节点的内核模块加载策略，随后值班连续收到三类告警：允许清单里写着的存储模块仍报策略拒绝；依赖链上三个模块的加载顺序被排反，加载器报符号未解析；策略回滚后此前被拒的请求依旧被拒，只有重启才恢复。更棘手的一次是某模块依赖闭包里出现互相引用的两个条目，加载器装上前两个依赖就停在半路，退出后这几个模块既不在已加载列表里，也不在待处理队列里。

问题落在 `gsb/batch53-go-safety-d-16` 的 `kernel_module_policy_gate.go`，包名 `task`，请求结构 `LoadRequest`，准入器 `Gate`，配置 `Config` 含 MaxEntries 与 MaxPending；策略条目 `PolicyEntry` 携带名称、路径、是否允许与备注，结论 `Decision` 携带是否允许、版本、加载顺序与理由 `Reason`，`GateState` 保存版本、条目、待处理请求与已加载引用计数。签名不得改动：

func NewGate(cfg Config) *Gate
func (g *Gate) Policy(entries []PolicyEntry) (uint64, error)
func (g *Gate) Request(name, path string, deps []string) (LoadRequest, error)
func (g *Gate) Admit(r LoadRequest) (Decision, error)
func (g *Gate) MarkLoaded(name string, refs int) error
func (g *Gate) Unload(name string, at time.Time) error
func (g *Gate) Pending() []LoadRequest
func (g *Gate) Explain(name string) Reason
func (g *Gate) Loaded(name string) (int, bool)
func (g *Gate) Version() uint64
func (g *Gate) Snapshot() (GateState, error)
func (g *Gate) Restore(s GateState) error

故障单要求补齐下面这些行为：

① Policy 安装：条目为空返回 ErrEmptyPolicy；名称为空或路径不以斜杠开头返回 ErrBadPath；条目数超过 MaxEntries 返回 ErrPolicyTooLarge；名称与路径都相同的条目重复出现返回 ErrDuplicateEntry。安装成功返回从 1 起单调递增的版本号，校验失败不得推进版本或改动现有条目。

② 名称与路径都填写的条目须两者同时命中才算匹配，只填名称的条目对该名称任意路径生效；同一名称在不同路径下可有多条结论，精确路径条目优先于只给名称的条目，同为精确或同为通配时禁止条目优先。黑名单优先于允许列表，命中任一禁止条目即返回 ErrDenied，Reason 的 Code 为 deny 并给出命中下标；一条未命中时结论为拒绝，Code 为 unlisted；命中允许条目时 Code 为 allow。

③ Request 校验名称与路径，依赖去重后按字典序写回 Deps，受理序号从 1 递增；名称已在待处理或已加载返回 ErrDuplicateName；待处理数达 MaxPending 返回 ErrTooManyPending。

④ Admit 只接受本准入器受理过的请求，其余返回 ErrNotDeclared；被拒请求不入队、不占加载位，重复提交结论不变；Decision.Version 取本次判定依据的生效版本。

⑤ Admit 把依赖闭包编译成加载顺序写入 Decision.Order：被依赖者在前，互不依赖的按名称字典序；闭包内任一依赖既不在策略中、也无对应待处理请求时返回 ErrDependencyGap。

⑥ 闭包内互相引用时返回 ErrDependencyLoop，且不得留下中间状态：待处理队列、已加载表、引用计数与版本须与调用前一致，不允许只装一半。

⑦ MarkLoaded 只接受在册模块，未受理返回 ErrUnknownModule；重复标记返回 ErrAlreadyLoaded；refs 小于 1 返回 ErrInvalidRefs；成功后记录引用计数。

⑧ Unload 在引用计数非零时返回 ErrInUse，仍有已加载模块依赖它时同样返回 ErrInUse；卸载成功后模块离开已加载表，at 记入卸载时刻，未加载或不存在返回 ErrUnknownModule。

⑨ Pending 返回尚未加载的请求，按受理序号升序且为副本，调用方修改不影响内部队列；Explain 只读，给出 allow、deny 或 unlisted 与命中下标，不占待处理名额，不改任何计数。

⑩ Snapshot 返回版本、条目、待处理请求与已加载引用计数的副本；Restore 校验快照版本不低于当前、每个已加载模块的依赖都在快照里，不自洽返回 ErrStateInvalid。

硬约束：策略切换是一次原子替换，进行中的 Admit 只能看到旧版或新版其中一版，不得读到拼接一半的策略；快照恢复后引用计数与版本原样延续，不能因重启把已加载模块清零。

验收口径：`go test ./...` 的 15 条必须全部通过；不得修改、跳过或按固定输入写死结果；并发与快照恢复需要自行验证；只做本地实现，只允许使用标准库。

## 运行方式

```bash
cd batch53-go-safety-d-16
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-d-16`，包名 `task`，实现文件 `kernel_module_policy_gate.go`，测试位于 `tests/test_kernel_module_policy_gate_test.go`。

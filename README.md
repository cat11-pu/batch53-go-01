# 逐段解析路径时的符号链接替换

## 题面

上线目录校验后，安全同事发现三起绕过都发生在解析路径的瞬间：有人在两层目录之间把中间目录换成符号链接，解析器跟过去就把校验落在别的树上；有人在解析完成后把目录改名再建同名目录，句柄还开着但后续操作落到新目录；还有一次上层拿到的路径结果在两次使用之间被改掉，第二次比对时父子关系已经错位。三起绕过都没有留下可复现的入口，告警里只剩一串时间点；更麻烦的是重试没有上限，遇到持续抖动的目录会把解析线程拖死。

问题落在 `gsb/batch53-go-safety-d-14` 的 `symlink_race_walker.go`，包名 `task`，解析结果结构 `PathWalk`，解析器 `Walker`，配置 `Config` 含 Root、MaxSegments、MaxHops 与 RetryBudget，身份用 `Fingerprint` 与 `Ino`，单段记录 `Hop`。请按下列约定修正行为：

func NewWalker(cfg Config) *Walker
func (w *Walker) Walk(path string) (PathWalk, error)
func (w *Walker) Step(cur PathWalk, name string) (PathWalk, error)
func (w *Walker) Fingerprint(p PathWalk) Fingerprint
func (w *Walker) Revalidate(p PathWalk) (bool, error)
func (w *Walker) Resolve(p PathWalk, expected Ino) error
func (w *Walker) RetryBudget(p PathWalk) int
func (w *Walker) Explain(p PathWalk) []Hop
func (w *Walker) Join(p PathWalk) string
func (w *Walker) Depth(p PathWalk) int

行为清单：

1. Root 为空时 Walk 返回 ErrInvalidRoot；MaxSegments、MaxHops、RetryBudget 任一非正时返回 ErrConfigInvalid。
2. Walk 从 Root 起逐段解析，结果的 Parts 只保留相对段，Hops 按顺序记录每段的设备号与 inode，Finger 取最后一段的身份，Final 为真；每段解析前后都要比对父目录的设备号与 inode，不一致按可重试语义扣减重试预算后重来，预算耗尽返回 ErrBudgetExhausted。
3. 路径里的 .. 直接返回 ErrPathEscape；段数超过 MaxSegments 返回 ErrSegmentLimit。
4. 段不存在返回 ErrPathGone；段是普通文件返回 ErrNotDirectory；段是符号链接返回 ErrSymlinkEncountered，全程不跟随链接。
5. 根路径与空路径都解析为 Root 自身，Parts 与 Hops 为空，Finger 取 Root 的身份。
6. Step 只接受单段名字，名字里带分隔符返回 ErrSegmentLimit；每成功解析一段跳数加一，累计超过 MaxHops 返回 ErrBudgetExhausted。
7. Step 在已有结果上追加，原结果的 Parts、Hops 与 Budget 不被改写；返回结果的 Budget 与入参一致。
8. Walk 的 Budget 初值取 RetryBudget，RetryBudget 返回该结果剩余的重试额度。
9. Revalidate 只重新比对最终目录一次、不重试：路径消失返回 false 与 ErrPathGone，身份不同返回 false 与空错误，身份一致返回 true。
10. Resolve 把最终 inode 与期望值比较，不相等返回 ErrInodeMismatch；它只核对最终目录，不重新遍历整条路径，也不改变结果的预算。
11. Explain 返回 Hops 的副本，调用方修改副本不影响结果；Join 返回 Root 与 Parts 拼出的绝对路径；Depth 返回已经解析的段数。
12. 目录被改名但 inode 不变的交换式替换，指纹仍然相等，Revalidate 不因此报错；末尾组件是指向目录的符号链接时，Step 与 Walk 的跳数计数差异必须给出确定口径。

硬约束：Walk、Step、Revalidate、Resolve、Explain 必须并发安全，解析结果对外不可变，多个协程共享同一个结果时不得互相影响；段数、跳数与重试预算三重上限同时生效，任一超限立刻失败，不得无限重试。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与边界场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-d-14
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-d-14`，包名 `task`，实现文件 `symlink_race_walker.go`，测试位于 `tests/test_symlink_race_walker_test.go`。

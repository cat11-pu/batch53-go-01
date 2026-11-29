# 路径访问规则编译与优先级求值故障

## 题面

运维在做一次基线收紧后收到一串互相矛盾的工单：同一条 `deny` 规则写在 `/etc/shadow` 上却没有生效，读操作照样被放行；把含变量的规则展开下发后，匹配结果与手工逐条写死的版本不一致，越靠左的变量组合反而排到了后面；带递归通配的规则在深层目录上偶发不命中，同一条路径连查两次结果不同；热加载新 profile 时，正在被查询的旧 profile 突然消失，导致整批请求回落到无规则状态。审计侧还发现大小写不同的同一路径在两台机器上得到相反结论，而这两台机器的挂载参数并不一致。

问题落在 `gsb/batch53-go-safety-d-07` 的 `apparmor_path_compiler.go`，包名 `task`；`PathRule` 是一条路径规则，`PatternSet` 是一个 profile 编译后的模式集，`Compiler` 负责装载、切换与求值。现有行为与约定不符，请按下列接口修正：

```go
func NewCompiler(cfg Config) (*Compiler, error)
func Parse(line string) (PathRule, error)
func Compile(rules []PathRule) (PatternSet, error)
func Expand(vars map[string][]string, r PathRule) ([]PathRule, error)
func (p PatternSet) Len() int
func (p PatternSet) Profile() string
func (p PatternSet) Rules() []PathRule
func (c *Compiler) Install(set PatternSet) error
func (c *Compiler) Use(profile string) error
func (c *Compiler) Match(path string, mask int) (Verdict, bool)
func (c *Compiler) Override(rule PathRule, at time.Time) error
func (c *Compiler) Trace(path string) []Step
func (c *Compiler) CacheStats() (hits, misses, evictions int)
func (c *Compiler) Backtracks() int
```

行为清单：

1. `Parse` 接受 `profile pattern mask` 三段，第四段可写 `deny`；掩码由 `r`、`w`、`x`、`l`、`k` 组合，出现其他字母返回 `ErrBadMask`，字段不足返回 `ErrInvalidRule`，pattern 不以 `/` 开头返回 `ErrBadPattern`。
2. `Expand` 对 `@{var}` 做笛卡尔展开，最左侧变量变化最慢；变量没有取值返回 `ErrUndefinedVar`，取值列表为空则产出 0 条；展开结果原样保留 Profile、Mask、Deny。
3. `Compile` 拒绝空规则集并返回 `ErrEmptySet`；同一批规则混用 profile 返回 `ErrInvalidRule`；出现空段（连续两个斜杠）返回 `ErrBadPattern`；`PatternSet.Len`、`Profile`、`Rules` 按输入顺序给出结果。
4. `Match` 只让掩码与查询掩码有交集的规则参与；没有激活 profile 或没有任何规则命中时返回 abstain 与 false。
5. 匹配上的 deny 规则覆盖所有匹配的 allow，返回 deny 与 true，与规则的书写位置无关。
6. 精确段更多的规则优先于纯 glob 规则；`Trace` 使用与 `Match` 相同的求值顺序，override 规则永远排在最前，编译规则按精确段数从多到少、同数按输入顺序排列。
7. 递归通配 `**` 匹配零到多段，每多跳过一段消耗一次回溯预算；预算在每次 `Match` 调用时重置，耗尽后该规则视为不匹配，`Backtracks` 累计已消耗的预算。
8. 路径末尾的斜杠与递归通配在大小写不敏感文件系统上应视为等价：`CaseFold` 为真时先折叠大小写再按段比较，末尾斜杠不产生额外的空段参与匹配。
9. `Override` 把规则插到最高优先级并立即生效，`at` 只作为生效时刻记录、不参与排序；规则非法时返回 `ErrInvalidRule` 且不改变现有规则集。
10. `Install` 与 `Use` 按 profile 名缓存编译结果，容量取 `CacheCapacity`、未配置时默认 4，超出容量逐出最久未使用的 profile；`Use` 命中与缺失分别累计 hits、misses，未知 profile 返回 `ErrProfileUnknown`；变量展开把规则条数放大几十倍时，逐出不得把正在求值的 profile 挤掉。

硬约束：`Install`、`Use`、`Match`、`Override` 并发调用时不得出现半更新的规则集，求值看到的必须是一个完整 profile；缓存容量固定，逐出按最近使用时刻判定，不得无界增长。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与缓存场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-d-07
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-d-07`，包名 `task`，实现文件 `apparmor_path_compiler.go`，测试位于 `tests/test_apparmor_path_compiler_test.go`。

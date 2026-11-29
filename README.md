故障单：订单查询接口的 SQL 审计结论前后不一致

订单查询服务在上线评审时被安全组退回。同一个查询，预发环境被判成「已参数化」，生产镜像里却被判成「未绑定动态值」；审计报表里同一条语句还会出现两条互相矛盾的分级，重启后计数又对不上。排查结论是审计器没有稳定的词法预算、没有按语句键去重、快照恢复后分级计数与游标发生漂移。相关代码在模块 `gsb/batch53-go-safety-b-01` 的 `sql_param_binding_auditor.go`，包名 `task`，核心类型 `SQLStatement`。

现有入口（包 `task`）：

- `func Lex(src string) ([]Token, error)`
- `func Split(src string) ([]string, error)`
- `func NewAuditor(opts ...Option) *Auditor`
- `func WithMaxTokens(n int) Option`
- `func (a *Auditor) Audit(src string) (SQLStatement, error)`
- `func (a *Auditor) Bind(st SQLStatement, args []any) (Bound, error)`
- `func (a *Auditor) Rewrite(st SQLStatement) (string, error)`
- `func (a *Auditor) AuditAll(sts []SQLStatement) ([]Verdict, error)`
- `func (a *Auditor) Register(st SQLStatement) (Grade, error)`
- `func (a *Auditor) Snapshot() (AuditState, error)`
- `func (a *Auditor) Restore(s AuditState) error`

需要落地的行为与边界：

① `Lex` 按源码顺序产出 `TokenWord`、`TokenNumber`、`TokenString`、`TokenParam`、`TokenVariable`、`TokenPunct`、`TokenComment` 七类 token，`Token.Offset` 记录首字节下标，空白不产出 token；源码为空或只有空白时返回 `ErrEmptySource`。

② 字符串字面量与注释内部出现的 `?`、`$1` 一律不计为参数点，只有普通代码位置上的才算；字符串被正确闭合之前不能提前结束扫描。

③ `Split` 只在顶层分号处切开脚本，逐段去掉首尾空白并丢弃空段；反引号标识符与 dollar-quoted 块内部的分号不参与切分；整段脚本没有非空语句时返回 `ErrEmptySource`。

④ `Audit` 依据 token 定级：没有参数点也没有变量记 `GradeLiteral`；只有参数点记 `GradeParameterized`；出现任一 `@name` 记 `GradeUnboundDynamic`；仅两个以上字符串字面量用 `||` 串联且无参数点时记 `GradeConstantConcat`。

⑤ `Audit` 返回的 `Placeholders` 按 `?` 与 `$n` 的出现次数累加，重复的 `$1` 每次都要计；`Variables` 按 `@name` 去重后的名字个数计。

⑥ 数字字面量紧邻关键字时按最长合法前缀切分，例如 `1FROM` 必须切成数字与关键字两个 token，不得当作一个标识符，也不得报错。

⑦ `WithMaxTokens(n)` 给出单语句 token 上限；超限时 `Audit` 返回 `ErrTokenBudget`，语句的 `Truncated` 置真、`Tokens` 只保留前 n 个、`Grade` 保持零值，不允许给出部分结论。

⑧ `Bind` 要求参数个数等于参数点个数，否则 `ErrArgCount`；`?` 依序改写为 `$1` 到 `$n`，其余字节原样保留；参数里出现结构体、通道等不可绑定类型返回 `ErrArgType`；语句含 `@name` 返回 `ErrUnboundVariable`；同时混用 `?` 与 `$n` 返回 `ErrMixedPlaceholders`；`$n` 编号不连续返回 `ErrPlaceholderGap`。

⑨ `Rewrite` 把 `@name` 依序替换成 `?`，给出可参数化的文本；其他分级原样返回源码；语句已被截断时返回 `ErrTokenBudget`。

⑩ `AuditAll` 按输入顺序返回等长的 `Verdict`，键与分级顺序必须与入参一致，`GradeUnboundDynamic` 的 `Reasons` 至少含一条非空原因；入参为空切片返回 `ErrEmptySource`。

⑪ 同一个语句键的并发 `Audit` 只允许登记一条，`Snapshot` 里分级计数之和必须等于不同键的个数；`Register` 对同一个键只保留首见分级，后到的不同分级既不覆盖也不报错，仍然返回首见分级。

⑫ 快照恢复是替换而不是叠加：`Snapshot` 取出 `MaxTokens`、`GradeCounts` 副本、`Cursor`、`Statements` 和升序键表；`Restore` 拒绝 `MaxTokens` 非正或计数为负的状态并返回 `ErrBadState`，恢复成功后 `Cursor` 从快照值继续递增。

硬约束有两条：一是同一键的并发审计与登记必须原子完成，分级和计数不允许出现半更新；二是快照与恢复必须能跨越进程重启还原预算、分级计数和游标水位。

验收方式：`go test ./...` 的 15 条用例必须全部通过；不得改动用例、跳过用例或按固定输入写死；并发与恢复自行压测确认；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-b-01`，源文件 `sql_param_binding_auditor.go`，包名 `task`；用例位于 `tests/test_sql_param_binding_auditor_test.go`。

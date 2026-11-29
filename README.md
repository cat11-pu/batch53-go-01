# batch53-go-safety-d-21 / keyfile_mode_guard

模块路径 `gsb/batch53-go-safety-d-21`，包名 `task`，实现文件 `keyfile_mode_guard.go`，对外类型 `KeyFile`（校验器类型 `Guard`）。

<!-- PROMPT-START -->
巡检组在周三的例行核查里遇到一串对不上的结论：同一台机器上的两份 TLS 密钥，检查脚本先后给出合规和权限过宽两种结论，重启检查服务后又变回合规；另一次发布里服务进程明明读得出密钥，安全组却按不可读拒绝上线，事后发现密钥是运维用 root 建好后忘了改属主；还有一次紧急变更把密钥放进了一个所有人都可写的目录，脚本只盯文件权限位，目录问题一路没报，直到审计被记了严重项。请把这条密钥文件校验与收紧的逻辑补齐，模块路径 gsb/batch53-go-safety-d-21，实现文件 keyfile_mode_guard.go，包名 task，核心类型 KeyFile，校验器类型 Guard。

对外签名固定为：NewGuard(cfg Config) *Guard、Register(k KeyFile) error、Unregister(path string) error、Audit(k KeyFile) ([]Finding, error)、Repair(k KeyFile) (Change, error)、Chain(path string) ([]DirState, error)、Deny(k KeyFile, why string) error、Open(k KeyFile) (FileHandle, error)、History(path string, n int) []Change、Status() GuardStatus、Close() error。

要处理的具体故障与边界：

（1）Register 把一条 KeyFile 连同目录链放进注册表：路径为空返回 ErrInvalidPath，目录链为空返回 ErrBadChain，同一路径重复登记返回 ErrDuplicate，失败时注册表保持原样。Close 之后的 Register、Unregister、Deny、Repair 一律返回 ErrClosed，重复 Close 本身不报错。

（2）Chain 按从根到父的顺序返回已登记路径的目录链；路径没有登记返回 ErrUnknownPath，不得凭参数凭空造出一条链。

（3）文件权限只允许 0400 与 0600，其他取值一律产出一条 ErrBadMode 发现，发现里的路径取文件自身的路径。

（4）属主必须等于配置里的服务账户，不相等时产出一条 ErrBadOwner 发现。

（5）硬链接计数必须为 1，大于 1 时产出一条 ErrHardLink 发现。

（6）目录链每一级都不许对组和其他用户可写，判定方式是 mode 与 0022 相与非零；违者以该目录自己的路径产出一条 ErrDirWritable 发现。

（7）发现按文件权限、属主、链接、目录链由根到叶的顺序产出；总数超过 MaxFindings 时只返回前 MaxFindings 条并同时返回 ErrFindingsFull。发现非空时 Open 不交句柄，返回 ErrDenied 并把该路径登记为拒绝；Status 的注册数、拒绝数、发现数、变更数与关闭标志都要跟着变。

（8）Repair 只在属主就是服务账户时动手：属主不符返回 ErrNotOwner，注册表、历史与计数都不许变；链接数大于 1 返回 ErrHardLink。

（9）Repair 把不合规文件收紧到 0600，已经是 0400 的保持只读；目录链上可写的每一级去掉组与其他写位后写回。每处收紧记一条 Change 进历史，Repair 返回的是文件自身那条 Change，文件本来就合规时 Applied 为 false；收紧完成后紧接着 Audit 必须为空。

（10）History 按最新在前返回该文件最近的收紧记录，记录里包含为它的目录链所做的收紧；n 不为正返回空，超过 HistoryDepth 的旧记录直接丢弃，不得返回比上限更多的条目。

（11）目录链某一级是符号链接时，按链接目标判断宽窄：目标对组或其他用户可写就按可写处理，收紧时不得顺着链接去改目标以外的路径，也不得把链接本身当成普通目录改写。

（12）密钥文件属主是 root 而服务以非 root 身份运行时，按不可读处理：审计记一条属主不符，Open 拒绝，不能因为 root 自己读得到就把这份文件判成合规。

硬约束有两类。其一是并发与原子性：同一路径的 Audit 与 Repair 必须串行，多个协程同时修同一份文件只能真正生效一次，Audit 不得看到修到一半的中间态。其二是容量上限：MaxFindings 与 HistoryDepth 都是硬上限，超限按上面的规则截断，既不能丢注册项，也不能打乱历史的新旧顺序。

验收：go test ./... 的 15 条用例必须全过，不得修改测试、跳过用例或按固定输入写死结果；并发与重启后的状态自行验证；只做本地实现，不依赖外部命令或第三方库。
<!-- PROMPT-END -->

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```

测试位于 `tests/test_keyfile_mode_guard_test.go`，通过模块路径导入被测包，只使用标准库。

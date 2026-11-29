# batch53-go-safety-d-30 / secureboot_state_machine

模块路径 `gsb/batch53-go-safety-d-30`，包名 `task`，实现文件 `secureboot_state_machine.go`，对外类型 `BootStage`。

<!-- PROMPT-START -->
安全启动切换那周，巡检报了三类问题。一台机器已经推进到用户模式，运维还能往允许列表里写新的签名库，重启后策略没生效；另一台机器因为重复推进同一阶段，允许列表里出现两条平台密钥，固件直接进了恢复模式；还有一张重置票据被两个值班同时点，第二次居然也生效，机器被重置两次，审计里留下的操作人对不上。巡检比对实读变量时还发现有人手工改过签名库，报表却显示一致。请补齐安全启动状态机与密钥集前置校验，模块路径 gsb/batch53-go-safety-d-30，实现文件 secureboot_state_machine.go，包名 task，对外类型 BootStage。

对外签名保持：NewMachine(cfg Config) *Machine、State() (BootStage, error)、Advance(to BootStage, proofs []Proof) error、Enroll(k VarKey) error、Reset(ticket Ticket) error、Reconcile(vars []VarState) []Drift、Explain(stage BootStage) []Gate、Ticket(ttl time.Duration) (Ticket, error)、Vars() []VarKey、Revoke(name string) error、Profile() (BootStage, int)。

要处理的具体故障与边界：

（一）State 初始为 StageDisabled；状态只允许从禁用经设置、用户到部署单向推进，跨级与回退返回 ErrIllegalTransition；同一阶段重复推进幂等返回 nil，不产生任何写入，Profile 的阶段与密钥数量不变。

（二）推进到设置模式要求平台密钥已登记，否则返回 ErrKeysIncomplete。

（三）推进到用户模式要求平台密钥与密钥交换密钥齐备，并要求一条 Kind 为 kek-auth 的凭据；密钥不齐返回 ErrKeysIncomplete，凭据缺失返回 ErrStaleProof。

（四）推进到部署模式要求平台密钥、密钥交换密钥与签名库三者齐备，并要求 db-sign 与 policy-sign 两条凭据，缺一即拒绝且状态不动。

（五）Enroll 只在设置模式可用，其他阶段返回 ErrIllegalTransition；密钥名为空返回 ErrInvalidKey。

（六）允许列表条目数达到 MaxAllowList 后登记返回 ErrAllowListFull，登记要么整体成功要么一条都不落，不能出现只写了一半的条目。

（七）重复登记平台密钥返回 ErrBadOrder，必须先清空平台密钥再重新登记；同名非平台密钥按覆盖处理，不占新条目。

（八）Vars 按密钥名升序返回登记内容；Revoke 移除密钥，未登记名称返回 ErrVarNotFound；Profile 返回当前阶段与已登记密钥数量。

（九）Reset 需要未过期且未使用的票据：未知票据返回 ErrBadTicket，过期返回 ErrTicketExpired，重复使用返回 ErrTicketUsed；成功后回到禁用阶段并清空允许列表。

（十）两张都有效的票据并发请求重置时只能成功一次，另一张按已使用处理，不能出现两次重置都生效或状态被回滚两次。

（十一）Reconcile 比对实读变量与登记密钥，缺失、数据不一致或属性不一致都记为漂移，按密钥名升序返回，只报告不回退状态，也不顺带清理允许列表。

（十二）Explain 按固定顺序给出阶段前置条件：设置模式只有平台密钥，用户模式是平台密钥与密钥交换密钥，部署模式再加签名库，Satisfied 反映登记实况；Ticket 签发编号形如 tkt-1、tkt-2 的限期票据并记下签发时所在阶段，ttl 非正返回 ErrBadTicket。

硬约束有三类。其一是幂等与顺序：推进只能单向且同阶段重复调用无写入，密钥登记顺序不可绕过，重新登记平台密钥前必须清空。其二是并发与原子性：票据校验与状态重置在同一临界区内完成，一张票据只能兑换一次，允许列表的整体替换不能暴露中间态。其三是容量与上限：允许列表条目上限是硬边界，达到上限后拒绝登记而不是覆盖旧条目。

验收：go test ./... 的 15 条用例必须全过，不得修改测试、跳过用例或按固定输入写死结果；并发重置自行验证；只做本地实现。
<!-- PROMPT-END -->

## 运行方式

```bash
go build ./...
go vet ./...
go test ./... -count=1
```

测试位于 `tests/test_secureboot_state_machine_test.go`，通过模块路径导入被测包；只使用标准库。

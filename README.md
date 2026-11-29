# batch53-go-safety-d-28 / mount_propagation_guard

模块路径 `gsb/batch53-go-safety-d-28`，包名 `task`，实现文件 `mount_propagation_guard.go`，对外类型 `MountEntry`。

<!-- PROMPT-START -->
沙箱隔离评审的复现单上写着一条吓人的现象：运维把一个宿主上的共享挂载绑进容器沙箱后，沙箱里新建的挂载点出现在宿主的 peer group 里，宿主上改一个文件，沙箱里跟着变；评审想用快照回滚，结果回滚把后来新增的挂载也一起带回来了；更麻烦的是同一挂载点在挂载信息里出现两次，泄漏告警重复计数，排查时根本对不上。请补齐挂载传播形态的裁决与快照逻辑，模块路径 gsb/batch53-go-safety-d-28，实现文件 mount_propagation_guard.go，包名 task，对外类型 MountEntry。

对外签名保持：NewGuard(cfg Config) *Guard、Parse(mountinfo []byte) ([]MountEntry, error)、Admit(e MountEntry) (Decision, error)、Convert(e MountEntry, target string) error、Peers(e MountEntry) ([]MountEntry, error)、Leaks(entries []MountEntry) []MountEntry、Snapshot() ([]MountEntry, uint64)、Rollback(gen uint64) error、Load(entries []MountEntry) error、Generations() int、Form(path string) (string, error)、Seal(entries []MountEntry) (int, error)。

要处理的具体故障与边界：

（一）Parse 按行解析挂载信息，每行至少十个字段并且必须包含 "-" 分隔符，字段不足或缺少分隔符返回 ErrBadMountInfo；可选字段里的 shared:N 解析为 peer group，未出现则记为零。

（二）可选字段缺失的绑定挂载不是无主挂载：它继承父挂载的 peer group，Parse 要按父子编号找回父项再填值，不能一律当成私有。

（三）Admit 拒绝把共享传播带进沙箱：挂载点位于沙箱根之下且 peer group 非零时返回 DecisionDeny 与 ErrSharedInSandbox；沙箱内的私有挂载、沙箱外的挂载允许进入；已登记的挂载点再申请返回 ErrDuplicateMount。Admit 只裁决不落库。

（四）Load 整批登记挂载并形成第 1 代快照，批内出现重复挂载点返回 ErrDuplicateMount，整批不生效，原状态与代数保持不变。

（五）Convert 只接受 private 与 slave 两个目标，其余返回 ErrInvalidTarget；挂载点未登记返回 ErrUnknownMount。

（六）同一挂载点的 Convert 串行化；每次有效转换落一代新快照，已是目标形态时幂等返回 nil，不新增快照代数，也不重复写状态。

（七）Form 返回挂载点当前形态，私有为 private、从属为 slave、带 peer group 为 shared；未登记返回 ErrUnknownMount。

（八）Peers 返回当前登记中与给定挂载同 peer group 的其他挂载，按挂载编号升序；peer group 为零时返回空。

（九）Leaks 以沙箱外挂载的 peer group 为基线，沙箱内出现基线之外的 peer group 即判泄漏，按编号升序返回；同一挂载点被多条路径重复列出时只算一次。

（十）Snapshot 返回登记副本与当前代数，调用方改动返回值不得影响内部状态；快照按代保留，超过 MaxGenerations 丢弃最旧一代；Rollback 到仍保留的代会恢复当时的形态，回滚后代数与保留数一起收敛，指向已被丢弃的代返回 ErrGenerationGone。

（十一）Seal 在登记基线前先核对，存在沙箱内新增 peer group 时整批拒绝并返回 ErrSharedInSandbox；通过时返回被封存的沙箱挂载数，并把沙箱外挂载的 peer group 记为基线。

硬约束有两类。其一是并发与顺序：同一挂载点的形态转换必须串行，转换、快照落代与基线登记不能交错出中间态，幂等调用不得推高代数。其二是快照与恢复：快照要带代数与完整登记内容，回滚只能落在仍保留的代上，代数上限之外的历史一律拒绝，不得用近似状态顶替。

验收：go test ./... 的 15 条用例必须全过，不得修改测试、跳过用例或按固定输入写死结果；并发转换与回滚自行验证；只做本地实现。
<!-- PROMPT-END -->

## 运行方式

```bash
go build ./...
go vet ./...
go test ./... -count=1
```

测试位于 `tests/test_mount_propagation_guard_test.go`，通过模块路径导入被测包；只使用标准库。

# batch53-go-safety-d-24 / boot_measurement_chain

模块路径 `gsb/batch53-go-safety-d-24`，包名 `task`，实现文件 `boot_measurement_chain.go`，对外类型 `PcrEvent`（链条类型 `Chain`）。

<!-- PROMPT-START -->
一台返修后的机器整机重启时，启动度量链在第二阶段就报度量不匹配，事件日志里却一条不少；另一台机器上日志写满上限后仍在继续追加，链条照样被判可信；还有一次同一寄存器上登记了两个阶段的期望值，后一个把前一个盖掉，前一个阶段的门禁形同虚设。请把这条启动度量链补齐，模块路径 gsb/batch53-go-safety-d-24，实现文件 boot_measurement_chain.go，包名 task，核心类型 PcrEvent，链条类型 Chain。

对外签名固定为：NewChain(cfg Config) *Chain、Extend(pcr int, ev PcrEvent) (Digest, error)、Expect(stage string, d Digest) error、Gate(stage string) error、Replay(from uint64) (Digest, error)、Attest(stage string) (Report, error)、Events(pcr int, n int) ([]PcrEvent, error)、PCRValue(pcr int) Digest、Status() Status、Untrusted() bool、Snapshot() ([]byte, error)、Restore(data []byte) error、Reset() error、Close() error。

要处理的具体故障与边界：

（1）Extend 的序号从 1 开始必须连续：跳号返回 ErrSeqGap，落后于当前最大序号返回 ErrOutOfOrder，同序号同内容属重复扩展直接返回 nil 且寄存器不变，同序号不同内容返回 ErrSeqConflict，寄存器下标越界返回 ErrBadPCR。

（2）扩展公式固定为：新值等于 SHA-256 的十六进制小写，输入是当前寄存器值的 32 字节原始内容拼接事件摘要的 32 字节原始内容；未度量过的寄存器取 64 个零作为初值。事件摘要与期望值必须是 64 位十六进制，否则 ErrBadDigest。

（3）事件日志条数以 MaxEvents 为硬上限：再追加返回 ErrLogFull，不写入事件，并标记为不可信；此后 Extend、Gate、Replay、Attest 一律返回 ErrUntrusted，只有 Reset 能清掉。Close 之后会改状态的调用返回 ErrClosed，重复 Close 不报错。

（4）Expect 登记阶段期望：阶段名为空返回 ErrBadStage，同一阶段重复登记返回 ErrDuplicateExpect，失败不改已有期望；登记顺序就是门禁顺序。

（5）Gate 要求阶段已登记期望，否则 ErrUnknownStage；前一阶段还没通过时返回 ErrStageBlocked 并置阻塞标志；阶段期望只能落在一个寄存器上，事件跨多个寄存器返回 ErrBadStage。比对该寄存器当前值，不等返回 ErrMeasurementMismatch，并把 FirstBad 记为该阶段最后一个事件的序号。

（6）Gate 通过后 Status 更新已通过阶段；Attest 只对已通过门禁的阶段出报告，报告带阶段、寄存器、当前值、事件数与已校验标志，未过门禁返回 ErrNotGated。

（7）Replay 把序号严格大于 from 的事件按序折叠成一个摘要，起始为 64 个零，空集也返回这串零；from 超过最大序号返回 ErrBadSeq。

（8）Events 按序号升序返回某寄存器最后 n 条事件，n 不为正返回空，下标越界返回 ErrBadPCR；PCRValue 对没度量过的寄存器返回 64 个零。

（9）Status 汇报事件总数、阶段数、最后通过的阶段、首个不匹配序号、阻塞与不可信标志。

（10）Snapshot 与 Restore 覆盖寄存器值、事件日志、阶段期望、已通过阶段与不可信标志，恢复后状态与快照时一致；被改写或截断的快照返回 ErrSnapshotCorrupt，且不得改动当前状态。

（11）事件已经写进日志而扩展还没落到寄存器时进程崩溃，恢复后必须能发现日志与寄存器对不上，缺一条就按不可信处理，不能静默补算出一条。

（12）同一寄存器上登记了两个阶段的期望值时，按登记顺序先校验靠前的阶段，靠后的阶段不得静默覆盖前一个阶段的期望值。

硬约束有两类。其一是并发与原子性：Extend 的序号检查、寄存器折叠与日志追加必须串行，同一序号被多个协程同时提交只能应用一次，Gate 读到的寄存器与日志必须是同一时刻的状态。其二是容量与恢复：日志条数是硬上限，超限按不可信处理而不是覆盖旧事件；快照恢复全有或全无，失败时旧状态不能丢一半。

验收：go test ./... 的 15 条用例必须全过，不得修改测试、跳过用例或按固定输入写死结果；并发与重启后的状态自行验证；只做本地实现，不依赖外部命令或第三方库。
<!-- PROMPT-END -->

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```

测试位于 `tests/test_boot_measurement_chain_test.go`，通过模块路径导入被测包，只使用标准库。

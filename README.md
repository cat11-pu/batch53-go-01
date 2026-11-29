# gRPC 元数据注入与反射暴露防护（安全 / 网络与通信安全）

## 现象

安全审计在交易网关的 gRPC 入口抓到两类问题：一条来源在 metadata 里塞了带换行的值，网关把它拼进上游头以后，凭空多出一条内部鉴权头，越权访问库存服务成功；另一条来源反复带超大的二进制头，单次调用解码后接近百兆，服务端解码线程被打满，同时在反射接口上扫服务列表，把内部方法名全捞了出去。复盘结论是入口只看键名不看值，二进制头不设上限，反射服务对所有调用方开放。防护逻辑收在模块 `gsb/batch53-go-safety-c-r3` 的 `grpc_metadata_injection_guard.go`，包名 `task`，核心类型 `MetadataInjectionGuard`。

## 接口

`NewMetadataInjectionGuard(cfg MetaConfig) *MetadataInjectionGuard` 建立防护器；`Inspect(md map[string][]string, peer string) (MetadataVerdict, error)` 校验一次调用携带的全部元数据；`AllowReflection(service string, caller Identity) error` 与 `ReflectionAllowed(service string, caller Identity) bool` 判断反射访问；`SetBudget(peer string, bytes int) error` 与 `Budget(peer string) int` 设置和查询来源预算；`RecordReject(verdict MetadataVerdict) error` 与 `Rejects(peer string) int` 记录与查询拒绝次数；`Snapshot() ([]byte, error)`、`Restore(data []byte) error`、`Stats() MetaStats` 负责状态迁移与统计。

## 类型

```go
type MetaConfig struct {
	MaxMetaBytes       int
	MaxBinHeaderBytes  int
	MaxHeaders         int
	ReflectionRoles    []string
	ReflectionServices []string
}

type Identity struct {
	Tenant  string
	Subject string
	Role    string
}

type MetadataVerdict struct {
	Peer    string
	Key     string
	Bytes   int
	Allowed bool
	Reason  string
}

type MetaStats struct {
	Peers      int
	Calls      int
	Rejected   int
	Bytes      int
	Reflection int
}
```

## 行为要求

1. `Inspect` 在来源地址为空时返回 `ErrInvalidInput`；空的元数据集合视为合法调用，`Bytes` 为零，`Stats().Calls` 加一；`Stats().Peers` 是被检查过的来源数。
2. 键名大小写不敏感，统一转成小写后再校验字符集，只允许小写字母、数字、点、下划线与连字符，非法键返回 `ErrInvalidMetadata`，`Reason` 为 `invalid-key`，`Verdict.Key` 是归一化之后的键名。
3. 值里出现回车、换行或 NUL 一律拒绝，`Reason` 为 `control-char`，这条规则优先于预算统计，被拒绝的值不进入 `Bytes`。
4. 键的数量超过 `MaxHeaders` 时返回 `ErrInvalidMetadata`，`Reason` 为 `too-many-headers`，检查顺序按归一化后的键名字典序，`Verdict.Key` 指向第一条越限的键。
5. 以 `-bin` 结尾的键按二进制头处理：值按 base64 解码，解码失败返回 `ErrInvalidMetadata`，`Reason` 为 `invalid-bin`。
6. 单个二进制头解码后的字节数超过 `MaxBinHeaderBytes` 时返回 `ErrInvalidMetadata`，`Reason` 为 `bin-too-large`；预算统计按解码后的字节数计，不按 base64 文本长度计。
7. 一次调用的元数据总量超过 `MaxMetaBytes` 时返回 `ErrInvalidMetadata`，`Reason` 为 `call-budget`，`Verdict.Bytes` 是触发越限时的累计字节。
8. 同一个键出现多个值时，每个值都要单独校验并分别计入预算，不能只检查第一个值就放行。
9. 来源预算由 `SetBudget` 设定，`Budget` 返回剩余额度，未设置时返回 `-1`；`SetBudget` 对空来源或负数额度返回 `ErrInvalidInput`。累计用量超过来源预算时返回 `ErrInvalidMetadata`，`Reason` 为 `peer-budget`，本次不做任何扣减。
10. `RecordReject` 只接受 `Allowed` 为假的结论，否则返回 `ErrInvalidInput`；成功记录后 `Rejects(peer)` 与 `Stats().Rejected` 各加一，`Inspect` 自身不重复计数。
11. `AllowReflection` 要求服务在 `ReflectionServices` 内、调用方角色在 `ReflectionRoles` 内，否则返回 `ErrReflectionDenied`；服务为空或调用方主体为空返回 `ErrInvalidInput`；每次调用计入 `Stats().Reflection`。
12. 不同来源的 `Inspect` 可以并发执行，同一来源的并发调用不得超发预算：预算检查与扣减必须在一个临界区内完成，`Budget` 与 `Stats().Calls` 必须与串行执行一致。

## 硬约束

并发：同一来源的预算检查与扣减必须原子完成，超支调用不得产生任何扣减。容量：单头解码上限、单调用总量、每来源累计预算、头数量四道限制缺一不可。恢复：快照重建后各来源的剩余预算与累计计数必须与导出时一致。

## 验收

`go test ./... -count=1` 全部通过；不得修改或跳过测试，不得按固定输入写死；并发与重建场景自行验证；只做本地实现。模块路径 `gsb/batch53-go-safety-c-r3`，包名 `task`，测试位于 `tests/` 目录，在模块目录执行 `go test ./... -count=1`。

# 网关信任库轮转异常（安全 / 身份认证）

## 现象

边缘网关做证书轮转时出了连环故障：新根证书激活的那一刻，一部分新建连接仍然按旧代校验，携带旧代证书链的客户端被放行；旧代进入排空后，过了截止时间仍有客户端新建成功；运维回滚一代想补救，结果网关把已经退休的代际重新置为生效，新旧两代同时在跑，握手结果完全不可预测。信任库代际管理放在 `gsb/batch53-go-safety-a-03`，文件名 `mtls_trust_generation_rotator.go`，包名 `task`，核心类型 `TrustGeneration`。

## 接口

`NewTrustGeneration(cfg RotatorConfig) *TrustGeneration` 建立管理器；`Stage(caBundle []CertRef) (TrustGeneration, error)` 登记一代待生效信任库；`Activate(genID string) error` 激活；`Drain(genID string, deadline time.Time) error` 排空；`Retire(genID string) error` 退休；`CheckPeer(genID string, chain []CertRef) (PeerIdentity, error)` 校验对端链；`AttachConn(genID string) error` 与 `DetachConn(genID string) error` 维护在途连接；`Generations() []GenerationState`、`Generation(genID string) (GenerationState, bool)`、`ActiveGeneration() (string, bool)` 查询视图；`Snapshot() ([]byte, error)` 与 `Restore(data []byte) error` 导出与重建。

## 类型

```go
type RotatorConfig struct {
	MaxCertsPerBundle int
	MaxChainLen       int
	MaxConns          int
}

type CertRef struct {
	Fingerprint string
	Subject     string
	Issuer      string
}

type GenerationState struct {
	ID            string
	Number        int
	Status        GenStatus
	CreatedAt     time.Time
	DrainDeadline time.Time
	InFlight      int
	Certs         []CertRef
}

type PeerIdentity struct {
	GenerationID      string
	LeafSubject       string
	LeafFingerprint   string
	AnchorFingerprint string
}

type TrustGeneration struct {
	ID     string
	Number int
	Status GenStatus
	Certs  []CertRef
}
```

## 行为要求

1. `Stage` 拒绝空 bundle（`ErrBundleEmpty`）、超量证书（`ErrTooManyCerts`）、同一 bundle 内重复指纹（`ErrDuplicateCert`）；成功后代际为待生效状态，标识形如 `gen-%06d`，编号从 1 起单调递增。
2. `Activate` 只接受待生效代际，激活后新代生效、原生效代自动转入排空；未知代返回 `ErrGenerationUnknown`，已是生效或排空状态返回 `ErrInvalidTransition`；已退休代际不允许再次激活，返回 `ErrRollbackForbidden`，代际号永不回退。
3. 同一时刻生效与排空代际合计最多两代，再多一代返回 `ErrTooManyGenerations`，被拒代际保持原状态。
4. `Drain` 只接受生效代际并记录截止时间，其余状态或重复排空返回 `ErrInvalidTransition`。
5. `Retire` 只接受排空且无在途连接的代际（否则 `ErrInFlightDrain`），退休不要求截止时间已到；待生效代际可直接丢弃，生效代际不得退休。
6. `AttachConn` 与 `DetachConn` 维护在途计数：待生效与已退休代际返回 `ErrGenerationNotActive`，超过 `MaxConns` 返回 `ErrConnLimit`。
7. `CheckPeer` 只对生效与排空代际开放，其它状态返回 `ErrGenerationNotActive`；链长度小于 2 返回 `ErrChainTooShort`，超过 `MaxChainLen` 返回 `ErrChainTooLong`；相邻两级中下一级的 `Subject` 必须等于上一级的 `Issuer`，否则 `ErrChainBroken`；锚点指纹必须出现在该代际的证书清单里，否则 `ErrUntrustedAnchor`；通过时返回代际标识、叶证书主体与指纹、锚点指纹。
8. 新代激活瞬间到达的握手必须按新代校验，不能因为读到旧视图而放行旧代证书链。
9. 排空代截止时间过后，新建连接即使携带旧代链也必须拒绝，只允许既有连接收尾。
10. 同一张 CA 证书同时出现在两代清单时，代际归属按该代自己的清单判定，不能对指纹做全局去重。
11. `Generations` 按编号升序返回全部代际；`ActiveGeneration` 返回当前生效代际，没有生效代际时返回 false；`Snapshot`/`Restore` 保留编号、状态、在途计数与截止时间，重建后继续登记必须接着既有编号递增。

## 硬约束

并发：激活切换必须原子，并发握手看到一致的代际视图。单调性：代际号只增不减，退休不可复活。容量：单代证书数、链长度、在途连接数都有硬上限。快照恢复：重建后的状态机与编号必须与导出时一致。

## 验收

`go test ./... -count=1` 全部通过；不得修改或跳过测试，不得按固定输入写死；并发与重建场景自行验证；只做本地实现。模块路径 `gsb/batch53-go-safety-a-03`，包名 `task`，测试位于 `tests/` 目录，在模块目录执行 `go test ./... -count=1`。

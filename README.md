# 设备信任委派链的逐跳签发、深度上限与级联撤销

## 题面

门禁系统的设备合规巡检在上周二凌晨报出一串互相矛盾的记录：一台刚入网的闸机只被授予了签名能力，证书检查却读到了撤销与审计两项；另一台设备的委派路径上有一环已经因为证书泄露被撤销，它下面的子设备仍然能通过验证；运维按流程给一台网关换了上级设备，旧的那条委派记录在验证接口里继续有效，直到整台服务重启才消失。请到 gsb/batch53-go-safety-a-11 的 device_trust_chain_verifier.go 里把 DeviceTrustChainVerifier 改到位，调用方按下面的签名使用：NewDeviceTrustChainVerifier(cfg VerifierConfig) *DeviceTrustChainVerifier、RegisterRoot(deviceID DeviceID, caps []Capability, ttl time.Duration) (TrustLink, error)、Issue(parent TrustLink, child DeviceID, caps []Capability, ttl time.Duration) (TrustLink, error)、Rebind(deviceID string, newParent TrustLink) (TrustLink, error)、RebindWith(deviceID string, newParent TrustLink, caps []Capability) (TrustLink, error)、Verify(link TrustLink, now time.Time) (TrustDecision, error)、Revoke(linkID string) error、Descendants(linkID string) []TrustLink、Depth(linkID string) (int, error)、Snapshot() ([]byte, error)、Restore([]byte) error。

需要落实的行为：
1) RegisterRoot 把设备登记为受信任根，返回深度为零、签发者与主体都是该设备、没有父链的链路，有效期等于传入的 ttl；设备号为空或 ttl 非正返回 ErrBadLink。
2) Issue 只接受已登记的父链，parent 的 ID 为空或没有登记返回 ErrNotRoot；child 为空、能力集为空或 ttl 非正返回 ErrBadLink。
3) 链深度由 MaxDepth 限制，根算零跳，超过上限的签发返回 ErrDepthExceeded。
4) 子链能力集必须是父链能力集的子集，出现父链没有的能力返回 ErrCapWidening；返回的 Caps 先排序再去重，重复能力只留一份。
5) 每台设备作为签发者挂载的子链数量不得超过 MaxChildrenPerDevice，超出返回 ErrChildLimit。
6) 子链的有效期从签发时刻起算 ttl，但父链先到期时必须随父链一起失效，不能各自独立计算。
7) Verify 以内部登记状态为准，返回主体、能力集、到期时间、深度以及从根到该链的 ID 序列；链路未登记返回 ErrUnknownLink，自身或任一祖先已撤销返回 ErrRevoked，已被重新绑定替代返回 ErrSuperseded，now 不早于到期时刻返回 ErrExpired。
8) Revoke 在一次提交内把该链和全部后代标记为撤销，未登记返回 ErrUnknownLink，重复撤销按幂等返回成功；Descendants 只返回仍然有效的后代，撤销之后为空。
9) Rebind 把设备挂到新的父链下，新链替代旧链，旧链之后验证返回 ErrSuperseded；新链能力取新旧交集，有效期取两者较早的到期时刻；设备没有有效链时返回 ErrUnknownDevice。
10) RebindWith 允许在重新绑定时显式申请能力集，申请的集合必须同时落在旧链和新父链之内，历史被收窄过的设备不能借更宽的父链把能力扩回来，越界返回 ErrCapWidening。
11) 级联撤销必须整体生效：撤销执行期间并发到达的 Verify 只能读到撤销前或撤销后的完整状态，不得看到部分后代已经失效、部分后代仍然通过的中间态。
12) Snapshot 序列化根、链路和撤销标记，Restore 整份替换状态；载荷损坏返回 ErrBadSnapshot 且不改变现有状态，恢复之后链路的 ID、深度、能力集与撤销标记必须和快照时一致。

硬约束：并发与原子性上，Revoke 的级联、Verify 的读路径和 Rebind 的替换要么看到旧状态要么看到新状态；容量上，深度上限和每设备子链数上限在并发签发时也必须严格守住；幂等上，重复撤销同一链路不得报错也不得产生第二条记录。快照与重启同样属于硬约束：恢复过程不得让半份状态生效。

验收要求：go test ./... 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发撤销与重启恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-a-11`
- 实现文件：`device_trust_chain_verifier.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`TrustLink`

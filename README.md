# gsb/batch53-go-safety-c-01

业务方把某个租户的客户端证书轮换到新的中间 CA 之后，网关在高峰时段开始大量握手超时：同一对端在十秒内重连七次，每次都把整条链重新验证一遍，CPU 被打满。更麻烦的是排查阶段发现两处矛盾：一张已经吊销的证书在吊销之后仍然被放行，另一张证书被拒，日志里只写了一句握手失败，分不清是过期、吊销、锚点不认识还是名字不匹配。安全组要求把准入结论做成可解释的分级结果，并把同一对端的并发握手合并成一次验证。

落点是模块 gsb/batch53-go-safety-c-01 的 client_cert_policy_engine.go，包名 task，核心类型 PeerPolicy，配套公开类型有 PolicyConfig、ClientHello、Verdict、Grade、CertRef、State、EngineStats 与 Option。关键签名如下：

func NewEngine(policy PolicyConfig, opts ...Option) *PeerPolicy

func (e *PeerPolicy) BindTenant(tenant string, anchors []CertRef) error

func (e *PeerPolicy) Revoke(serial string, at time.Time) bool

func (e *PeerPolicy) IsRevoked(serial string, at time.Time) bool

func (e *PeerPolicy) Evaluate(hello *ClientHello, chain []*x509.Certificate) (Verdict, error)

func (e *PeerPolicy) Snapshot() (State, error)

func (e *PeerPolicy) Restore(st State) error

func (e *PeerPolicy) Stats() EngineStats

func Fingerprint(cert *x509.Certificate) string

func WithMaxAnchorsPerTenant(n int) Option

func WithClock(now func() time.Time) Option

行为与边界：

① BindTenant 拒绝空锚点集合返回 ErrEmptyAnchors；锚点数量超过 MaxAnchorsPerTenant 时返回 ErrAnchorLimit，不得只写入一部分锚点。

② Fingerprint 用证书原始字节做 sha256 并输出小写十六进制，同一张证书多次调用结果必须一致。

③ Revoke 首次登记某序列号返回 true 并累加吊销计数，重复登记同一序列号返回 false，空序列号直接返回 false 且不计入计数。

④ IsRevoked 只承认登记时间不晚于查询时间的吊销记录，未来生效的吊销不得提前生效。

⑤ Evaluate 先校验入参：空链返回 ErrEmptyChain，hello 为空或租户为空返回 ErrInvalidHello，租户未绑定锚点返回 ErrUnknownTenant。

⑥ 叶证书序列号命中吊销表返回 GradeRevoked；NotAfter 早于当前时间返回 GradeExpired；两者同时命中时吊销优先。

⑦ 链中必须有一张证书的指纹命中该租户的锚点，否则返回 GradeUnknownCA；锚点之下每一级都要能与下一级的签发者对齐，断链返回 GradeChainBroken。

⑧ 链中间出现自签节点时按整条链的完整性判定，不能只看叶证书的名字是否匹配就放行，也不能因为中间节点自签就直接判断链。

⑨ 叶证书 SAN 与 hello 的 ServerName 不匹配返回 GradeNameMismatch，通配符只覆盖一级标签。

⑩ 同一租户同一对端指纹的并发握手合并为一次链验证，其余请求共享同一结论并分别计入命中去重计数；验证失败瞬间引用计数归零与缓存清理的先后必须保证不留下半成品条目。

⑪ 结论缓存只接受通过的结果，条目数超过 MaxCacheEntries 时按最近最少使用淘汰并累加淘汰计数。

⑫ Snapshot 与 Restore 保存租户锚点、吊销表、缓存条目与全部计数，恢复后的表必须能直接参与判定。

硬约束：并发握手必须按租户与对端指纹单飞合并，计数只加一次；每租户锚点数与缓存条目数是两处硬上限，超限按既定顺序处理而不是无限增长；状态恢复必须幂等，恢复后的计数、吊销表与缓存要和快照逐个对应。

验收：go test ./... 的十五条用例必须全过，不得改动用例、跳调用例或按固定输入写死；并发与状态恢复自行验证；只做本地实现，只依赖标准库。

## 运行方式

模块路径 `gsb/batch53-go-safety-c-01`，包名 `task`，实现文件 `client_cert_policy_engine.go`，用例位于 `tests/`。

```bash
go test ./... -count=1
```

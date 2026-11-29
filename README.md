故障单：出站代理把元数据地址放行了

开放平台在上周红队演练时被攻破：用户填写的回调地址 `http://169.254.169.254/latest/meta-data/` 被出站代理原样放行，直接读到实例元数据；同一个演练里，指向 `http://10.20.30.40:8080/` 的地址在第一轮被拦住，重启后却被放行，因为固定记录只存在内存里且没有条目上限，旧条目被挤掉后重新解析又拿到了私有地址。安全组的演练报告写得很直接：出站模块必须把解析、网段裁决、逐跳复核与固定记录一次性补齐，并给出拦截与放行的判定依据。相关代码在模块 `gsb/batch53-go-safety-b-03` 的 `ssrf_egress_resolver.go`，包名 `task`，核心类型 `EgressEndpoint`。

现有入口（包 `task`）：

- `func Parse(raw string) (EgressEndpoint, error)`
- `func Classify(addr netip.Addr) (Class, error)`
- `func NewEgressGuard(opts ...Option) *EgressGuard`
- `func WithFamilyMask(mask uint8) Option`
- `func (g *EgressGuard) Resolve(ep EgressEndpoint, r Resolver) ([]netip.Addr, error)`
- `func (g *EgressGuard) Pin(ep EgressEndpoint, addrs []netip.Addr) (EgressEndpoint, error)`
- `func (g *EgressGuard) Verify(ep EgressEndpoint) (Verdict, error)`
- `func (g *EgressGuard) Redirect(ep EgressEndpoint, location string) (EgressEndpoint, error)`
- `func (g *EgressGuard) Snapshot() (AuditState, error)`
- `func (g *EgressGuard) Restore(s AuditState) error`

需要落地的行为与边界：

① `Parse` 只接受 `http` 与 `https`，其他协议返回 `ErrBadScheme`；缺少主机返回 `ErrNoHost`；主机统一折成小写；userinfo 与省略的默认端口按同一条 authority 归一规则处理；端口必须落在 1 到 65535。

② `Classify` 把地址分成 `ClassPublic`、`ClassPrivate`、`ClassLoopback`、`ClassLinkLocal`、`ClassReserved`、`ClassMulticast` 六类；零值地址返回 `ErrBadAddr`。

③ 回环、私有、链路本地、保留与组播地址一律不可出站；IPv4 映射的 IPv6 地址与 NAT64 前缀地址必须先还原成 IPv4 再定类，不得因表示形式不同绕过网段判定。

④ 十进制或十六进制整型写法的 IPv4、带尾点的完全限定域名按同一条解析路径处理，不能因为书写形式不同被当成普通域名跳过裁决。

⑤ `Resolve` 对 IP 字面量直接定类，对域名调用 `Resolver`；结果先按地址族掩码过滤再定类，过滤后为空返回 `ErrFamilyBlocked`，任一地址落在不可出站网段返回 `ErrEgressBlocked`。

⑥ `WithFamilyMask` 只认低两位，`FamilyIPv4` 与 `FamilyIPv6` 可以按位组合；掩码为 0 时按两者都允许处理。

⑦ 同一个 host 的并发 `Resolve` 必须单飞：底层 `Resolver` 只允许被调用一次，结果原子写入固定记录；固定记录按最近使用淘汰，条目上限是 `MaxPins`（32）。

⑧ `Pin` 要求地址非空，否则返回 `ErrNoAddr`；成功后 `Pinned` 置真、`Addrs` 按传入顺序保存、`Hops` 与 `Bytes` 原样保留；同一 host 再次 `Pin` 覆盖旧记录而不是追加。

⑨ `Verify` 对未固定的端点返回 `ErrNotPinned`；固定地址全部可出站时 `Allowed` 为真；出现不可出站地址时 `Allowed` 为假并返回 `ErrEgressBlocked`，`Reasons` 至少一条非空。

⑩ `Redirect` 以当前端点解析相对或绝对的 `Location`，跳数加一；累计跳数超过 `MaxRedirects`（5）返回 `ErrTooManyHops`，累计读取字节超过 `ByteBudget`（1 MiB）返回 `ErrByteBudget`。

⑪ 固定记录带 TTL 与条目上限，淘汰先按最近使用、再按插入序稳定裁决，同一 key 不允许存在两条记录。

⑫ `Snapshot` 返回 `FamilyMask`、`Pinned`、`Rejected`、`Hops` 与升序键表；`Restore` 拒绝掩码大于 3 的状态并返回 `ErrBadState`，恢复后固定记录与计数必须一致。

硬约束有两条：一是同一 host 的并发解析必须单飞并原子写入固定结果，计数器不允许半更新；二是固定记录、跳数与字节预算必须受硬上限约束，超限即拒绝而不是截断放行。

验收方式：`go test ./...` 的 15 条用例必须全部通过；不得改动用例、跳过用例或按固定输入写死；并发与恢复自行压测确认；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-b-03`，源文件 `ssrf_egress_resolver.go`，包名 `task`；用例位于 `tests/test_ssrf_egress_resolver_test.go`。

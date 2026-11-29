# DNSSEC 信任链逐级校验与否定应答证明

## 题面

一家政务域名的递归解析节点在换届期间出现大范围解析失败：运维刚把新的信任锚引进去，旧锚就被立刻停用，重叠窗口根本没有生效，所有依赖旧密钥的区在一分钟内全部被判为不安全；同一时间，某个不存在的子域被上游用伪造的否定应答搪塞，节点却把那份证明当成有效结果返回。审计还发现，摘要算法降级到早已弃用的取值时校验没有及时拦下，NSEC3 迭代次数报得很大的应答也没有被限制。请在 gsb/batch53-go-safety-c-05 的 chain_of_trust_walker.go 里把 TrustAnchor 与 Walker 补全，包名 task，调用方按以下签名接入：NewWalker(anchor TrustAnchor, limits WalkerLimits) *Walker、Walk(zone string, now time.Time) (ChainState, error)、VerifyRRSet(rrs []RR, sigs []RRSIG, keys []DNSKEY) error、VerifyDenial(q Question, nsec []RR) error、RotateAnchor(next TrustAnchor) error、Anchor() TrustAnchor、Secure(zone string) bool、Depth(zone string) int、Snapshot() (ChainState, error)、Restore(state ChainState) error、Reset(zone string) bool。

需要落实的行为：

1) 配置要求 MaxDepth 至少为 1、MaxIterations 至少为 1、MaxSigsPerRRSet 至少为 1、Overlap 大于 0；不满足时 Walk、VerifyRRSet、VerifyDenial、RotateAnchor、Snapshot 一律返回 ErrBadLimits；信任锚的区名不能为空、KeyTag 不能为 0、Digest 不能为空，且 NotAfter 必须晚于当前时刻；过期或残缺的锚返回 ErrBadAnchor，不得继续向下走链。
2) Walk 的目标区必须等于锚区或位于锚区之下，否则返回 ErrBadZone；链深度按目标区相对锚区多出的标签数计算，超过 MaxDepth 返回 ErrDepthExceeded。
3) 每下降一级消耗一次 DS 与 DNSKEY 校验，累计次数超过 MaxIterations 返回 ErrIterationsExceeded；成功时把区名、安全标记、深度、迭代次数与校验时间写进链状态。
4) 同一区重复 Walk 幂等，直接复用缓存结果；多个协程同时 Walk 同一区时共享同一份在途校验，只允许真正校验一次，其余等待同一结果。
5) VerifyRRSet 要求记录集、签名集与密钥集都非空，签名条数超过 MaxSigsPerRRSet 返回 ErrSignatureInvalid；签名必须与某个密钥的 KeyTag、Algorithm 以及签名者区名对齐，落在有效期内且密钥未被吊销，否则一律 ErrSignatureInvalid。
6) 链上某一级把摘要算法降级到已弃用的取值时，拒绝必须发生在该级写入缓存之前，不能先接受再回滚。
7) VerifyDenial 要求 NSEC 或 NSEC3 证明覆盖被查询名称与类型；NSEC3 的迭代次数受 MaxIterations 约束，超过上限返回 ErrDenialInvalid，恰好等于上限时按边界规则判定。
8) RotateAnchor 只接受同一区、字段完整且未过期的候选锚；轮换开始时进入重叠窗口，窗口内新旧两个锚任一能验证即接受，窗口结束后原子切到新锚，旧锚立即失效。
9) 重叠窗口未结束时再次轮换返回 ErrOverlapActive；候选锚不合法返回 ErrBadAnchor 且当前锚保持不变。
10) Snapshot 按区名升序输出链状态、当前锚、待生效锚与重叠截止时间；Restore 校验重复区、空区名与负深度，非法内容返回 ErrBadChainState 且不改动现有缓存。
11) Reset 删除一个区的缓存并返回它此前是否存在；Anchor 始终返回当前生效的锚，而不是待生效的锚。

硬约束：多个解析协程会并发 Walk 同一区，在途校验必须共享且只落一份结果；锚轮换的重叠窗口与自动切换必须原子可见，任何时刻都不能出现两个锚都失效的窗口。验证深度、迭代次数与每份记录集的签名条数都是硬上限，攻击者构造超深链或超大签名集不得拖垮节点。

验收要求：go test ./... 的 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发走链与锚轮换自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-c-05`
- 实现文件：`chain_of_trust_walker.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`TrustAnchor`、`Walker`

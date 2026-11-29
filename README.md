# 邻居入向前缀策略的逐条判定与 max-prefix 熔断

## 题面

凌晨割接后，边界路由器上报的入向前缀数和上游监控对不上：同一家运营商的两条路径把同一个 /20 各自宣告了一次，本地计数翻倍，max-prefix 保护提前打满，整台邻居会话被上游掐断；另一台设备上前缀长度上界被写宽了一档，超长明细路由照样放进来，转发表直接告警。现在要把 gsb/batch53-go-safety-c-18 里 bgp_inbound_prefix_filter.go 的 PrefixPolicy 补齐，调用方按这些签名使用：NewFilter(cfg FilterLimits) *Filter、AddRule(peer PeerID, rule PrefixRule) error、ReplaceRules(peer PeerID, rules []PrefixRule) error、Admit(peer PeerID, pfx Prefix, attrs Attrs) (Decision, error)、Commit(peer PeerID) (int, error)、Withdraw(peer PeerID, pfx Prefix) int、Reset(peer PeerID) error、Stats(peer PeerID) (PeerState, bool)、SetMaxPrefixes(peer PeerID, n int) error、Snapshot() ([]PeerState, error)、Restore(states []PeerState) error。

需要落地的行为：

1) peer 是空串返回 ErrBadPeer；没有登记过规则的邻居，Admit 与 Commit 返回 ErrUnknownPeer，Stats 返回零值和 false，不得隐式建表。
2) 前缀地址必须是点分四段十进制、每段不超过 255，长度在 0 到 32 之间，否则 Admit 返回 ErrBadPrefix，并且不改变任何计数。
3) 规则按登记顺序逐条判定，第一条命中的规则给出最终结论并把下标写进 Decision 的 Rule 字段；一条都没命中时 Rule 为 -1。
4) 规则命中要同时满足三点：宣告前缀的前 rule.Prefix.Length 位与规则前缀一致、宣告长度落在 MinLen 到 MaxLen 之间、ASPath 末段的 origin 命中 AllowOrigin（空列表视为不限）。
5) RequireCommunities 非空时，宣告必须带齐列出的社区才命中，缺一个就跳过这条规则继续往下看。
6) 命中 permit 且未超限时返回 Admitted 为真、Reason 为 admitted、Count 为接纳后的累计数；没有命中且 DefaultAction 为 deny（缺省）时返回 Admitted 为假、Reason 为 no_match，error 为 nil。
7) 命中 deny 规则返回 Admitted 为假、Reason 为 denied，不计入前缀数，也不动已接纳集合。
8) 累计前缀数达到 MaxPrefixes 后邻居进入超限态，后续新前缀一律返回 ErrPeerOverLimit，已接纳的保留；超限态只能由 Reset 清除，Reset 同时清空已接纳前缀和增量计数，但保留规则集。
9) 同一个前缀经不同路径重复宣告只算一条；新增计数由 Commit 上报后清零，没有新接纳时 Commit 返回 0；Withdraw 只能把已接纳的前缀减一次，不存在的前缀原样返回当前计数，不允许把计数减成负数。
10) AddRule 校验 Action 只能是 permit 或 deny、MinLen 不大于 MaxLen、规则前缀合法且长度在 0 到 32 之间，任一不满足返回 ErrBadRule 且不入表；同一邻居规则数达到 MaxRules 返回 ErrRuleLimit；ReplaceRules 用新列表整体替换并让 Revision 加一；SetMaxPrefixes 传入非正数返回 ErrBadLimit。
11) Snapshot 返回的每个 PeerState 带邻居编号、已接纳前缀、规则、计数、超限标志和 MaxPrefixes；Restore 先校验邻居编号非空、计数与已接纳前缀一致、规则合法，任一不符返回 ErrBadSnapshot 且不破坏现有状态。

硬约束：Admit、Commit、Withdraw 和 Snapshot 会被同一邻居的多个采集协程并发调用，判定、计数增减和超限标记必须在邻居级临界区内一次完成，不允许出现判定通过却没有计数、或者同一个前缀被累加两次；策略回滚只认快照那一刻的规则集，回滚后 Revision 与规则条数必须与快照一致。

验收：go test ./... 15 条必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发和回滚自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-c-18`
- 实现文件：`bgp_inbound_prefix_filter.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`PrefixPolicy`

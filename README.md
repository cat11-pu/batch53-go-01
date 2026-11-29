# 跨域 SSO 一次性票据的签发、兑换与作废

## 题面

接入统一登录的三个业务域在上线周报里互相甩锅：A 域拿到的一张票据被 B 域先兑换掉，用户在 A 域刷新页面就变成未登录；另一位用户在中心会话续期之后，手里那张还没过期的旧票据仍然能换到本地会话，等于续期没有把旧的登录凭据收回来；还有一次中心侧登出之后，未兑换的票据在十分钟里依然有效，直到缓存过期才失效。请到 gsb/batch53-go-safety-a-15 的 sso_ticket_broker.go 里把 SSOTicketBroker 改到位，调用方按下面的签名使用：NewSSOTicketBroker(cfg BrokerConfig) *SSOTicketBroker、RegisterDomain(domain string) error、OpenSession(accountID string) (SessionInfo, error)、Issue(centralSessionID, targetDomain string) (DomainTicket, error)、Redeem(ticketID, domain string, now time.Time) (LocalSession, error)、InvalidateBySession(centralSessionID string) int、Refresh(centralSessionID string) (SessionInfo, error)、Pending(domain string) int、Logout(centralSessionID string) error、Snapshot() ([]byte, error)、Restore([]byte) error。

需要落实的行为：
1) RegisterDomain 登记参与域，空域返回 ErrBadDomain，重复登记同一域按幂等成功；Domains 按字典序返回全部已登记域。
2) OpenSession 建中心会话，版本从一算起、状态有效、到期时间为签发时刻加 SessionTTL；Logout 把会话置为失效。
3) Issue 校验会话存在且有效、目标域已登记，未知会话返回 ErrUnknownSession，已登出返回 ErrSessionInactive，未登记域返回 ErrBadDomain。
4) 票据绑定中心会话、目标域与签发时的会话版本，有效期固定为 TicketTTL，初始未兑换也未作废。
5) Redeem 依次校验票据存在、未作废、未兑换、未过期、域一致、版本一致，成功时返回本地会话并把票据标记为已兑换；未知票据返回 ErrUnknownTicket，重复兑换返回 ErrTicketRedeemed，过期返回 ErrTicketExpired。
6) 票据在错误域兑换必须拒绝且不消耗票据，持票方可以拿着它到正确域重试。
7) 每个域的未兑换票据数不超过 MaxPendingPerDomain，单个会话可签发的票据数不超过 MaxTicketsPerSession，超限分别返回 ErrPendingLimit 与 ErrSessionTicketLimit。
8) InvalidateBySession 作废该会话全部未兑换票据并返回条数，已兑换的本地会话保留；Logout 视同一次作废。
9) Refresh 把会话版本加一并延长到期时间；版本推进之后，旧版本签发的未过期票据也必须作废。
10) 同一票据的并发兑换只有一个域能拿到本地会话，其余返回 ErrTicketRedeemed，票据标记与本地会话创建必须原子提交。
11) 同一浏览器并发打开两个域时两张票据各自独立，一个域兑换失败不得让另一个域的票据失效。
12) 跨域时钟偏移只影响过期判断，不影响一次性语义：过期判断使用调用方传入的 now，兑换次数以票据状态为准；Snapshot 与 Restore 覆盖会话、票据与本地会话，载荷损坏返回 ErrBadSnapshot 且不改变现有状态。

硬约束：并发与原子性方面，兑换与作废必须一次提交，任何读路径都不能看到票据已兑换而本地会话还没落地的中间态；容量方面，每域未兑换票据数与单会话票据数上限在并发签发票据时也必须守住；快照与重启方面，恢复之后已兑换票据不得重新变成可用，已登出的会话不得复活。

验收要求：go test ./... 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发兑换与重启恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-a-15`
- 实现文件：`sso_ticket_broker.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`DomainTicket`

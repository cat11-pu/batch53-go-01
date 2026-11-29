# 邮件附件的日界过期、批量领取幂等与过期只读

## 题面

春节活动邮件在零点前后集中发放，客服后台收到三类报障：附件在跨日之后仍然能领，玩家把同一份奖励领了两次，仓库里多出一份；有玩家点一键领取，界面提示失败但背包里多了一件，剩下的附件却显示已领取；还有玩家把邮箱塞满之后，最早的一封运营邮件连同附件一起消失，连正文都查不到。值班同学把现象归成三类：过期时刻按自然时间而不是服务器日界算、批量领取没有按附件粒度结算、邮箱超限时的淘汰顺序把关键邮件也卷了进去。问题定位到 `gsb/batch53-go-game-a-15` 的 `mail_attachment_expiry.go`，核心类型 `MailAttachment`（构造入口 `NewMailbox` 返回它的别名 `Mailbox`），包名 `task`，调用方按下面的签名接入：`NewMailbox(cfg MailConfig) *Mailbox`、`Deliver(mail Mail, now UnixMilli) (MailID, error)`、`Claim(mailID MailID, attIDs []AttachID, now UnixMilli) (ClaimResult, error)`、`ClaimAll(now UnixMilli) (ClaimResult, error)`、`Expire(now UnixMilli) int`、`List(filter MailFilter) []Mail`、`Purge(now UnixMilli) int`、`Unclaimed(mailID MailID) []AttachID`、`Bytes() int`、`Count() int`、`IsExpired(mailID MailID, now UnixMilli) bool`。

需要落实的行为：

1）`Deliver` 校验：没有附件的邮件返回 `ErrInvalidMail`；成功返回从 1 起递增的 `MailID`，未填编号的附件按邮箱内递增序号补齐。
2）附件过期时刻按服务器日界计算：附件的 `ExpireAt` 为零时取当前时刻所在日界的下一日界，即 `(now/DayMillis+1)*DayMillis`；显式给出的 `ExpireAt` 原样保留。
3）可领判定严格：只有 `now` 严格小于 `ExpireAt` 才可领，`now` 到达 `ExpireAt` 即视为过期。
4）同一附件只能领一次，重复领取不报错，在结果的 `Skipped` 里带 `already_claimed`；`Unclaimed` 返回该邮件尚未领取的附件编号。
5）过期未领的附件在 `Skipped` 里带 `expired`，同样不报错。
6）未知邮件返回 `ErrMailUnknown`，未知附件编号返回 `ErrAttachUnknown`，这两种错误下不领取任何附件。
7）`Claim` 只处理请求里列出的附件，成功的按请求顺序写入 `Claimed`，`Bytes` 为本次领取的字节合计。
8）`ClaimAll` 遍历全部邮件领取可领附件并汇总结果，重复调用不得重复领取。
9）`Expire(now)` 把已到过期时刻且未领取的附件标记为过期并返回本次新标记的条数，重复扫描不再计数。
10）`List` 过滤：`OnlyUnclaimed` 只留还有未领未过期附件的邮件；`IncludeExpired` 为 false 时排除附件全部过期的邮件；`Sender` 非空按发件人精确匹配。
11）邮箱有条数与附件总字节上限，超限时按最旧的非关键邮件淘汰，关键邮件不参与淘汰；腾不出空间返回 `ErrMailboxFull` 且不改动现有邮件。
12）过期邮件保留只读视图，直到 `Purge(now)` 删除附件全部过期的邮件并返回删除条数；同一封邮件里既有已领附件又有已过期附件时，批量领取只对仍未领且未过期的附件生效，已领与过期分别按各自原因码返回；`ClaimAll` 与单封 `Claim` 并发作用于同一附件时只能成功一次，另一次按已领幂等返回。

硬约束：并发与幂等上，同一附件的领取必须原子完成，重复请求与并发请求都不能产生第二次入账；容量上邮件条数与附件总字节双向封顶，淘汰按投递顺序从最旧的非关键邮件开始，并发投递时也不得超限；过期与只读上，已过期邮件只能被 `Purge` 物理删除，其他调用都不得改写其内容。

验收要求：`go test ./...` 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发领取与批量结算自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-a-15`
- 实现文件：`mail_attachment_expiry.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`MailAttachment`（别名 `Mailbox`）

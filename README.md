# 密码重置仪式的票据族作废与并发完成唯一性

## 题面

值班运维在凌晨处理了一起密码重置事故：一位用户连续点了几次发送验证码，最早那封邮件里的验证码仍然可以完成重置，把新密码写进了一个本不该生效的旧票据；另一位用户在同一张票据上并发提交了两次新密码，后台版本号跳了两格，第二次写入覆盖了第一次，审计里只留下一条记录；还有一位用户所属的账号在流程中途被风控锁定，完成动作照样写入了新凭据，并把该账号的会话全部清掉。请到 gsb/batch53-go-safety-a-13 的 password_reset_ceremony.go 里把 PasswordResetCeremony 改到位，调用方按下面的签名使用：NewPasswordResetCeremony(cfg CeremonyConfig) *PasswordResetCeremony、Request(accountID, channel string) (ResetTicket, error)、Verify(ticketID, code string) (CeremonyState, error)、VerifyAt(ticketID, code string, now time.Time) (CeremonyState, error)、Complete(ticketID, newSecret string) (Result, error)、Cancel(ticketID string) error、Sweep(now time.Time) int、Pending(accountID string) []ResetTicket、Sessions(accountID string) int、Snapshot() ([]byte, error)、Restore([]byte) error。

需要落实的行为：
1) Request 校验账号和渠道，账号为空返回 ErrBadAccount，渠道不在 email、sms、voice 之内返回 ErrBadChannel；成功时返回状态 issued、带验证码、到期时间为签发时刻加 TicketTTL 的票据。
2) 同一账号同一渠道重发时，此前所有未完成的同渠道票据立即置为 superseded，新票据是唯一可用的一张。
3) 同一账号连续请求的冷却时间从最后一次请求时刻起算，由 NextRequestAt 读出；重发作废旧票据是立即的，不等待冷却结束。
4) 每账号未完成票据总数跨渠道计算，不超过 MaxPendingPerAccount，超限返回 ErrPendingLimit；已完成、已取消、已过期的票据不占额度。
5) VerifyAt 比对验证码，正确则票据转 verified 并返回该状态；错误则尝试次数加一并返回 ErrBadCode，票据仍是 issued，可以重试。
6) 验证尝试次数用尽后票据转为终态，之后即使输入正确验证码也不能恢复，返回 ErrWrongState。
7) 票据处于终态（completed、cancelled、expired、superseded、burned）时一律返回 ErrWrongState；仍可用的票据在 now 不早于到期时刻时返回 ErrTicketExpired 并转 expired。
8) Complete 只接受 verified 票据，issued 直接完成返回 ErrWrongState；newSecret 为空返回 ErrBadSecret。
9) Complete 在一次提交内写入新凭据、把凭据版本加一、清退该账号全部活跃会话、把同账号其他未完成票据置为 cancelled，Result 带回版本、清退会话数与作废票据数。
10) 同一票据的并发 Complete 只有一个成功，其余返回 ErrAlreadyCompleted，凭据版本只递增一次。
11) 账号在仪式中途被锁定时，Complete 必须拒绝，并且除票据自身外不得改动凭据、会话或其他票据的任何状态。
12) Cancel 把未完成票据置为 cancelled，已完成票据返回 ErrAlreadyCompleted；Sweep(now) 把过期的未完成票据置为 expired 并返回条数。

硬约束：并发与原子性方面，完成动作里的写凭据、作废票据、清退会话必须一次提交，失败方不得覆盖已写入的凭据；容量方面，每账号未完成票据数与验证尝试次数都有上限，在并发请求下也必须守住；快照与重启方面，崩溃恢复后不得出现凭据已经换掉而旧票据仍然可用，恢复损坏载荷返回 ErrBadSnapshot 且不改变现有状态。

验收要求：go test ./... 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发完成与重启恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-safety-a-13`
- 实现文件：`password_reset_ceremony.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`ResetTicket`

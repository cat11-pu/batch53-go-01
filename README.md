# gsb/batch53-go-safety-c-12

- 模块路径：`gsb/batch53-go-safety-c-12`
- 包名：`task`
- 文件：`syn_cookie_verifier.go`
- 测试：`tests/test_syn_cookie_verifier_test.go`（15 条）

## 题面

黑五当天边缘节点遭到 SYN 洪水，半开连接表几分钟内被塞满，正常用户的重传握手全部被丢弃，清洗设备上却看不到任何 cookie 校验记录；再往下查发现时间槽密钥从未轮换，旧 cookie 永远有效，重复握手还会把同一个源地址反复计入半开表，表满之后连清洗设备自己的探测也被拒之门外。现在把无状态握手校验落到 gsb/batch53-go-safety-c-12 的 syn_cookie_verifier.go，包名 task，核心类型叫 SynCookie，负责 cookie 生成、校验、时间槽轮换与半开表维护。

对外接口按以下签名落地：

```go
func NewVerifier(cfg CookieConfig) *Verifier
func (v *Verifier) Limits() CookieConfig
func (v *Verifier) Issue(src, dst netip.AddrPort, seq uint32, now time.Time) uint32
func (v *Verifier) Verify(src, dst netip.AddrPort, seq, ack uint32, now time.Time) (bool, error)
func (v *Verifier) Rotate(now time.Time) error
func (v *Verifier) Track(src netip.AddrPort, now time.Time) error
func (v *Verifier) Reap(now time.Time) int
func (v *Verifier) HalfOpen(src netip.AddrPort) bool
func (v *Verifier) Pending() int
func (v *Verifier) Snapshot() (CookieState, error)
func (v *Verifier) Restore(s CookieState) error
```

行为要求：

1. NewVerifier 保存密钥、槽宽与容量；Limits 返回构造时的配置。
2. Issue 由密钥、源地址、目的地址、序列号与当前时间槽派生出 32 位 cookie，同一时间槽内相同五元组必须得到相同结果，不同时间槽必须得到不同结果。
3. cookie 携带时间槽信息，校验只接受当前槽与前一槽；更早的槽返回 ErrSlotExpired。
4. Verify 在五元组或序列号不匹配时返回 false 与 ErrCookieMismatch，匹配时返回 true 与 nil，且校验本身不得改动半开表。
5. Rotate 在跨过整数个槽宽时推进密钥环并把轮换次数记到快照；同一槽内重复调用不产生轮换。
6. 时间槽刚切换的瞬间，切换前签发、切换后才到达的 cookie 仍必须通过校验，不能出现两头都不认的空档。
7. Track 把源地址登记进半开表，同一源地址重复登记必须幂等，只保留一条并刷新过期时间。
8. 半开表条目过期时间为登记时刻加 HalfOpenTTL；Reap 删除过期条目并返回条数，未过期条目不受影响。
9. 半开表满了之后新的 SYN 被丢弃并返回 ErrHalfOpenFull，已通过校验的连接保持不动。
10. Reap 先清理过期条目再判定容量，清理腾出的位置可以被下一次 Track 直接使用。
11. HalfOpen 只报告源地址是否在表中，Pending 返回当前条目数，两者都不触发清理。
12. Snapshot 返回轮换次数与半开表条目，Restore 对负轮换次数或非法地址返回 ErrSnapshotCorrupt，成功时整体替换当前状态。

硬约束：半开表与轮换计数必须由同一把互斥量保护，并发 Track 与 Reap 不得让同一源地址被计两次或被误删；轮换只前进不回退，跨多个槽时按跨越个数累加，轮换过程不得让已签发的 cookie 立刻失效；快照恢复后的轮换次数与条目必须与快照一致，恢复不得触发批量清理；cookie 生成不得依赖全局随机源。

验收方式：go test ./... 的 15 条必须全过；不得修改测试、跳过或用固定输入写死结果；并发与恢复场景自行压测；只做本地实现，不引第三方依赖。

## 运行方式

在任务包根目录执行：

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

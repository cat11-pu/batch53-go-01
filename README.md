# gsb/batch53-go-safety-d-r1

凌晨两点，某云文件网关的多租户存储池遭到批量刷写：攻击者用同一批低权限账号在几分钟内申请了数千笔几乎为空的写入预占，又给同一个大文件制造上百个硬链接、塞进几个逻辑大小达到数 TB 的稀疏文件，把项目容量与 inode 计数迅速推到上限，其他租户的正常写入全部被判超额。值班人员还发现两处对不上的账：扫描报表把同一个 inode 的多个链接重复累加；一笔预占之后实际只写了三分之一，剩余额度却一直没有回来。安全组要求把预占、提交与扫描三段账目做成可恢复的防护组件，任何超额尝试都要被拦截并留下审计记录。

落点是模块 gsb/batch53-go-safety-d-r1 的 quota_escape_watch.go，包名 task，核心类型 QuotaEscapeWatch，配套公开类型有 QuotaPolicy、Reservation、ReservationState、FileRef、Usage 与 QuotaStats。关键签名如下：

func NewQuotaEscapeWatch(cfg QuotaPolicy) *QuotaEscapeWatch

func (w *QuotaEscapeWatch) Reserve(project, path string, bytes int64, inodes int) (Reservation, error)

func (w *QuotaEscapeWatch) Commit(res Reservation, actualBytes int64, actualInodes int) error

func (w *QuotaEscapeWatch) Release(res Reservation) error

func (w *QuotaEscapeWatch) Observe(project string, ref FileRef) (Usage, error)

func (w *QuotaEscapeWatch) Scan(path string) (Usage, error)

func (w *QuotaEscapeWatch) SetLimit(project string, bytes int64, inodes int) error

func (w *QuotaEscapeWatch) Usage(project string) (Usage, error)

func (w *QuotaEscapeWatch) Snapshot() ([]byte, error)

func (w *QuotaEscapeWatch) Restore(data []byte) error

func (w *QuotaEscapeWatch) Stats() QuotaStats

行为与边界：

① 每个项目同时受字节与 inode 两条额度约束，未显式设置时取 QuotaPolicy 的默认值；任一维度不足都必须在预占阶段拒绝，不能先记账再回滚。

② Reserve 收到空项目名、空路径、负字节或负 inode 一律返回 ErrInvalidInput，非法请求不得改变任何账目。

③ 字节超额返回 ErrQuotaExceeded，inode 超额返回 ErrInodeExhausted，两维同时超额时按字节优先返回；拒绝计数必须与实际拒绝次数一致。

④ 待定预占数量受 MaxPending 限制，超过返回 ErrTooManyPending；每条成功预占的 ID 必须非空且互不相同。

⑤ Commit 只接受本实例登记且仍处于待定状态的预占，陌生预占返回 ErrUnknownReservation，已关闭的预占返回 ErrReservationClosed，失败时不得改动已用量。

⑥ 实际用量高于预占量时必须按差额重新核对剩余额度，额度不足则整笔拒绝并保持预占原样，不能先写入一半再回滚。

⑦ 预占后实际用量小于预占量时只退还差额，不能整笔释放，已提交的部分也不得被后续预占重复占用。

⑧ Release 只对待定预占生效并全额归还；同一预占重复调用返回 nil 且释放计数只加一次；对已提交的预占调用返回 ErrReservationClosed。

⑨ Observe 按 FileRef 的 Blocks 乘 512 记字节，稀疏文件按实际分配块计算而不是逻辑大小；同一个 inode 的多个硬链接只计一次，删除其中任一链接都不能释放额度。

⑩ Scan 只返回已登记路径的用量，未登记路径返回 ErrUnknownPath；未出现过的项目返回零用量与 nil；扫描不得改动额度账。

⑪ 并发预占必须在同一临界区内完成检查与记账，多个并发请求的成功数不得超过剩余额度，拒绝计数与用量统计要和实际结果对得上。

⑫ Snapshot 与 Restore 保存项目额度、已用与预占、观测目录和全部计数，恢复后的实例必须沿用剩余额度继续拦截，且恢复动作可重复执行。

硬约束：额度检查与记账必须原子完成，并发下不得超发；快照恢复必须幂等，恢复后的字节、inode、待定预占与统计要和快照逐项一致；待定预占与观测目录都有容量上限，超限按既定错误码拒绝而不是无限增长。

验收：go test ./... 的十五条用例必须全过，不得改动用例、跳调用例或按固定输入写死；并发与恢复场景自行验证；只做本地实现，只依赖标准库。

## 运行方式

模块路径 `gsb/batch53-go-safety-d-r1`，包名 `task`，实现文件 `quota_escape_watch.go`，用例位于 `tests/`。

```bash
go test ./... -count=1
```

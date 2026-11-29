# gsb/batch53-go-safety-d-r4

上周五，某共享宿主机的内存告警连续触发了四次：攻击者在自己的租户里反复调用内存锁定接口，把同一段地址拆成大量互相重叠的区间重复申请，账面每次都只占很小一块，实际却把宿主可锁内存吃到见底，同一节点上另外三个租户的进程陆续被内核杀掉。事后排查还发现，攻击者的守护进程崩溃退出后，它持有的锁定区间一直挂在账上，既没有回收也没有释放，正常租户反而因为额度被占满无法启动。安全组要求把租户锁定预算做成按区间并集计费、可按 owner 整批回收的防护组件，超额申请必须被拒绝并记录攻击来源。

落点是模块 gsb/batch53-go-safety-d-r4 的 mlock_tenant_dos_guard.go，包名 task，核心类型 MlockTenantGuard，配套公开类型有 LockPolicy、LockGrant 与 LockStats。关键签名如下：

func NewMlockTenantGuard(cfg LockPolicy) *MlockTenantGuard

func (g *MlockTenantGuard) Reserve(tenant, owner string, start, end uintptr) (LockGrant, error)

func (g *MlockTenantGuard) Release(grant LockGrant) error

func (g *MlockTenantGuard) Merge(tenant string) (int, error)

func (g *MlockTenantGuard) SetQuota(tenant string, bytes int) error

func (g *MlockTenantGuard) OnOwnerExit(owner string) []LockGrant

func (g *MlockTenantGuard) Usage(tenant string) (int, error)

func (g *MlockTenantGuard) Grants(tenant string) []LockGrant

func (g *MlockTenantGuard) Snapshot() ([]byte, error)

func (g *MlockTenantGuard) Restore(data []byte) error

func (g *MlockTenantGuard) Stats() LockStats

行为与边界：

① Reserve 的租户或 owner 为空返回 ErrInvalidInput；start 大于等于 end 返回 ErrInvalidRange；锁定区间一律按半开区间 [start,end) 解释。

② 每租户额度默认取 LockPolicy 的 DefaultQuota，SetQuota 可以调整；调整值低于当前并集用量返回 ErrQuotaBelowUsage，且旧额度必须继续有效。

③ 用量按租户所有区间的并集计算，重叠部分只计一次；新申请加入后并集超过额度返回 ErrQuotaExceeded 并累加拒绝计数，被拒绝的申请不得进入账本。

④ 每租户的原始申请条数受 MaxRanges 限制，超过返回 ErrRangeLimit；条数统计按申请计，不按合并后的区间计。

⑤ Merge 按起点排序后只合并真正重叠的区间，边界相接但不相交的两个区间必须保持为两条，返回合并后剩余的区间条数，且不改变原始申请条数与 grant ID。

⑥ Release 按 grant ID 精确移除，未知或已经释放的 grant 返回 ErrUnknownGrant；释放后用量按剩余区间的并集重新计算。

⑦ 同一 owner 重复申请完全相同的区间按幂等处理，返回原来的 grant，不重复计费、不新增记录、也不改变统计。

⑧ OnOwnerExit 回收该 owner 在所有租户下的 grant，返回列表按租户名升序、同租户按 start 升序排列；其他 owner 的区间不受影响，回收计数按实际移除条数累加。

⑨ Usage 返回并集字节数，Grants 返回按 start 升序的申请副本；两个查询都不得改动账本，未出现过的租户返回零与 nil。

⑩ 并发申请必须在同一临界区内完成并集计算与记账，多个并发互不重叠的申请成功数不得超过额度，拒绝计数、区间数、owner 数与总字节数要和实际账本一致。

⑪ Snapshot 与 Restore 保存租户额度、grant 列表与全部计数，恢复后的并集用量、剩余额度与回收行为必须和快照一致，恢复动作可重复执行。

硬约束：额度检查与并集记账必须原子完成，并发下不得超发；owner 退出与单条释放都要幂等，同一 grant 只能被回收一次；租户条数、区间数与字节额度三处上限必须同时生效，任何拒绝都要落进统计。

验收：go test ./... 的十五条用例必须全过，不得改动用例、跳调用例或按固定输入写死；并发与恢复场景自行验证；只做本地实现，只依赖标准库。

## 运行方式

模块路径 `gsb/batch53-go-safety-d-r4`，包名 `task`，实现文件 `mlock_tenant_dos_guard.go`，用例位于 `tests/`。

```bash
go test ./... -count=1
```

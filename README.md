# batch53-go-safety-d-29 / userns_id_map_allocator

模块路径 `gsb/batch53-go-safety-d-29`，包名 `task`，实现文件 `userns_id_map_allocator.go`，对外类型 `IdMap`。

<!-- PROMPT-START -->
多租户主机升级后，容器起不来的工单一下子堆了几十张，报错都是写 uid_map 失败之类的参数错误。逐个复现发现几种情况：同一个租户连续申请两次，拿到的宿主区间有重叠，第二个容器里的文件属主变成了别人；有租户的映射把宿主 0 到 999 的保留区间占了，机器上的系统账号直接不可用；还有一台机器上的预留超时没回收，容量被吃光，新租户一个映射都申请不到。请补齐 subuid、subgid 区间分配与校验逻辑，模块路径 gsb/batch53-go-safety-d-29，实现文件 userns_id_map_allocator.go，包名 task，对外类型 IdMap。

对外签名保持：NewAllocator(cfg Config) *Allocator、Reserve(owner string, length uint64) (IdMap, error)、Map(owner string, m IdMap) error、Release(m IdMap) error、Check(m IdMap) error、Overlaps(m IdMap) ([]IdMap, error)、Used(owner string) uint64、Explain(m IdMap) string、Maps(owner string) []IdMap、Expire(now time.Time) []IdMap、Limit(owner string) uint64。

要处理的具体故障与边界：

（一）Reserve 在 MinID 到 MaxID 之间找最低可用起点，起点必须满足与 MinID 的差值是 4096 的整数倍；找不到可用空隙返回 ErrNoSpace。预留返回的映射容器起点从零开始，长度等于请求长度。

（二）长度小于二一律拒绝并返回 ErrInvalidLength；长度为一的映射无法表达子区间，也最容易与保留区间擦边。

（三）起点小于 MinID，或起点加长度减一超过 MaxID，返回 ErrBadRange。

（四）与宿主保留区间相交返回 ErrReservedRange；保留区间按半开区间判定，起点落在区间内或终点落在区间内都算冲突。

（五）映射长度恰好跨到保留区间边界时按半开区间判定：以保留区间起点结束的映射合法，只有真正覆盖到保留区间内部第一个编号才算冲突。

（六）Reserve 要避开已提交映射与未过期预留；同一 owner 的已提交长度与未过期预留长度之和加上本次请求超过 PerOwnerMax 时返回 ErrOwnerLimit，超限不改变任何已有分配。

（七）Map 先做长度与区间校验，再匹配预留：没有对应预留返回 ErrNoReservation，预留已过期返回 ErrReservationExpired，与其它 owner 的已提交映射重叠返回 ErrOverlap，三种情况都不写入任何状态。

（八）Overlaps 返回与给定映射相交的已提交映射，按宿主起点升序；Check 对同样输入返回 ErrOverlap，检查本身不分配也不占用。

（九）Used 只累计已提交映射的长度；Maps 按宿主起点升序返回；Explain 按容器起点、宿主起点、长度三段输出，段间用冒号分隔；Limit 返回该 owner 的长度上限。

（十）Release 撤销已提交映射并释放对应长度，未知映射返回 ErrNotFound；Expire 回收超过 ReserveTTL 的预留并按宿主起点升序返回，回收后的预留再次提交按无预留处理。

（十一）owner 已有映射与新请求区间相邻时不合并成一条，Used 按各区间实长累加，相邻预留与相邻已提交映射不得把长度重复计入，Explain 也只表达单段映射。

硬约束有三类。其一是并发与原子性：分配与回收共用同一段锁，预留登记、提交与释放不得交错，任何路径都不能超发同一区间。其二是幂等与顺序：重复提交同一映射返回成功但不重复占用长度，重叠一律显式报错而不静默挪位。其三是容量与上限：单 owner 总量与预留有效期都是硬边界，超限与过期都拒绝而不是排队。

验收：go test ./... 的 15 条用例必须全过，不得修改测试、跳过用例或按固定输入写死结果；并发分配与过期回收自行验证；只做本地实现。
<!-- PROMPT-END -->

## 运行方式

```bash
go build ./...
go vet ./...
go test ./... -count=1
```

测试位于 `tests/test_userns_id_map_allocator_test.go`，通过模块路径导入被测包；只使用标准库。

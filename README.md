# 组播成员登记与转发恢复故障

## 题面

园区接入交换机升级组播监听后，视频分发出现大面积花屏：运维在核心口抓包发现，某个组在最后一个成员离开后仍在转发流量；同一主机从两个端口分别加入同一个组时，成员数被重复计算，组容量提前打满；另外几台设备把第二版离开报文当成第三版源过滤处理，抑制窗口内的重新加入没有及时恢复转发，直播流卡了十几秒。

问题落在 `gsb/batch53-go-safety-c-17` 的 `multicast_membership_registry.go`，包名 `task`，成员类型 `GroupMember`，注册表 `Registry`，配置 `GroupLimits`（MaxGroupsPerPort、MaxHostsPerGroup、MembershipTimeout、SuppressWindow、Robustness），端口 `PortID`，主机 `HostID`，组状态 `GroupInfo` 与 `GroupState`。请按下列约定修正行为：

func NewRegistry(cfg GroupLimits) *Registry
func (r *Registry) Join(port PortID, group netip.Addr, host HostID, now time.Time) error
func (r *Registry) Leave(port PortID, group netip.Addr, host HostID) bool
func (r *Registry) Query(port PortID, group netip.Addr, now time.Time) []netip.Addr
func (r *Registry) Expire(now time.Time) int
func (r *Registry) SetVersion(port PortID, v int) error
func (r *Registry) Snapshot() ([]GroupState, error)
func (r *Registry) Restore(states []GroupState) error
func (r *Registry) Members(port PortID, group netip.Addr) []GroupMember
func (r *Registry) GroupCount(port PortID) int
func (r *Registry) Forwarding(port PortID, group netip.Addr) bool
func (r *Registry) Version(port PortID) (int, error)

行为清单：

1. Join 校验组地址必须是组播地址、主机标识非空、端口非零，否则分别返回 ErrInvalidGroup、ErrInvalidHost、ErrInvalidPort。
2. 同一主机重复 Join 同一组必须幂等，不重复计数，JoinedAt 保留首次加入时刻，LastSeen 刷新为本次时间。
3. 每端口组数达到 MaxGroupsPerPort 后新增组返回 ErrGroupLimit，每组主机数达到 MaxHostsPerGroup 后新增成员返回 ErrHostLimit，两个上限都不得靠事后裁剪绕过。
4. Leave 只移除目标成员；最后一个成员离开时立即停止转发，但组记录与抑制窗口必须保留一段时间，供审计与快速恢复使用。
5. 同一主机经由不同端口加入同一组时，成员关系按端口维度独立计算，不得把另一个端口的成员算进本端口。
6. 通用查询返回该端口全部活跃组并按组地址升序排列，组特定查询只返回该组本身；查询结果按成员快照生成，遍历期间不被并发修改打乱。
7. Expire 按 MembershipTimeout 清理超期成员并返回清理条数，刷新过 LastSeen 的成员不得被清掉；组因成员清空而停止转发。
8. 抑制窗口内再次 Join 的转发恢复时机必须确定：组记录仍在保留期内时重新加入应立即恢复转发，且不得产生重复成员。
9. 第二版离开与第三版源过滤的兼容处理必须给出明确口径：版本只影响离开语义，不得让一种版本的成员操作清空另一种版本登记的成员。
10. SetVersion 只接受 1、2、3，返回 ErrInvalidVersion 时不得改动已存版本；Version 对未登记端口返回 0 与 ErrPortUnknown。
11. Snapshot 按端口、组地址、主机名三级升序输出，包含抑制中的组；Restore 校验重复端口与重复成员，不自洽返回 ErrStateInvalid。
12. GroupCount 只统计有成员的活跃组，Members 返回按主机名排序的副本，Forwarding 仅在组内有成员且不在抑制状态时为真。

硬约束：成员登记必须幂等，重复加入与重复离开都不得改变计数；每端口组数与每组主机数是两条硬上限，超限一律拒绝而不是静默挤掉旧成员；快照恢复后抑制窗口的剩余时间必须按 SuppressedTill 延续，重启不得把抑制中的组立刻转为转发。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与恢复场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-c-17
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-c-17`，包名 `task`，实现文件 `multicast_membership_registry.go`，测试位于 `tests/test_multicast_membership_registry_test.go`。

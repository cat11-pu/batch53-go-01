# batch53-go-safety-a-09 / tenant_namespace_isolator

模块路径 `gsb/batch53-go-safety-a-09`，包名 `task`，实现文件 `tenant_namespace_isolator.go`，主体键类型 `SubjectKey`，注册表类型 `TenantNamespace`。

<!-- PROMPT-START -->
共享门户改成多租户后的第一个月，客服收到三张互相矛盾的工单。一家外部合作方的员工在租户甲下能查到自己的档案，换个入口登进租户乙，列表里却躺着甲部门的一整批审批记录；安全审计顺着日志追下去，发现有人拿着别家租户的主体标识直接调属性接口，返回的居然是有数据的；更麻烦的是一个合同到期被停用的租户，第二天商务临时把它恢复，恢复后旧授权全部照常可用，连几个月前就已经过期的跨租户授权又活了过来。请把多租户主体键的隔离与解析补齐，模块路径 gsb/batch53-go-safety-a-09，实现文件 tenant_namespace_isolator.go，包名 task，主体键类型 SubjectKey，注册表类型 TenantNamespace。

对外签名保持：NewTenantNamespace(cfg NamespaceConfig) *TenantNamespace、Register(tenantID, canonical string, attrs Attrs) (SubjectKey, error)、Resolve(tenantID, canonical string) (SubjectKey, bool)、ResolveAttrs(tenantID, canonical string) (Attrs, bool)、GrantCrossTenant(from, to TenantID, subject SubjectKey) (GrantRef, error)、ResolveWithGrant(grant GrantRef, subject SubjectKey) (SubjectKey, error)、RevokeGrant(grant GrantRef) error、SealTenant(tenantID string) error、UnsealTenant(tenantID string, grace time.Duration) error、TenantState(tenantID string) (string, error)、Count(tenantID string) int、Snapshot() ([]byte, error)、Restore(data []byte) error、Close() error、SubjectKey.String() string。

要处理的具体故障与边界：

（1）主体键是租户号加折叠后标识的复合唯一键：Register 返回带租户号与折叠后标识的 SubjectKey，Count 按租户统计主体数，Resolve 与 ResolveAttrs 只在本租户命名空间内匹配。

（2）tenantID 或 canonical 去掉首尾空白后为空返回 ErrInvalidKey；canonical 折叠统一为去掉首尾空白并转小写，折叠规则在所有租户下一致。

（3）同一复合键重复注册返回 ErrDuplicateSubject，原属性不被覆盖；每租户主体数达到 MaxSubjectsPerTenant 后新注册返回 ErrTenantFull，不驱逐已有主体。

（4）同一 canonical 在两个租户下必须解析成两个不同主体，属性互不可见，不能因为标识相同就命中另一租户的记录。

（5）租户封存后拒绝新建主体并返回 ErrTenantSealed，已存在主体仍可正常解析；封存状态以墓碑持久化，快照恢复后依然生效。

（6）SealTenant 对已封存租户重复调用返回 nil；UnsealTenant 对未封存租户返回 ErrNotSealed，grace 非正返回 ErrBadGrace。

（7）跨租户解析必须携带显式授权：GrantCrossTenant 要求主体属于来源租户，否则返回 ErrGrantScope；来源与目标不能是同一租户；任一端已封存返回 ErrTenantSealed；每对租户授权数超过 MaxGrantsPerPair 返回 ErrGrantLimit。

（8）ResolveWithGrant 依次校验授权存在、未吊销、未过期、主体一致，分别返回 ErrUnknownGrant、ErrGrantRevoked、ErrGrantExpired、ErrGrantScope，通过后返回该主体；来源租户封存后未兑换的授权一律失效。

（9）RevokeGrant 幂等：重复吊销返回 nil，从未签发的授权返回 ErrUnknownGrant。

（10）租户封存期间已经在途的注册必须失败，不能因为先读到了未封存的快照就把主体写进去。

（11）Unseal 的宽限期内恢复租户时，不得自动复活已经过期的 GrantRef，过期的授权只能重新签发。

（12）canonical 的大小写折叠缓存不得跨租户共享条目，同一标识在两个租户下的折叠结果必须各自独立结算。

硬约束有两类。其一是并发与原子性：同一复合键的并发注册只能有一个成功，其余一律 ErrDuplicateSubject，封存判定与键写入必须在同一把锁的保护下完成，不能出现封存已生效却又写进主体的窗口。其二是容量与恢复：每租户主体数与每对租户授权数都有硬上限，超限拒绝而不是驱逐有效记录；快照要带出主体表、租户墓碑与授权表，恢复后隔离关系与吊销状态与原来一致，任意字节被改写或截断的快照返回 ErrSnapshotCorrupt 且不得改动当前状态。

验收：go test ./... 的 15 条用例必须全过，不得修改测试、跳过用例或按固定输入写死结果；并发与重启恢复自行验证；只做本地实现。
<!-- PROMPT-END -->

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```

测试位于 `tests/test_tenant_namespace_isolator_test.go`，通过模块路径导入被测包；只使用标准库。

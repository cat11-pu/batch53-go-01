# 证书指纹钉扎集合的灰度切换故障

## 题面

移动端网关在做证书指纹钉扎切换时出了事故：运维把新证书的 SPKI 指纹加为备份钉后，灰度环境全部被拒，客户端只看到「无强制钉命中」；随后有人把备份钉提升为强制钉，已灰度的域名恢复握手，另一批域名却继续失败。更严重的是，旧钉到期被清理后，网关没有报错，而是跳过校验继续放行，被安全审计判为高危；另外有域名因为末尾带点号、大小写不一致，钉扎集合被当成两套，重复登记把每主机钉位撑满。

问题落在 `gsb/batch53-go-safety-c-14` 的 `spki_pin_registry.go`，包名 `task`，类型 `PinSet` 表示单个主机的钉扎集合，管理器 `Registry`，配置 `PinLimits`（MaxPinsPerHost、MaxHosts、RotationGrace），指纹结构 `Pin`（Hash [32]byte、Backup、ExpiresAt），匹配结果 `MatchResult`。请按下列约定修正行为：

func NewRegistry(cfg PinLimits) *Registry
func (r *Registry) Add(host string, pin Pin) error
func (r *Registry) Remove(host string, pin Pin) error
func (r *Registry) Match(host string, chain []*x509.Certificate) (MatchResult, error)
func (r *Registry) Promote(host string, pin Pin) error
func (r *Registry) Expire(now time.Time) int
func (r *Registry) Snapshot() ([]PinSet, error)
func (r *Registry) Restore(sets []PinSet) error
func (r *Registry) HostCount() int
func (r *Registry) PinCount(host string) (int, error)
func (r *Registry) HasPin(host string, pin Pin) (bool, error)
func (r *Registry) NormalizeHost(host string) string

行为清单：

1. Add 以主机名与指纹哈希为唯一键，同主机重复加入同一指纹返回 ErrPinDuplicate，全零哈希返回 ErrInvalidPin。
2. 每主机钉数达到 MaxPinsPerHost 后新增返回 ErrPinLimit，全局主机数达到 MaxHosts 后新增返回 ErrHostLimit，两个上限都必须先判定再落库。
3. Match 逐张计算链上证书的 SPKI 摘要，只认集合内指纹；叶证书命中时 ChainDepth 为 0，未命中任何强制钉返回 ErrPinMismatch。
4. 仅备份钉命中不得单独放行，必须返回 ErrBackupOnly 且 Matched 为 false；Promote 把备份钉转为强制钉后，同一链才能通过。
5. 链上中间证书命中而叶证书未命中的判定需给出明确结论，不得默认放行也不得直接判主机不可用。
6. 主机名大小写与末尾点号的归一化必须在写入、查询、匹配三条路径上一致，NormalizeHost 返回规范形式。
7. 未知主机返回 ErrHostUnknown；主机钉集合被清空（主动移除或全部到期）后 Match 返回 ErrHostDisabled，绝不能回退为不校验。
8. Expire 删除到期钉并返回删除条数，主机条目本身保留，便于审计发现“有主机但无可用钉”。
9. 旧钉退役瞬间进行中的匹配结果必须确定：要么完整按旧集合判定完成，要么以 ErrHostDisabled 结束，不得出现半集合。
10. Snapshot 按主机名升序输出，每条含完整指纹、备份标记与到期时间；Restore 校验重复主机与非零哈希，不自洽返回 ErrStateInvalid。
11. HostCount 统计已登记主机数（含无可用钉的主机），PinCount 与 HasPin 对未知主机返回 ErrHostUnknown。
12. 并发 Add、Remove、Promote、Match 不得互相破坏内部状态，同一主机的高频匹配在登记变更期间不得读到半更新的钉集合。

硬约束：钉集合变更是原子的，Match 读到的是某一次完整变更前后的集合；每主机钉数与全局主机数双重容量上限必须严格生效；快照恢复后到期时间与备份标记原样延续，重启不得把已到期钉复活。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与恢复场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-c-14
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-c-14`，包名 `task`，实现文件 `spki_pin_registry.go`，测试位于 `tests/test_spki_pin_registry_test.go`。

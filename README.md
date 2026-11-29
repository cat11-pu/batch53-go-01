# SUID/SGID 位台账的提权前校验

## 题面

跳板机在两周里出了三次说不清的提权记录：软件包原地升级了某个二进制，SUID 位原样保留、inode 也没变，台账却一路放行，事后比对摘要才发现早就不是同一个文件；另一次是有人给同一个 inode 建了硬链接，换一个路径调用，台账里根本没有这条路径，却被当成陌生文件放了过去；撤销操作在控制台上点了两遍，第二次直接报错退出，值班同学以为没撤成，又手工删了一遍条目，第二天对账两边数量对不上。安全审计要求给出可复算的结论：哪个 epoch、哪条路径、哪个摘要才允许提权，撤销之后多久生效，重启后这些状态还在不在。

问题落在 `gsb/batch53-go-safety-d-04` 的 `suid_allowlist_registry.go`，包名 `task`，台账类型 `Registry`，配置 `Config` 只有 MaxEntries。条目 `SuidEntry` 有 Path、Dev、Ino、Digest、Mode、Epoch、GrantedAt、ExpiresAt、Once、Uses、Revoked、RevokedAt、Expired；判定 `Decision` 有 Allowed、Reason、Epoch、Entry；位翻转 `Flip` 有 Path、Kind、Prev、Cur。结论原因常量是 `ReasonOK`、`ReasonUnknown`、`ReasonRevoked`、`ReasonExpired`、`ReasonEpoch`、`ReasonIdentity`、`ReasonDigest`、`ReasonUsed`；翻转类别常量是 `FlipAppeared`、`FlipVanished`、`FlipModeFlipped`、`FlipIdentityChange`。

公开入口保持不变：

```go
func NewRegistry(cfg Config) *Registry
func (r *Registry) Register(e SuidEntry) (uint64, error)
func (r *Registry) Revoke(path string, at time.Time) error
func (r *Registry) Check(path string, dev, ino uint64, digest string) (Decision, error)
func (r *Registry) ScanDelta(found []SuidEntry) []Flip
func (r *Registry) SetEpoch(epoch uint64) error
func (r *Registry) Expire(now time.Time) []SuidEntry
func (r *Registry) Snapshot() ([]SuidEntry, uint64)
func (r *Registry) Restore(entries []SuidEntry, epoch uint64) error
func (r *Registry) Version() uint64
func (r *Registry) Epoch() uint64
func (r *Registry) Lookup(path string) (SuidEntry, bool)
func (r *Registry) Entries() []SuidEntry
```

需要落地的行为与边界：

① `Register` 要求路径绝对（否则 `ErrBadPath`）、Dev 与 Ino 都非零（否则 `ErrBadIdentity`）、摘要非空（否则 `ErrBadDigest`）、ExpiresAt 非零时晚于 GrantedAt（否则 `ErrBadEntry`）；同一路径重复登记报 `ErrEntryExists`，条目数达到 MaxEntries 报 `ErrCapacity`。

② 登记时把当前 epoch 写进条目、Uses 归零，返回从 1 开始递增的写版本号；`Version` 反映最近一次成功写入的版本，无实际变化的调用不得推高版本。

③ `Check` 的拒绝顺序固定为：路径不在册记 `ReasonUnknown`，已撤销记 `ReasonRevoked`，已到期记 `ReasonExpired`，条目 epoch 与当前 epoch 不一致记 `ReasonEpoch`，设备或 inode 不一致记 `ReasonIdentity`，摘要不一致记 `ReasonDigest`，一次性条目已用完记 `ReasonUsed`；拒绝一律返回零值 error，放行返回 `Allowed` 为真、`ReasonOK`，并把 Uses 加一。

④ 登记后文件被包管理器原地替换、mode 位不变、inode 也没变，只有摘要变了，`Check` 必须按摘要不一致拒绝，不得因为身份相同就放行。

⑤ 同一个 inode 通过硬链接挂在另一条未登记的路径上时，`Check` 只按调用方给出的路径归属判定，不在册即拒绝，不得因为 inode 在别处登记过就放行。

⑥ `Revoke` 对未知路径报 `ErrEntryUnknown`，重复撤销报 `ErrEntryRevoked`，成功后写入 RevokedAt 并推高版本；撤销一旦返回，后续任何 `Check` 都必须立即看到拒绝，不允许读缓存。

⑦ epoch 从 1 起，`SetEpoch` 小于当前值报 `ErrEpochRegress`，等于当前值按无操作返回，大于当前值才切换并推高版本；切换后旧 epoch 下登记的条目一律按 `ReasonEpoch` 拒绝。

⑧ `Expire` 只处理未撤销、未过期且 ExpiresAt 已到（不晚于 now）的条目，按 Path 升序返回本次标记的条目；第二次以同一时刻调用返回空，已过期条目 `Check` 记 `ReasonExpired`。

⑨ `ScanDelta` 按 Path 对齐台账与本次扫描：台账有、扫描无记 `FlipVanished`，扫描有、台账无记 `FlipAppeared`，身份变化记 `FlipIdentityChange`，仅 mode 位变化记 `FlipModeFlipped`；输出按 Path 升序，任一翻转存在时推高版本。

⑩ `Snapshot` 返回按 Path 升序的条目副本与当前 epoch，调用方修改返回值不得影响台账；`Restore` 校验 epoch 不小于 1、路径与身份合法，不自洽时报 `ErrStateInvalid`，恢复后 `Version` 至少为 1，条目状态（撤销、过期、用量）原样延续。

⑪ 并发：多个提权请求与撤销、登记同时发生，`Check` 对同一条目必须给出线性一致的结论，条目字段不得出现半更新状态，撤销返回之后的读方不得再看到放行。

硬约束：条目表是有上限的资源约束，达到 MaxEntries 必须显式失败而不是覆盖旧条目；撤销与登记共用同一个写版本，任何写入都要先落库再回读核验，重启或快照恢复后 epoch、撤销标记与用量不得回退。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与恢复场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-d-04
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-d-04`，包名 `task`，实现文件 `suid_allowlist_registry.go`，测试位于 `tests/test_suid_allowlist_registry_test.go`。

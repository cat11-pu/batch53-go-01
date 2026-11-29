# 会话票据密钥代际轮换的故障处理

## 题面

线上 TLS 网关在凌晨完成一次票据密钥轮换后，第二天早高峰出现三类矛盾现象：弱网重连的客户端被判「代际已过期」而直接断开；开启早数据的客户端在轮换窗口内被拒后又无法回退到完整握手；值班同学手动下线一代旧密钥后，仍在复用的长连接瞬间全部解密失败。监控还显示同一张票据在窗口期内被两代密钥各自解出一次，解密次数账面翻倍，容量评估因此失真；审计侧则无法判断这类重叠解密应记在哪一代名下。

问题落在 `gsb/batch53-go-safety-c-13` 的 `ticket_key_rotation_ledger.go`，包名 `task`，单代密钥结构 `TicketKeyRing`，管理器 `Ring`，配置 `RingConfig` 含 KeyTTL、MaxDecrypts、EarlyDataSkew、OverlapGenerations。票据结构 `SealedTicket` 携带代际、载荷、签发时刻与早数据标记。请按下列约定修正行为：

func NewRing(cfg RingConfig) *Ring
func (r *Ring) ActiveKeyID() KeyID
func (r *Ring) Generations() []TicketKeyRing
func (r *Ring) Encrypt(plain []byte, now time.Time) (SealedTicket, error)
func (r *Ring) Decrypt(t SealedTicket, now time.Time) ([]byte, error)
func (r *Ring) Rotate(now time.Time) (KeyID, error)
func (r *Ring) Retire(id KeyID) bool
func (r *Ring) AllowEarlyData(t SealedTicket, now time.Time) bool
func (r *Ring) Snapshot() (RingState, error)
func (r *Ring) Restore(s RingState) error
func (r *Ring) DecryptCount(id KeyID) int
func (r *Ring) IsRetired(id KeyID) bool

行为清单：

1. 新环只有一代密钥，ActiveKeyID 非空，Generations 从头到尾按代际生成顺序排列，最新一代即激活代。
2. Encrypt 只使用激活代封装，票据的 IssuedAt 取传入的 now，载荷为空或 nil 时必须返回 ErrEmptyPlaintext。
3. Decrypt 对未知代际返回 ErrKeyUnknown，对已退役代际返回 ErrKeyRetired，代际绝对过期后返回 ErrTicketTooOld，其余情况返回原始明文。
4. Rotate 追加新代并切换激活代，返回值即新代 ID，且不得与既有 ID 重复；旧代保留为解密代。
5. Retire 只能下线非激活代，对激活代与不存在的代返回 false，下线后 IsRetired 为真。
6. 同一票据在重叠期内被两代同时解密成功时的归属（计入哪一代的解密计数）需给出确定结论。
7. 轮换与 Decrypt 并发时的可见性：切换瞬间的读方要么看到旧代集合、要么看到新集合，不能看到半新半旧。
8. 每代解密次数达到 MaxDecrypts 后必须整代退役，耗尽次数的那一张票据是否算成功需要有确定口径。
9. AllowEarlyData 仅在票据标记为早数据、年龄未超过 EarlyDataSkew、且代际未退役未过期时返回 true；拒绝早数据后 1-RTT 解密必须仍然可用。
10. Snapshot 返回可序列化的代际快照（含解密计数与退役标记），Restore 校验激活代存在于代际列表中，状态不自洽时返回 ErrStateInvalid。
11. 解密计数只统计成功解密，失败调用不得推高计数。
12. 并发下 Encrypt、Decrypt、Snapshot 不得互相破坏内部状态，重复跑不得出现丢代或计数错乱。

硬约束：代际切换必须原子，签发键与解密键集合在切换瞬间对读方一致，任何读路径都不得观察到只换了一半的状态；快照恢复后各代的剩余寿命与解密额度必须延续，不能因重启而重置，否则运维重启一次就等于给旧代续命。

验收：`go test ./...` 的 15 条测试必须全过；不得修改或跳过测试、不得按固定输入写死；并发与恢复场景自行验证；只做本地实现，不引入第三方依赖。

## 运行方式

```bash
cd batch53-go-safety-c-13
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-c-13`，包名 `task`，实现文件 `ticket_key_rotation_ledger.go`，测试位于 `tests/test_ticket_key_rotation_ledger_test.go`。

# 动态口令校验异常（安全 / 身份认证）

## 现象

运维后台的动态口令二次验证上线后，安全组收到三类告警：同一个口令在一秒内被两个终端同时提交，两条记录都判为通过；某账户在口令有效期尾部连续提交相邻两个口令，前一个通过、后一个也被记成通过；还有一批账户因为服务器时钟回拨了十来秒，把已经用过的口令重新提交，居然再次放行。轮换密钥当天，正在校验中的请求还被切换到了新密钥，同一步的口令被重复接受了一次。校验状态放在 `gsb/batch53-go-safety-a-05`，文件名 `totp_replay_window_guard.go`，包名 `task`，核心类型 `TimeStep`。

## 接口

`NewTimeStep(cfg GuardConfig) *TimeStep` 建立校验状态；`Enroll(accountID string, now time.Time) (Generation, error)` 登记账户并签发密钥；`Verify(accountID, code string, now time.Time) (Verdict, error)` 校验口令；`UsedSteps(accountID string) []int64` 返回已用步号；`RotateSecret(accountID string) (Generation, error)` 轮换密钥；`SetDrift(accountID string, steps int) error` 与 `Drift(accountID string) (int, bool)` 读写漂移容忍；`Prune(now time.Time) int` 清理；`Accounts() []string` 列出账户；`Snapshot() ([]byte, error)` 与 `Restore(data []byte) error` 导出与重建。

## 类型

```go
type GuardConfig struct {
	Period      time.Duration
	Digits      int
	MaxDrift    int
	WindowSteps int
}

type Generation struct {
	AccountID string
	Epoch     int
	Secret    []byte
	CreatedAt time.Time
}

type Verdict struct {
	Valid      bool
	Step       int64
	Drift      int
	Generation int
}
```

## 行为要求

1. `Enroll` 为账户生成 20 字节随机密钥，代际从 1 起，`CreatedAt` 取传入时刻；重复登记返回 `ErrAlreadyEnrolled`，账户标识为空返回 `ErrInvalidInput`。
2. 步号等于基准时刻的 Unix 秒数除以 `Period` 的秒数；口令按 HMAC-SHA1 动态截断后对 `Digits` 位取模并左侧补零。
3. `Verify` 在「当前步减 `MaxDrift`」到「当前步加 `MaxDrift`」的范围内寻找匹配口令，返回的 `Verdict` 里 `Valid`、`Step`、`Drift`（命中步减当前步）、`Generation` 都要正确；多个步同时命中时取漂移绝对值最小的一个，绝对值相同取步号较小的；没有命中返回 `ErrCodeMismatch`，未知账户返回 `ErrAccountUnknown`。
4. 命中后把该步记为已用，同一步在同一代际内第二次提交返回 `ErrCodeReplay`；同一账户同一步的并发校验只能有一次成功，其余一律 `ErrCodeReplay`。
5. 时钟回拨导致基准时刻落到已用步之前时，命中步不得大于该代际已接受的最大步，否则视为重放。
6. 漂移边界上相邻两步都有效时只允许其一被消费，随后另一个必须判为重放。
7. `SetDrift` 只接受零到 `MaxDrift` 之间的步数，越界或负数返回 `ErrInvalidDrift`，未知账户返回 `ErrAccountUnknown`；`Drift` 返回当前值。
8. `RotateSecret` 让代际加一、更换密钥，已用集合随代际换新，旧代记录不参与新代校验；未知账户返回 `ErrAccountUnknown`。
9. `Prune` 只清理早于「当前步减 `WindowSteps`」的已用步并返回条数，当前可接受范围内的步不得淘汰；`UsedSteps` 升序返回当前代际剩余已用步。
10. 轮换密钥时已经进入校验流程的请求仍按旧代际判定，不能中途换代际后重复放行。
11. `Snapshot`/`Restore` 保留密钥、代际、已用步与漂移设置，重建后重放判定、轮换与清理行为保持一致；无法解析的内容返回 `ErrInvalidSnapshot`。

## 硬约束

并发：同一步的并发校验只能有一个赢家，占位与记账必须在同一临界区内完成。单调性：已用步号只能推进，时钟回拨不能让旧步复活。容量：已用步只保留最近 `WindowSteps` 个步长，按键值边界淘汰。快照恢复：重建后密钥、代际与已用集合必须与导出时一致。

## 验收

`go test ./... -count=1` 全部通过；不得修改或跳过测试，不得按固定输入写死；并发与重建场景自行验证；只做本地实现。模块路径 `gsb/batch53-go-safety-a-05`，包名 `task`，测试位于 `tests/` 目录，在模块目录执行 `go test ./... -count=1`。

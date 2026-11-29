# 定时任务漂移检测：声明集差分、漏跑与频次分级

## 题面

凌晨的备份窗口过去之后，值班在巡检面板上看到一组互相矛盾的数据：备份单元每小时的运行记录都在，面板却报「漏跑两次」；同步单元实际间隔比声明慢了一半，面板显示正常；还有几台机器上被临时启用的巡检脚本在跑，却完全不出现在任何报表里。复核与安全审计发现面板把声明集和实际运行集当成两套互不相干的数据在算，声明变更后旧版本还在生效，采集端重复上报的时间点又被当成两次独立运行，周期判断因此整体偏了一档。

问题落在 `gsb/batch53-go-safety-d-17` 的 `cron_drift_detector.go`，包名 `task`，声明条目结构 `CronEntry`，检测器 `Detector`，配置 `Config` 含 MaxUnits、MaxRuns、MissCycles、FreqWindow 与 FreqTolerance；漂移结构 `Drift` 携带单元、类别 `DriftKind`、等级 `Severity`、期望间隔、观测间隔与漏跑次数。签名不得改动：

func NewDetector(cfg Config) *Detector
func (det *Detector) Declare(entries []CronEntry) (uint64, error)
func (det *Detector) ObserveRun(unit string, at time.Time) error
func (det *Detector) Evaluate(now time.Time) []Drift
func (det *Detector) Classify(d Drift) Severity
func (det *Detector) Ack(unit string, rev uint64) error
func (det *Detector) Runs(unit string, n int) []time.Time
func (det *Detector) Ghosts() []string
func (det *Detector) ActiveRev() uint64
func (det *Detector) Interval(unit string) (time.Duration, error)
func (det *Detector) Declared() []CronEntry
func (det *Detector) Snapshot() (DetectorState, error)
func (det *Detector) Restore(s DetectorState) error

故障单要求补齐下面这些行为：

① Declare 校验收到的声明集：为空返回 ErrEmptyDeclare；单元名为空返回 ErrEmptyUnit；间隔非正返回 ErrInvalidInterval；同一单元重复出现返回 ErrDuplicateUnit；条目数超过 MaxUnits 返回 ErrUnitLimit。成功时返回当前生效版本加一，新声明先暂存，不立即生效。

② 暂存的声明在下一次 Evaluate 开头整体生效，ActiveRev 随之变为该版本；Declared 只列出生效条目并按单元名升序。声明尚未生效时 Evaluate 仍按旧版判定，不能新旧混用。

③ 漏跑按距最近一次运行的时间判定：超过 MissCycles 个声明间隔再加 Grace 即判漏跑，Drift 的 Missed 记超出允许量之后的完整周期数，至少为 1。

④ 频次漂移取最近 FreqWindow 个运行间隔的中位数，与声明间隔的偏离比超过 FreqTolerance 即判漂移，Observed 记该中位数；间隔样本不足 FreqWindow 个时不判频次漂移。

⑤ 有运行记录但不在生效声明里的单元判为幽灵，Evaluate 产出类别为 ghost 的条目，Ghosts 按名称升序给出；声明生效前不报幽灵。

⑥ Classify 分级规则：漏跑 1 次为 medium、2 次及以上为 high；频次偏离比不超过两倍 FreqTolerance 为 low，不超过四倍为 medium，其余为 high；幽灵固定为 high；类别未知返回 none。

⑦ ObserveRun 对同一单元串行追加：时间必须严格晚于上一条，回退返回 ErrRunOutOfOrder；每个单元只保留最近 MaxRuns 次运行。周期判断按绝对时刻计算，不做本地时区换算，主机时区或夏令时切换造成的本地时间跳变不得改变漏跑结论。

⑧ 同一时刻被两个采集端重复上报的运行只计一次，且不得返回错误；重复上报不得让漏跑计数或频次中位数偏移。

⑨ Ack 要求 rev 等于当前生效版本，否则 ErrRevMismatch；上一次 Evaluate 没有为该单元报出漂移时返回 ErrNoDrift；确认后同一单元同等级的漂移在下一轮被抑制，该单元出现新的运行记录后重新计数。

⑩ Runs 返回该单元最近 n 次运行并按时间升序，n 非正返回空；Interval 返回生效声明里的间隔，单元未声明返回 ErrUnknownUnit。

⑪ Snapshot 保存版本、生效声明、暂存声明、各单元运行记录与已确认单元；Restore 校验快照版本不低于当前、每条声明间隔为正、各单元运行记录升序，不自洽返回 ErrStateInvalid；恢复后 Runs 与 ActiveRev 必须与恢复前一致。

硬约束：同一单元的写入必须串行且原子，并发上报不得让时间序列重排或丢记录，Evaluate 读到的每个单元都应是某一完整时刻的序列；快照恢复后漂移判定与确认状态原样延续，不能因重启把漏跑计数清零。

验收口径：`go test ./...` 的 15 条必须全部通过；不得修改、跳过或按固定输入写死结果；并发与快照恢复需要自行验证；只做本地实现，只允许使用标准库。

## 运行方式

```bash
cd batch53-go-safety-d-17
go test ./... -count=1
```

模块路径 `gsb/batch53-go-safety-d-17`，包名 `task`，实现文件 `cron_drift_detector.go`，测试位于 `tests/test_cron_drift_detector_test.go`。

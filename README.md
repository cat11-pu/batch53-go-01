# batch53-go-game-c-02

版本更新后，音乐对战服的混音链路连续接到两类客诉：一类是鼓点整体后移十几毫秒，人声与节拍对不上；另一类出现在三条总线同时拉满时，主输出削顶失真，可是单独试听每一条总线都干净。音频同事复现后确认，串联限幅的每一级都在各自计算前瞻延迟和增益包络，级与级之间没有共用延迟样本数，旁链挂接也没有真正作用到从属总线上。现在需要把这条链路补完：代码放在模块路径 gsb/batch53-go-game-c-02 的 bus_limiter_chain.go，包名 task，核心类型 Limiter，对外只暴露下面这些方法。

构造与操作接口：
NewLimiter(cfg Config, buses ...string) (*Limiter, error)
(*Limiter) PushBlock(bus string, in []float32) ([]float32, error)
(*Limiter) SetThreshold(bus string, db float64) error
(*Limiter) SetAttackRelease(bus string, attackMs, releaseMs int) error
(*Limiter) LinkSidechain(master, slave string) error
(*Limiter) UnlinkSidechain(master, slave string) error
(*Limiter) LatencySamples(bus string) int
(*Limiter) GainReduction(bus string) float64
(*Limiter) TotalLatency() int
(*Limiter) Snapshot() ChainSnapshot
(*Limiter) Restore(s ChainSnapshot) error
(*Limiter) Reset(bus string) error

Config 带有 SampleRate、MaxLatencyTotal、MaxBusBuffer 三个字段，采样率按整数毫秒折算，attackMs 折算样本数用 SampleRate*attackMs/1000 向下取整。错误码用 ErrInvalidConfig、ErrUnknownBus、ErrLatencyBudget、ErrSidechainCycle 四个，不能用别的字符串代替。

行为与边界如下：
① 采样率、总延迟上限、每总线缓冲上限任一非正，或总线列表为空、总线名重复，构造时返回 ErrInvalidConfig；总线名为空串返回 ErrUnknownBus。
② PushBlock 对未登记的总线返回 ErrUnknownBus；对正常总线返回与入参等长的块，样本顺序不得改变。
③ 单块样本数超过 MaxBusBuffer/4 时返回 ErrLatencyBudget，且该总线已有的延迟线与包络状态保持不变，后续小块仍能正常处理。
④ SetThreshold 只接受小于等于 0 的 dBFS 值，正数返回 ErrInvalidConfig；阈值只影响该总线之后的块。
⑤ SetAttackRelease 的延迟样本数等于采样率乘以 attackMs 再除以一千的向下取整结果，LatencySamples 返回它；attackMs 或 releaseMs 非正返回 ErrInvalidConfig。
⑥ 所有总线延迟样本数之和不得超过 MaxLatencyTotal，否则返回 ErrLatencyBudget，原配置与总延迟数不变。
⑦ 峰值低于阈值时输出与输入逐样本一致（误差不超过 1e-6），GainReduction 为 0；峰值高于阈值时输出峰值压到阈值以内，GainReduction 为正的 dB 数。
⑧ 包络与延迟线跨块连续：同一段输入拆成两块推送与一次性推送，输出序列逐样本一致。
⑨ 峰值恰好等于阈值（等号侧）时不触发增益缩减。
⑩ 重配 attackMs 之后，延迟线里残留的样本必须与新长度平滑衔接，不得出现跳变、重复样本或吞掉样本。
⑪ LinkSidechain 生效后，从属总线当块的缩减量不得超过主总线当块的缩减量，且结果与先挂主后挂从、先挂从后挂主的顺序无关；UnlinkSidechain 之后从属总线不再受主总线影响。
⑫ 旁链成环（A 到 B 再回到 A）必须被拒绝并回滚本次已建立的挂接，返回 ErrSidechainCycle。

硬约束：同一条总线的 PushBlock、SetThreshold、SetAttackRelease 必须串行化，两条不同总线之间允许并行推进，任何一次返回错误都不能留下半更新的延迟线或包络；延迟样本总数与每总线缓冲字节数是硬上限，超出时按上面的错误码拒绝，不能靠扩容掩盖。

验收：go test ./... 的 15 条用例必须全部通过，不允许改测试、跳过或用固定输入写死；并发行为和快照恢复需要自行验证；只做本地实现，不接外部服务。

## 运行方式

模块路径 `gsb/batch53-go-game-c-02`，包名 `task`，实现文件 `bus_limiter_chain.go`，测试目录 `tests/`。

```bash
go build ./...
go vet ./...
go test ./...
```

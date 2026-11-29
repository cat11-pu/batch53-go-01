# 3D 场景音效的声像与衰减算歪了

## 题面

开放世界的 3D 场景音效上线后收到几类投诉：玩家绕着篝火走一圈，声音忽左忽右，甚至出现过左右完全反过来的情况；走到离声源很远的地方，音量没有继续下降，一直挂着不小的底噪；同屏十来个声源时每帧把所有声源重算一遍导致掉帧，而临时把每帧重算预算砍掉之后，远处的声源又突然静音，没有任何过渡。请到 `gsb/batch53-go-game-c-11` 的 `spatial_attenuation_model.go` 里把 `Attenuation` 修到可用，包名 `task`，调用方按下面的签名使用：`NewAttenuation(cfg SpatialConfig) *Attenuation`、`SetListener(pos, forward Vec3) error`、`UpsertSource(id string, pos Vec3, model RolloffModel) error`、`RemoveSource(id string) error`、`Mix(tick int) ([]SpatialGain, error)`、`SetSmoothing(maxDelta float64) error`、`SourceCount() int`、`StaleCount() int`、`Sources() []string`、`Gain(id string) (SpatialGain, bool)`、`Snapshot() SpatialSnapshot`、`Restore(s SpatialSnapshot) error`。

需要落实的行为：

1) `SetListener` 校验：`forward` 分量为 NaN 或 Inf、长度为 0、与上方向 (0,1,0) 平行时返回 `ErrBadListener`；设置成功后全部声源标记为待重算。
2) 听者未设置时 `Mix` 返回 `ErrNoListener`，不得返回空结果冒充成功。
3) `UpsertSource` 校验：ID 为空、坐标含 NaN 或 Inf 返回 `ErrBadSource`；`MinDistance` 非正、`MaxDistance` 小于等于 `MinDistance`、`RolloffFactor` 非正、`Kind` 未知返回 `ErrBadModel`；新 ID 超过 `MaxSources` 返回 `ErrTooManySources`，同 ID 视为更新不占新额度。
4) `RemoveSource` 幂等：未知 ID 不报错；移除后该声源不再出现在 `Sources` 与混音结果里，平滑缓存立即丢弃。
5) 距离 d 不超过 `MinDistance` 时增益为 1；达到或超过 `MaxDistance` 时取下限 `FloorGain` 而不是 0；线性滚降的增益等于 1 减去 (1-FloorGain) 乘以 (d-MinDistance) 除以 (MaxDistance-MinDistance)；反比滚降的增益等于 MinDistance 除以 (MinDistance 加上 RolloffFactor 乘以 (d-MinDistance))，到上限后同样取下限。
6) 声像：right 是 forward 与 (0,1,0) 叉乘后归一化，lateral 是归一化声源方向与 right 的点积并钳到 -1 到 1；`Left` 等于增益乘以 cos((pan+1)·π/4)，`Right` 等于增益乘以 sin((pan+1)·π/4)，左右增益平方和等于增益的平方。
7) 声源与听者坐标重合时方位退化：pan 取 0、增益取 1，任何中间量都不得出现 NaN。
8) `Mix` 按 tick 计算，tick 为负或小于上一次的 tick 返回 `ErrBadTick`，等于上一次允许；输出按声源标识升序。
9) 每个声源首次参与计算时增益直接取目标值；之后每拍增益变化量不超过平滑上限，上限为 0 表示不限制，超出上限时按步进逼近目标值而不是瞬跳。
10) 每拍只重算待重算的声源，最多 `MaxRecalcPerTick` 个并按标识升序取，小于等于 0 表示不限制；超出预算的声源沿用上一拍的增益并在结果里标记 `Stale`，同时累加 `StaleCount`；`Gain` 返回某个声源最近一拍的增益结果。
11) 声源移除后残留的平滑状态不得参与后续混音：移除当拍起即从结果与预算中消失，缓存直接清除。
12) `Snapshot` 导出听者、声源、平滑上限、`Stale` 计数与上一拍 tick；`Restore` 对未设置听者却带声源、滚降区间非法、计数为负返回 `ErrBadSnapshot` 且不改变现有状态，恢复后增益、声像与预算位置必须与导出时一致。

硬约束：并发与原子性上，`Mix` 与 `UpsertSource`、`RemoveSource` 并发时不得读到半更新的声源集合，声源上限在并发写入下也必须守住；容量上声源总数与每拍重算数双上限必须严格守住；顺序上 tick 单调，重算按标识升序；快照与重启上恢复必须整份生效，半份状态不得落地。

验收要求：`go test ./... -count=1` 全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发添加与恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./... -count=1
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-c-11`
- 实现文件：`spatial_attenuation_model.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`Attenuation`

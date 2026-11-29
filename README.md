# 实例化合批：同网格同材质归批、槽位环形分配与超容量拆分

## 故障单：大场景帧率骤降且阴影出现错位

美术组把主城场景的摆件数量翻了一倍之后，中端机型帧率从六十掉到二十出头，画面里还出现摆件贴图错位和阴影跳变。渲染组抓帧后发现，同一个网格同一个材质的摆件被拆成了几十个小批次，槽位号在拆批时被重复使用，释放过的槽位又被下一个实例占用，导致上一帧的绘制指令读到了新实例的变换矩阵。相关代码在模块 `gsb/batch53-go-game-b-01` 的 `instanced_batch_merger.go`，包名 `task`，核心类型 `DrawBatch`。

现有入口（包 `task`）：

- `func NewBatchMerger(cfg MergeConfig) *BatchMerger`
- `func (m *BatchMerger) BeginFrame(frameID uint64) error`
- `func (m *BatchMerger) AddInstance(meshID, materialID uint32, transform [16]float32) (BatchID, SlotID, error)`
- `func (m *BatchMerger) SealBatch(id BatchID) error`
- `func (m *BatchMerger) Batches() []DrawBatch`
- `func (m *BatchMerger) Instances() []Instance`
- `func (m *BatchMerger) ReleaseSlot(slot SlotID) error`
- `func (m *BatchMerger) Snapshot() FrameSnapshot`
- `func (m *BatchMerger) Restore(s FrameSnapshot) error`
- `func (m *BatchMerger) FrameID() uint64`
- `func (m *BatchMerger) InstanceCount() int`
- `func (m *BatchMerger) SlotCount() int`

需要落地的行为与边界：

① `BeginFrame` 的帧号必须为正且严格大于当前帧号，否则返回 `ErrFrameOrder`；开启新帧时清空上一帧的批次表、实例表与槽位游标，计数归零。

② 没有活动帧时调用 `AddInstance` 返回 `ErrNoFrame`，不分配槽位也不建批次。

③ 同一帧内网格与材质都相同的实例必须落入同一批次，槽位按提交顺序单调分配；批次内槽位数达到 `BatchCapacity` 之后，下一次提交必须按顺序拆出新批次。

④ 批次编号从 1 开始按创建顺序递增；`Batches` 按编号升序返回批次副本，调用方改动返回值不得影响内部状态。

⑤ 槽位号在整帧内单调递增且不重复，跨批次也连续；释放过的槽位号不再复用，后续实例继续取新的槽位号；`SlotCount` 返回本帧已分配过的槽位总数，包含已经释放的。

⑥ `ReleaseSlot` 只接受当前帧内仍被占用的槽位，未知槽位或重复释放都返回 `ErrSlotNotFound`。

⑦ `SealBatch` 对未知批次返回 `ErrBatchNotFound`，重复封存返回 `ErrBatchSealed`；封存之后同网格同材质的新实例必须落进新批次，原批次的槽位列表不再变化。

⑧ 每帧批次数与实例总数受 `MaxBatches`、`MaxInstances` 硬上限约束，超限返回 `ErrBatchBudget`；超限的这次提交不得建新批、不得占槽、不得改变任何计数。

⑨ 同一实例在同一帧里重复提交时按实例身份去重，已经占用的槽位不重复分配，去重后只有第一次提交保留变换矩阵，后续重复提交返回首次的批次与槽位。

⑩ 批次拆分之后跨批次的绘制仍然保持全局提交序：同一帧内先提交的实例在绘制顺序上必须排在后面提交的实例之前，不允许因为拆批把顺序打乱。

⑪ `Snapshot` 取出帧号、批次（含封存标记）、实例表与槽位游标；`Restore` 用快照整体替换当前帧，恢复后计数与批次表必须与快照一致，后续 `AddInstance` 从快照的槽位游标继续分配。

⑫ `Restore` 校验：任何实例槽号必须小于快照的槽位游标，批次编号不得重复，批次数与实例总数不得超过上限，否则返回 `ErrInvalidSnapshot`；校验失败时保留原有帧状态不动。`Instances` 按槽号升序返回副本。

硬约束两条：一是帧内并发 `AddInstance` 必须原子完成批次归属与槽位分配，任何时刻不允许出现两个实例拿到同一个槽位、或批次槽位列表与实例表不一致；二是快照与恢复必须跨重启还原批次表与槽位占用，恢复后不得把已占用的槽位再分配出去。

验收口径：`go test ./...` 的 15 条必须全部通过；不得修改、跳过或按固定输入写死结果；并发与恢复需要自行验证；只做本地实现，只允许使用标准库。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```

模块路径 `gsb/batch53-go-game-b-01`，源文件 `instanced_batch_merger.go`，包名 `task`；用例位于 `tests/test_instanced_batch_merger_test.go`。

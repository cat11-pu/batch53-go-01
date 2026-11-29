# 多重采样解析规划与跨通道解析复用

## 题面

周六上午接入新的阴影管线后，某些相机角度下整屏闪一下黑：主通道和后期通道都要读同一张四倍采样的颜色附件，两个通道各触发了一次解析，第二次解析把已经被后期写过的样本又摊平了一遍；同一台机器上把某个目标改成八倍采样也没有报错，可那个格式本身只支持到四倍，驱动直接返回空纹理。画质档切回上一档又正常，说明解析时机与采样数校验都没有真正落到代码里。

需要补齐 gsb/batch53-go-game-b-19 中 msaa_resolve_planner.go 的 Planner（核心类型 SampleTarget），包名 task，只用标准库。签名如下，不得修改：

```go
func NewPlanner(caps ResolveCaps) *Planner
func (p *Planner) RegisterTarget(id uint32, samples int, format Format) error
func (p *Planner) UnregisterTarget(id uint32) error
func (p *Planner) Use(target uint32, pass string, needResolved bool) error
func (p *Planner) Plan(passes []string) ([]ResolveOp, error)
func (p *Planner) MarkResolved(target uint32, frameID uint64) error
func (p *Planner) Invalidate(target uint32) error
func (p *Planner) BeginFrame(frameID uint64) error
func (p *Planner) Frame() uint64
func (p *Planner) Targets() []SampleTarget
func (p *Planner) Snapshot() ResolveSnapshot
func (p *Planner) Restore(snap ResolveSnapshot) error
func (p *Planner) Stats() ResolveStats
```

故障单要求落地下面这些行为：

① ResolveCaps 的 MaxTargets 小于等于 0 时按 32、MaxSamples 小于等于 0 时按 8、MaxResolvesPerFrame 小于等于 0 时按 16 处理。
② 格式与采样数的合法组合固定为：RGBA8 支持 1、2、4，RGBA16F 支持 1、2、4、8，Depth32F 支持 1、2、4；不在此列返回 ErrSampleMismatch，未知格式返回 ErrBadFormat。
③ RegisterTarget 对完全相同的重复登记幂等返回 nil，同编号但采样数或格式不同返回 ErrDuplicateTarget；目标数达到 MaxTargets 时新编号返回 ErrTooManyTargets，原表保持不变。
④ Use 对未登记目标返回 ErrUnknownTarget，pass 为空返回 ErrInvalidPass；同一通道对同一目标重复声明幂等，先声明需要解析再声明不需要时仍按需要解析处理。
⑤ Plan 按通道顺序安排解析动作，At 取第一个需要该目标的通道下标，多个目标在同一通道需要时按目标编号升序；同一帧内同一目标只出一次解析动作，后续通道复用结果。
⑥ 通道只读未解析样本时，隐式解析插在读取之前还是并入显式计划由实现按管线布局决定，但这类隐式解析不能打乱显式动作的下标。
⑦ 每帧显式解析次数上限是 MaxResolvesPerFrame，超出的目标标记 Deferred 并把 At 放到通道列表末尾，仍要保证之后读取该目标的通道拿到解析结果。
⑧ MarkResolved 的帧号必须等于当前帧，否则 ErrFrameOrder；同一目标在同一帧重复标记幂等；目标未登记返回 ErrUnknownTarget。
⑨ 目标在本帧解析后又发生写入时，缓存按写入的子资源失效还是整目标失效由实现按存储布局决定，但后续通道不得读到过期的解析结果。
⑩ Invalidate 清掉该目标的计划与已解析记录，重复调用返回 nil；目标重建后必须重新出现在下一份计划里。
⑪ Snapshot 返回深拷贝，目标按编号升序；Restore 校验格式、采样数、重复编号与计划里的目标归属，不合法返回 ErrBadSnapshot 且不改动当前状态，恢复后帧号、计划与已解析记录逐项一致。

硬约束：Plan 与 Invalidate 会被渲染线程和资源线程并发调用，计划表的更新必须原子完成，读方不能看到只登记了一半的目标或偏移的动作下标；目标数、每帧解析次数与单目标采样数都是硬上限，超限只能合并为一次解析或延迟到帧末，不允许靠重复解析或偷偷提高采样数绕过；快照与恢复期间的列表顺序必须稳定，同一份状态两次快照结果一致。

验收：go test ./... 15 条必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发与快照恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-b-19`
- 实现文件：`msaa_resolve_planner.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`SampleTarget`

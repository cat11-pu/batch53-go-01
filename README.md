# 透明特效的深度分桶、桶内稳定序与跨帧滞回

## 题面

业务故障单：某太空射击游戏的爆炸与护盾特效在相机靠近时前后穿透：同屏几十层透明特效，近处的烟尘压在远处爆炸上面，护盾边缘还周期性闪一下；切到低画质档之后桶数量变化，同一批特效的相对顺序每帧都在跳；有一帧还出现了某个特效被漏掉的情况，排查发现是桶满了之后被直接丢弃；同一份特效列表在编辑器预览里顺序正常，进游戏就乱成一团。渲染组要求把 gsb/batch53-go-game-b-11 的 transparent_order_bucketer.go 里的 Bucketer 与 DepthBucket 补齐，调用方按下面的签名使用：NewBucketer(bucketCount int, limits SortLimits) *Bucketer、BeginFrame(view ViewDesc) error、Insert(objID uint32, depth float32, layer int) (DepthBucket, error)、Sort() ([]uint32, error)、SetHysteresis(band float32) error、BucketOf(objID uint32) (DepthBucket, bool)、OverflowCount() int、BucketCapacity(index int) int、Snapshot() SortSnapshot、Restore(snap SortSnapshot) error、Stats() BucketStats、Reset() error。

需要落实的行为：
1) 没有 BeginFrame 之前 Insert 与 Sort 都返回 ErrFrameNotStarted；视图的 Near 必须小于 Far，否则 BeginFrame 返回 ErrInvalidView。
2) 深度先量化到固定桶：把 Near 到 Far 等分成 bucketCount 段，深度落在哪一段就进哪个桶，桶号从近到远递增；越界的深度返回 ErrInvalidDepth。
3) Insert 返回该物体所在的桶，同一帧内插入的物体数超过 MaxObjects 返回 ErrObjectLimit。
4) Sort 从远到近输出：桶号大的在前；同一桶内先按 layer 升序，再按 objID 升序。
5) 单个桶的物体数超过 MaxPerBucket 时，多出的物体进入溢出桶，DepthBucket 的 Overflow 置位，OverflowCount 统计数量，这些物体不得从结果里丢失。
6) 同一 objID 在一帧里重复 Insert 时以最后一次为准，排序结果里该物体只出现一次。
7) 溢出桶与普通桶之间的相对输出顺序固定为：普通桶全部输出之后，再输出溢出桶里的物体。
8) SetHysteresis 的带宽为负返回 ErrInvalidBand；滞回带用于抑制跨帧抖动，同一物体相邻两帧的深度变化不超过带宽时沿用上一帧的桶。
9) Snapshot 导出视图、带宽与全部物体记录，Restore 整份替换；恢复之后 Sort 的结果必须与快照时逐元素一致。
10) Stats 的 FrameID、Objects、Overflow 分别反映当前帧号、参与排序的物体数与溢出数量，Hysteresis 反映当前带宽。
11) 快照里引用了不存在的桶号或超出视图范围的深度时 Restore 返回 ErrInvalidDepth，且原有状态保持不变。
12) Reset 清空当前帧的记录，Reset 之后再调用 Sort 返回 ErrFrameNotStarted。

硬约束：顺序上，桶内排序必须稳定且可复现，同一批物体无论插入先后，只要 layer 与 objID 相同，输出必须一致；容量上，每帧物体总数与单桶容量两个上限都要守住，溢出部分只能改道不能丢失；快照恢复必须整份生效，恢复之后的分桶状态与顺序要和快照时完全一致。

验收要求：go test ./... 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；跨帧滞回与快照恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-b-11`
- 实现文件：`transparent_order_bucketer.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`DepthBucket`

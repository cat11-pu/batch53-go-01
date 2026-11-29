# 相邻地形块接缝缝合与每帧缝合预算

## 题面

周五傍晚更新地形以后，开放世界的西侧边缘出现了一条亮线：站在山脊上能透过相邻地块的接缝看到天空，镜头一拉远亮线变成一闪一闪的锯齿；同一片区域凑近看又有重复的三角面叠在草皮上，走进接缝还会掉出地表。把关卡切回上一版就正常，说明问题出在相邻地块边界的高程网格拼接上——近处地块细、远处地块粗，两边顶点数不同，接缝处既没有补齐三角形，也没有把多余的顶点收进同一条缝合带。

需要补齐的是模块 gsb/batch53-go-game-b-17 中 terrain_seam_stitcher.go 的 Stitcher（核心类型 SeamPatch），包名 task，只使用标准库。对接方按下面的签名调用，签名不得修改：

```go
func NewStitcher(limits StitchLimits) *Stitcher
func (s *Stitcher) SetTile(tile TileKey, lod int, edgeVerts [4][]uint32) error
func (s *Stitcher) RemoveTile(tile TileKey) error
func (s *Stitcher) Build(tile TileKey) ([]SeamPatch, error)
func (s *Stitcher) Patch(tile TileKey, edge int) (SeamPatch, bool)
func (s *Stitcher) Invalidate(tile TileKey) error
func (s *Stitcher) Budget(perFrame int) error
func (s *Stitcher) BeginFrame(frame uint64) error
func (s *Stitcher) Frame() uint64
func (s *Stitcher) Pending() []TileKey
func (s *Stitcher) Snapshot() StitchSnapshot
func (s *Stitcher) Restore(snap StitchSnapshot) error
func (s *Stitcher) Stats() StitchStats
```

故障单要求落地下面这些行为：

① TileKey 的 X、Y 绝对值不得超过 1000000，越界返回 ErrInvalidTile；lod 必须落在 0 到 StitchLimits.MaxLOD 之间，MaxLOD 小于 1 时按 8 处理，越界返回 ErrInvalidLOD。
② edgeVerts 必须给满四条边，每条边至少两个顶点且不超过 MaxVerts，否则 ErrInvalidEdge；相邻两条边共用角点（前一条的末顶点等于后一条的首顶点，第四条末顶点回到第一条首顶点），不闭合返回 ErrRingBroken。
③ 边号 0 到 3 依次为北、东、南、西，邻块分别是 (X,Y-1)、(X+1,Y)、(X,Y+1)、(X-1,Y)；未登记的邻块不参与缝合；新块超过 MaxTiles 返回 ErrTooManyTiles，对已登记块重复登记属于幂等操作，几何数据一旦变化必须丢弃该块旧 patch 再重新生成。
④ Build 对未登记块返回 ErrTileMissing；邻块 LOD 与本块相同则不生成 patch，该边已有 patch 一并作废；LOD 不同时按较粗边的顶点序列去匹配较细边，生成三角形缝合带，三角形数等于较细边顶点数减较粗边顶点数。
⑤ patch 的 Ring 按被缝合块自己的边走向排列：本块是较细一侧时直接用本块顶点序列，本块是较粗一侧时用较细边的逆序；两侧端点必须重合，顶点数关系不成立返回 ErrEdgeMismatch。
⑥ 每帧缝合三角形总数有硬预算，Budget 小于等于 0 返回 ErrInvalidBudget，从未调用时默认不限；预算不足的块返回 ErrBudgetExceeded，保留上一帧 patch 并进入 Pending，Patch 仍能查到旧数据，不能出现空洞。
⑦ BeginFrame 的帧号必须严格递增，否则 ErrFrameOrder；换帧后本帧用量清零、Pending 清空；同一帧内对同一块重复 Build 直接返回已有 patch，不重复扣预算。
⑧ LOD 相差超过一级时，较细边上多出来的中间顶点只保留与缝合三角形实际相连的那部分，取舍以缝合带不断裂、不产生零面积三角形为准。
⑨ 块被 RemoveTile 卸载或被重新登记后，凡是引用它那条边界的相邻块 patch 都必须进入待更新状态，不允许旧缝合带继续贴在新地形上；级联范围按实际引用关系计算。
⑩ Invalidate 重复调用必须幂等，第二次及以后返回 nil；Snapshot 返回与内部状态互不影响的深拷贝，Restore 先整体校验 LOD、边列表与 patch 归属，任一项不合法返回 ErrBadSnapshot，且不改动当前状态。

硬约束：Build、Patch、Invalidate 会被多个地形流式加载协程同时调用，预算领取与 patch 提交必须在同一临界区内完成，任何一次并发 Build 都不能让本帧三角形总数超过预算，也不能读到写了一半的 patch 或半张块表；每帧预算、块数与单边顶点数都是硬上限，超限只能报错或延后，不允许靠覆盖在用 patch 绕过。

验收：go test ./... 15 条必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发与快照恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-b-17`
- 实现文件：`terrain_seam_stitcher.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`SeamPatch`

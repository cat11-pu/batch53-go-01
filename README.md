# 骨骼蒙皮调色板的块复用与增量脏区间上传

## 题面

业务故障单：某开放世界项目在一次骑乘动画上线后出现怪现象：同一角色在不同绘制里骨骼矩阵互相串味，坐骑的小腿会跟着主角的手臂一起抖；战斗场景里骨骼数多的角色一多，调色板槽位被占满，后续绘制整帧丢失；另外某个角色被销毁后，仍在共享同一块调色板的绘制读到上一帧的旧矩阵，要退出战斗才恢复。同一个角色在训练场单独渲染时一切正常，只有多人同屏混战才复现，说明问题出在块共享与释放的配合上。渲染组要求把 gsb/batch53-go-game-b-08 的 skin_palette_uploader.go 里的 Uploader 与 PaletteBlock 补齐，调用方按下面的签名使用：NewUploader(caps PaletteCaps) *Uploader、Acquire(drawID uint64, bones []BoneRef) (PaletteBlock, error)、UpdateBone(block PaletteBlock, boneIdx int, m Matrix4) error、Flush() ([]UploadRange, error)、Release(drawID uint64) error、Lookup(drawID uint64) (PaletteBlock, bool)、Matrix(block PaletteBlock, boneIdx int) (Matrix4, bool)、DirtyCount(block PaletteBlock) int、SlotsUsed() int、Snapshot() PaletteSnapshot、Restore(snap PaletteSnapshot) error、Stats() PaletteStats。

需要落实的行为：
1) Acquire 按骨骼集合查重：骨骼 ID 与顺序都相同的两次申请复用同一块，返回的 BlockID 与 BaseSlot 必须一致，块内骨索引映射保持稳定。
2) 同一 drawID 重复 Acquire 返回 ErrDuplicateDraw，已有绑定不得被改动。
3) 空骨骼集合返回 ErrInvalidBones；骨骼数超过 MaxBonesPerBlock、或槽位总数超过 MaxSlots 返回 ErrPaletteFull，失败时不得留下半块分配。
4) UpdateBone 传入的块不存在返回 ErrBlockNotFound，boneIdx 为负或不小于块内骨骼数返回 ErrBoneOutOfRange。
5) 同一根骨骼并发写入时以最后写入为准，Matrix 读到的必须是最近一次成功写入的矩阵。
6) 连续脏骨合并为一段上传区间，中间断开就分成两段，Flush 返回的区间按 Start 升序；Flush 之后脏标记清零，再次 Flush 返回空。
7) 同一块被多个绘制共享时，单侧 Release 只减少一次引用，块不得提前回收，另一个绘制仍然能读到自己的矩阵。
8) Release 未登记的 drawID 返回 ErrDrawMissing，重复 Release 按幂等返回成功。
9) Release 之后块回到空闲池，SlotsUsed 相应减少，后续 Acquire 可以复用槽位。
10) Snapshot 导出绘制绑定、块内容与脏区间，Restore 整份替换；快照引用了未知块返回 ErrBlockNotFound，且原有状态保持不变。
11) 脏区间跨越多个块时，Flush 必须按块拆成多条上传区间，不能把不同块的骨骼合并进一条区间。
12) Stats 的 Blocks、Draws、DirtyBones 分别反映在用块数、绑定绘制数与未上传骨骼数。

硬约束：原子性与幂等上，并发 UpdateBone 的最后写入必须获胜，重复 Release 既不能报错也不能把共享块回收；容量上，调色板总槽位与单块骨骼数两个上限在并发申请时都要严格守住；快照恢复必须整份生效，恢复出的矩阵与脏区间要和快照时一致。

验收要求：go test ./... 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发写入与快照恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-b-08`
- 实现文件：`skin_palette_uploader.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`PaletteBlock`

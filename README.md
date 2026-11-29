# 法线贴图切线空间的退化三角形与接缝复制

## 题面

业务故障单：某横版动作游戏的角色服装换装之后，金属扣件表面的高光整片翻到背光侧，白天关卡里还算正常，切到夜间关卡亮面完全反了；美术把同一套资源导出两次，问题只出现在带 UV 接缝的那一版，接缝两侧还有一条细亮的缝。图形组定位到切线空间构建环节：引擎按网格逐块推进，接缝处要复制顶点，退化三角形要跳过。请到 gsb/batch53-go-game-b-07 的 tangent_frame_builder.go 里把 Builder 与 TangentFrame 补齐，调用方按下面的签名使用：NewBuilder(limits BuildLimits) *Builder、AddMesh(meshID uint32, pos []Vec3, uv []Vec2, idx []uint32) error、Build(meshID uint32) ([]TangentFrame, error)、BuildAll() (map[uint32][]TangentFrame, error)、Frame(meshID uint32, vertex uint32) (TangentFrame, bool)、Invalidate(meshID uint32) error、Remap(meshID uint32) ([]uint32, error)、VertexCount(meshID uint32) (int, error)、DegenerateCount(meshID uint32) (int, error)、Snapshot() BuildSnapshot、Restore(snap BuildSnapshot) error、Stats() BuildStats。

需要落实的行为：
1) AddMesh 校验三个数组：uv 数量必须与 pos 对齐、idx 长度必须是三的倍数、索引不得越界，前两种返回 ErrInvalidLayout，越界返回 ErrIndexRange；顶点数超过 MaxVertices 返回 ErrBuildBudget。
2) 同一 meshID 再次登记按覆盖处理，旧的登记与构建结果一并作废，VertexCount 反映最近一次登记的顶点数。
3) Build 遇到没有登记的网格返回 ErrMeshNotFound；构建成功后返回长度等于顶点数的切片，顺序与输入顶点一致。
4) 切线按三角形累加：用位置差与 UV 差求切线与副切线，累加到三个顶点后正交化并归一化；平面四边形四个顶点的切线应为 (1,0,0)、法线应为 (0,0,1)。
5) UV 面积为零的退化三角形整块跳过，不参与累加，DegenerateCount 统计被跳过的数量；退化三角形不能污染同一网格其他顶点的累加结果，不能让它们的切线退化为零向量。
6) 副切线手性写进 Handedness：正常朝向取 +1，镜像 UV 取 -1，调用方靠这个符号在着色器里翻转副切线。
7) 同一位置存在多份 UV 的接缝顶点要复制成独立顶点，VertexCount 大于原始顶点数，Remap 返回按复制后顶点重排的索引数组。
8) 块数由 BlockVertices 与顶点数算出，超过 MaxBlocks 返回 ErrBuildBudget；构建按块切分，用原子计数领取任务块，同一网格并发构建多次的结果必须与一次串行构建逐元素一致。
9) Frame 在构建完成后按顶点号取出切线空间，未构建或顶点号越界返回零值与 false；Invalidate 丢弃该网格的构建结果但保留登记数据，之后可以重新 Build。
10) Snapshot 导出已构建网格的顺序、逐顶点结果与构建标记，Restore 整份替换；快照引用了没有对应结果的网格返回 ErrMeshNotFound，且原有状态保持不变。
11) 全部三角形都退化时，每个顶点的切线必须是明确的零向量，不能出现 NaN 或 Inf。
12) 接缝复制之后 Remap 给出的索引必须保持原三角形的绕序，不能因为复制顶点把三角形翻面。

硬约束：并发与原子性上，按块并发构建的结果要与串行一致，任务领取不能重复也不能漏块；容量上，顶点数、块数与单块顶点数三个上限在并发构建时都必须严格守住；快照恢复必须整份生效，中途失败不得留下半份状态。

验收要求：go test ./... 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发构建与快照恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-b-07`
- 实现文件：`tangent_frame_builder.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`TangentFrame`

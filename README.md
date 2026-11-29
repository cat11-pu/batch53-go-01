打包组的纹理数组容器在两张新地图上连续报障：一批贴图装进去以后层号对不上，材质取到的层里是另一张贴图的下半截；一张带完整 mip 链的贴图装不进空容器，接口却返回成功，运行时读到全黑的尾巴；层数用满以后删除几张再整理，空出的容量仍然凑不出一个整层，最后新贴图只能报失败。相关代码收在 gsb/batch53-go-game-b-06 的 texture_array_container.go 里，包名 task，核心类型 ArrayLayer，调用方按下面的签名接入：NewContainer(caps ContainerCaps) *TextureArrayContainer、Insert(tex TextureDesc) (ArrayLayer, error)、Remove(layer ArrayLayer) error、Reserve(layer int, texels int) error、Layers() []LayerInfo、Compact() ([]Move, error)、Snapshot() ContainerSnapshot、Restore(snap ContainerSnapshot) error、Find(handle uint64) (ArrayLayer, bool)、Usage(layer int) (LayerInfo, error)、Stats() ContainerStats。

需要落实的行为：
1) NewContainer 记录的容量必须满足层数为正、单层容量为正、对齐为非零的二次幂，违反时所有依赖容量的调用返回 ErrInvalidCaps。
2) Insert 要求纹理名非空、宽高为正、mip 层数不小于一且不超过最大维度能支撑的层数，违反任一条返回 ErrInvalidTexture；同名纹理重复装入返回 ErrDuplicateTexture。
3) 一张纹理占用的纹素量按 mip 链逐级减半求和，从基础层一直加到最末一层，四乘四三层就是十六加四加一。
4) 槽位偏移按对齐值向上取整，同一层里第二个槽位从前一个槽位的末尾对齐后再放，对齐产生的空隙不得被后续槽位复用。
5) 装入时按层号升序找第一个能放下且偏移合法的位置；现有层都放不下时允许新开一层，层数达到上限返回 ErrNoLayer，单张纹理大于单层容量同样返回 ErrNoLayer，不得静默降级到更小的尺寸。
6) 单层容量是硬上限，Reserve 在层尾预留容量，超出返回 ErrLayerFull，层号越界或预留量为非正分别返回 ErrInvalidLayer 与 ErrInvalidInput。
7) Remove 释放槽位并让空间可再次使用；同一个句柄重复释放按幂等成功返回，从未见过的句柄返回 ErrUnknownHandle，句柄号单调递增且不复用。
8) Layers 按层号升序返回已存在的层，Used 等于该层槽位跨度与预留量之和，Slots 是该层槽位数量。
9) Compact 按句柄升序把槽位重排到编号更小的层，返回的每条迁移都带句柄、原层、目标层与目标偏移，迁移后 Find 必须给出新层号；没有任何迁移时返回 ErrNothingToCompact。
10) 同一层里 mip 尾部对齐产生的共享填充区可能被两个槽位同时引用，释放时必须按引用计数处理，只有最后一个引用释放才归还容量。
11) 层数已经用满时，Compact 要尽量把上层槽位收拢到下层，腾出完整的整层而不是只把空洞挪个位置。
12) Snapshot 导出全部槽位记录，Restore 校验层号范围、偏移对齐、跨度不越界、同层不重叠、句柄与名称唯一，非法返回 ErrInvalidSnapshot 且不改变现有状态；恢复后层内空洞不得被重复分配。

硬约束：并发上，装入、释放与整理必须在同一把读写锁下完成，句柄分配与槽位写入要么一起可见要么都不可见，查找侧不能读到只写了一半的槽位；容量上，层数与单层纹素量都是硬上限，任何路径都不得越过；幂等上，重复释放同一句柄只允许成功一次，不得重复归还容量；快照恢复不得让半份状态生效。

验收要求：go test ./... -count=1 十五条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发装入与恢复场景自行验证；只做本地实现。在模块目录 gsb/batch53-go-game-b-06 下执行 go test ./... 即可。

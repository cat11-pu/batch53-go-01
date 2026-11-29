图形组的材质变体在版本发布后出现两类互相矛盾的告警：某个只被一条渲染通道引用的变体被回收掉了，该通道首帧渲染读到空槽，画面整片发黑；另一个材质切到新通道后，旧变体一直占着缓存，容量水位不降反升；同一材质在一帧内被两次标记需要重编译，编译队列里排了两份同样的作业，第二份把刚上传的变体又清了一遍。相关代码收在 gsb/batch53-go-game-b-02 的 pass_variant_culler.go 里，包名 task，核心类型 VariantMask，调用方按下面的签名接入：NewVariantMask(cfg VariantConfig) *VariantMask、RegisterMaterial(id uint32, variants []uint32) error、SetPassMask(passID uint32, mask uint64) error、AcquireVariant(key VariantKey) (uint32, error)、ReleaseVariant(key VariantKey) error、Cull() ([]VariantRef, error)、Invalidate(materialID uint32) error、Snapshot() map[uint32]uint64、Restore(snap map[uint32]uint64) error、Stats() VariantStats、RefCount(key VariantKey) int、PendingRecompiles() []uint32。

需要落实的行为：
1) RegisterMaterial 把材质号与变体序号写进登记表，变体序号必须互不相同且小于 64，材质号为零、变体集合为空或序号越界都返回 ErrInvalidInput；同一材质号重复登记返回 ErrDuplicateMaterial。
2) 登记会让这些变体进入缓存，驻留变体总数受 MaxCached 限制，超出返回 ErrCapacity，失败时不得留下半份登记。
3) SetPassMask 写入某条渲染通道的使用掩码，通道号必须小于 MaxPasses，否则返回 ErrUnknownPass；掩码里出现任何材质都没有登记过的位返回 ErrInvalidInput，成功后整份替换旧掩码；某一位被任意通道掩码置位，对应变体就是通道在用的，不能回收，掩码清零后该变体才重新具备回收资格。
4) AcquireVariant 返回变体序号，同一 key 连续获取只占一个缓存槽，引用计数逐次加一；key 未登记返回 ErrUnknownVariant；缓存已满且没有可淘汰对象返回 ErrCapacity。
5) ReleaseVariant 递减引用计数，计数已经为零时返回 ErrRefUnderflow，key 未登记返回 ErrUnknownVariant；归零之后该变体在下一次裁剪中可回收。
6) Cull 按材质号、变体序号升序扫描驻留变体，单次最多检查 ScanBudget 个；因为预算不够而没扫完时，把本次已经回收的结果一并返回并给出 ErrScanBudget，调用方据此再次调用；返回结果必须按材质号、变体序号升序稳定排列，同一批输入两次调用的顺序完全一致，回收计数累加到统计里。
7) Invalidate 把该材质驻留的变体全部标记为需要重编译，待重编译清单按材质号升序给出，变体本身仍留在缓存里等待后续裁剪；材质未登记返回 ErrUnknownMaterial。
8) 掩码里被清除、但外部仍持有引用的变体不得被裁掉，必须等最后一个引用释放后才回收。
9) 同一材质连续两次 Invalidate 只应合并成一次重编译，待重编译清单里不出现重复项。
10) Snapshot 导出每个材质当前驻留缓存的变体位图，Restore 整份替换并清空引用计数；快照里出现未登记的材质，或出现超出该材质变体范围的位，返回 ErrInvalidSnapshot 且不改变现有状态。

硬约束：并发上，登记、掩码替换、引用计数增减与裁剪要在同一把读写锁下完成，裁剪期间到达的获取要么看到裁剪前、要么看到裁剪后的完整状态，不能读到一半变体已经消失的中间态；容量上，驻留变体总数与单次扫描量都是硬上限，任何路径都不得越过；幂等上，同一 key 的重复获取只累加计数、不重复占槽。

验收要求：go test ./... -count=1 十五条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发与容量场景自行验证；只做本地实现。在模块目录 gsb/batch53-go-game-b-02 下执行 go test ./... 即可。

# 字形图集缓存的分页装箱与逐帧引用淘汰

## 题面

上线中文版界面以后，战斗文字偶尔整帧掉到个位数帧率：第一帧还正常，第二帧开始一部分字形变成空白方框，图集里的大号字形被后来的小号字形挤掉，复用同一张纹理的旧字形出现花屏。字体美术确认多个字库、多个字号共用同一套图集，行装箱按先来后到放，问题是引用计数和页增长都没有真正生效，图集一旦到上限就盖掉还在用的条目。

需要补齐 gsb/batch53-go-game-b-18 中 glyph_atlas_cache.go 的 AtlasCache（核心类型 GlyphEntry），包名 task，只用标准库。签名如下，不得修改：

```go
func NewCache(caps GlyphCaps) *AtlasCache
func (c *AtlasCache) Get(fontID uint32, glyphID uint32, size int) (GlyphEntry, error)
func (c *AtlasCache) Touch(entry GlyphEntry)
func (c *AtlasCache) EndFrame(frameID uint64) ([]GlyphEntry, error)
func (c *AtlasCache) Pack(entry GlyphEntry) (GlyphEntry, error)
func (c *AtlasCache) InvalidateFont(fontID uint32) error
func (c *AtlasCache) Release(entry GlyphEntry) error
func (c *AtlasCache) Lookup(fontID uint32, glyphID uint32, size int) (GlyphEntry, bool)
func (c *AtlasCache) Frame() uint64
func (c *AtlasCache) PageCount() int
func (c *AtlasCache) Snapshot() GlyphSnapshot
func (c *AtlasCache) Restore(snap GlyphSnapshot) error
func (c *AtlasCache) Stats() GlyphStats
```

故障单要求落地下面这些行为：

① NewCache 的 PageSize 小于等于 0 时按 256、MaxPages 小于等于 0 时按 4、MaxGlyphs 小于等于 0 时按 4096 处理；Get 的 size 小于等于 0 返回 ErrInvalidSize。
② 字形盒是正方形，边长取 size，W 与 H 都等于 size；size 超过 PageSize 返回 ErrGlyphTooLarge，不做缩放降级。
③ Get 命中同一字形键时不得新建条目，引用计数加一、最后使用帧更新为当前帧、淘汰候选标记清除，返回的位置与首次完全一致。
④ 未命中时按行装箱：优先放进当前页当前行的剩余宽度，放不下就换到下一行，行高取该行最高字形；当前页连新行都放不下时才开新页，页号从 0 递增。
⑤ 页数达到 MaxPages 后仍放不下时，先按最后使用帧升序、同帧按字体号、字形号、字号升序清除全部淘汰候选，再由第一页起重新装箱在用条目，仍放不下返回 ErrAtlasFull，绝不允许覆盖在用条目。
⑥ 常驻条目数达到 MaxGlyphs 时同样先清候选再尝试分配，仍无空位返回 ErrAtlasFull。
⑦ EndFrame 的帧号必须严格大于当前帧，否则 ErrFrameOrder；帧末把引用计数为零的条目标为淘汰候选并返回，顺序按最后使用帧、字体号、字形号、字号升序。
⑧ 帧末把全部条目的引用计数清零；本帧被 Get 或 Touch 过的条目保持非候选，要到下个帧末才会进入候选。
⑨ 候选条目在同一帧内再次被 Get 或 Touch 时恢复为在用状态，引用计数从 1 重新计，位置保持不变。
⑩ Pack 用于预置尚未引用的字形：键已存在时幂等返回原位置，尺寸非法返回 ErrInvalidSize；Pack 出来的条目引用计数为 0。
⑪ InvalidateFont 删除该字体全部条目并重新装箱，重复调用与未知字体都返回 nil；Release 删除单个条目，键不存在返回 ErrUnknownGlyph。
⑫ Snapshot 返回与内部互不影响的深拷贝，条目按字形键升序并附带每页游标；Restore 校验尺寸、页号、矩形越界与同页重叠，任一项不合法返回 ErrBadSnapshot 且不改动当前状态，恢复后条目位置、引用计数与候选标记必须与快照一致。

硬约束：Get 会被多个文字渲染协程并发调用，同一字形键的并发请求必须合并成一次分配，所有调用方拿到同一位置；任何时刻常驻条目数、页数与单页纹素面积都不能超过上限；淘汰与重新装箱必须在同一临界区内完成，读方不得看到半个图集或指向已释放区域的条目。

验收：go test ./... 15 条必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发与快照恢复自行验证；只做本地实现。

## 运行方式

```bash
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch53-go-game-b-18`
- 实现文件：`glyph_atlas_cache.go`
- 包名：`task`；测试目录 `tests/` 同样声明 `package task`，通过导入路径引用本模块
- 主要类型：`GlyphEntry`

# 贴图流式加载（图形渲染）

开放世界场景切到新版本后，贴图组收到三张互相对不上的故障单：一张说玩家快速转身时远处建筑的贴图一小块一小块地闪白，像是回包比请求晚到了一步，把已经取消的页又塞回了驻留表；一张说同一条流水线上取消后又立刻重新请求同一张页，结果旧请求的回包覆盖了新请求，页数据整块错位；还有一张说页面在采样期间被驱逐，显存统计里槽位已经释放，采样管线却还在读，帧末校验直接报越界。三张单子都落在同一份流式加载代码上：模块路径 `gsb/batch53-go-game-b-15`，文件名 `texture_stream_residency.go`，包名 `task`，核心类型 `PageTicket`，加载器是 `TextureStreamer`。请求、取消、回包落驻留、驱逐、延迟释放与状态导出都在这里收口。

调用方按下面的签名使用：`NewStreamer(caps StreamCaps) *TextureStreamer`、`Request(texID uint32, mip, page int, priority int) (PageTicket, error)`、`Cancel(ticket PageTicket) error`、`Complete(ticket PageTicket, data PageData) error`、`Resident(texID uint32) []PageRef`、`Evict(texID uint32, pages int) ([]PageRef, error)`、`BeginSample(ref PageRef) error`、`EndSample(ref PageRef) error`、`Pending(texID uint32) int`、`Stats() StreamStats`、`Snapshot() StreamSnapshot`、`Restore(snap StreamSnapshot) error`。

```go
type PageTicket struct {
	TexID uint32
	Mip   int
	Page  int
	Gen   uint64
}
type PageRef struct {
	TexID    uint32
	Mip      int
	Page     int
	Priority int
	Gen      uint64
}
type PageData struct {
	Bytes []byte
}
type StreamCaps struct {
	MaxResident         int
	MaxPerTexture       int
	MaxEvictPerComplete int
}
type StreamStats struct {
	Pending       int
	Resident      int
	Deferred      int
	DeferredSlots int
	Completed     int
	Dropped       int
	Evicted       int
}
type StreamSnapshot struct {
	NextGen  uint64
	Tickets  []PageTicket
	Resident []PageRef
}
```

需要落实的行为：

1) `Request` 的 `texID` 为零返回 `ErrInvalidTexture`，`mip` 或 `page` 为负返回 `ErrInvalidPage`，`priority` 超出 0 到 9 返回 `ErrInvalidPriority`；成功返回的票据代际从 1 起单调递增，`Pending` 随之加一。
2) 同一 `texID`、`mip`、`page` 已经在等待时重复 `Request` 合并为同一张票据，代际不变，优先级取两次里较大的值，等待计数不增加。
3) `Cancel` 把等待中的票据标记为取消，重复 `Cancel` 返回 nil；未知票据返回 `ErrUnknownTicket`。
4) 取消之后才到达的 `Complete` 必须丢弃并返回 `ErrStaleTicket`，不得改变驻留表，丢弃计数加一。
5) `Complete` 成功时该页进入驻留表，`Resident` 按 `mip`、`page` 升序返回该纹理的驻留页；同一张票据第二次 `Complete` 返回 `ErrTicketState`。
6) 驻留上限：`Complete` 时若驻留总数已达 `MaxResident` 或该纹理页数已达 `MaxPerTexture`，先按优先级从低到高驱逐；需要驱逐的数量超过 `MaxEvictPerComplete` 时返回 `ErrResidentFull`，本次不做任何修改。
7) 驱逐优先级相同的页时按驻留先后处理，先驻留的先驱逐。
8) `Evict` 的 `pages` 必须为正，否则返回 `ErrInvalidPage`；该纹理没有驻留页返回 `ErrNoResidentPage`；成功时按驱逐顺序返回被移除的页，返回项里的 `Priority`、`Gen` 与驻留时一致。
9) 取消之后对同一页立即重新请求，必须分配严格更大的代际，旧票据随后的回包仍然丢弃，不得覆盖新请求的数据。
10) `BeginSample` 标记一页正在被采样，`EndSample` 结束采样；被采样的页遭驱逐时立即从 `Resident` 消失，但槽位记为延迟释放，`EndSample` 之后才真正归还，`Stats` 的 `Deferred` 与 `DeferredSlots` 必须反映这段窗口。
11) 并发 `Complete` 同一张票据只能成功一次，其余返回 `ErrTicketState` 或 `ErrStaleTicket`，驻留表只增加一页。
12) `Snapshot` 导出下一代际、等待中的票据与驻留页，`Restore` 整份替换；快照里出现重复驻留页、负的 `mip` 或 `page`、`NextGen` 为零时返回 `ErrBadSnapshot` 且现有状态不变；恢复后新票据的代际必须继续递增，不得回退。

硬约束：并发与原子性上，并发 `Complete` 的状态迁移与驻留表写入必须在同一临界区内完成，采样标记与驱逐不能交错出半个状态；容量上驻留总数与单纹理驻留页数都是硬上限，不允许先超再驱逐；幂等与顺序上重复 `Cancel`、重复 `Evict` 同一批页都不能产生第二条记录；快照与重启要求整份生效，恢复后的代际严格单调。

验收要求：`go test ./...` 15 条用例必须全部通过，测试文件不得修改、不得跳过、不得按固定输入写死；并发回包与快照恢复自行验证；只做本地实现。

## 运行方式

模块路径 `gsb/batch53-go-game-b-15`，包名 `task`，实现在 `texture_stream_residency.go`，测试位于 `tests/` 目录。在模块目录执行：

```
go test ./... -count=1
```

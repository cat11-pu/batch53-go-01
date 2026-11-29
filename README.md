# 点播 CDN 分片续传台账的版本漂移与配额失控

## 题面

点播 CDN 的边缘节点在晚高峰连续报障：同一部剧集在码率切换后，播放器从错误的字节位置续接，解码出来的画面花屏；运营侧把 playlist 版本从 7 升到 8，已经下完的分片又被重新拉了一遍，节点带宽被打满；还有一批分片在媒体序列回退之后一直挂在台账里，磁盘占用只涨不降；运维翻看节点日志时还发现，个别分片的续接偏移越过了分片长度，却仍然被当成未完成状态反复请求。问题收口在 gsb/batch53-go-game-c-14 的 hls_resume_ledger.go 里，包名 task，核心类型 SegmentFetch，调用方按下面的签名使用：NewSegmentFetch(cfg LedgerConfig) *SegmentFetch、Plan(pl Playlist, mediaSeq uint32) ([]SegmentState, error)、OnPartial(seg SegmentState, n int) error、OnComplete(seg SegmentState, digest string) error、Resume(seg SegmentState) (int64, bool)、Invalidate(reason string) int、InFlight() int、DiskBytes() int64、Completed(mediaSeq uint32) int、Invalidations() int、Snapshot() ResumeSnapshot、Restore(s ResumeSnapshot) error。

需要落实的行为：

1. Plan 校验 playlist 版本为正、分片非空、传入的 mediaSeq 与 playlist 的媒体序列一致、每个分片 URI 非空且字节区间合法，任一不满足返回 ErrInvalidPlaylist。
2. Plan 按 playlist 顺序返回 SegmentState，版本、序列、URI 与区间与原分片一致，长度取字节区间的 Length，未下载的分片 Received 为 0、Done 为 false。
3. 同一媒体序列重复 Plan 时，已完成的分片按完成态返回，Completed 计数不重复增加。
4. OnPartial 只接受台账里登记过的分片，未登记返回 ErrUnknownSegment；增量非正或累计超过分片长度返回 ErrBadOffset，且不写入任何字节。
5. 在飞分片数（已收字节大于零且未完成）与累计磁盘字节同时受 MaxInFlight、MaxDiskBytes 限制，任一超限返回 ErrQuota，计数与字节数保持不变。
6. OnComplete 要求摘要非空，否则返回 ErrBadDigest；成功后 Received 等于分片长度、Done 为 true、记录摘要并释放在飞名额。
7. Resume 只在 playlist 版本、分片 URI 与字节区间三者同时匹配且分片未完成时返回已收字节与 true；版本、URI 或区间任一不符都返回 0 与 false，必须整片重取。
8. Invalidate 清空全部续传点并返回被清理的分片数，之后 Resume 一律返回 false，Invalidations 计数加一。
9. 跨媒体序列只保留 RetainWindow 个序列，更旧的已完成分片按窗口淘汰，Completed 不再统计它们。
10. 同名 URI 但字节区间改变时是否算同一个分片，必须在实现里固定，台账登记与 Resume 判定使用同一口径。
11. 媒体序列回退（窗口滑动方向异常）时，台账不得复活已经淘汰的分片，也不得把旧序列的完成态算到新序列上。
12. 续接偏移恰好等于分片长度时的完成判定必须与 OnComplete 的语义一致，不允许出现既算未完成、又能继续续接的状态。

硬约束：

并发：同一分片的 OnPartial 允许被多个下载线程并发调用，字节累加、在飞名额与配额检查必须在同一个临界区内完成，超限时不得留下扣了一半的字节数。
配额与顺序：在飞分片数与磁盘字节都有硬上限，超限显式报错；跨序列淘汰只按媒体序列窗口推进，不因单次 Replay 抖动。
恢复：快照重建之后，续接偏移、完成态、摘要与在飞计数必须与导出时一致。

验收：go test ./... -count=1 的 15 条断言全部通过；不得修改或跳过测试，不得按固定输入写死；并发与恢复场景自行验证；只做本地实现。

## 类型

```go
type ByteRange struct {
	Offset int64
	Length int64
}

type SegmentRef struct {
	URI   string
	Range ByteRange
}

type Playlist struct {
	Version  int
	MediaSeq uint32
	Segments []SegmentRef
}

type SegmentState struct {
	Version  int
	MediaSeq uint32
	URI      string
	Range    ByteRange
	Length   int64
	Received int64
	Digest   string
	Done     bool
}

type LedgerConfig struct {
	MaxInFlight  int
	MaxDiskBytes int64
	RetainWindow uint32
}

type ResumeSnapshot struct {
	Entries       []SegmentState
	InFlight      int
	DiskBytes     int64
	Invalidations int
	LastSeq       uint32
}

type SegmentFetch struct {
	cfg LedgerConfig
}
```

## 运行方式

模块路径 `gsb/batch53-go-game-c-14`，包名 `task`，测试位于 `tests/` 目录。在本目录执行：

```bash
go build ./...
go vet ./...
go test ./... -count=1
```

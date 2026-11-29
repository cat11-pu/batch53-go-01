# 客服录音分片落盘的原子提交与序号漂移

## 题面

客服中心的音视频通话录音在月初盘点时对不上账：同一天有三段录音被标记成完整分片，实际文件尾部却缺了半个采样帧，播放器解到结尾直接报错；服务在改名之前崩溃重启，第二天新录的片段从 000001 重新编号，把前一天的 000001 覆盖掉；磁盘告警的那天，写入接口在额度耗尽之后仍然留下一个零字节的临时文件，恢复扫描之后再也没清理掉。问题收口在 gsb/batch53-go-game-c-16 的 record_chunk_writer.go 里，包名 task，核心类型 ChunkSink，调用方按下面的签名使用：Open(dir string, policy RotatePolicy) (*ChunkSink, error)、Write(pcm []byte) error、Rotate(force bool) (ChunkInfo, error)、Sync() error、Recover(dir string) (RecoveryReport, error)、PendingBytes() int、Snapshot() SinkState、Restore(st SinkState) error、Close() error、Chunks() []ChunkInfo、NextSeq() uint32。

需要落实的行为：

1. Open 校验目录非空、ChunkFrames 为正、DiskQuota 为正，任一不满足返回 ErrInvalidPolicy；打开时扫描目录里已有的 chunk_%06d.pcm，把下一个序号定为最大序号加一，目录里没有分片时从 1 开始。
2. Write 只接受长度为 SampleFrameBytes（4 字节）整数倍的输入，否则返回 ErrPartialFrame 且不缓冲任何字节；空输入按无操作成功返回。
3. 写入先进入临时文件，PendingBytes 反映尚未提交的字节数；累计字节达到 min(ChunkFrames*4, MaxChunkBytes) 时自动提交分片。
4. 累计写入字节数超过 DiskQuota 时返回 ErrDiskQuota，既不缓冲也不产生半个分片。
5. Rotate(false) 在未达到切分阈值时返回 ErrNotReady；Rotate(true) 可以把未满阈值的分片提交；Close 提交尚未落盘的数据并关闭写入器。
6. 提交时先把临时文件刷盘，再原子改名成 chunk_%06d.pcm，返回的 ChunkInfo 里序号、字节数、帧数与落盘内容一致。
7. 分片序号一旦提交就单调递增，不得复用；NextSeq 返回下一个将要使用的序号。
8. Sync 把未提交的数据刷到磁盘，没有待提交数据时按无操作成功返回。
9. Recover 扫描目录，按 chunk_%06d.pcm 的最大序号加一定出下一个序号，把残留的 .part 临时文件截断到完整采样帧边界，并报告截断文件数与截断字节数。
10. 最后一次 Write 恰好填满分片时，再调用 Rotate 是否会产生空分片，必须在实现里固定。
11. Recover 遇到序号空洞时，是跳号继续还是补号，必须与 Open 的扫描口径一致。
12. Close 与 Rotate 并发时的双写与序号冲突，必须靠同一把锁串行化，不能出现两个分片抢同一个序号。

硬约束：

原子性：可见分片只能来自临时文件刷盘后的原子改名，任何时刻都不能让外部读到写了一半的分片；同一时刻只允许一个未提交的临时分片。
资源上限：磁盘额度与单分片字节上限都是硬限制，超限显式报错，不允许先写一部分再回滚。
恢复：快照重建之后，下一个序号、未提交字节与已提交分片列表必须与导出时一致；恢复扫描只认约定命名，不清理无关文件。

验收：go test ./... -count=1 的 15 条断言全部通过；不得修改或跳过测试，不得按固定输入写死；并发与恢复场景自行验证；只做本地实现。

## 类型

```go
const SampleFrameBytes = 4

type RotatePolicy struct {
	ChunkFrames   int
	MaxOpen       int
	MaxChunkBytes int
	DiskQuota     int64
}

type ChunkInfo struct {
	Seq    uint32
	Path   string
	Bytes  int64
	Frames int
}

type RecoveryReport struct {
	NextSeq         uint32
	RecoveredChunks int
	TruncatedFiles  int
	TruncatedBytes  int64
}

type SinkState struct {
	Seq          uint32
	PendingBytes int
	TotalBytes   int64
	TempPath     string
	Chunks       []ChunkInfo
}

type ChunkSink struct {
	dir    string
	policy RotatePolicy
}
```

## 运行方式

模块路径 `gsb/batch53-go-game-c-16`，包名 `task`，测试位于 `tests/` 目录。在本目录执行：

```bash
go build ./...
go vet ./...
go test ./... -count=1
```

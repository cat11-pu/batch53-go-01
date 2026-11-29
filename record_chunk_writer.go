package task

import "errors"

// SampleFrameBytes 是一个 16 位立体声样本帧的字节数。
const SampleFrameBytes = 4

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidPolicy = errors.New("invalid rotate policy")
	ErrPartialFrame  = errors.New("partial sample frame")
	ErrDiskQuota     = errors.New("disk quota exceeded")
	ErrNotReady      = errors.New("no pending samples to commit")
	ErrBadSnapshot   = errors.New("inconsistent sink state")
	ErrClosed        = errors.New("sink closed")
)

// RotatePolicy 配置分片帧数、同时打开分片数、单分片字节上限与磁盘额度。
type RotatePolicy struct {
	ChunkFrames   int
	MaxOpen       int
	MaxChunkBytes int
	DiskQuota     int64
}

// ChunkInfo 描述一个已经原子提交的录音分片。
type ChunkInfo struct {
	Seq    uint32
	Path   string
	Bytes  int64
	Frames int
}

// RecoveryReport 是恢复扫描的结果。
type RecoveryReport struct {
	NextSeq         uint32
	RecoveredChunks int
	TruncatedFiles  int
	TruncatedBytes  int64
}

// SinkState 是录音分片写入器的可恢复状态。
type SinkState struct {
	Seq          uint32
	PendingBytes int
	TotalBytes   int64
	TempPath     string
	Chunks       []ChunkInfo
}

// ChunkSink 把录音流切成有序分片并原子提交。
type ChunkSink struct {
	dir    string
	policy RotatePolicy
}

// Open 在目录上建立录音分片写入器。
func Open(dir string, policy RotatePolicy) (*ChunkSink, error) {
	return nil, errNotImplemented
}

// Write 追加一段录音数据。
func (s *ChunkSink) Write(pcm []byte) error {
	return errNotImplemented
}

// Rotate 提交当前临时分片，force 为真时允许提交未满阈值的分片。
func (s *ChunkSink) Rotate(force bool) (ChunkInfo, error) {
	return ChunkInfo{}, errNotImplemented
}

// Sync 把未提交的数据刷到磁盘。
func (s *ChunkSink) Sync() error {
	return errNotImplemented
}

// Recover 扫描目录，恢复序号并截断崩溃残留的临时分片。
func Recover(dir string) (RecoveryReport, error) {
	return RecoveryReport{}, errNotImplemented
}

// PendingBytes 返回尚未提交的字节数。
func (s *ChunkSink) PendingBytes() int {
	return 0
}

// Snapshot 导出一份可恢复的写入器状态。
func (s *ChunkSink) Snapshot() SinkState {
	return SinkState{}
}

// Restore 用快照整体替换当前状态。
func (s *ChunkSink) Restore(st SinkState) error {
	return errNotImplemented
}

// Close 提交未完成的分片并关闭写入器。
func (s *ChunkSink) Close() error {
	return errNotImplemented
}

// Chunks 返回已经提交的分片列表。
func (s *ChunkSink) Chunks() []ChunkInfo {
	return nil
}

// NextSeq 返回下一个分片序号。
func (s *ChunkSink) NextSeq() uint32 {
	return 0
}

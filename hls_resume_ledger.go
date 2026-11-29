package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidPlaylist = errors.New("invalid playlist")
	ErrUnknownSegment  = errors.New("segment not tracked")
	ErrBadOffset       = errors.New("invalid partial offset")
	ErrBadDigest       = errors.New("empty segment digest")
	ErrQuota           = errors.New("quota exceeded")
	ErrBadSnapshot     = errors.New("inconsistent resume snapshot")
)

// ByteRange 是一个分片的字节区间，Length 为负表示取到分片结尾。
type ByteRange struct {
	Offset int64
	Length int64
}

// SegmentRef 是 playlist 里的一个分片引用。
type SegmentRef struct {
	URI   string
	Range ByteRange
}

// Playlist 是一个媒体序列对应的分片清单。
type Playlist struct {
	Version  int
	MediaSeq uint32
	Segments []SegmentRef
}

// SegmentState 是台账里的分片下载状态。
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

// LedgerConfig 配置在飞分片数、磁盘额度与跨序列保留窗。
type LedgerConfig struct {
	MaxInFlight  int
	MaxDiskBytes int64
	RetainWindow uint32
}

// ResumeSnapshot 是续传台账的可恢复状态。
type ResumeSnapshot struct {
	Entries       []SegmentState
	InFlight      int
	DiskBytes     int64
	Invalidations int
	LastSeq       uint32
}

// SegmentFetch 维护分片下载的续传台账。
type SegmentFetch struct {
	cfg LedgerConfig
}

// NewSegmentFetch 按给定配置建立台账。
func NewSegmentFetch(cfg LedgerConfig) *SegmentFetch {
	return &SegmentFetch{cfg: cfg}
}

// Plan 把一个 playlist 登记成待下载分片并返回逐片状态。
func (l *SegmentFetch) Plan(pl Playlist, mediaSeq uint32) ([]SegmentState, error) {
	return nil, errNotImplemented
}

// OnPartial 记录一次部分下载的增量字节数。
func (l *SegmentFetch) OnPartial(seg SegmentState, n int) error {
	return errNotImplemented
}

// OnComplete 记录一个分片下载完成及其内容摘要。
func (l *SegmentFetch) OnComplete(seg SegmentState, digest string) error {
	return errNotImplemented
}

// Resume 查询一个分片是否可以续接及其已收字节数。
func (l *SegmentFetch) Resume(seg SegmentState) (int64, bool) {
	return 0, false
}

// Invalidate 作废全部续传点并返回被清理的分片数。
func (l *SegmentFetch) Invalidate(reason string) int {
	return 0
}

// InFlight 返回在飞分片数。
func (l *SegmentFetch) InFlight() int {
	return 0
}

// DiskBytes 返回台账累计已收字节数。
func (l *SegmentFetch) DiskBytes() int64 {
	return 0
}

// Completed 返回某媒体序列下已完成的分片数。
func (l *SegmentFetch) Completed(mediaSeq uint32) int {
	return 0
}

// Invalidations 返回累计作废次数。
func (l *SegmentFetch) Invalidations() int {
	return 0
}

// Snapshot 导出一份可恢复的续传台账。
func (l *SegmentFetch) Snapshot() ResumeSnapshot {
	return ResumeSnapshot{}
}

// Restore 用快照整体替换当前台账。
func (l *SegmentFetch) Restore(s ResumeSnapshot) error {
	return errNotImplemented
}

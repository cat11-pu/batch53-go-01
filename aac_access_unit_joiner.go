package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	// ErrInvalidConfig 表示容量配置不合法。
	ErrInvalidConfig = errors.New("invalid config")
	// ErrInvalidFragment 表示分片的偏移、长度或数据不自洽。
	ErrInvalidFragment = errors.New("invalid fragment")
	// ErrFragmentConflict 表示重叠区的字节与已收到的内容不一致。
	ErrFragmentConflict = errors.New("fragment conflict")
	// ErrAUSizeExceeded 表示访问单元字节数超过上限。
	ErrAUSizeExceeded = errors.New("access unit size exceeded")
	// ErrTooManyPending 表示同时在拼的访问单元数超过上限。
	ErrTooManyPending = errors.New("too many pending access units")
)

// JoinerConfig 描述重组器的容量与缺片等待时间。
type JoinerConfig struct {
	MaxAUBytes      int
	MaxPending      int
	FragmentTimeout time.Duration
}

// Fragment 是传输层送来的一个分片。
type Fragment struct {
	AUIndex uint32
	Offset  int
	Size    int
	Data    []byte
}

// AU 是一个重组完成的访问单元。
type AU struct {
	Index     uint32
	Data      []byte
	Fragments int
}

// JoinerSnapshot 是重组器的可恢复快照。
type JoinerSnapshot struct {
	NextIndex uint32
	Pending   map[uint32][]Fragment
	Assembled int
	Dropped   int
}

// JoinerStats 是重组器的累计计数。
type JoinerStats struct {
	Assembled int
	Dropped   int
	Rejected  int
	Pending   int
}

// AccessUnit 是把分片重组为完整访问单元的组装器。
type AccessUnit struct {
	cfg JoinerConfig
}

// NewAccessUnit 按配置构造组装器。
func NewAccessUnit(cfg JoinerConfig) (*AccessUnit, error) {
	return &AccessUnit{cfg: cfg}, nil
}

// PushFragment 提交一个分片。
func (j *AccessUnit) PushFragment(f Fragment) error {
	return errNotImplemented
}

// NextAU 在下一个序号已拼满时返回完整访问单元。
func (j *AccessUnit) NextAU() (AU, bool) {
	return AU{}, false
}

// SetFragmentTimeout 设置缺片等待时间。
func (j *AccessUnit) SetFragmentTimeout(d time.Duration) error {
	return errNotImplemented
}

// Tick 处理到期挂起，返回本次整单元丢弃的数量。
func (j *AccessUnit) Tick(now time.Time) int {
	return 0
}

// DropUntil 丢弃序号小于 auIndex 的待拼单元，返回丢弃数量。
func (j *AccessUnit) DropUntil(auIndex uint32) int {
	return 0
}

// Pending 返回正在拼装的单元数。
func (j *AccessUnit) Pending() int {
	return 0
}

// Snapshot 导出组装器状态。
func (j *AccessUnit) Snapshot() JoinerSnapshot {
	return JoinerSnapshot{}
}

// Restore 用快照覆盖组装器状态。
func (j *AccessUnit) Restore(s JoinerSnapshot) error {
	return errNotImplemented
}

// SetLimits 重设单元字节上限与同时在拼单元数上限。
func (j *AccessUnit) SetLimits(maxAUBytes, maxPending int) error {
	return errNotImplemented
}

// Stats 返回累计计数。
func (j *AccessUnit) Stats() JoinerStats {
	return JoinerStats{}
}

// Reset 清空待拼状态与累计计数。
func (j *AccessUnit) Reset() error {
	return errNotImplemented
}

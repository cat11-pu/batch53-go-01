package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidLength      = errors.New("invalid mapping length")
	ErrBadRange           = errors.New("mapping outside host range")
	ErrReservedRange      = errors.New("mapping hits host reserved range")
	ErrOverlap            = errors.New("mapping overlaps committed range")
	ErrOwnerLimit         = errors.New("owner length limit exceeded")
	ErrNoReservation      = errors.New("reservation not found")
	ErrReservationExpired = errors.New("reservation expired")
	ErrNoSpace            = errors.New("no aligned gap available")
	ErrNotFound           = errors.New("mapping not found")
)

// IDRange 是宿主侧的一段区间。
type IDRange struct {
	Start  uint64
	Length uint64
}

// IdMap 是一段容器 id 到宿主 id 的映射。
type IdMap struct {
	ContainerID uint64
	HostID      uint64
	Length      uint64
}

// Config 是映射分配器的参数。
type Config struct {
	MinID        uint64
	MaxID        uint64
	HostReserved []IDRange
	PerOwnerMax  uint64
	ReserveTTL   time.Duration
	Now          func() time.Time
}

// Allocator 分配并校验 subuid/subgid 映射区间。
type Allocator struct {
	cfg Config
}

// NewAllocator 构造映射分配器。
func NewAllocator(cfg Config) *Allocator {
	return &Allocator{cfg: cfg}
}

// Reserve 预占一段映射，返回尚未提交的映射。
func (a *Allocator) Reserve(owner string, length uint64) (IdMap, error) {
	return IdMap{}, errNotImplemented
}

// Map 提交一段已预占的映射。
func (a *Allocator) Map(owner string, m IdMap) error {
	return errNotImplemented
}

// Release 撤销一段已提交的映射。
func (a *Allocator) Release(m IdMap) error {
	return errNotImplemented
}

// Check 校验一段映射是否可提交。
func (a *Allocator) Check(m IdMap) error {
	return errNotImplemented
}

// Overlaps 返回与给定映射重叠的已提交映射。
func (a *Allocator) Overlaps(m IdMap) ([]IdMap, error) {
	return nil, errNotImplemented
}

// Used 返回 owner 已提交映射的总长度。
func (a *Allocator) Used(owner string) uint64 {
	return 0
}

// Explain 返回 subuid 格式的映射描述。
func (a *Allocator) Explain(m IdMap) string {
	return ""
}

// Maps 返回 owner 已提交的映射。
func (a *Allocator) Maps(owner string) []IdMap {
	return nil
}

// Expire 回收已过期的预留。
func (a *Allocator) Expire(now time.Time) []IdMap {
	return nil
}

// Limit 返回 owner 的长度上限。
func (a *Allocator) Limit(owner string) uint64 {
	return 0
}

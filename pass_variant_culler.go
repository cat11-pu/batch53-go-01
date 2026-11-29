package task

import (
	"errors"
	"sync"
)

// 未完成实现时统一返回的错误；补齐实现后所有导出方法都应改写为真实语义。
var errNotImplemented = errors.New("not implemented")

// 对外错误码，测试与题面引用同一批名字。
var (
	ErrInvalidInput      = errors.New("invalid input")
	ErrDuplicateMaterial = errors.New("duplicate material")
	ErrUnknownMaterial   = errors.New("unknown material")
	ErrUnknownPass       = errors.New("unknown pass")
	ErrUnknownVariant    = errors.New("unknown variant")
	ErrRefUnderflow      = errors.New("variant reference underflow")
	ErrCapacity          = errors.New("variant cache full")
	ErrScanBudget        = errors.New("cull scan budget exhausted")
	ErrInvalidSnapshot   = errors.New("invalid snapshot")
)

// VariantKey 是材质与变体序号的组合键。
type VariantKey struct {
	Material uint32
	Variant  uint32
}

// VariantRef 描述一个被裁剪回收的变体。
type VariantRef struct {
	Key VariantKey
}

// VariantConfig 是缓存与扫描预算的配置；零值字段按默认值处理。
type VariantConfig struct {
	MaxCached  int
	ScanBudget int
	MaxPasses  int
}

// VariantStats 汇总当前掩码与缓存状态。
type VariantStats struct {
	Registered int
	Cached     int
	Passes     int
	Culled     int
	Evicted    int
	Recompiles int
}

// VariantMask 维护材质变体的缓存位图与各渲染通道的使用掩码。
type VariantMask struct {
	cfg VariantConfig
	mu  sync.RWMutex
}

// NewVariantMask 建立一张空的变体掩码表。
func NewVariantMask(cfg VariantConfig) *VariantMask {
	return &VariantMask{cfg: cfg}
}

// RegisterMaterial 登记材质与其变体序号集合。
func (v *VariantMask) RegisterMaterial(id uint32, variants []uint32) error {
	return errNotImplemented
}

// SetPassMask 设置某个渲染通道的变体使用掩码。
func (v *VariantMask) SetPassMask(passID uint32, mask uint64) error {
	return errNotImplemented
}

// AcquireVariant 取得变体的缓存槽并累加引用计数。
func (v *VariantMask) AcquireVariant(key VariantKey) (uint32, error) {
	return 0, errNotImplemented
}

// ReleaseVariant 归还一次变体引用。
func (v *VariantMask) ReleaseVariant(key VariantKey) error {
	return errNotImplemented
}

// Cull 回收既无外部引用又不在任何通道掩码中的变体。
func (v *VariantMask) Cull() ([]VariantRef, error) {
	return nil, errNotImplemented
}

// Invalidate 标记某个材质的全部变体需要重编译。
func (v *VariantMask) Invalidate(materialID uint32) error {
	return errNotImplemented
}

// Snapshot 导出每个材质当前仍驻留缓存的变体位图。
func (v *VariantMask) Snapshot() map[uint32]uint64 {
	return nil
}

// Restore 用导出的位图整体替换缓存驻留状态。
func (v *VariantMask) Restore(snap map[uint32]uint64) error {
	return errNotImplemented
}

// Stats 返回当前统计计数。
func (v *VariantMask) Stats() VariantStats {
	return VariantStats{}
}

// RefCount 返回某个变体当前的引用计数。
func (v *VariantMask) RefCount(key VariantKey) int {
	return 0
}

// PendingRecompiles 返回待重编译的材质号，升序。
func (v *VariantMask) PendingRecompiles() []uint32 {
	return nil
}

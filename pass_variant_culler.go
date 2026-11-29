package task

import (
	"errors"
	"math/bits"
	"sort"
	"sync"
)

const (
	defaultMaxCached  = 64
	defaultScanBudget = 64
	defaultMaxPasses  = 64
)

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

	registered      map[uint32]uint64
	registeredUnion uint64
	resident        map[uint32]uint64
	refs            map[VariantKey]int
	passMasks       []uint64
	passUnion       uint64
	activePasses    int
	pending         map[uint32]struct{}
	cached          int
	culled          int
	evicted         int
	recompiles      int
}

// NewVariantMask 建立一张空的变体掩码表。
func NewVariantMask(cfg VariantConfig) *VariantMask {
	if cfg.MaxCached <= 0 {
		cfg.MaxCached = defaultMaxCached
	}
	if cfg.ScanBudget <= 0 {
		cfg.ScanBudget = defaultScanBudget
	}
	if cfg.MaxPasses <= 0 {
		cfg.MaxPasses = defaultMaxPasses
	}
	return &VariantMask{
		cfg:        cfg,
		registered: make(map[uint32]uint64),
		resident:   make(map[uint32]uint64),
		refs:       make(map[VariantKey]int),
		passMasks:  make([]uint64, cfg.MaxPasses),
		pending:    make(map[uint32]struct{}),
	}
}

// RegisterMaterial 登记材质与其变体序号集合。
func (v *VariantMask) RegisterMaterial(id uint32, variants []uint32) error {
	if id == 0 || len(variants) == 0 {
		return ErrInvalidInput
	}

	var mask uint64
	for _, variant := range variants {
		if variant >= 64 {
			return ErrInvalidInput
		}
		bit := uint64(1) << variant
		if mask&bit != 0 {
			return ErrInvalidInput
		}
		mask |= bit
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if _, exists := v.registered[id]; exists {
		return ErrDuplicateMaterial
	}
	if len(variants) > v.cfg.MaxCached-v.cached {
		return ErrCapacity
	}

	v.registered[id] = mask
	v.registeredUnion |= mask
	v.resident[id] = mask
	v.cached += len(variants)
	return nil
}

// SetPassMask 设置某个渲染通道的变体使用掩码。
func (v *VariantMask) SetPassMask(passID uint32, mask uint64) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if uint64(passID) >= uint64(len(v.passMasks)) {
		return ErrUnknownPass
	}
	if mask&^v.registeredUnion != 0 {
		return ErrInvalidInput
	}

	oldMask := v.passMasks[passID]
	v.passMasks[passID] = mask
	v.passUnion = (v.passUnion &^ oldMask) | mask
	if oldMask == 0 && mask != 0 {
		v.activePasses++
	} else if oldMask != 0 && mask == 0 {
		v.activePasses--
	}
	return nil
}

// AcquireVariant 取得变体的缓存槽并累加引用计数。
func (v *VariantMask) AcquireVariant(key VariantKey) (uint32, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	materialMask, exists := v.registered[key.Material]
	if !exists || key.Variant >= 64 {
		return 0, ErrUnknownVariant
	}
	bit := uint64(1) << key.Variant
	if materialMask&bit == 0 {
		return 0, ErrUnknownVariant
	}

	if v.resident[key.Material]&bit == 0 {
		if v.cached >= v.cfg.MaxCached {
			candidate, ok := v.firstEvictableLocked()
			if !ok {
				return 0, ErrCapacity
			}
			v.removeResidentLocked(candidate)
			v.evicted++
		}
		v.resident[key.Material] |= bit
		v.cached++
	}

	v.refs[key]++
	return key.Variant, nil
}

// ReleaseVariant 归还一次变体引用。
func (v *VariantMask) ReleaseVariant(key VariantKey) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	materialMask, exists := v.registered[key.Material]
	if !exists || key.Variant >= 64 || materialMask&(uint64(1)<<key.Variant) == 0 {
		return ErrUnknownVariant
	}
	count := v.refs[key]
	if count <= 0 {
		return ErrRefUnderflow
	}
	if count == 1 {
		delete(v.refs, key)
	} else {
		v.refs[key] = count - 1
	}
	return nil
}

// Cull 回收既无外部引用又不在任何通道掩码中的变体。
func (v *VariantMask) Cull() ([]VariantRef, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	keys := v.sortedResidentKeysLocked()
	limit := v.cfg.ScanBudget
	if limit > len(keys) {
		limit = len(keys)
	}

	culled := make([]VariantRef, 0)
	for i := 0; i < limit; i++ {
		key := keys[i]
		bit := uint64(1) << key.Variant
		if v.refs[key] != 0 || v.passUnion&bit != 0 {
			continue
		}
		v.removeResidentLocked(key)
		v.culled++
		culled = append(culled, VariantRef{Key: key})
	}

	if len(keys) > limit {
		return culled, ErrScanBudget
	}
	return culled, nil
}

// Invalidate 标记某个材质的全部变体需要重编译。
func (v *VariantMask) Invalidate(materialID uint32) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if _, exists := v.registered[materialID]; !exists {
		return ErrUnknownMaterial
	}
	if _, exists := v.pending[materialID]; !exists {
		v.pending[materialID] = struct{}{}
		v.recompiles++
	}
	return nil
}

// Snapshot 导出每个材质当前仍驻留缓存的变体位图。
func (v *VariantMask) Snapshot() map[uint32]uint64 {
	v.mu.RLock()
	defer v.mu.RUnlock()

	snap := make(map[uint32]uint64, len(v.registered))
	for materialID := range v.registered {
		snap[materialID] = v.resident[materialID]
	}
	return snap
}

// Restore 用导出的位图整体替换缓存驻留状态。
func (v *VariantMask) Restore(snap map[uint32]uint64) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	resident := make(map[uint32]uint64)
	total := 0
	for materialID, mask := range snap {
		materialMask, exists := v.registered[materialID]
		if !exists || mask&^materialMask != 0 {
			return ErrInvalidSnapshot
		}
		count := bits.OnesCount64(mask)
		total += count
		if mask != 0 {
			resident[materialID] = mask
		}
	}
	if total > v.cfg.MaxCached {
		return ErrCapacity
	}

	v.resident = resident
	v.cached = total
	v.refs = make(map[VariantKey]int)
	return nil
}

// Stats 返回当前统计计数。
func (v *VariantMask) Stats() VariantStats {
	v.mu.RLock()
	defer v.mu.RUnlock()

	return VariantStats{
		Registered: len(v.registered),
		Cached:     v.cached,
		Passes:     v.activePasses,
		Culled:     v.culled,
		Evicted:    v.evicted,
		Recompiles: v.recompiles,
	}
}

// RefCount 返回某个变体当前的引用计数。
func (v *VariantMask) RefCount(key VariantKey) int {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.refs[key]
}

// PendingRecompiles 返回待重编译的材质号，升序。
func (v *VariantMask) PendingRecompiles() []uint32 {
	v.mu.RLock()
	defer v.mu.RUnlock()

	materials := make([]uint32, 0, len(v.pending))
	for materialID := range v.pending {
		materials = append(materials, materialID)
	}
	sort.Slice(materials, func(i, j int) bool {
		return materials[i] < materials[j]
	})
	return materials
}

func (v *VariantMask) sortedResidentKeysLocked() []VariantKey {
	materials := make([]uint32, 0, len(v.resident))
	for materialID, mask := range v.resident {
		if mask != 0 {
			materials = append(materials, materialID)
		}
	}
	sort.Slice(materials, func(i, j int) bool {
		return materials[i] < materials[j]
	})

	keys := make([]VariantKey, 0, v.cached)
	for _, materialID := range materials {
		mask := v.resident[materialID]
		for mask != 0 {
			variant := uint32(bits.TrailingZeros64(mask))
			keys = append(keys, VariantKey{Material: materialID, Variant: variant})
			mask &= mask - 1
		}
	}
	return keys
}

func (v *VariantMask) firstEvictableLocked() (VariantKey, bool) {
	for _, key := range v.sortedResidentKeysLocked() {
		bit := uint64(1) << key.Variant
		if v.refs[key] == 0 && v.passUnion&bit == 0 {
			return key, true
		}
	}
	return VariantKey{}, false
}

func (v *VariantMask) removeResidentLocked(key VariantKey) {
	mask := v.resident[key.Material] &^ (uint64(1) << key.Variant)
	if mask == 0 {
		delete(v.resident, key.Material)
	} else {
		v.resident[key.Material] = mask
	}
	delete(v.refs, key)
	v.cached--
}

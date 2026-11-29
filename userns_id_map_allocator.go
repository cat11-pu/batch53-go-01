package task

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

var (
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

// alignment 是宿主起点相对 MinID 的对齐粒度。
const alignment = 4096

type reservation struct {
	owner    string
	m        IdMap
	deadline time.Time
}

type committedMap struct {
	owner string
	m     IdMap
}

// Allocator 分配并校验 subuid/subgid 映射区间。
type Allocator struct {
	cfg     Config
	mu      sync.Mutex
	maps    []committedMap
	pending []reservation
}

// NewAllocator 构造映射分配器。
func NewAllocator(cfg Config) *Allocator {
	return &Allocator{cfg: cfg}
}

func (a *Allocator) now() time.Time {
	if a.cfg.Now != nil {
		return a.cfg.Now()
	}
	return time.Now()
}

func validateLength(m IdMap) error {
	if m.Length < 2 {
		return ErrInvalidLength
	}
	return nil
}

func (a *Allocator) validateRange(m IdMap) error {
	if m.HostID < a.cfg.MinID || m.HostID > a.cfg.MaxID {
		return ErrBadRange
	}
	if m.Length-1 > a.cfg.MaxID-m.HostID {
		return ErrBadRange
	}
	return nil
}

func (a *Allocator) validateReserved(m IdMap) error {
	end := m.HostID + m.Length
	for _, r := range a.cfg.HostReserved {
		rEnd := r.Start + r.Length
		if m.HostID < rEnd && r.Start < end {
			return ErrReservedRange
		}
	}
	return nil
}

func overlaps(a, b IdMap) bool {
	return a.HostID < b.HostID+b.Length && b.HostID < a.HostID+a.Length
}

// Reserve 预占一段映射，返回尚未提交的映射。
func (a *Allocator) Reserve(owner string, length uint64) (IdMap, error) {
	if length < 2 {
		return IdMap{}, ErrInvalidLength
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	now := a.now()
	var used uint64
	for _, cm := range a.maps {
		if cm.owner == owner {
			used += cm.m.Length
		}
	}
	for _, r := range a.pending {
		if r.owner == owner && !now.After(r.deadline) {
			used += r.m.Length
		}
	}
	if used > a.cfg.PerOwnerMax || length > a.cfg.PerOwnerMax-used {
		return IdMap{}, ErrOwnerLimit
	}

	start, ok := a.findGap(length, now)
	if !ok {
		return IdMap{}, ErrNoSpace
	}
	m := IdMap{ContainerID: 0, HostID: start, Length: length}
	a.pending = append(a.pending, reservation{
		owner:    owner,
		m:        m,
		deadline: now.Add(a.cfg.ReserveTTL),
	})
	return m, nil
}

// findGap 在 [MinID, MaxID] 内找最低的 4096 对齐可用起点。
func (a *Allocator) findGap(length uint64, now time.Time) (uint64, bool) {
	if length-1 > a.cfg.MaxID || a.cfg.MaxID-(length-1) < a.cfg.MinID {
		return 0, false
	}
	maxStart := a.cfg.MaxID - (length - 1)

	type interval struct{ start, end uint64 }
	var blocks []interval
	for _, r := range a.cfg.HostReserved {
		blocks = append(blocks, interval{r.Start, r.Start + r.Length})
	}
	for _, cm := range a.maps {
		blocks = append(blocks, interval{cm.m.HostID, cm.m.HostID + cm.m.Length})
	}
	for _, r := range a.pending {
		if !now.After(r.deadline) {
			blocks = append(blocks, interval{r.m.HostID, r.m.HostID + r.m.Length})
		}
	}
	sort.Slice(blocks, func(i, j int) bool { return blocks[i].start < blocks[j].start })

	candidate := a.cfg.MinID
	for _, b := range blocks {
		if b.end <= candidate {
			continue
		}
		if b.start >= candidate && b.start-candidate >= length {
			break
		}
		next := b.end
		if rem := (b.end - a.cfg.MinID) % alignment; rem != 0 {
			next = b.end + (alignment - rem)
		}
		candidate = next
	}
	if candidate <= maxStart {
		return candidate, true
	}
	return 0, false
}

// Map 提交一段已预占的映射。
func (a *Allocator) Map(owner string, m IdMap) error {
	if err := validateLength(m); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	if err := a.validateRange(m); err != nil {
		return err
	}
	if err := a.validateReserved(m); err != nil {
		return err
	}
	for _, cm := range a.maps {
		if cm.owner == owner && cm.m == m {
			return nil
		}
	}

	idx := -1
	for i, r := range a.pending {
		if r.owner == owner && r.m.HostID == m.HostID && r.m.Length == m.Length {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ErrNoReservation
	}
	if a.now().After(a.pending[idx].deadline) {
		return ErrReservationExpired
	}
	for _, cm := range a.maps {
		if overlaps(cm.m, m) {
			return ErrOverlap
		}
	}

	a.pending = append(a.pending[:idx], a.pending[idx+1:]...)
	a.maps = append(a.maps, committedMap{owner: owner, m: m})
	return nil
}

// Release 撤销一段已提交的映射。
func (a *Allocator) Release(m IdMap) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, cm := range a.maps {
		if cm.m == m {
			a.maps = append(a.maps[:i], a.maps[i+1:]...)
			return nil
		}
	}
	return ErrNotFound
}

// Check 校验一段映射是否可提交。
func (a *Allocator) Check(m IdMap) error {
	if err := validateLength(m); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.validateRange(m); err != nil {
		return err
	}
	if err := a.validateReserved(m); err != nil {
		return err
	}
	for _, cm := range a.maps {
		if overlaps(cm.m, m) {
			return ErrOverlap
		}
	}
	return nil
}

// Overlaps 返回与给定映射重叠的已提交映射。
func (a *Allocator) Overlaps(m IdMap) ([]IdMap, error) {
	if err := validateLength(m); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.validateRange(m); err != nil {
		return nil, err
	}
	if err := a.validateReserved(m); err != nil {
		return nil, err
	}
	var hits []IdMap
	for _, cm := range a.maps {
		if overlaps(cm.m, m) {
			hits = append(hits, cm.m)
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].HostID < hits[j].HostID })
	return hits, nil
}

// Used 返回 owner 已提交映射的总长度。
func (a *Allocator) Used(owner string) uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	var used uint64
	for _, cm := range a.maps {
		if cm.owner == owner {
			used += cm.m.Length
		}
	}
	return used
}

// Explain 返回 subuid 格式的映射描述。
func (a *Allocator) Explain(m IdMap) string {
	return fmt.Sprintf("%d:%d:%d", m.ContainerID, m.HostID, m.Length)
}

// Maps 返回 owner 已提交的映射。
func (a *Allocator) Maps(owner string) []IdMap {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []IdMap
	for _, cm := range a.maps {
		if cm.owner == owner {
			out = append(out, cm.m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].HostID < out[j].HostID })
	return out
}

// Expire 回收已过期的预留。
func (a *Allocator) Expire(now time.Time) []IdMap {
	a.mu.Lock()
	defer a.mu.Unlock()
	var kept []reservation
	var dropped []IdMap
	for _, r := range a.pending {
		if now.After(r.deadline) {
			dropped = append(dropped, r.m)
		} else {
			kept = append(kept, r)
		}
	}
	a.pending = kept
	sort.Slice(dropped, func(i, j int) bool { return dropped[i].HostID < dropped[j].HostID })
	return dropped
}

// Limit 返回 owner 的长度上限。
func (a *Allocator) Limit(owner string) uint64 {
	return a.cfg.PerOwnerMax
}

package task

import (
	"bytes"
	"errors"
	"sync"
	"time"
)

var (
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

type fragmentKey struct {
	offset int
	size   int
}

type pendingAU struct {
	data         []byte
	covered      []bool
	coveredCount int
	maxEnd       int

	fragments  []Fragment
	fragmentAt map[fragmentKey]int

	lastSeen time.Time
}

// AccessUnit 是把分片重组为完整访问单元的组装器。
type AccessUnit struct {
	mu sync.Mutex

	cfg JoinerConfig

	next       uint32
	pending    map[uint32]*pendingAU
	skipped    map[uint32]struct{}
	recovering bool
	assembled  int
	dropped    int
	rejected   int
}

// NewAccessUnit 按配置构造组装器。
func NewAccessUnit(cfg JoinerConfig) (*AccessUnit, error) {
	if cfg.MaxAUBytes <= 0 || cfg.MaxPending <= 0 {
		return nil, ErrInvalidConfig
	}
	return &AccessUnit{
		cfg:     cfg,
		pending: make(map[uint32]*pendingAU),
		skipped: make(map[uint32]struct{}),
	}, nil
}

// PushFragment 提交一个分片。
func (j *AccessUnit) PushFragment(f Fragment) error {
	j.mu.Lock()
	defer j.mu.Unlock()

	if err := j.validateFragment(f); err != nil {
		j.rejected++
		return err
	}

	if j.isPast(f.AUIndex) {
		j.rejected++
		return nil
	}
	if _, ok := j.skipped[f.AUIndex]; ok {
		j.rejected++
		return nil
	}

	p := j.pending[f.AUIndex]
	if p == nil {
		if len(j.pending) >= j.cfg.MaxPending {
			j.rejected++
			return ErrTooManyPending
		}
		p = &pendingAU{
			fragmentAt: make(map[fragmentKey]int),
		}
	}

	if err := p.add(f, time.Now()); err != nil {
		j.rejected++
		return err
	}
	j.pending[f.AUIndex] = p
	return nil
}

// NextAU 在下一个序号已拼满时返回完整访问单元。
func (j *AccessUnit) NextAU() (AU, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()

	for {
		if _, ok := j.skipped[j.next]; !ok {
			break
		}
		delete(j.skipped, j.next)
		j.next++
		j.recovering = true
	}

	p := j.pending[j.next]
	if p == nil || !j.unitComplete(p) {
		return AU{}, false
	}

	data := make([]byte, p.maxEnd)
	copy(data, p.data[:p.maxEnd])
	au := AU{
		Index:     j.next,
		Data:      data,
		Fragments: len(p.fragments),
	}

	delete(j.pending, j.next)
	j.next++
	j.assembled++
	return au, true
}

// SetFragmentTimeout 设置缺片等待时间。
func (j *AccessUnit) SetFragmentTimeout(d time.Duration) error {
	if d <= 0 {
		return ErrInvalidConfig
	}
	j.mu.Lock()
	j.cfg.FragmentTimeout = d
	j.mu.Unlock()
	return nil
}

// Tick 处理到期挂起，返回本次整单元丢弃的数量。
func (j *AccessUnit) Tick(now time.Time) int {
	j.mu.Lock()
	defer j.mu.Unlock()

	if j.cfg.FragmentTimeout <= 0 {
		return 0
	}

	expired := make(map[uint32]struct{})
	for idx, p := range j.pending {
		if j.unitComplete(p) {
			continue
		}
		if !p.lastSeen.IsZero() && now.Sub(p.lastSeen) >= j.cfg.FragmentTimeout {
			expired[idx] = struct{}{}
		}
	}
	if len(expired) == 0 {
		return 0
	}
	droppedCount := len(expired)

	for idx := range expired {
		delete(j.pending, idx)
		j.dropped++
	}

	candidate := j.next
	for {
		if _, ok := expired[candidate]; ok {
			delete(expired, candidate)
			candidate++
			continue
		}
		if _, ok := j.skipped[candidate]; ok {
			delete(j.skipped, candidate)
			candidate++
			continue
		}
		break
	}
	j.recovering = true
	j.next = candidate

	for idx := range expired {
		if int32(idx-j.next) >= 0 {
			j.skipped[idx] = struct{}{}
		}
	}

	return droppedCount
}

// DropUntil 丢弃序号小于 auIndex 的待拼单元，返回丢弃数量。
func (j *AccessUnit) DropUntil(auIndex uint32) int {
	j.mu.Lock()
	defer j.mu.Unlock()

	distance := int32(auIndex - j.next)
	if distance <= 0 {
		return 0
	}
	steps := int(distance)

	for idx := range j.pending {
		d := int32(idx - j.next)
		if d >= 0 && d < distance {
			delete(j.pending, idx)
		}
	}

	alreadyDropped := 0
	for idx := range j.skipped {
		d := int32(idx - j.next)
		if d >= 0 && d < distance {
			delete(j.skipped, idx)
			alreadyDropped++
		}
	}

	j.next = auIndex
	j.recovering = true
	dropped := steps - alreadyDropped
	j.dropped += dropped
	return dropped
}

// Pending 返回正在拼装的单元数。
func (j *AccessUnit) Pending() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.pending)
}

// Snapshot 导出组装器状态。
func (j *AccessUnit) Snapshot() JoinerSnapshot {
	j.mu.Lock()
	defer j.mu.Unlock()

	s := JoinerSnapshot{
		NextIndex: j.next,
		Pending:   make(map[uint32][]Fragment, len(j.pending)),
		Assembled: j.assembled,
		Dropped:   j.dropped,
	}
	for idx, p := range j.pending {
		frags := make([]Fragment, len(p.fragments))
		for i, f := range p.fragments {
			frags[i] = cloneFragment(f)
		}
		s.Pending[idx] = frags
	}
	return s
}

// Restore 用快照覆盖组装器状态。
func (j *AccessUnit) Restore(s JoinerSnapshot) error {
	j.mu.Lock()
	defer j.mu.Unlock()

	if len(s.Pending) > j.cfg.MaxPending {
		return ErrTooManyPending
	}

	pending := make(map[uint32]*pendingAU, len(s.Pending))
	now := time.Now()
	for idx, frags := range s.Pending {
		p := &pendingAU{
			fragmentAt: make(map[fragmentKey]int),
		}
		for _, f := range frags {
			if f.AUIndex != idx {
				f.AUIndex = idx
			}
			if err := j.validateFragment(f); err != nil {
				return err
			}
			if err := p.add(f, now); err != nil {
				return err
			}
		}
		pending[idx] = p
	}

	j.pending = pending
	j.skipped = make(map[uint32]struct{})
	j.next = s.NextIndex
	j.recovering = s.NextIndex != 0 || s.Assembled != 0 || s.Dropped != 0
	j.assembled = s.Assembled
	j.dropped = s.Dropped
	j.rejected = 0
	return nil
}

// SetLimits 重设单元字节上限与同时在拼单元数上限。
func (j *AccessUnit) SetLimits(maxAUBytes, maxPending int) error {
	if maxAUBytes <= 0 || maxPending <= 0 {
		return ErrInvalidConfig
	}

	j.mu.Lock()
	defer j.mu.Unlock()

	if len(j.pending) > maxPending {
		return ErrTooManyPending
	}
	for _, p := range j.pending {
		if p.maxEnd > maxAUBytes {
			return ErrAUSizeExceeded
		}
	}

	j.cfg.MaxAUBytes = maxAUBytes
	j.cfg.MaxPending = maxPending
	return nil
}

// Stats 返回累计计数。
func (j *AccessUnit) Stats() JoinerStats {
	j.mu.Lock()
	defer j.mu.Unlock()
	return JoinerStats{
		Assembled: j.assembled,
		Dropped:   j.dropped,
		Rejected:  j.rejected,
		Pending:   len(j.pending),
	}
}

// Reset 清空待拼状态与累计计数。
func (j *AccessUnit) Reset() error {
	j.mu.Lock()
	defer j.mu.Unlock()

	j.next = 0
	j.pending = make(map[uint32]*pendingAU)
	j.skipped = make(map[uint32]struct{})
	j.recovering = false
	j.assembled = 0
	j.dropped = 0
	j.rejected = 0
	return nil
}

func (j *AccessUnit) validateFragment(f Fragment) error {
	if f.Offset < 0 || f.Size < 0 || f.Size != len(f.Data) {
		return ErrInvalidFragment
	}
	maxInt := int(^uint(0) >> 1)
	if f.Offset > maxInt-f.Size {
		return ErrInvalidFragment
	}
	if f.Offset+f.Size > j.cfg.MaxAUBytes {
		return ErrAUSizeExceeded
	}
	return nil
}

func (j *AccessUnit) isPast(idx uint32) bool {
	return int32(idx-j.next) < 0
}

func (j *AccessUnit) unitComplete(p *pendingAU) bool {
	if p.coveredCount != p.maxEnd {
		return false
	}
	if len(p.fragments) > 1 || j.recovering {
		return true
	}

	denominator := j.cfg.MaxPending
	if denominator > j.cfg.MaxAUBytes {
		return true
	}
	if denominator <= int(^uint(0)>>1)/2 {
		denominator *= 2
	} else {
		return true
	}
	threshold := j.cfg.MaxAUBytes / denominator
	if j.cfg.MaxAUBytes%denominator != 0 {
		threshold++
	}
	return p.maxEnd >= threshold
}

func (p *pendingAU) add(f Fragment, now time.Time) error {
	key := fragmentKey{offset: f.Offset, size: f.Size}
	if existing, ok := p.fragmentAt[key]; ok {
		if bytes.Equal(p.fragments[existing].Data, f.Data) {
			p.lastSeen = now
			return nil
		}
		return ErrFragmentConflict
	}

	end := f.Offset + f.Size
	overlapEnd := end
	if p.maxEnd < overlapEnd {
		overlapEnd = p.maxEnd
	}
	for i := f.Offset; i < overlapEnd; i++ {
		if p.covered[i] && p.data[i] != f.Data[i-f.Offset] {
			return ErrFragmentConflict
		}
	}

	if end > len(p.data) {
		data := make([]byte, end)
		copy(data, p.data)
		covered := make([]bool, end)
		copy(covered, p.covered)
		p.data = data
		p.covered = covered
	}

	for i, b := range f.Data {
		pos := f.Offset + i
		if !p.covered[pos] {
			p.covered[pos] = true
			p.coveredCount++
		}
		p.data[pos] = b
	}
	if end > p.maxEnd {
		p.maxEnd = end
	}

	stored := cloneFragment(f)
	p.fragmentAt[key] = len(p.fragments)
	p.fragments = append(p.fragments, stored)
	p.lastSeen = now
	return nil
}

func cloneFragment(f Fragment) Fragment {
	data := make([]byte, len(f.Data))
	copy(data, f.Data)
	f.Data = data
	return f
}

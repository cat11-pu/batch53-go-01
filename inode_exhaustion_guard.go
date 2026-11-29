package task

import (
	"errors"
	"sort"
	"sync"
	"time"
)

var (
	ErrUnknownSubtree = errors.New("unknown subtree")
	ErrInvalidCount   = errors.New("invalid count")
	ErrQuotaExhausted = errors.New("inode quota exhausted")
	ErrNoSamples      = errors.New("no usage samples")
	ErrNotTemporary   = errors.New("not a temporary directory")
	ErrNoProgress     = errors.New("nothing reclaimed")
)

// Level 是子树 inode 用量的分级判定。
type Level int

const (
	// LevelOK 表示用量正常。
	LevelOK Level = iota
	// LevelWarn 表示越过预警阈值，仍允许创建。
	LevelWarn
	// LevelDeny 表示越过拒绝阈值，进入前置拒绝。
	LevelDeny
)

// Config 是 inode 防护的参数。
type Config struct {
	WarnRatio float64
	DenyRatio float64
	Window    int
	Now       func() time.Time
}

// InodeBudget 是一个子树的容量与用量快照。
type InodeBudget struct {
	Sub    string
	Cap    uint64
	Used   uint64
	WarnAt uint64
	DenyAt uint64
}

// tempLease 记录临时目录的保留期到期时刻。
type tempLease struct {
	expiresAt time.Time
}

// usageSample 是某一时刻的用量样本，用于创建速率平滑。
type usageSample struct {
	at   time.Time
	used uint64
}

// subtree 是单个子树的账本，所有字段只允许在 Guard.mu 下访问。
type subtree struct {
	capacity uint64
	used     uint64
	// charges 按目录记录最近一次上报的 inode 数，重复上报覆盖而非累加。
	charges map[string]int64
	// temps 是受保留期保护的临时目录租约。
	temps map[string]tempLease
	// samples 是最近窗口内的用量样本。
	samples []usageSample
	// drifts 记录回读值低于记账值的漂移次数。
	drifts int
}

// Guard 跟踪多个子树的 inode 用量并预测耗尽时间。
type Guard struct {
	mu   sync.Mutex
	cfg  Config
	subs map[string]*subtree
}

// NewGuard 构造 inode 防护。
func NewGuard(cfg Config) *Guard {
	return &Guard{
		cfg:  cfg,
		subs: map[string]*subtree{},
	}
}

func (g *Guard) now() time.Time {
	if g.cfg.Now != nil {
		return g.cfg.Now()
	}
	return time.Now()
}

func (g *Guard) thresholds(capacity uint64) (warnAt, denyAt uint64) {
	return uint64(float64(capacity) * g.cfg.WarnRatio),
		uint64(float64(capacity) * g.cfg.DenyRatio)
}

func (s *subtree) level(warnAt, denyAt uint64) Level {
	switch {
	case s.used >= denyAt:
		return LevelDeny
	case s.used >= warnAt:
		return LevelWarn
	default:
		return LevelOK
	}
}

// recordSample 追加用量样本，窗口满时丢弃最旧样本；
// 回读/回收造成的负增量在速率计算时夹零，并记一次漂移。
func (g *Guard) recordSample(s *subtree) {
	if len(s.samples) > 0 && s.used < s.samples[len(s.samples)-1].used {
		s.drifts++
	}
	s.samples = append(s.samples, usageSample{at: g.now(), used: s.used})
	if g.cfg.Window > 0 && len(s.samples) > g.cfg.Window {
		s.samples = s.samples[len(s.samples)-g.cfg.Window:]
	}
}

// Budget 登记子树的 inode 容量。
func (g *Guard) Budget(sub string, inodes uint64) error {
	if inodes == 0 {
		return ErrInvalidCount
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.subs[sub]
	if st == nil {
		st = &subtree{
			charges: map[string]int64{},
			temps:   map[string]tempLease{},
		}
		g.subs[sub] = st
	}
	st.capacity = inodes
	return nil
}

// BudgetOf 返回子树的容量与用量快照。
func (g *Guard) BudgetOf(sub string) (InodeBudget, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st, ok := g.subs[sub]
	if !ok {
		return InodeBudget{}, ErrUnknownSubtree
	}
	warnAt, denyAt := g.thresholds(st.capacity)
	return InodeBudget{
		Sub:    sub,
		Cap:    st.capacity,
		Used:   st.used,
		WarnAt: warnAt,
		DenyAt: denyAt,
	}, nil
}

// Charge 按目录增量记账。
func (g *Guard) Charge(sub, dir string, n int64) error {
	if n <= 0 {
		return ErrInvalidCount
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st, ok := g.subs[sub]
	if !ok {
		return ErrUnknownSubtree
	}
	_, denyAt := g.thresholds(st.capacity)
	// 同一目录重复上报按覆盖处理，增量为新旧上报值之差。
	delta := n - st.charges[dir]
	next := int64(st.used) + delta
	if next < 0 {
		next = 0
	}
	// 前置硬边界：只有真正新增创建才触发拒绝，整笔不落地。
	if delta > 0 && uint64(next) >= denyAt {
		return ErrQuotaExhausted
	}
	st.charges[dir] = n
	st.used = uint64(next)
	g.recordSample(st)
	return nil
}

// Calibrate 用文件系统的 total 与 free 回读校准用量。
func (g *Guard) Calibrate(sub string, total, free uint64) error {
	if free > total {
		return ErrInvalidCount
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st, ok := g.subs[sub]
	if !ok {
		return ErrUnknownSubtree
	}
	// 直接改写为回读值；低于记账值的负增量由样本夹零并记漂移，不报错。
	st.used = total - free
	g.recordSample(st)
	return nil
}

// Forecast 预测子树到达拒绝阈值的剩余时间。
func (g *Guard) Forecast(sub string) (time.Duration, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st, ok := g.subs[sub]
	if !ok {
		return 0, ErrUnknownSubtree
	}
	_, denyAt := g.thresholds(st.capacity)
	// 已越过拒绝线，剩余时间为零。
	if st.used >= denyAt {
		return 0, nil
	}
	if len(st.samples) < 2 {
		return 0, ErrNoSamples
	}
	alpha := 0.5
	if g.cfg.Window > 0 {
		alpha = 2.0 / (float64(g.cfg.Window) + 1.0)
	}
	ewma := 0.0
	have := false
	for i := 1; i < len(st.samples); i++ {
		prev, cur := st.samples[i-1], st.samples[i]
		dt := cur.at.Sub(prev.at).Seconds()
		if dt <= 0 {
			continue
		}
		delta := int64(cur.used) - int64(prev.used)
		if delta < 0 {
			// 并发删除导致的负增量不参与创建速率，夹到零。
			delta = 0
		}
		rate := float64(delta) / dt
		if !have {
			ewma = rate
			have = true
			continue
		}
		ewma = alpha*rate + (1-alpha)*ewma
	}
	if !have {
		return 0, ErrNoSamples
	}
	if ewma <= 0 {
		return 0, nil
	}
	seconds := float64(denyAt-st.used) / ewma
	return time.Duration(seconds * float64(time.Second)), nil
}

// Verdict 返回子树当前的分级判定。
func (g *Guard) Verdict(sub string) (Level, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st, ok := g.subs[sub]
	if !ok {
		return LevelOK, ErrUnknownSubtree
	}
	warnAt, denyAt := g.thresholds(st.capacity)
	return st.level(warnAt, denyAt), nil
}

// Reclaim 回收超过保留期的临时目录，最多 n 个。
func (g *Guard) Reclaim(sub string, n int) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st, ok := g.subs[sub]
	if !ok {
		return 0, ErrUnknownSubtree
	}
	if n <= 0 {
		return 0, ErrNoProgress
	}
	now := g.now()
	eligible := make([]string, 0)
	for dir, lease := range st.temps {
		if now.After(lease.expiresAt) {
			eligible = append(eligible, dir)
		}
	}
	if len(eligible) == 0 {
		return 0, ErrNoProgress
	}
	sort.Strings(eligible)
	if len(eligible) > n {
		eligible = eligible[:n]
	}
	// 回读账本确认与扣减在同一把锁内完成，不可交错；
	// 扣减量取自账本记录而非调用方参数。
	reclaimed := 0
	for _, dir := range eligible {
		if recorded := st.charges[dir]; recorded > 0 {
			if uint64(recorded) >= st.used {
				st.used = 0
			} else {
				st.used -= uint64(recorded)
			}
		}
		delete(st.charges, dir)
		delete(st.temps, dir)
		reclaimed++
	}
	g.recordSample(st)
	return reclaimed, nil
}

// Stats 返回子树的已用与容量。
func (g *Guard) Stats(sub string) (used, cap uint64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st, ok := g.subs[sub]
	if !ok {
		return 0, 0
	}
	return st.used, st.capacity
}

// RegisterTemp 把目录登记为受保留期保护的临时目录。
func (g *Guard) RegisterTemp(sub, dir string, retain time.Duration) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	st, ok := g.subs[sub]
	if !ok {
		return ErrUnknownSubtree
	}
	st.temps[dir] = tempLease{expiresAt: g.now().Add(retain)}
	return nil
}

// DeregisterTemp 取消临时目录登记。
func (g *Guard) DeregisterTemp(sub, dir string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	st, ok := g.subs[sub]
	if !ok {
		return ErrUnknownSubtree
	}
	if _, ok := st.temps[dir]; !ok {
		return ErrNotTemporary
	}
	delete(st.temps, dir)
	return nil
}

// Dirs 返回子树已登记的临时目录。
func (g *Guard) Dirs(sub string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	st, ok := g.subs[sub]
	if !ok {
		return nil
	}
	dirs := make([]string, 0, len(st.temps))
	for dir := range st.temps {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	return dirs
}

// Drop 移除子树的账本。
func (g *Guard) Drop(sub string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.subs[sub]; !ok {
		return ErrUnknownSubtree
	}
	delete(g.subs, sub)
	return nil
}

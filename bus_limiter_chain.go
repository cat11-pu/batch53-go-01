package task

import (
	"errors"
	"math"
	"sort"
	"sync"
)

var (
	// ErrInvalidConfig 表示配置或参数取值不被接受。
	ErrInvalidConfig = errors.New("invalid config")
	// ErrUnknownBus 表示总线名未在链路中登记。
	ErrUnknownBus = errors.New("unknown bus")
	// ErrLatencyBudget 表示延迟样本或缓冲字节超出硬上限。
	ErrLatencyBudget = errors.New("latency budget exceeded")
	// ErrSidechainCycle 表示旁链挂接会形成环。
	ErrSidechainCycle = errors.New("sidechain cycle")
)

const (
	// DefaultThresholdDB 是新建总线的默认阈值。
	DefaultThresholdDB = 0.0
	// DefaultAttackMs 是新建总线的默认前瞻时间。
	DefaultAttackMs = 5
	// DefaultReleaseMs 是新建总线的默认释放时间。
	DefaultReleaseMs = 50
)

// Config 描述串联限幅链的全局约束。
type Config struct {
	SampleRate      int
	MaxLatencyTotal int
	MaxBusBuffer    int
}

// BusState 是单条总线在快照中的可恢复状态。
type BusState struct {
	ThresholdDB float64
	AttackMs    int
	ReleaseMs   int
	Envelope    float64
	DelayFill   int

	delay       []float32
	delayPos    int
	lastBlockGR float64
}

// ChainSnapshot 是整条串联链的可恢复快照。
type ChainSnapshot struct {
	Buses        map[string]BusState
	Links        map[string]string
	TotalLatency int

	links map[string]map[string]struct{}
}

type busRuntime struct {
	mu sync.Mutex

	thresholdDB float64
	attackMs    int
	releaseMs   int
	latency     int

	delay     []float32
	delayPos  int
	delayFill int

	envelope    float64
	lastBlockGR float64
}

// Limiter 是按总线串联的限幅链。
type Limiter struct {
	cfg Config

	mu           sync.RWMutex
	buses        map[string]*busRuntime
	links        map[string]map[string]struct{}
	totalLatency int
}

// NewLimiter 按配置和总线名列表构造限幅链。
func NewLimiter(cfg Config, buses ...string) (*Limiter, error) {
	if cfg.SampleRate <= 0 || cfg.MaxLatencyTotal <= 0 || cfg.MaxBusBuffer <= 0 {
		return nil, ErrInvalidConfig
	}
	if len(buses) == 0 {
		return nil, ErrInvalidConfig
	}

	seen := make(map[string]struct{}, len(buses))
	for _, name := range buses {
		if name == "" {
			return nil, ErrUnknownBus
		}
		if _, ok := seen[name]; ok {
			return nil, ErrInvalidConfig
		}
		seen[name] = struct{}{}
	}

	latency, ok := sampledLatency(cfg.SampleRate, DefaultAttackMs)
	if !ok {
		return nil, ErrLatencyBudget
	}
	if latency > cfg.MaxLatencyTotal/len(buses) {
		return nil, ErrLatencyBudget
	}

	l := &Limiter{
		cfg:   cfg,
		buses: make(map[string]*busRuntime, len(buses)),
		links: make(map[string]map[string]struct{}),
	}
	for _, name := range buses {
		l.buses[name] = &busRuntime{
			thresholdDB: DefaultThresholdDB,
			attackMs:    DefaultAttackMs,
			releaseMs:   DefaultReleaseMs,
			latency:     latency,
			delay:       make([]float32, latency),
			envelope:    1,
		}
		l.totalLatency += latency
	}
	return l, nil
}

// PushBlock 向指定总线推送一块样本，返回同长度的处理结果。
func (l *Limiter) PushBlock(bus string, in []float32) ([]float32, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	b, ok := l.buses[bus]
	if !ok {
		return nil, ErrUnknownBus
	}
	if len(in) > l.cfg.MaxBusBuffer/4 {
		return nil, ErrLatencyBudget
	}

	masters := l.masterNames(bus)
	sort.Strings(masters)

	b.mu.Lock()
	defer b.mu.Unlock()

	sidechain := false
	linkedGain := 1.0
	for _, name := range masters {
		m := l.buses[name]
		m.mu.Lock()
		gain := gainFromReductionDB(m.lastBlockGR)
		m.mu.Unlock()
		if !sidechain || gain > linkedGain {
			linkedGain = gain
		}
		sidechain = true
	}

	out := make([]float32, len(in))
	if len(in) == 0 {
		b.lastBlockGR = 0
		return out, nil
	}

	threshold := dbToLinear(b.thresholdDB)
	releaseSamples, _ := sampledLatency(l.cfg.SampleRate, b.releaseMs)
	releaseStep := 1.0
	if releaseSamples > 0 {
		releaseStep = 1 / float64(releaseSamples)
	}

	blockGR := 0.0
	for i, sample := range in {
		peak := math.Abs(float64(sample))
		overThreshold := peak > threshold+1e-12
		if overThreshold {
			targetGain := 1.0
			if threshold <= 0 {
				targetGain = 0
			} else {
				targetGain = threshold / peak
			}
			if targetGain < b.envelope {
				b.envelope = targetGain
			}
		} else if b.envelope < 1 {
			b.envelope += releaseStep
			if b.envelope > 1 {
				b.envelope = 1
			}
		}

		appliedGain := 1.0
		if sidechain {
			appliedGain = linkedGain
		} else if overThreshold {
			appliedGain = b.envelope
		}

		out[i] = float32(float64(sample) * appliedGain)
		if gr := gainReductionDB(appliedGain); gr > blockGR {
			blockGR = gr
		}

		b.writeDelay(sample)
	}
	b.lastBlockGR = blockGR
	return out, nil
}

// SetThreshold 设置指定总线的限幅阈值，单位 dBFS。
func (l *Limiter) SetThreshold(bus string, db float64) error {
	if math.IsNaN(db) || db > 0 {
		return ErrInvalidConfig
	}

	l.mu.RLock()
	defer l.mu.RUnlock()
	b, ok := l.buses[bus]
	if !ok {
		return ErrUnknownBus
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.thresholdDB = db
	return nil
}

// SetAttackRelease 设置指定总线的前瞻与释放时间，单位毫秒。
func (l *Limiter) SetAttackRelease(bus string, attackMs, releaseMs int) error {
	if attackMs <= 0 || releaseMs <= 0 {
		return ErrInvalidConfig
	}
	newLatency, ok := sampledLatency(l.cfg.SampleRate, attackMs)
	if !ok {
		return ErrLatencyBudget
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buses[bus]
	if !ok {
		return ErrUnknownBus
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	otherLatency := l.totalLatency - b.latency
	if newLatency > l.cfg.MaxLatencyTotal-otherLatency {
		return ErrLatencyBudget
	}

	if newLatency != b.latency {
		newDelay, newFill := resizeDelay(b.delay, b.delayPos, b.delayFill, newLatency)
		b.delay = newDelay
		b.delayPos = 0
		b.delayFill = newFill
	}
	b.attackMs = attackMs
	b.releaseMs = releaseMs
	b.latency = newLatency
	l.totalLatency = otherLatency + newLatency
	return nil
}

// LinkSidechain 把从属总线挂到主总线旁链上。
func (l *Limiter) LinkSidechain(master, slave string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if _, ok := l.buses[master]; !ok {
		return ErrUnknownBus
	}
	if _, ok := l.buses[slave]; !ok {
		return ErrUnknownBus
	}
	if _, ok := l.links[master]; ok {
		if _, exists := l.links[master][slave]; exists {
			return nil
		}
	}
	if master == slave || reachable(l.links, slave, master) {
		return ErrSidechainCycle
	}

	if l.links[master] == nil {
		l.links[master] = make(map[string]struct{})
	}
	l.links[master][slave] = struct{}{}
	return nil
}

// UnlinkSidechain 解除主从总线之间的旁链。
func (l *Limiter) UnlinkSidechain(master, slave string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if _, ok := l.buses[master]; !ok {
		return ErrUnknownBus
	}
	if _, ok := l.buses[slave]; !ok {
		return ErrUnknownBus
	}
	if slaves, ok := l.links[master]; ok {
		delete(slaves, slave)
		if len(slaves) == 0 {
			delete(l.links, master)
		}
	}
	return nil
}

// LatencySamples 返回指定总线当前引入的延迟样本数。
func (l *Limiter) LatencySamples(bus string) int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	b, ok := l.buses[bus]
	if !ok {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.latency
}

// GainReduction 返回指定总线最近一块的增益缩减量，单位 dB，非负。
func (l *Limiter) GainReduction(bus string) float64 {
	l.mu.RLock()
	defer l.mu.RUnlock()
	b, ok := l.buses[bus]
	if !ok {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lastBlockGR < 0 || math.IsNaN(b.lastBlockGR) {
		return 0
	}
	return b.lastBlockGR
}

// TotalLatency 返回所有总线延迟样本数之和。
func (l *Limiter) TotalLatency() int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.totalLatency
}

// Reset 清空指定总线的延迟线与包络。
func (l *Limiter) Reset(bus string) error {
	l.mu.RLock()
	defer l.mu.RUnlock()
	b, ok := l.buses[bus]
	if !ok {
		return ErrUnknownBus
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.delay {
		b.delay[i] = 0
	}
	b.delayPos = 0
	b.delayFill = 0
	b.envelope = 1
	b.lastBlockGR = 0
	return nil
}

// Snapshot 导出当前链路状态。
func (l *Limiter) Snapshot() ChainSnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()

	s := ChainSnapshot{
		Buses:        make(map[string]BusState, len(l.buses)),
		Links:        make(map[string]string),
		TotalLatency: l.totalLatency,
		links:        cloneLinks(l.links),
	}
	for name, b := range l.buses {
		b.mu.Lock()
		s.Buses[name] = BusState{
			ThresholdDB: b.thresholdDB,
			AttackMs:    b.attackMs,
			ReleaseMs:   b.releaseMs,
			Envelope:    b.envelope,
			DelayFill:   b.delayFill,
			delay:       append([]float32(nil), b.delay...),
			delayPos:    b.delayPos,
			lastBlockGR: b.lastBlockGR,
		}
		b.mu.Unlock()
	}
	for master, slaves := range l.links {
		names := sortedSet(slaves)
		if len(names) > 0 {
			s.Links[master] = names[0]
		}
	}
	return s
}

// Restore 用快照覆盖当前链路状态。
func (l *Limiter) Restore(s ChainSnapshot) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	for name := range s.Buses {
		if _, ok := l.buses[name]; !ok {
			return ErrUnknownBus
		}
	}
	if len(s.Buses) != len(l.buses) {
		return ErrInvalidConfig
	}

	type stagedBus struct {
		state BusState
		delay []float32
		pos   int
		fill  int
		lat   int
	}
	staged := make(map[string]stagedBus, len(s.Buses))
	total := 0

	for name, state := range s.Buses {
		if state.AttackMs <= 0 || state.ReleaseMs <= 0 ||
			math.IsNaN(state.ThresholdDB) || state.ThresholdDB > 0 ||
			math.IsNaN(state.Envelope) || math.IsInf(state.Envelope, 0) ||
			state.Envelope < 0 || state.Envelope > 1 ||
			math.IsNaN(state.lastBlockGR) || math.IsInf(state.lastBlockGR, -1) ||
			state.lastBlockGR < 0 || state.DelayFill < 0 {
			return ErrInvalidConfig
		}
		latency, ok := sampledLatency(l.cfg.SampleRate, state.AttackMs)
		if !ok || latency > l.cfg.MaxLatencyTotal-total {
			return ErrLatencyBudget
		}

		var delay []float32
		var pos int
		var fill int
		if len(state.delay) > 0 || state.delayPos != 0 {
			if state.delayPos < 0 ||
				(len(state.delay) > 0 && state.delayPos >= len(state.delay)) ||
				state.DelayFill > len(state.delay) {
				return ErrInvalidConfig
			}
			if len(state.delay) == latency {
				delay = append([]float32(nil), state.delay...)
				pos = state.delayPos
				fill = state.DelayFill
			} else {
				delay, fill = resizeDelay(state.delay, state.delayPos, state.DelayFill, latency)
			}
		} else {
			delay = make([]float32, latency)
			fill = state.DelayFill
			if fill > latency {
				return ErrInvalidConfig
			}
		}

		total += latency
		staged[name] = stagedBus{state: state, delay: delay, pos: pos, fill: fill, lat: latency}
	}

	links, err := linksFromSnapshot(s, l.buses)
	if err != nil {
		return err
	}

	for name, item := range staged {
		b := l.buses[name]
		b.mu.Lock()
		b.thresholdDB = item.state.ThresholdDB
		b.attackMs = item.state.AttackMs
		b.releaseMs = item.state.ReleaseMs
		b.latency = item.lat
		b.delay = item.delay
		b.delayPos = item.pos
		b.delayFill = item.fill
		b.envelope = item.state.Envelope
		b.lastBlockGR = item.state.lastBlockGR
		b.mu.Unlock()
	}
	l.links = links
	l.totalLatency = total
	return nil
}

func (l *Limiter) masterNames(slave string) []string {
	var names []string
	for master, slaves := range l.links {
		if _, ok := slaves[slave]; ok {
			names = append(names, master)
		}
	}
	return names
}

func (b *busRuntime) writeDelay(sample float32) {
	if len(b.delay) == 0 {
		return
	}
	b.delay[b.delayPos] = sample
	b.delayPos++
	if b.delayPos == len(b.delay) {
		b.delayPos = 0
	}
	if b.delayFill < len(b.delay) {
		b.delayFill++
	}
}

func sampledLatency(sampleRate, ms int) (int, bool) {
	if sampleRate <= 0 || ms <= 0 {
		return 0, false
	}
	maxInt := int64(^uint(0) >> 1)
	rate := int64(sampleRate)
	millis := int64(ms)
	if millis > maxInt/rate {
		return 0, false
	}
	samples := rate * millis / 1000
	if samples > maxInt {
		return 0, false
	}
	return int(samples), true
}

func resizeDelay(delay []float32, pos, fill, newLen int) ([]float32, int) {
	if fill < 0 {
		fill = 0
	}
	if fill > len(delay) {
		fill = len(delay)
	}

	if newLen == 0 {
		return nil, 0
	}
	if newLen == len(delay) {
		return append([]float32(nil), delay...), fill
	}

	values := make([]float32, fill)
	if fill > 0 && len(delay) > 0 {
		start := pos - fill
		for start < 0 {
			start += len(delay)
		}
		for i := range values {
			values[i] = delay[(start+i)%len(delay)]
		}
	}
	if fill > newLen {
		values = values[len(values)-newLen:]
		fill = newLen
	}

	resized := make([]float32, newLen)
	if fill > 0 {
		copy(resized[newLen-fill:], values[len(values)-fill:])
	}
	return resized, fill
}

func reachable(links map[string]map[string]struct{}, from, to string) bool {
	if from == to {
		return true
	}
	seen := make(map[string]struct{})
	stack := []string{from}
	for len(stack) > 0 {
		n := len(stack) - 1
		cur := stack[n]
		stack = stack[:n]
		if cur == to {
			return true
		}
		if _, ok := seen[cur]; ok {
			continue
		}
		seen[cur] = struct{}{}
		for next := range links[cur] {
			stack = append(stack, next)
		}
	}
	return false
}

func linksFromSnapshot(s ChainSnapshot, buses map[string]*busRuntime) (map[string]map[string]struct{}, error) {
	result := make(map[string]map[string]struct{})
	if s.links != nil && samePublicLinks(s.links, s.Links) {
		for master, slaves := range s.links {
			if _, ok := buses[master]; !ok {
				return nil, ErrUnknownBus
			}
			for slave := range slaves {
				if _, ok := buses[slave]; !ok {
					return nil, ErrUnknownBus
				}
				if result[master] == nil {
					result[master] = make(map[string]struct{})
				}
				result[master][slave] = struct{}{}
			}
		}
		return result, validateLinks(result)
	}

	for master, slave := range s.Links {
		if _, ok := buses[master]; !ok {
			return nil, ErrUnknownBus
		}
		if _, ok := buses[slave]; !ok {
			return nil, ErrUnknownBus
		}
		if result[master] == nil {
			result[master] = make(map[string]struct{})
		}
		result[master][slave] = struct{}{}
	}
	return result, validateLinks(result)
}

func validateLinks(links map[string]map[string]struct{}) error {
	check := make(map[string]map[string]struct{})
	masters := make([]string, 0, len(links))
	for master := range links {
		masters = append(masters, master)
	}
	sort.Strings(masters)
	for _, master := range masters {
		slaves := sortedSet(links[master])
		for _, slave := range slaves {
			if check[master] == nil {
				check[master] = make(map[string]struct{})
			}
			if master == slave || reachable(check, slave, master) {
				return ErrSidechainCycle
			}
			check[master][slave] = struct{}{}
		}
	}
	return nil
}

func samePublicLinks(links map[string]map[string]struct{}, public map[string]string) bool {
	expected := make(map[string]string)
	for master, slaves := range links {
		names := sortedSet(slaves)
		if len(names) > 0 {
			expected[master] = names[0]
		}
	}
	if len(expected) != len(public) {
		return false
	}
	for master, slave := range expected {
		if public[master] != slave {
			return false
		}
	}
	return true
}

func cloneLinks(links map[string]map[string]struct{}) map[string]map[string]struct{} {
	if links == nil {
		return nil
	}
	out := make(map[string]map[string]struct{}, len(links))
	for master, slaves := range links {
		out[master] = make(map[string]struct{}, len(slaves))
		for slave := range slaves {
			out[master][slave] = struct{}{}
		}
	}
	return out
}

func sortedSet(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for value := range set {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func dbToLinear(db float64) float64 {
	return math.Pow(10, db/20)
}

func gainReductionDB(gain float64) float64 {
	if gain >= 1 {
		return 0
	}
	if gain <= 0 {
		return math.Inf(1)
	}
	return -20 * math.Log10(gain)
}

func gainFromReductionDB(db float64) float64 {
	if db <= 0 {
		return 1
	}
	return math.Pow(10, -db/20)
}

package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrRunUnknown    = errors.New("run unknown")
	ErrGenUnknown    = errors.New("generation unknown")
	ErrGenGone       = errors.New("generation pruned")
	ErrSealed        = errors.New("snapshot generation sealed")
	ErrAlreadySealed = errors.New("snapshot generation already sealed")
	ErrSeqOrder      = errors.New("event sequence out of order")
	ErrEventLimit    = errors.New("event count limit reached")
)

// UnixMilli 是毫秒级时间戳。
type UnixMilli int64

// RunID 是副本运行编号。
type RunID string

// Gen 是快照代数，从 1 开始递增。
type Gen uint64

// RunState 是一份副本全量状态。
type RunState struct {
	Floor   int
	Members []string
	Loot    []string
}

// RunEvent 是一条可重放的增量事件，序号从 1 起严格递增。
type RunEvent struct {
	Seq    uint64
	Floor  int
	Member string
	Loot   string
}

// SnapshotConfig 是每个 run 保留代数与单代增量上限。
type SnapshotConfig struct {
	Keep      int
	MaxEvents int
}

// RunSnapshot 维护各 run 的全量快照、增量事件与封存标记。
type RunSnapshot struct {
	mu   sync.RWMutex
	cfg  SnapshotConfig
	runs map[RunID]*runLedger
}

type runLedger struct {
	lastGen Gen
	gens    map[Gen]*snapshot
}

type snapshot struct {
	state  RunState
	events []RunEvent
	sealed bool
	now    UnixMilli
}

// SnapshotLedger 是对外暴露的快照账本类型别名。
type SnapshotLedger = RunSnapshot

// NewSnapshotLedger 建立快照账本。
func NewSnapshotLedger(cfg SnapshotConfig) *SnapshotLedger {
	return &SnapshotLedger{
		cfg:  cfg,
		runs: make(map[RunID]*runLedger),
	}
}

// Checkpoint 写入一代全量快照并返回代数。
func (l *RunSnapshot) Checkpoint(run RunID, state RunState, now UnixMilli) (Gen, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.runs == nil {
		l.runs = make(map[RunID]*runLedger)
	}
	entry := l.runs[run]
	if entry == nil {
		entry = &runLedger{gens: make(map[Gen]*snapshot)}
		l.runs[run] = entry
	}
	if entry.gens == nil {
		entry.gens = make(map[Gen]*snapshot)
	}

	entry.lastGen++
	gen := entry.lastGen
	entry.gens[gen] = &snapshot{
		state: cloneState(state),
		now:   now,
	}
	return gen, nil
}

// Delta 给最新一代追加一条增量事件。
func (l *RunSnapshot) Delta(run RunID, ev RunEvent) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry := l.runs[run]
	if entry == nil || entry.lastGen == 0 {
		return ErrRunUnknown
	}
	current := entry.gens[entry.lastGen]
	if current == nil {
		return ErrRunUnknown
	}
	if current.sealed {
		return ErrSealed
	}

	want := uint64(len(current.events) + 1)
	if ev.Seq != want {
		return ErrSeqOrder
	}
	if l.cfg.MaxEvents >= 0 && len(current.events) >= l.cfg.MaxEvents {
		return ErrEventLimit
	}

	current.events = append(current.events, ev)
	return nil
}

// Restore 载入某代并重放增量得到完整状态。
func (l *RunSnapshot) Restore(run RunID, gen Gen) (RunState, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	entry := l.runs[run]
	if entry == nil {
		return RunState{}, ErrRunUnknown
	}
	current, err := entry.lookup(gen)
	if err != nil {
		return RunState{}, err
	}

	return replay(cloneState(current.state), cloneEvents(current.events)), nil
}

// Prune 每个 run 只保留最近 keep 代并返回淘汰代数。
func (l *RunSnapshot) Prune(keep int) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	if keep < 0 {
		keep = 0
	}
	if l.cfg.Keep > 0 && keep > l.cfg.Keep {
		keep = l.cfg.Keep
	}

	removed := 0
	for _, entry := range l.runs {
		if len(entry.gens) <= keep {
			continue
		}
		gens := entry.sortedGens()
		drop := len(gens) - keep
		for _, gen := range gens[:drop] {
			delete(entry.gens, gen)
			removed++
		}
	}
	return removed
}

// Latest 返回某 run 的最新代数。
func (l *RunSnapshot) Latest(run RunID) (Gen, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	entry := l.runs[run]
	if entry == nil {
		return 0, false
	}
	gens := entry.sortedGens()
	if len(gens) == 0 {
		return 0, false
	}
	return gens[len(gens)-1], true
}

// Verify 校验某代的全量与增量是否完整连续。
func (l *RunSnapshot) Verify(run RunID, gen Gen) error {
	l.mu.RLock()
	defer l.mu.RUnlock()

	entry := l.runs[run]
	if entry == nil {
		return ErrRunUnknown
	}
	current, err := entry.lookup(gen)
	if err != nil {
		return err
	}
	for i, ev := range current.events {
		if ev.Seq != uint64(i+1) {
			return ErrSeqOrder
		}
	}
	return nil
}

// Seal 把某一代标记为不可再写。
func (l *RunSnapshot) Seal(run RunID, gen Gen) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry := l.runs[run]
	if entry == nil {
		return ErrRunUnknown
	}
	current, err := entry.lookup(gen)
	if err != nil {
		return err
	}
	if current.sealed {
		return ErrAlreadySealed
	}
	current.sealed = true
	return nil
}

// Events 返回某代已记录增量事件的副本。
func (l *RunSnapshot) Events(run RunID, gen Gen) ([]RunEvent, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	entry := l.runs[run]
	if entry == nil {
		return nil, ErrRunUnknown
	}
	current, err := entry.lookup(gen)
	if err != nil {
		return nil, err
	}

	events := cloneEvents(current.events)
	sort.Slice(events, func(i, j int) bool { return events[i].Seq < events[j].Seq })
	return events, nil
}

// Reset 清除一个 run 的全部代数与增量。
func (l *RunSnapshot) Reset(run RunID) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.runs[run] == nil {
		return ErrRunUnknown
	}
	delete(l.runs, run)
	return nil
}

// Gens 返回某 run 现存代数，升序。
func (l *RunSnapshot) Gens(run RunID) []Gen {
	l.mu.RLock()
	defer l.mu.RUnlock()

	entry := l.runs[run]
	if entry == nil {
		return nil
	}
	return entry.sortedGens()
}

// DeltaCount 返回某 run 最新一代已记录的增量条数。
func (l *RunSnapshot) DeltaCount(run RunID) int {
	l.mu.RLock()
	defer l.mu.RUnlock()

	entry := l.runs[run]
	if entry == nil || entry.lastGen == 0 {
		return 0
	}
	current := entry.gens[entry.lastGen]
	if current == nil {
		return 0
	}
	return len(current.events)
}

func (r *runLedger) lookup(gen Gen) (*snapshot, error) {
	if gen == 0 || gen > r.lastGen {
		return nil, ErrGenUnknown
	}
	current := r.gens[gen]
	if current == nil {
		return nil, ErrGenGone
	}
	return current, nil
}

func (r *runLedger) sortedGens() []Gen {
	gens := make([]Gen, 0, len(r.gens))
	for gen := range r.gens {
		gens = append(gens, gen)
	}
	sort.Slice(gens, func(i, j int) bool { return gens[i] < gens[j] })
	return gens
}

func cloneState(state RunState) RunState {
	return RunState{
		Floor:   state.Floor,
		Members: cloneStrings(state.Members),
		Loot:    cloneStrings(state.Loot),
	}
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	out := make([]string, len(values))
	copy(out, values)
	return out
}

func cloneEvents(events []RunEvent) []RunEvent {
	if events == nil {
		return nil
	}
	out := make([]RunEvent, len(events))
	copy(out, events)
	return out
}

func replay(state RunState, events []RunEvent) RunState {
	for _, ev := range events {
		if ev.Floor != 0 {
			state.Floor = ev.Floor
		}
		if ev.Member != "" {
			state.Members = append(state.Members, ev.Member)
		}
		if ev.Loot != "" {
			state.Loot = append(state.Loot, ev.Loot)
		}
	}
	return state
}

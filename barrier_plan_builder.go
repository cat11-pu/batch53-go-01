package task

import (
	"errors"
	"sync"
)

var (
	ErrInvalidPass    = errors.New("invalid pass")
	ErrInvalidDecl    = errors.New("invalid declaration")
	ErrUnknownPass    = errors.New("unknown pass")
	ErrOrderMismatch  = errors.New("order mismatch")
	ErrDuplicateOrder = errors.New("duplicate pass in order")
	ErrBarrierBudget  = errors.New("barrier budget exceeded")
	ErrBadSnapshot    = errors.New("bad snapshot")
)

// StateKind 是资源在通道里的可见状态。
type StateKind int

const (
	StateUndefined StateKind = iota
	StateVertexRead
	StatePixelWrite
	StateComputeRead
	StateCopySource
)

// QueueKind 是执行队列。
type QueueKind int

const (
	QueueGraphics QueueKind = iota + 1
	QueueCompute
	QueueCopy
)

// ResourceState 是一个资源在某个队列下的状态。
type ResourceState struct {
	Resource string
	State    StateKind
	Queue    QueueKind
}

// BarrierOp 是一条资源状态迁移屏障。
type BarrierOp struct {
	Pass string
	From ResourceState
	To   ResourceState
}

// BarrierLimits 是规划器的硬上限。
type BarrierLimits struct {
	MaxBarriers int
	MaxPasses   int
}

// BarrierStats 是规划器计数。
type BarrierStats struct {
	Passes   int
	Declared int
	Barriers int
	Merged   int
	Budget   int
}

// PassDecl 是一个通道的屏障声明。
type PassDecl struct {
	Pass string
	Ops  []BarrierOp
}

// BarrierSnapshot 是可导出的规划器状态。
type BarrierSnapshot struct {
	Passes []PassDecl
}

type passState struct {
	decls   []BarrierOp
	inserts []BarrierOp
	index   map[string]int
}

// BarrierPlanBuilder 收集声明并生成最小屏障序列。
type BarrierPlanBuilder struct {
	mu         sync.Mutex
	limits     BarrierLimits
	passOrder  []string
	passes     map[string]*passState
	lastPlan   []BarrierOp
	lastMerged int
}

// NewBuilder 建立屏障规划器。
func NewBuilder(limits BarrierLimits) *BarrierPlanBuilder {
	if limits.MaxBarriers < 0 {
		limits.MaxBarriers = 0
	}
	if limits.MaxPasses < 0 {
		limits.MaxPasses = 0
	}
	return &BarrierPlanBuilder{
		limits: limits,
		passes: make(map[string]*passState),
	}
}

// Declare 登记一个通道对某个资源的状态迁移。
func (b *BarrierPlanBuilder) Declare(pass string, before, after ResourceState) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if pass == "" {
		return ErrInvalidPass
	}
	if before.Resource == "" || after.Resource == "" || before.Resource != after.Resource {
		return ErrInvalidDecl
	}

	ps, ok := b.passes[pass]
	if !ok {
		ps = &passState{index: make(map[string]int)}
		b.passes[pass] = ps
		b.passOrder = append(b.passOrder, pass)
	}

	op := BarrierOp{Pass: pass, From: before, To: after}
	if idx, exists := ps.index[before.Resource]; exists {
		ps.decls[idx] = op
		return nil
	}
	ps.index[before.Resource] = len(ps.decls)
	ps.decls = append(ps.decls, op)
	return nil
}

// Insert 在通道末尾追加一条显式屏障。
func (b *BarrierPlanBuilder) Insert(pass string, op BarrierOp) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	ps, ok := b.passes[pass]
	if !ok {
		return ErrUnknownPass
	}
	op.Pass = pass
	if !validOp(op) {
		return ErrInvalidDecl
	}
	if op.From == op.To {
		return nil
	}
	projected := b.opsInRegistrationOrderLocked(pass, op)
	merged, err := mergeBarrierOps(projected)
	if err != nil {
		return err
	}
	if len(merged) > b.limits.MaxBarriers {
		return ErrBarrierBudget
	}
	ps.inserts = append(ps.inserts, op)
	return nil
}

// Plan 按给定通道顺序生成屏障序列。
func (b *BarrierPlanBuilder) Plan(order []string) ([]BarrierOp, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(order) > b.limits.MaxPasses {
		return nil, ErrBarrierBudget
	}

	seen := make(map[string]struct{}, len(order))
	for _, pass := range order {
		if _, duplicate := seen[pass]; duplicate {
			return nil, ErrDuplicateOrder
		}
		seen[pass] = struct{}{}
		if _, ok := b.passes[pass]; !ok {
			return nil, ErrUnknownPass
		}
	}
	if len(seen) != len(b.passes) {
		return nil, ErrOrderMismatch
	}

	raw := make([]BarrierOp, 0, b.nonEmptyCountLocked())
	for _, pass := range order {
		ps := b.passes[pass]
		for _, op := range ps.decls {
			if op.From != op.To {
				raw = append(raw, op)
			}
		}
		raw = append(raw, ps.inserts...)
	}

	merged, err := mergeBarrierOps(raw)
	if err != nil {
		return nil, err
	}
	if len(merged) > b.limits.MaxBarriers {
		return nil, ErrBarrierBudget
	}

	b.lastPlan = cloneOps(merged)
	b.lastMerged = len(raw) - len(merged)
	return cloneOps(merged), nil
}

// Merge 对给定屏障序列做归并。
func (b *BarrierPlanBuilder) Merge(ops []BarrierOp) ([]BarrierOp, error) {
	return mergeBarrierOps(ops)
}

// Clear 清空一个通道的全部声明。
func (b *BarrierPlanBuilder) Clear(pass string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	ps, ok := b.passes[pass]
	if !ok {
		return ErrUnknownPass
	}
	ps.decls = nil
	ps.inserts = nil
	ps.index = make(map[string]int)
	return nil
}

// Passes 按登记顺序返回通道名。
func (b *BarrierPlanBuilder) Passes() []string {
	b.mu.Lock()
	defer b.mu.Unlock()

	passes := make([]string, len(b.passOrder))
	copy(passes, b.passOrder)
	return passes
}

// LastPlan 返回最近一次成功规划的结果。
func (b *BarrierPlanBuilder) LastPlan() []BarrierOp {
	b.mu.Lock()
	defer b.mu.Unlock()
	return cloneOps(b.lastPlan)
}

// Stats 返回规划器计数。
func (b *BarrierPlanBuilder) Stats() BarrierStats {
	b.mu.Lock()
	defer b.mu.Unlock()

	budget := b.limits.MaxBarriers - len(b.lastPlan)
	if budget < 0 {
		budget = 0
	}
	return BarrierStats{
		Passes:   len(b.passOrder),
		Declared: b.recordCountLocked(),
		Barriers: len(b.lastPlan),
		Merged:   b.lastMerged,
		Budget:   budget,
	}
}

// Snapshot 导出声明状态。
func (b *BarrierPlanBuilder) Snapshot() BarrierSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()

	passes := make([]PassDecl, 0, len(b.passOrder))
	for _, name := range b.passOrder {
		ps := b.passes[name]
		ops := make([]BarrierOp, 0, len(ps.decls)+len(ps.inserts))
		ops = append(ops, ps.decls...)
		ops = append(ops, ps.inserts...)
		passes = append(passes, PassDecl{Pass: name, Ops: cloneOps(ops)})
	}
	return BarrierSnapshot{Passes: passes}
}

// Restore 用快照整份替换声明状态。
func (b *BarrierPlanBuilder) Restore(s BarrierSnapshot) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	order := make([]string, 0, len(s.Passes))
	passes := make(map[string]*passState, len(s.Passes))
	for _, decl := range s.Passes {
		if decl.Pass == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := passes[decl.Pass]; duplicate {
			return ErrBadSnapshot
		}

		ps := &passState{index: make(map[string]int)}
		for _, op := range decl.Ops {
			if !validOp(op) {
				return ErrBadSnapshot
			}
			op.Pass = decl.Pass
			if _, exists := ps.index[op.From.Resource]; exists {
				ps.decls = append(ps.decls, op)
				ps.index[op.From.Resource] = len(ps.decls) - 1
				continue
			}
			ps.index[op.From.Resource] = len(ps.decls)
			ps.decls = append(ps.decls, op)
		}
		order = append(order, decl.Pass)
		passes[decl.Pass] = ps
	}

	b.passOrder = order
	b.passes = passes
	return nil
}

func validOp(op BarrierOp) bool {
	return op.From.Resource != "" &&
		op.To.Resource != "" &&
		op.From.Resource == op.To.Resource
}

func crossQueue(op BarrierOp) bool {
	return op.From.Queue != op.To.Queue
}

func mergeable(prev, next BarrierOp) bool {
	if crossQueue(prev) || crossQueue(next) {
		return false
	}
	if prev.From.Resource != next.From.Resource {
		return false
	}
	if prev.From.Queue != next.From.Queue || prev.To.Queue != next.To.Queue {
		return false
	}
	return prev.To == next.From
}

func mergeBarrierOps(ops []BarrierOp) ([]BarrierOp, error) {
	for _, op := range ops {
		if !validOp(op) {
			return nil, ErrInvalidDecl
		}
	}

	merged := make([]BarrierOp, 0, len(ops))
	for _, op := range ops {
		if op.From == op.To {
			continue
		}
		if len(merged) > 0 && mergeable(merged[len(merged)-1], op) {
			merged[len(merged)-1].To = op.To
			merged[len(merged)-1].Pass = op.Pass
			continue
		}
		merged = append(merged, op)
	}
	return merged, nil
}

func cloneOps(ops []BarrierOp) []BarrierOp {
	cloned := make([]BarrierOp, len(ops))
	copy(cloned, ops)
	return cloned
}

func (b *BarrierPlanBuilder) recordCountLocked() int {
	count := 0
	for _, name := range b.passOrder {
		ps := b.passes[name]
		count += len(ps.decls) + len(ps.inserts)
	}
	return count
}

func (b *BarrierPlanBuilder) nonEmptyCountLocked() int {
	count := 0
	for _, name := range b.passOrder {
		ps := b.passes[name]
		for _, op := range ps.decls {
			if op.From != op.To {
				count++
			}
		}
		count += len(ps.inserts)
	}
	return count
}

func (b *BarrierPlanBuilder) opsInRegistrationOrderLocked(extraPass string, extra BarrierOp) []BarrierOp {
	ops := make([]BarrierOp, 0, b.nonEmptyCountLocked()+1)
	for _, name := range b.passOrder {
		ps := b.passes[name]
		for _, op := range ps.decls {
			if op.From != op.To {
				ops = append(ops, op)
			}
		}
		ops = append(ops, ps.inserts...)
		if name == extraPass {
			ops = append(ops, extra)
		}
	}
	return ops
}

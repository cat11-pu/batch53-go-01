package task

import (
	"errors"
	"strings"
	"sync"
)

var (
	ErrInvalidDefinition = errors.New("invalid definition")
	ErrQuestUnknown      = errors.New("unknown quest")
	ErrQuestLocked       = errors.New("quest locked")
	ErrQuestActive       = errors.New("quest already active")
	ErrBranchRequired    = errors.New("branch choice required")
	ErrBranchLocked      = errors.New("branch locked")
	ErrBranchUnknown     = errors.New("unknown branch")
	ErrNotCompletable    = errors.New("quest not completable")
	ErrRewardGranted     = errors.New("reward already granted")
	ErrNotAbandonable    = errors.New("quest not abandonable")
)

// QuestID 是任务节点编号。
type QuestID string

// BranchID 是分支编号。
type BranchID string

// QuestState 是节点状态。
type QuestState string

const (
	StateLocked    QuestState = "locked"
	StateActive    QuestState = "active"
	StateCompleted QuestState = "completed"
	StateAbandoned QuestState = "abandoned"
)

// Reward 是节点完成后的奖励内容。
type Reward struct {
	Granted bool
	Items   map[string]int64
	Points  int64
}

// ProgressEvent 是玩家上报的一条进度事件。
type ProgressEvent struct {
	Seq     int64
	Counter string
	Amount  int64
	At      int64
}

// BranchDef 描述一个分支及其后继节点。
type BranchDef struct {
	ID        BranchID
	Successor QuestID
}

// NodeDef 描述一个任务节点的前置、目标与分支。
type NodeDef struct {
	Quest    QuestID
	Require  []QuestID
	Need     map[string]int64
	Branches []BranchDef
	Reward   Reward
}

// ChainDef 是任务链定义。
type ChainDef struct {
	Version int
	Nodes   []NodeDef
}

// QuestChainState 是单个节点在链内的运行视图。
type QuestChainState struct {
	Quest    QuestID
	State    QuestState
	Counters map[string]int64
	Branch   BranchID
	Events   int64
	Version  int
}

type questRuntime struct {
	def           NodeDef
	state         QuestState
	counters      map[string]int64
	seenSeq       map[int64]struct{}
	branch        BranchID
	events        int64
	version       int
	rewardGranted bool
	completionSeq uint64
	acceptedAt    int64
	branchNeeds   map[BranchID]map[string]struct{}
}

// QuestChain 负责任务链的接受、推进、分支、完成与放弃。
type QuestChain struct {
	mu            sync.RWMutex
	def           ChainDef
	nodes         map[QuestID]*questRuntime
	completionSeq uint64
}

func NewQuestChain(def ChainDef) *QuestChain {
	return &QuestChain{
		def:   cloneChainDef(def),
		nodes: make(map[QuestID]*questRuntime),
	}
}

func (c *QuestChain) Accept(quest QuestID, now int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	nd, ok := c.currentNode(quest)
	if !ok {
		return ErrQuestUnknown
	}

	rt := c.nodes[quest]
	if rt != nil && (rt.state == StateActive || rt.state == StateCompleted) {
		return ErrQuestActive
	}

	for _, req := range nd.Require {
		reqRT := c.nodes[req]
		if reqRT == nil || reqRT.state != StateCompleted {
			return ErrQuestLocked
		}
	}

	for _, req := range nd.Require {
		reqRT := c.nodes[req]
		if _, gated := reqRT.branchSuccessor(quest); gated && !reqRT.selectedSuccessor(quest) {
			return ErrQuestLocked
		}
	}
	for _, candidate := range c.nodes {
		if candidate.state != StateCompleted {
			continue
		}
		if _, gated := candidate.branchSuccessor(quest); gated && !candidate.selectedSuccessor(quest) {
			return ErrQuestLocked
		}
	}

	pinned := cloneNodeDef(nd)
	branchNeeds := buildBranchNeeds(c.def, pinned)
	if rt == nil {
		rt = &questRuntime{seenSeq: make(map[int64]struct{})}
		c.nodes[quest] = rt
	} else {
		if rt.branch != "" && !hasBranch(pinned, rt.branch) {
			rt.branch = ""
		}
		rt.counters = make(map[string]int64)
		rt.seenSeq = make(map[int64]struct{})
		rt.events = 0
		rt.rewardGranted = false
		rt.completionSeq = 0
	}

	rt.def = pinned
	rt.state = StateActive
	rt.version = c.def.Version
	rt.acceptedAt = now
	rt.branchNeeds = branchNeeds
	if rt.counters == nil {
		rt.counters = make(map[string]int64)
	}
	if rt.seenSeq == nil {
		rt.seenSeq = make(map[int64]struct{})
	}
	return nil
}

func (c *QuestChain) Advance(quest QuestID, evt ProgressEvent) (QuestState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	rt := c.nodes[quest]
	if rt == nil {
		if _, known := c.currentNode(quest); !known {
			return StateLocked, ErrQuestUnknown
		}
		return StateLocked, ErrQuestLocked
	}
	if rt.state != StateActive {
		return rt.state, ErrQuestLocked
	}
	if len(rt.def.Branches) > 0 && rt.branch == "" {
		return StateActive, ErrBranchRequired
	}
	if _, duplicate := rt.seenSeq[evt.Seq]; duplicate {
		return rt.state, nil
	}

	rt.seenSeq[evt.Seq] = struct{}{}
	if rt.branch != "" && rt.isForeignBranchCounter(evt.Counter) {
		rt.events++
		return rt.state, nil
	}

	rt.events++
	metBefore := rt.needMet()
	rt.counters[evt.Counter] += evt.Amount
	if rt.needMet() && (metBefore || rt.exactlyMet()) {
		c.completionSeq++
		rt.completionSeq = c.completionSeq
		rt.state = StateCompleted
	}
	return rt.state, nil
}

func (c *QuestChain) Choose(quest QuestID, branch BranchID) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	rt := c.nodes[quest]
	if rt == nil {
		if _, known := c.currentNode(quest); !known {
			return ErrQuestUnknown
		}
		return ErrQuestLocked
	}
	if rt.state != StateActive {
		return ErrQuestLocked
	}
	if !hasBranch(rt.def, branch) {
		return ErrBranchUnknown
	}
	if rt.branch != "" {
		if rt.branch == branch {
			return nil
		}
		return ErrBranchLocked
	}
	rt.branch = branch
	return nil
}

func (c *QuestChain) Abandon(quest QuestID) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	rt := c.nodes[quest]
	if rt == nil {
		if _, known := c.currentNode(quest); !known {
			return ErrQuestUnknown
		}
		return ErrNotAbandonable
	}
	if rt.state != StateActive {
		return ErrNotAbandonable
	}

	rt.state = StateAbandoned
	rt.counters = make(map[string]int64)
	rt.events = 0
	rt.completionSeq = 0
	return nil
}

func (c *QuestChain) Complete(quest QuestID) (Reward, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	rt := c.nodes[quest]
	if rt == nil {
		if _, known := c.currentNode(quest); !known {
			return Reward{}, ErrQuestUnknown
		}
		return Reward{}, ErrNotCompletable
	}
	if rt.state != StateCompleted {
		return Reward{}, ErrNotCompletable
	}
	if rt.rewardGranted {
		return Reward{}, ErrRewardGranted
	}

	rt.rewardGranted = true
	reward := cloneReward(rt.def.Reward)
	reward.Granted = true
	return reward, nil
}

func (c *QuestChain) State(quest QuestID) QuestState {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if rt := c.nodes[quest]; rt != nil {
		return rt.state
	}
	return StateLocked
}

func (c *QuestChain) Counters(quest QuestID) map[string]int64 {
	c.mu.RLock()
	defer c.mu.RUnlock()

	rt := c.nodes[quest]
	if rt == nil {
		return make(map[string]int64)
	}
	return cloneCounters(rt.counters)
}

func (c *QuestChain) Branches(quest QuestID) []BranchID {
	c.mu.RLock()
	defer c.mu.RUnlock()

	var def NodeDef
	if rt := c.nodes[quest]; rt != nil {
		def = rt.def
	} else {
		nd, ok := c.currentNode(quest)
		if !ok {
			return []BranchID{}
		}
		def = nd
	}

	branches := make([]BranchID, len(def.Branches))
	for i, branch := range def.Branches {
		branches[i] = branch.ID
	}
	return branches
}

func (c *QuestChain) StableNode(quest QuestID) QuestID {
	c.mu.RLock()
	defer c.mu.RUnlock()

	rt := c.nodes[quest]
	if rt != nil && rt.state == StateCompleted {
		return quest
	}

	def, ok := c.definitionFor(quest)
	if !ok {
		return ""
	}

	visited := make(map[QuestID]struct{})
	var best QuestID
	var bestSeq uint64

	var visit func(QuestID)
	visit = func(current QuestID) {
		if _, seen := visited[current]; seen {
			return
		}
		visited[current] = struct{}{}

		nodeDef, exists := c.definitionFor(current)
		if !exists {
			return
		}
		for _, req := range nodeDef.Require {
			candidate := c.nodes[req]
			if candidate != nil && candidate.state == StateCompleted {
				if best == "" || candidate.completionSeq > bestSeq {
					best = req
					bestSeq = candidate.completionSeq
				}
			}
			visit(req)
		}
	}

	for _, req := range def.Require {
		candidate := c.nodes[req]
		if candidate != nil && candidate.state == StateCompleted {
			if best == "" || candidate.completionSeq > bestSeq {
				best = req
				bestSeq = candidate.completionSeq
			}
		}
		visit(req)
	}
	return best
}

func (c *QuestChain) Upgrade(def ChainDef) error {
	if err := validateChainDef(def); err != nil {
		return ErrInvalidDefinition
	}

	cloned := cloneChainDef(def)
	c.mu.Lock()
	c.def = cloned
	c.mu.Unlock()
	return nil
}

func (c *QuestChain) Version() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.def.Version
}

func (c *QuestChain) Progress(quest QuestID) QuestChainState {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if rt := c.nodes[quest]; rt != nil {
		return QuestChainState{
			Quest:    quest,
			State:    rt.state,
			Counters: cloneCounters(rt.counters),
			Branch:   rt.branch,
			Events:   rt.events,
			Version:  rt.version,
		}
	}

	state := QuestChainState{
		Quest:    quest,
		State:    StateLocked,
		Counters: make(map[string]int64),
	}
	if _, known := c.currentNode(quest); known {
		state.Version = c.def.Version
	}
	return state
}

func (c *QuestChain) currentNode(quest QuestID) (NodeDef, bool) {
	for i := range c.def.Nodes {
		if c.def.Nodes[i].Quest == quest {
			return c.def.Nodes[i], true
		}
	}
	return NodeDef{}, false
}

func (c *QuestChain) definitionFor(quest QuestID) (NodeDef, bool) {
	if rt := c.nodes[quest]; rt != nil {
		return rt.def, true
	}
	return c.currentNode(quest)
}

func (r *questRuntime) needMet() bool {
	for counter, need := range r.def.Need {
		if r.counters[counter] < need {
			return false
		}
	}
	return true
}

func (r *questRuntime) exactlyMet() bool {
	for counter, need := range r.def.Need {
		if r.counters[counter] != need {
			return false
		}
	}
	return true
}

func (r *questRuntime) branchSuccessor(quest QuestID) (BranchID, bool) {
	for _, branch := range r.def.Branches {
		if branch.Successor == quest {
			return branch.ID, true
		}
	}
	return "", false
}

func (r *questRuntime) selectedSuccessor(quest QuestID) bool {
	if r.branch == "" {
		return false
	}
	for _, branch := range r.def.Branches {
		if branch.ID == r.branch {
			return branch.Successor == quest
		}
	}
	return false
}

func (r *questRuntime) isForeignBranchCounter(counter string) bool {
	if _, needed := r.def.Need[counter]; needed {
		return false
	}
	if needs := r.branchNeeds[r.branch]; needs != nil {
		if _, needed := needs[counter]; needed {
			return false
		}
	}
	for branch, needs := range r.branchNeeds {
		if branch == r.branch {
			continue
		}
		if _, needed := needs[counter]; needed {
			return true
		}
	}
	for _, branch := range r.def.Branches {
		if branch.ID == r.branch {
			continue
		}
		prefix := string(branch.ID)
		if counter == prefix ||
			counter == string(branch.Successor) ||
			strings.HasPrefix(counter, prefix+":") ||
			strings.HasPrefix(counter, prefix+".") ||
			strings.HasPrefix(counter, prefix+"|") {
			return true
		}
	}
	return false
}

func hasBranch(def NodeDef, branch BranchID) bool {
	for _, candidate := range def.Branches {
		if candidate.ID == branch {
			return true
		}
	}
	return false
}

func buildBranchNeeds(def ChainDef, node NodeDef) map[BranchID]map[string]struct{} {
	result := make(map[BranchID]map[string]struct{})
	for _, branch := range node.Branches {
		needs := make(map[string]struct{})
		for i := range def.Nodes {
			if def.Nodes[i].Quest != branch.Successor {
				continue
			}
			for counter := range def.Nodes[i].Need {
				needs[counter] = struct{}{}
			}
			break
		}
		result[branch.ID] = needs
	}
	return result
}

func cloneChainDef(def ChainDef) ChainDef {
	cloned := ChainDef{
		Version: def.Version,
		Nodes:   make([]NodeDef, len(def.Nodes)),
	}
	for i := range def.Nodes {
		cloned.Nodes[i] = cloneNodeDef(def.Nodes[i])
	}
	return cloned
}

func cloneNodeDef(def NodeDef) NodeDef {
	return NodeDef{
		Quest:    def.Quest,
		Require:  append([]QuestID(nil), def.Require...),
		Need:     cloneCounters(def.Need),
		Branches: append([]BranchDef(nil), def.Branches...),
		Reward:   cloneReward(def.Reward),
	}
}

func cloneReward(reward Reward) Reward {
	return Reward{
		Granted: reward.Granted,
		Items:   cloneCounters(reward.Items),
		Points:  reward.Points,
	}
}

func cloneCounters(counters map[string]int64) map[string]int64 {
	cloned := make(map[string]int64, len(counters))
	for counter, value := range counters {
		cloned[counter] = value
	}
	return cloned
}

func validateChainDef(def ChainDef) error {
	known := make(map[QuestID]struct{}, len(def.Nodes))
	for i := range def.Nodes {
		quest := def.Nodes[i].Quest
		if quest == "" {
			return ErrInvalidDefinition
		}
		if _, duplicate := known[quest]; duplicate {
			return ErrInvalidDefinition
		}
		known[quest] = struct{}{}
	}

	for i := range def.Nodes {
		node := def.Nodes[i]
		for _, req := range node.Require {
			if _, exists := known[req]; !exists {
				return ErrInvalidDefinition
			}
		}

		branches := make(map[BranchID]struct{}, len(node.Branches))
		for _, branch := range node.Branches {
			if branch.ID == "" {
				return ErrInvalidDefinition
			}
			if _, duplicate := branches[branch.ID]; duplicate {
				return ErrInvalidDefinition
			}
			branches[branch.ID] = struct{}{}
			if _, exists := known[branch.Successor]; !exists {
				return ErrInvalidDefinition
			}
		}
	}

	visiting := make(map[QuestID]bool, len(def.Nodes))
	visited := make(map[QuestID]bool, len(def.Nodes))
	var visit func(QuestID) bool
	visit = func(quest QuestID) bool {
		if visiting[quest] {
			return false
		}
		if visited[quest] {
			return true
		}
		visiting[quest] = true
		for i := range def.Nodes {
			if def.Nodes[i].Quest != quest {
				continue
			}
			for _, req := range def.Nodes[i].Require {
				if !visit(req) {
					return false
				}
			}
			break
		}
		delete(visiting, quest)
		visited[quest] = true
		return true
	}
	for quest := range known {
		if !visit(quest) {
			return ErrInvalidDefinition
		}
	}
	return nil
}

package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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

// QuestChain 负责任务链的接受、推进、分支、完成与放弃。
type QuestChain struct {
	def ChainDef
}

func NewQuestChain(def ChainDef) *QuestChain {
	return &QuestChain{def: def}
}

func (c *QuestChain) Accept(quest QuestID, now int64) error {
	return errNotImplemented
}

func (c *QuestChain) Advance(quest QuestID, evt ProgressEvent) (QuestState, error) {
	return "", errNotImplemented
}

func (c *QuestChain) Choose(quest QuestID, branch BranchID) error {
	return errNotImplemented
}

func (c *QuestChain) Abandon(quest QuestID) error {
	return errNotImplemented
}

func (c *QuestChain) Complete(quest QuestID) (Reward, error) {
	return Reward{}, errNotImplemented
}

func (c *QuestChain) State(quest QuestID) QuestState {
	return ""
}

func (c *QuestChain) Counters(quest QuestID) map[string]int64 {
	return nil
}

func (c *QuestChain) Branches(quest QuestID) []BranchID {
	return nil
}

func (c *QuestChain) StableNode(quest QuestID) QuestID {
	return ""
}

func (c *QuestChain) Upgrade(def ChainDef) error {
	return errNotImplemented
}

func (c *QuestChain) Version() int {
	return 0
}

func (c *QuestChain) Progress(quest QuestID) QuestChainState {
	return QuestChainState{}
}

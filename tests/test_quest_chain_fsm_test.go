package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-a-07"
)

func questChainDef() impl.ChainDef {
	return impl.ChainDef{
		Version: 1,
		Nodes: []impl.NodeDef{
			{
				Quest:  "n1",
				Need:   map[string]int64{"kill": 3},
				Reward: impl.Reward{Items: map[string]int64{"gold": 10}, Points: 5},
			},
			{Quest: "n2", Require: []impl.QuestID{"n1"}, Need: map[string]int64{"collect": 2}},
			{Quest: "n3", Require: []impl.QuestID{"n1"}, Need: map[string]int64{"escort": 1}},
		},
	}
}

func branchChainDef() impl.ChainDef {
	return impl.ChainDef{
		Version: 1,
		Nodes: []impl.NodeDef{
			{
				Quest:    "n1",
				Need:     map[string]int64{"talk": 1},
				Branches: []impl.BranchDef{{ID: "b1", Successor: "n2"}, {ID: "b2", Successor: "n3"}},
			},
			{Quest: "n2", Require: []impl.QuestID{"n1"}, Need: map[string]int64{"collect": 1}},
			{Quest: "n3", Require: []impl.QuestID{"n1"}, Need: map[string]int64{"escort": 1}},
		},
	}
}

func TestAcceptFirstNodeBecomesActive(t *testing.T) {
	chain := impl.NewQuestChain(questChainDef())
	if err := chain.Accept("n1", 1000); err != nil {
		t.Fatalf("accept n1: %v", err)
	}
	if got := chain.State("n1"); got != impl.StateActive {
		t.Fatalf("state = %q, want %q", got, impl.StateActive)
	}
	prog := chain.Progress("n1")
	if prog.State != impl.StateActive || prog.Version != 1 {
		t.Fatalf("progress = %+v", prog)
	}
}

func TestAcceptUnknownQuestRejected(t *testing.T) {
	chain := impl.NewQuestChain(questChainDef())
	if err := chain.Accept("missing", 1000); !errors.Is(err, impl.ErrQuestUnknown) {
		t.Fatalf("want ErrQuestUnknown, got %v", err)
	}
}

func TestAcceptLockedNodeRejected(t *testing.T) {
	chain := impl.NewQuestChain(questChainDef())
	if err := chain.Accept("n2", 1000); !errors.Is(err, impl.ErrQuestLocked) {
		t.Fatalf("want ErrQuestLocked, got %v", err)
	}
	if got := chain.State("n2"); got != impl.StateLocked {
		t.Fatalf("state = %q, want %q", got, impl.StateLocked)
	}
	if counters := chain.Counters("n2"); len(counters) != 0 {
		t.Fatalf("rejected accept must not touch counters, got %v", counters)
	}
}

func TestAcceptActiveTwiceRejected(t *testing.T) {
	chain := impl.NewQuestChain(questChainDef())
	if err := chain.Accept("n1", 1000); err != nil {
		t.Fatalf("first accept: %v", err)
	}
	if err := chain.Accept("n1", 2000); !errors.Is(err, impl.ErrQuestActive) {
		t.Fatalf("want ErrQuestActive, got %v", err)
	}
}

func TestAdvanceAccumulatesUntilNeedMet(t *testing.T) {
	chain := impl.NewQuestChain(questChainDef())
	if err := chain.Accept("n1", 1000); err != nil {
		t.Fatalf("accept: %v", err)
	}
	st, err := chain.Advance("n1", impl.ProgressEvent{Seq: 1, Counter: "kill", Amount: 1, At: 1100})
	if err != nil || st != impl.StateActive {
		t.Fatalf("first advance: state=%q err=%v", st, err)
	}
	st, err = chain.Advance("n1", impl.ProgressEvent{Seq: 2, Counter: "kill", Amount: 2, At: 1200})
	if err != nil || st != impl.StateCompleted {
		t.Fatalf("second advance: state=%q err=%v", st, err)
	}
	if counters := chain.Counters("n1"); counters["kill"] != 3 {
		t.Fatalf("counter kill = %d, want 3", counters["kill"])
	}
}

func TestAdvanceOnLockedQuestHasNoSideEffect(t *testing.T) {
	chain := impl.NewQuestChain(questChainDef())
	_, err := chain.Advance("n2", impl.ProgressEvent{Seq: 9, Counter: "collect", Amount: 1, At: 1100})
	if !errors.Is(err, impl.ErrQuestLocked) {
		t.Fatalf("want ErrQuestLocked, got %v", err)
	}
	if got := chain.State("n2"); got != impl.StateLocked {
		t.Fatalf("state = %q, want %q", got, impl.StateLocked)
	}
	if counters := chain.Counters("n2"); len(counters) != 0 {
		t.Fatalf("locked advance must not record progress, got %v", counters)
	}
}

func TestAdvanceRequiresBranchChoice(t *testing.T) {
	chain := impl.NewQuestChain(branchChainDef())
	if err := chain.Accept("n1", 1000); err != nil {
		t.Fatalf("accept: %v", err)
	}
	_, err := chain.Advance("n1", impl.ProgressEvent{Seq: 1, Counter: "talk", Amount: 1, At: 1100})
	if !errors.Is(err, impl.ErrBranchRequired) {
		t.Fatalf("want ErrBranchRequired, got %v", err)
	}
	if got := chain.State("n1"); got != impl.StateActive {
		t.Fatalf("state = %q, want %q", got, impl.StateActive)
	}
}

func TestChooseLocksBranchAndRejectsOther(t *testing.T) {
	chain := impl.NewQuestChain(branchChainDef())
	if err := chain.Accept("n1", 1000); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if err := chain.Choose("n1", "b1"); err != nil {
		t.Fatalf("choose b1: %v", err)
	}
	if err := chain.Choose("n1", "b2"); !errors.Is(err, impl.ErrBranchLocked) {
		t.Fatalf("want ErrBranchLocked, got %v", err)
	}
	if branch := chain.Progress("n1").Branch; branch != impl.BranchID("b1") {
		t.Fatalf("branch = %q, want b1", branch)
	}
}

func TestChooseUnknownBranchRejected(t *testing.T) {
	chain := impl.NewQuestChain(branchChainDef())
	if err := chain.Accept("n1", 1000); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if err := chain.Choose("n1", "b9"); !errors.Is(err, impl.ErrBranchUnknown) {
		t.Fatalf("want ErrBranchUnknown, got %v", err)
	}
	if branch := chain.Progress("n1").Branch; branch != impl.BranchID("") {
		t.Fatalf("branch must stay empty, got %q", branch)
	}
	if err := chain.Choose("n1", "b2"); err != nil {
		t.Fatalf("valid choose after rejection: %v", err)
	}
}

func TestBranchChoiceGatesSuccessorAccept(t *testing.T) {
	chain := impl.NewQuestChain(branchChainDef())
	if err := chain.Accept("n1", 1000); err != nil {
		t.Fatalf("accept n1: %v", err)
	}
	if err := chain.Choose("n1", "b1"); err != nil {
		t.Fatalf("choose b1: %v", err)
	}
	if _, err := chain.Advance("n1", impl.ProgressEvent{Seq: 1, Counter: "talk", Amount: 1, At: 1100}); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if err := chain.Accept("n3", 1200); !errors.Is(err, impl.ErrQuestLocked) {
		t.Fatalf("unselected successor: want ErrQuestLocked, got %v", err)
	}
	if err := chain.Accept("n2", 1200); err != nil {
		t.Fatalf("selected successor accept: %v", err)
	}
}

func TestCompleteGrantsRewardOnce(t *testing.T) {
	chain := impl.NewQuestChain(questChainDef())
	if err := chain.Accept("n1", 1000); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if _, err := chain.Advance("n1", impl.ProgressEvent{Seq: 1, Counter: "kill", Amount: 3, At: 1100}); err != nil {
		t.Fatalf("advance: %v", err)
	}
	reward, err := chain.Complete("n1")
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if !reward.Granted || reward.Points != 5 || reward.Items["gold"] != 10 {
		t.Fatalf("reward = %+v", reward)
	}
	if _, err := chain.Complete("n1"); !errors.Is(err, impl.ErrRewardGranted) {
		t.Fatalf("second complete: want ErrRewardGranted, got %v", err)
	}
	if got := chain.State("n1"); got != impl.StateCompleted {
		t.Fatalf("state = %q, want %q", got, impl.StateCompleted)
	}
}

func TestCompleteBeforeReadyRejected(t *testing.T) {
	chain := impl.NewQuestChain(questChainDef())
	if err := chain.Accept("n1", 1000); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if _, err := chain.Complete("n1"); !errors.Is(err, impl.ErrNotCompletable) {
		t.Fatalf("want ErrNotCompletable, got %v", err)
	}
	if got := chain.State("n1"); got != impl.StateActive {
		t.Fatalf("state = %q, want %q", got, impl.StateActive)
	}
}

func TestAbandonRevertsToStableNodeAndClearsCounters(t *testing.T) {
	chain := impl.NewQuestChain(questChainDef())
	if err := chain.Accept("n1", 1000); err != nil {
		t.Fatalf("accept n1: %v", err)
	}
	if _, err := chain.Advance("n1", impl.ProgressEvent{Seq: 1, Counter: "kill", Amount: 3, At: 1100}); err != nil {
		t.Fatalf("advance n1: %v", err)
	}
	if err := chain.Accept("n2", 1200); err != nil {
		t.Fatalf("accept n2: %v", err)
	}
	if _, err := chain.Advance("n2", impl.ProgressEvent{Seq: 1, Counter: "collect", Amount: 1, At: 1300}); err != nil {
		t.Fatalf("advance n2: %v", err)
	}
	if err := chain.Abandon("n2"); err != nil {
		t.Fatalf("abandon: %v", err)
	}
	if got := chain.State("n2"); got != impl.StateAbandoned {
		t.Fatalf("state = %q, want %q", got, impl.StateAbandoned)
	}
	if counters := chain.Counters("n2"); len(counters) != 0 {
		t.Fatalf("counters must roll back on abandon, got %v", counters)
	}
	if stable := chain.StableNode("n2"); stable != impl.QuestID("n1") {
		t.Fatalf("stable node = %q, want n1", stable)
	}
	if err := chain.Accept("n2", 1400); err != nil {
		t.Fatalf("re-accept after abandon: %v", err)
	}
	if counters := chain.Counters("n2"); len(counters) != 0 {
		t.Fatalf("re-accepted node must start from zero, got %v", counters)
	}
}

func TestUpgradeKeepsRunningInstanceOnPinnedVersion(t *testing.T) {
	chain := impl.NewQuestChain(questChainDef())
	if err := chain.Accept("n1", 1000); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if _, err := chain.Advance("n1", impl.ProgressEvent{Seq: 1, Counter: "kill", Amount: 4, At: 1100}); err != nil {
		t.Fatalf("advance: %v", err)
	}
	upgraded := impl.ChainDef{
		Version: 2,
		Nodes: []impl.NodeDef{
			{Quest: "n1", Need: map[string]int64{"kill": 8}},
			{Quest: "n2", Require: []impl.QuestID{"n1"}, Need: map[string]int64{"collect": 2}},
			{Quest: "n3", Require: []impl.QuestID{"n1"}, Need: map[string]int64{"escort": 1}},
		},
	}
	if err := chain.Upgrade(upgraded); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if got := chain.Version(); got != 2 {
		t.Fatalf("chain version = %d, want 2", got)
	}
	prog := chain.Progress("n1")
	if prog.Version != 1 {
		t.Fatalf("running instance pinned version = %d, want 1", prog.Version)
	}
	if got := chain.State("n1"); got != impl.StateActive {
		t.Fatalf("state after upgrade = %q, want %q", got, impl.StateActive)
	}
	st, err := chain.Advance("n1", impl.ProgressEvent{Seq: 2, Counter: "kill", Amount: 1, At: 1200})
	if err != nil {
		t.Fatalf("advance after upgrade: %v", err)
	}
	if st != impl.StateCompleted {
		t.Fatalf("state = %q, want %q under pinned need", st, impl.StateCompleted)
	}
}

func TestStateOfUnknownQuestIsLocked(t *testing.T) {
	chain := impl.NewQuestChain(questChainDef())
	if got := chain.State("missing"); got != impl.StateLocked {
		t.Fatalf("state = %q, want %q", got, impl.StateLocked)
	}
}

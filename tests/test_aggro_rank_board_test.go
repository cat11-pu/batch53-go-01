package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-a-04"
)

func aggroCfg() impl.AggroConfig {
	return impl.AggroConfig{
		MaxPerSource:       1000,
		RangedFactor:       0.5,
		Hysteresis:         0.2,
		DecayPercentPerSec: 25,
	}
}

func TestAddThreatMeleeFull(t *testing.T) {
	b := impl.NewAggroBoard(aggroCfg())
	if got := b.AddThreat("mob-1", "tank", 100, impl.ThreatMelee); got != 100 {
		t.Fatalf("total after add = %d, want 100", got)
	}
	rows := b.Snapshot("mob-1")
	if len(rows) != 1 || rows[0].Source != "tank" || rows[0].Threat != 100 {
		t.Fatalf("snapshot = %+v, want one tank row with 100 threat", rows)
	}
	if got := b.Total("mob-1"); got != 100 {
		t.Fatalf("total = %d, want 100", got)
	}
}

func TestAddThreatRangedScaled(t *testing.T) {
	b := impl.NewAggroBoard(aggroCfg())
	if got := b.AddThreat("mob-1", "hunter", 101, impl.ThreatRanged); got != 50 {
		t.Fatalf("ranged total = %d, want the floored 50", got)
	}
	rows := b.Snapshot("mob-1")
	if len(rows) != 1 || rows[0].Threat != 50 {
		t.Fatalf("snapshot = %+v, want the floored ranged threat", rows)
	}
	if got := b.Total("mob-1"); got != 50 {
		t.Fatalf("total = %d, want 50", got)
	}
}

func TestAddThreatCapsPerSource(t *testing.T) {
	cfg := aggroCfg()
	cfg.MaxPerSource = 100
	b := impl.NewAggroBoard(cfg)
	if got := b.AddThreat("mob-1", "tank", 80, impl.ThreatMelee); got != 80 {
		t.Fatalf("first add = %d, want 80", got)
	}
	if got := b.AddThreat("mob-1", "tank", 50, impl.ThreatMelee); got != 100 {
		t.Fatalf("capped add = %d, want 100", got)
	}
	if got := b.Total("mob-1"); got != 100 {
		t.Fatalf("total = %d, want the cap 100", got)
	}
}

func TestAddThreatIgnoresNonPositive(t *testing.T) {
	b := impl.NewAggroBoard(aggroCfg())
	b.AddThreat("mob-1", "tank", 60, impl.ThreatMelee)
	if got := b.AddThreat("mob-1", "tank", 0, impl.ThreatMelee); got != 60 {
		t.Fatalf("zero add = %d, want 60", got)
	}
	if got := b.AddThreat("mob-1", "tank", -20, impl.ThreatMelee); got != 60 {
		t.Fatalf("negative add = %d, want 60", got)
	}
	if got := b.Total("mob-1"); got != 60 {
		t.Fatalf("total = %d, want 60", got)
	}
	if rows := b.Snapshot("mob-1"); len(rows) != 1 {
		t.Fatalf("snapshot = %+v, want a single row", rows)
	}
}

func TestAddThreatRanksSources(t *testing.T) {
	b := impl.NewAggroBoard(aggroCfg())
	b.AddThreat("mob-1", "tank", 50, impl.ThreatMelee)
	b.AddThreat("mob-1", "rogue", 70, impl.ThreatMelee)
	if got := b.Total("mob-1"); got != 120 {
		t.Fatalf("total = %d, want 120", got)
	}
	rows := b.Snapshot("mob-1")
	if len(rows) != 2 || rows[0].Source != "rogue" || rows[0].Threat != 70 || rows[1].Source != "tank" {
		t.Fatalf("snapshot = %+v, want rogue then tank", rows)
	}
}

func TestDecayReducesPerSecond(t *testing.T) {
	b := impl.NewAggroBoard(aggroCfg())
	b.AddThreat("mob-1", "tank", 160, impl.ThreatMelee)
	b.AddThreat("mob-1", "rogue", 80, impl.ThreatMelee)
	if got := b.Decay("mob-1", 2000); got != 2 {
		t.Fatalf("decayed rows = %d, want 2", got)
	}
	if got := b.Total("mob-1"); got != 135 {
		t.Fatalf("total = %d, want 135 after two seconds of 25%% decay", got)
	}
	if got := b.Decay("mob-1", 2000); got != 0 {
		t.Fatalf("repeated decay = %d, want 0", got)
	}
	if got := b.Total("mob-1"); got != 135 {
		t.Fatalf("total = %d, want 135 unchanged", got)
	}
}

func TestDecaySkipsPartialSecond(t *testing.T) {
	b := impl.NewAggroBoard(aggroCfg())
	b.AddThreat("mob-1", "tank", 80, impl.ThreatMelee)
	if got := b.Decay("mob-1", 999); got != 0 {
		t.Fatalf("decayed rows = %d, want 0 before a full second", got)
	}
	if got := b.Total("mob-1"); got != 80 {
		t.Fatalf("total = %d, want 80", got)
	}
	if got := b.Decay("mob-1", 1000); got != 1 {
		t.Fatalf("decayed rows = %d, want 1", got)
	}
	if got := b.Total("mob-1"); got != 60 {
		t.Fatalf("total = %d, want 60", got)
	}
}

func TestCurrentTargetPicksHighest(t *testing.T) {
	b := impl.NewAggroBoard(aggroCfg())
	b.AddThreat("mob-1", "tank", 50, impl.ThreatMelee)
	b.AddThreat("mob-1", "rogue", 70, impl.ThreatMelee)
	target, ok := b.CurrentTarget("mob-1", 100)
	if !ok || target != "rogue" {
		t.Fatalf("target = %q ok=%v, want rogue", target, ok)
	}
	if _, ok := b.CurrentTarget("mob-none", 100); ok {
		t.Fatal("an empty threat table returned a target")
	}
}

func TestCurrentTargetHysteresis(t *testing.T) {
	b := impl.NewAggroBoard(aggroCfg())
	b.AddThreat("mob-1", "tank", 100, impl.ThreatMelee)
	if target, ok := b.CurrentTarget("mob-1", 10); !ok || target != "tank" {
		t.Fatalf("initial target = %q ok=%v, want tank", target, ok)
	}
	b.AddThreat("mob-1", "rogue", 110, impl.ThreatMelee)
	if target, _ := b.CurrentTarget("mob-1", 20); target != "tank" {
		t.Fatalf("target = %q, want tank to keep the mob below the hysteresis band", target)
	}
	b.AddThreat("mob-1", "rogue", 20, impl.ThreatMelee)
	if target, _ := b.CurrentTarget("mob-1", 30); target != "rogue" {
		t.Fatalf("target = %q, want rogue after crossing the hysteresis band", target)
	}
}

func TestCurrentTargetTieByRecentAdd(t *testing.T) {
	b := impl.NewAggroBoard(aggroCfg())
	b.AddThreat("mob-1", "tank", 100, impl.ThreatMelee)
	b.AddThreat("mob-1", "rogue", 100, impl.ThreatMelee)
	target, ok := b.CurrentTarget("mob-1", 10)
	if !ok || target != "rogue" {
		t.Fatalf("target = %q ok=%v, want the most recently added source", target, ok)
	}
}

func TestTauntForcesThenExpires(t *testing.T) {
	b := impl.NewAggroBoard(aggroCfg())
	b.AddThreat("mob-1", "tank", 100, impl.ThreatMelee)
	b.AddThreat("mob-1", "rogue", 10, impl.ThreatMelee)
	if err := b.Taunt("mob-1", "rogue", 5000); err != nil {
		t.Fatalf("taunt: %v", err)
	}
	if target, ok := b.CurrentTarget("mob-1", 1000); !ok || target != "rogue" {
		t.Fatalf("target during the taunt = %q ok=%v, want rogue", target, ok)
	}
	if src, ok := b.TauntActive("mob-1", 1000); !ok || src != "rogue" {
		t.Fatalf("taunt active = %q ok=%v, want rogue", src, ok)
	}
	if target, _ := b.CurrentTarget("mob-1", 5000); target != "tank" {
		t.Fatalf("target after the taunt = %q, want the threat leader tank", target)
	}
	if _, ok := b.TauntActive("mob-1", 5000); ok {
		t.Fatal("taunt is still reported active at its expiry time")
	}
}

func TestTauntValidatesSource(t *testing.T) {
	b := impl.NewAggroBoard(aggroCfg())
	if err := b.Taunt("mob-none", "tank", 5000); !errors.Is(err, impl.ErrUnknownMob) {
		t.Fatalf("unknown mob: want ErrUnknownMob, got %v", err)
	}
	b.AddThreat("mob-1", "tank", 30, impl.ThreatMelee)
	if err := b.Taunt("mob-1", "ghost", 5000); !errors.Is(err, impl.ErrUnknownSource) {
		t.Fatalf("unknown source: want ErrUnknownSource, got %v", err)
	}
}

func TestTransferMovesFraction(t *testing.T) {
	b := impl.NewAggroBoard(aggroCfg())
	b.AddThreat("mob-1", "tank", 100, impl.ThreatMelee)
	b.AddThreat("mob-2", "tank", 51, impl.ThreatMelee)
	if err := b.Transfer("tank", "rogue", 0.5); err != nil {
		t.Fatalf("transfer: %v", err)
	}
	if got := b.Total("mob-1"); got != 100 {
		t.Fatalf("mob-1 total = %d, want 100 preserved by the transfer", got)
	}
	rows := b.Snapshot("mob-1")
	if len(rows) != 2 || rows[0].Threat != 50 || rows[1].Threat != 50 {
		t.Fatalf("mob-1 snapshot = %+v, want 50/50", rows)
	}
	if got := b.Total("mob-2"); got != 51 {
		t.Fatalf("mob-2 total = %d, want 51; the floored move keeps the remainder", got)
	}
	kept := int64(-1)
	moved := int64(-1)
	for _, row := range b.Snapshot("mob-2") {
		switch row.Source {
		case "tank":
			kept = row.Threat
		case "rogue":
			moved = row.Threat
		}
	}
	if kept != 26 || moved != 25 {
		t.Fatalf("mob-2 tank=%d rogue=%d, want 26 kept and 25 moved", kept, moved)
	}
	if err := b.Transfer("tank", "rogue", 0); !errors.Is(err, impl.ErrBadRatio) {
		t.Fatalf("zero ratio: want ErrBadRatio, got %v", err)
	}
	if err := b.Transfer("tank", "rogue", 1.5); !errors.Is(err, impl.ErrBadRatio) {
		t.Fatalf("ratio above one: want ErrBadRatio, got %v", err)
	}
	if err := b.Transfer("ghost", "rogue", 0.5); !errors.Is(err, impl.ErrUnknownSource) {
		t.Fatalf("unknown source: want ErrUnknownSource, got %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	b := impl.NewAggroBoard(aggroCfg())
	entries := []impl.AggroEntry{
		{Source: "tank", Threat: 30, Seq: 1},
		{Source: "rogue", Threat: 20, Seq: 2},
	}
	if err := b.Restore("mob-1", entries); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := b.Total("mob-1"); got != 50 {
		t.Fatalf("total = %d, want 50", got)
	}
	if target, _ := b.CurrentTarget("mob-1", 100); target != "rogue" {
		t.Fatalf("target = %q, want rogue", target)
	}
	copied := b.Snapshot("mob-1")
	copied[0].Threat = 999
	if got := b.Total("mob-1"); got != 50 {
		t.Fatalf("total = %d after mutating the snapshot copy, want 50", got)
	}
	duplicate := []impl.AggroEntry{{Source: "tank", Threat: 10, Seq: 1}, {Source: "tank", Threat: 5, Seq: 2}}
	if err := b.Restore("mob-2", duplicate); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("duplicate source: want ErrBadSnapshot, got %v", err)
	}
	negative := []impl.AggroEntry{{Source: "tank", Threat: -1, Seq: 1}}
	if err := b.Restore("mob-3", negative); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("negative threat: want ErrBadSnapshot, got %v", err)
	}
}

func TestClearAndDropResetThreat(t *testing.T) {
	b := impl.NewAggroBoard(aggroCfg())
	b.AddThreat("mob-1", "tank", 60, impl.ThreatMelee)
	b.AddThreat("mob-1", "rogue", 40, impl.ThreatMelee)
	b.AddThreat("mob-2", "tank", 30, impl.ThreatMelee)
	if got := b.Drop("tank"); got != 2 {
		t.Fatalf("drop touched %d mobs, want 2", got)
	}
	if got := b.Total("mob-1"); got != 40 {
		t.Fatalf("mob-1 total = %d, want the rogue's 40", got)
	}
	if got := b.Total("mob-2"); got != 0 {
		t.Fatalf("mob-2 total = %d, want 0", got)
	}
	if target, _ := b.CurrentTarget("mob-1", 100); target != "rogue" {
		t.Fatalf("target = %q, want rogue after the drop", target)
	}
	if got := b.Clear("mob-1"); got != 1 {
		t.Fatalf("clear removed %d rows, want 1", got)
	}
	if got := b.Total("mob-1"); got != 0 {
		t.Fatalf("mob-1 total = %d, want 0", got)
	}
	if _, ok := b.CurrentTarget("mob-1", 100); ok {
		t.Fatal("cleared table still returns a target")
	}
}

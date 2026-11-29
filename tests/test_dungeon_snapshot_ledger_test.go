package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-a-13"
)

func newLedger() *impl.SnapshotLedger {
	return impl.NewSnapshotLedger(impl.SnapshotConfig{Keep: 3, MaxEvents: 16})
}

func wantStrings(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("strings = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("strings = %v, want %v", got, want)
		}
	}
}

func wantGens(t *testing.T, got, want []impl.Gen) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("gens = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("gens = %v, want %v", got, want)
		}
	}
}

func TestCheckpointStartsAtGenOne(t *testing.T) {
	lg := newLedger()
	gen, err := lg.Checkpoint("run-a", impl.RunState{Floor: 1}, 1000)
	if err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}
	if gen != 1 {
		t.Fatalf("gen = %d, want 1", gen)
	}
	if got, ok := lg.Latest("run-a"); !ok || got != 1 {
		t.Fatalf("Latest = %v,%v, want 1,true", got, ok)
	}
}

func TestCheckpointAdvancesGeneration(t *testing.T) {
	lg := newLedger()
	for want := impl.Gen(1); want <= 3; want++ {
		gen, err := lg.Checkpoint("run-b", impl.RunState{Floor: int(want)}, 1000)
		if err != nil {
			t.Fatalf("Checkpoint: %v", err)
		}
		if gen != want {
			t.Fatalf("gen = %d, want %d", gen, want)
		}
	}
	if got, ok := lg.Latest("run-b"); !ok || got != 3 {
		t.Fatalf("Latest = %v,%v, want 3,true", got, ok)
	}
}

func TestDeltaRequiresCheckpoint(t *testing.T) {
	lg := newLedger()
	if err := lg.Delta("ghost", impl.RunEvent{Seq: 1, Floor: 2}); !errors.Is(err, impl.ErrRunUnknown) {
		t.Fatalf("want ErrRunUnknown, got %v", err)
	}
}

func TestRestoreAppliesDeltas(t *testing.T) {
	lg := newLedger()
	if _, err := lg.Checkpoint("run-c", impl.RunState{Floor: 1, Members: []string{"a"}}, 1000); err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}
	for _, ev := range []impl.RunEvent{
		{Seq: 1, Floor: 2},
		{Seq: 2, Member: "b"},
		{Seq: 3, Loot: "sword"},
	} {
		if err := lg.Delta("run-c", ev); err != nil {
			t.Fatalf("Delta(%+v): %v", ev, err)
		}
	}
	st, err := lg.Restore("run-c", 1)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if st.Floor != 2 {
		t.Fatalf("floor = %d, want 2", st.Floor)
	}
	wantStrings(t, st.Members, []string{"a", "b"})
	wantStrings(t, st.Loot, []string{"sword"})
}

func TestRestoreUnknownGenFails(t *testing.T) {
	lg := newLedger()
	if _, err := lg.Checkpoint("run-d", impl.RunState{Floor: 1}, 1000); err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}
	if _, err := lg.Restore("run-d", 9); !errors.Is(err, impl.ErrGenUnknown) {
		t.Fatalf("want ErrGenUnknown, got %v", err)
	}
}

func TestRestorePrunedGenReturnsGenGone(t *testing.T) {
	lg := newLedger()
	for i := 0; i < 3; i++ {
		if _, err := lg.Checkpoint("run-e", impl.RunState{Floor: i + 1}, 1000); err != nil {
			t.Fatalf("Checkpoint: %v", err)
		}
	}
	if n := lg.Prune(1); n != 2 {
		t.Fatalf("prune = %d, want 2", n)
	}
	if _, err := lg.Restore("run-e", 1); !errors.Is(err, impl.ErrGenGone) {
		t.Fatalf("want ErrGenGone, got %v", err)
	}
	st, err := lg.Restore("run-e", 3)
	if err != nil {
		t.Fatalf("Restore latest: %v", err)
	}
	if st.Floor != 3 {
		t.Fatalf("floor = %d, want 3", st.Floor)
	}
}

func TestPruneKeepsRecentGens(t *testing.T) {
	lg := newLedger()
	for i := 0; i < 4; i++ {
		if _, err := lg.Checkpoint("run-f", impl.RunState{Floor: i + 1}, 1000); err != nil {
			t.Fatalf("Checkpoint: %v", err)
		}
	}
	if n := lg.Prune(2); n != 2 {
		t.Fatalf("prune = %d, want 2", n)
	}
	wantGens(t, lg.Gens("run-f"), []impl.Gen{3, 4})
}

func TestLatestReportsNewestGen(t *testing.T) {
	lg := newLedger()
	for i := 0; i < 3; i++ {
		if _, err := lg.Checkpoint("run-g", impl.RunState{Floor: i + 1}, 1000); err != nil {
			t.Fatalf("Checkpoint: %v", err)
		}
	}
	if got, ok := lg.Latest("run-g"); !ok || got != 3 {
		t.Fatalf("Latest = %v,%v, want 3,true", got, ok)
	}
	if _, ok := lg.Latest("missing"); ok {
		t.Fatalf("Latest reported a generation for an unknown run")
	}
}

func TestDeltaRejectsDuplicateSeq(t *testing.T) {
	lg := newLedger()
	if _, err := lg.Checkpoint("run-h", impl.RunState{Floor: 1}, 1000); err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}
	if err := lg.Delta("run-h", impl.RunEvent{Seq: 1, Floor: 2}); err != nil {
		t.Fatalf("first Delta: %v", err)
	}
	if err := lg.Delta("run-h", impl.RunEvent{Seq: 1, Floor: 3}); !errors.Is(err, impl.ErrSeqOrder) {
		t.Fatalf("want ErrSeqOrder, got %v", err)
	}
	if n := lg.DeltaCount("run-h"); n != 1 {
		t.Fatalf("delta count = %d, want 1", n)
	}
}

func TestVerifyOnContiguousGensSucceeds(t *testing.T) {
	lg := newLedger()
	if _, err := lg.Checkpoint("run-i", impl.RunState{Floor: 1}, 1000); err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}
	if err := lg.Delta("run-i", impl.RunEvent{Seq: 1, Floor: 2}); err != nil {
		t.Fatalf("Delta 1: %v", err)
	}
	if err := lg.Delta("run-i", impl.RunEvent{Seq: 2, Member: "x"}); err != nil {
		t.Fatalf("Delta 2: %v", err)
	}
	if err := lg.Verify("run-i", 1); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

func TestSealTwiceReturnsAlreadySealed(t *testing.T) {
	lg := newLedger()
	if _, err := lg.Checkpoint("run-j", impl.RunState{Floor: 4}, 1000); err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}
	if err := lg.Seal("run-j", 1); err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if err := lg.Seal("run-j", 1); !errors.Is(err, impl.ErrAlreadySealed) {
		t.Fatalf("want ErrAlreadySealed, got %v", err)
	}
}

func TestEventsReturnsDeltasInOrder(t *testing.T) {
	lg := newLedger()
	if _, err := lg.Checkpoint("run-k", impl.RunState{Floor: 1}, 1000); err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}
	if err := lg.Delta("run-k", impl.RunEvent{Seq: 1, Floor: 5}); err != nil {
		t.Fatalf("Delta 1: %v", err)
	}
	if err := lg.Delta("run-k", impl.RunEvent{Seq: 2, Member: "y"}); err != nil {
		t.Fatalf("Delta 2: %v", err)
	}
	evs, err := lg.Events("run-k", 1)
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if len(evs) != 2 {
		t.Fatalf("events = %d, want 2", len(evs))
	}
	if evs[0].Seq != 1 || evs[0].Floor != 5 {
		t.Fatalf("event 0 = %+v", evs[0])
	}
	if evs[1].Seq != 2 || evs[1].Member != "y" {
		t.Fatalf("event 1 = %+v", evs[1])
	}
}

func TestCheckpointCapturesMembersAndLoot(t *testing.T) {
	lg := newLedger()
	if _, err := lg.Checkpoint("run-l", impl.RunState{
		Floor:   2,
		Members: []string{"m1", "m2"},
		Loot:    []string{"l1"},
	}, 1000); err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}
	st, err := lg.Restore("run-l", 1)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if st.Floor != 2 {
		t.Fatalf("floor = %d, want 2", st.Floor)
	}
	wantStrings(t, st.Members, []string{"m1", "m2"})
	wantStrings(t, st.Loot, []string{"l1"})
}

func TestResetRemovesRun(t *testing.T) {
	lg := newLedger()
	if _, err := lg.Checkpoint("run-m", impl.RunState{Floor: 1}, 1000); err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}
	if err := lg.Reset("run-m"); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if _, ok := lg.Latest("run-m"); ok {
		t.Fatalf("run still present after Reset")
	}
	if _, err := lg.Restore("run-m", 1); !errors.Is(err, impl.ErrRunUnknown) {
		t.Fatalf("want ErrRunUnknown, got %v", err)
	}
	if err := lg.Reset("run-m"); !errors.Is(err, impl.ErrRunUnknown) {
		t.Fatalf("want ErrRunUnknown on second Reset, got %v", err)
	}
}

func TestGensListsAllGenerations(t *testing.T) {
	lg := newLedger()
	for i := 0; i < 3; i++ {
		if _, err := lg.Checkpoint("run-n", impl.RunState{Floor: i + 1}, 1000); err != nil {
			t.Fatalf("Checkpoint: %v", err)
		}
	}
	wantGens(t, lg.Gens("run-n"), []impl.Gen{1, 2, 3})
}

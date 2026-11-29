package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-a-24"
)

const base = int64(1700006400000)

func verifyConfig() impl.VerifyConfig {
	return impl.VerifyConfig{
		MaxEvents:      64,
		WaitLimitMs:    5000,
		PricePerDamage: 2,
		MaxReward:      1000,
	}
}

func newVerifier() *impl.SettlementProof {
	return impl.NewSettlementVerifier(verifyConfig())
}

func sampleEvents() []impl.BattleEvent {
	return []impl.BattleEvent{
		{Seq: 1, Kind: "damage", Actor: "hero", Value: 120, At: base + 1000},
		{Seq: 2, Kind: "damage", Actor: "hero", Value: 80, At: base + 2000},
		{Seq: 3, Kind: "drop", Actor: "gold", Value: 3, At: base + 3000},
		{Seq: 4, Kind: "drop", Actor: "gold", Value: 2, At: base + 4000},
		{Seq: 5, Kind: "drop", Actor: "gem", Value: 1, At: base + 5000},
	}
}

func battleResult(matchID string, events []impl.BattleEvent) impl.BattleResult {
	return impl.BattleResult{
		MatchID:  impl.MatchID(matchID),
		Events:   events,
		EndedAt:  base,
		Duration: 120000,
	}
}

func submitVerified(t *testing.T, v *impl.SettlementProof, res impl.BattleResult) impl.Digest {
	t.Helper()
	dig, err := v.Recompute(res)
	if err != nil {
		t.Fatalf("recompute: %v", err)
	}
	res.ClientDigest = dig
	verdict, err := v.Submit(res)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if verdict.Status != impl.VerdictVerified {
		t.Fatalf("want verified got %+v", verdict)
	}
	return dig
}

func TestRecomputeDigestDeterministic(t *testing.T) {
	v := newVerifier()
	events := sampleEvents()
	first, err := v.Recompute(battleResult("m-1", events))
	if err != nil {
		t.Fatalf("recompute: %v", err)
	}
	if len(first) != 64 {
		t.Fatalf("digest want 64 hex chars got %d", len(first))
	}
	shuffled := []impl.BattleEvent{events[3], events[0], events[4], events[2], events[1]}
	second, err := v.Recompute(battleResult("m-1", shuffled))
	if err != nil {
		t.Fatalf("recompute shuffled: %v", err)
	}
	if first != second {
		t.Fatalf("order must not change digest: %q vs %q", first, second)
	}
	changed := sampleEvents()
	changed[4].Value = 2
	third, err := v.Recompute(battleResult("m-1", changed))
	if err != nil {
		t.Fatalf("recompute changed: %v", err)
	}
	if third == first {
		t.Fatal("changed event value must change digest")
	}
}

func TestRecomputeRejectsDuplicateSeq(t *testing.T) {
	v := newVerifier()
	events := []impl.BattleEvent{
		{Seq: 1, Kind: "damage", Actor: "hero", Value: 10, At: base},
		{Seq: 1, Kind: "damage", Actor: "hero", Value: 20, At: base + 1},
	}
	if _, err := v.Recompute(battleResult("m-1", events)); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("want ErrDuplicateEvent got %v", err)
	}
}

func TestRecomputeRejectsBadInput(t *testing.T) {
	v := newVerifier()
	if _, err := v.Recompute(impl.BattleResult{Events: sampleEvents()}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty match want ErrInvalidInput got %v", err)
	}
	if _, err := v.Recompute(impl.BattleResult{MatchID: "m-1"}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty events want ErrInvalidInput got %v", err)
	}
	events := sampleEvents()
	events[0].Seq = 0
	if _, err := v.Recompute(battleResult("m-1", events)); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("seq zero want ErrInvalidInput got %v", err)
	}
}

func TestRecomputeRejectsEventBudget(t *testing.T) {
	cfg := verifyConfig()
	cfg.MaxEvents = 2
	v := impl.NewSettlementVerifier(cfg)
	events := sampleEvents()[:3]
	if _, err := v.Recompute(battleResult("m-1", events)); !errors.Is(err, impl.ErrEventBudget) {
		t.Fatalf("want ErrEventBudget got %v", err)
	}
}

func TestCompareDigests(t *testing.T) {
	v := newVerifier()
	same := v.Compare("abc", "abc")
	if same.Status != impl.VerdictVerified {
		t.Fatalf("equal digests want verified got %+v", same)
	}
	if len(same.Reasons) != 0 {
		t.Fatalf("equal digests want no reasons got %v", same.Reasons)
	}
	if same.ClientDigest != "abc" || same.ServerDigest != "abc" {
		t.Fatalf("comparison must echo digests, got %+v", same)
	}
	diff := v.Compare("abc", "abd")
	if diff.Status != impl.VerdictMismatch {
		t.Fatalf("different digests want mismatch got %+v", diff)
	}
	if len(diff.Reasons) == 0 || diff.Reasons[0] == "" {
		t.Fatalf("mismatch want non-empty reason got %v", diff.Reasons)
	}
}

func TestSubmitVerified(t *testing.T) {
	v := newVerifier()
	res := battleResult("m-1", sampleEvents())
	dig, err := v.Recompute(res)
	if err != nil {
		t.Fatalf("recompute: %v", err)
	}
	res.ClientDigest = dig
	verdict, err := v.Submit(res)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if verdict.Status != impl.VerdictVerified || verdict.MatchID != "m-1" {
		t.Fatalf("want verified m-1 got %+v", verdict)
	}
	if verdict.ServerDigest != dig || verdict.ClientDigest != dig {
		t.Fatalf("digests want %q got %+v", dig, verdict)
	}
}

func TestSubmitMismatchQuarantines(t *testing.T) {
	v := newVerifier()
	res := battleResult("m-1", sampleEvents())
	res.ClientDigest = "client-forged"
	verdict, err := v.Submit(res)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if verdict.Status != impl.VerdictQuarantined {
		t.Fatalf("mismatch want quarantined got %+v", verdict)
	}
	if len(verdict.Reasons) == 0 || verdict.Reasons[0] == "" {
		t.Fatalf("mismatch want reason got %v", verdict.Reasons)
	}
	if verdict.ServerDigest == res.ClientDigest {
		t.Fatal("server digest must be recomputed, not copied")
	}
	if _, err := v.Settle("m-1"); !errors.Is(err, impl.ErrQuarantined) {
		t.Fatalf("settle quarantined want ErrQuarantined got %v", err)
	}
}

func TestSettleUnknownMatch(t *testing.T) {
	v := newVerifier()
	if _, err := v.Settle("ghost"); !errors.Is(err, impl.ErrMatchUnknown) {
		t.Fatalf("unknown settle want ErrMatchUnknown got %v", err)
	}
	if err := v.Quarantine("ghost", "manual hold"); !errors.Is(err, impl.ErrMatchUnknown) {
		t.Fatalf("unknown quarantine want ErrMatchUnknown got %v", err)
	}
}

func TestSettleComputesRewards(t *testing.T) {
	v := newVerifier()
	dig := submitVerified(t, v, battleResult("m-1", sampleEvents()))
	st, err := v.Settle("m-1")
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if st.MatchID != "m-1" || st.Damage != 200 || st.Amount != 400 {
		t.Fatalf("unexpected settlement %+v", st)
	}
	wantDrops := []impl.Drop{{Item: "gem", Qty: 1}, {Item: "gold", Qty: 5}}
	if !reflect.DeepEqual(st.Drops, wantDrops) {
		t.Fatalf("drops want %+v got %+v", wantDrops, st.Drops)
	}
	if st.RewardKey != "m-1:"+string(dig) {
		t.Fatalf("reward key want %q got %q", "m-1:"+string(dig), st.RewardKey)
	}
	if st.Duration != 120000 || st.At != base || st.Released {
		t.Fatalf("unexpected settlement timing %+v", st)
	}
}

func TestSettleIdempotent(t *testing.T) {
	v := newVerifier()
	submitVerified(t, v, battleResult("m-1", sampleEvents()))
	first, err := v.Settle("m-1")
	if err != nil {
		t.Fatalf("first settle: %v", err)
	}
	second, err := v.Settle("m-1")
	if err != nil {
		t.Fatalf("second settle: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeat settle want %+v got %+v", first, second)
	}
}

func TestQuarantineThenRelease(t *testing.T) {
	v := newVerifier()
	submitVerified(t, v, battleResult("m-2", sampleEvents()))
	if err := v.Quarantine("m-2", "manual hold"); err != nil {
		t.Fatalf("quarantine: %v", err)
	}
	if _, err := v.Settle("m-2"); !errors.Is(err, impl.ErrQuarantined) {
		t.Fatalf("settle while quarantined want ErrQuarantined got %v", err)
	}
	if err := v.Release("m-2"); err != nil {
		t.Fatalf("release: %v", err)
	}
	first, err := v.Settle("m-2")
	if err != nil {
		t.Fatalf("settle after release: %v", err)
	}
	if err := v.Release("m-2"); err != nil {
		t.Fatalf("second release must be idempotent: %v", err)
	}
	second, err := v.Settle("m-2")
	if err != nil {
		t.Fatalf("settle after second release: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("settlement must not change, want %+v got %+v", first, second)
	}
}

func TestQuarantineRejectsEmptyReason(t *testing.T) {
	v := newVerifier()
	submitVerified(t, v, battleResult("m-3", sampleEvents()))
	if err := v.Quarantine("m-3", ""); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty reason want ErrInvalidInput got %v", err)
	}
}

func TestReplayKeepsSettlement(t *testing.T) {
	v := newVerifier()
	dig := submitVerified(t, v, battleResult("m-4", sampleEvents()))
	first, err := v.Settle("m-4")
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	verdict, err := v.Replay("m-4")
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if verdict.Status != impl.VerdictVerified || verdict.ServerDigest != dig {
		t.Fatalf("replay want verified %q got %+v", dig, verdict)
	}
	second, err := v.Settle("m-4")
	if err != nil {
		t.Fatalf("settle after replay: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("replay must not change settlement, want %+v got %+v", first, second)
	}
}

func TestSnapshotRestoreKeepsVerdict(t *testing.T) {
	v := newVerifier()
	dig := submitVerified(t, v, battleResult("m-5", sampleEvents()))
	want, err := v.Settle("m-5")
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	snap := v.Snapshot()
	restored := newVerifier()
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	got, err := restored.Settle("m-5")
	if err != nil {
		t.Fatalf("settle after restore: %v", err)
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("restored settlement want %+v got %+v", want, got)
	}
	verdict, err := restored.Replay("m-5")
	if err != nil {
		t.Fatalf("replay after restore: %v", err)
	}
	if verdict.Status != impl.VerdictVerified || verdict.ServerDigest != dig {
		t.Fatalf("restored verdict want verified %q got %+v", dig, verdict)
	}
}

func TestConcurrentSettleSingleResult(t *testing.T) {
	v := newVerifier()
	submitVerified(t, v, battleResult("m-6", sampleEvents()))
	const workers = 8
	var mu sync.Mutex
	var wg sync.WaitGroup
	out := make([]impl.Settlement, 0, workers)
	errs := make([]error, 0, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, err := v.Settle("m-6")
			mu.Lock()
			defer mu.Unlock()
			out = append(out, st)
			errs = append(errs, err)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("concurrent settle: %v", err)
		}
	}
	for _, st := range out {
		if !reflect.DeepEqual(out[0], st) {
			t.Fatalf("settlements differ: %+v vs %+v", out[0], st)
		}
	}
}

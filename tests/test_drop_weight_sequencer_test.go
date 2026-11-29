package task

import (
	"errors"
	"strconv"
	"testing"

	impl "gsb/batch53-go-game-a-05"
)

func baseTables() []impl.DropTable {
	return []impl.DropTable{
		{
			ID: "boss",
			Entries: []impl.DropEntry{
				{Item: "sword", Weight: 50},
				{Item: "shield", Weight: 50},
			},
		},
		{
			ID: "rare",
			Entries: []impl.DropEntry{
				{Item: "ring", Weight: 1},
			},
		},
	}
}

func rollReq(id, table, scope string, count int) impl.RollRequest {
	return impl.RollRequest{
		RollID:  impl.RollID(id),
		TableID: table,
		Scope:   impl.ScopeID(scope),
		Count:   count,
	}
}

func TestRollReturnsRequestedCount(t *testing.T) {
	r := impl.NewDropRoller(baseTables(), 7)
	res, err := r.Roll(rollReq("r1", "boss", "enc-1", 3))
	if err != nil {
		t.Fatalf("roll: %v", err)
	}
	if res.RollID != "r1" || res.TableID != "boss" || res.Scope != "enc-1" {
		t.Fatalf("result = %+v, want the request echoed", res)
	}
	if res.Seq != 1 {
		t.Fatalf("seq = %d, want 1", res.Seq)
	}
	if len(res.Items) != 3 {
		t.Fatalf("items = %v, want 3 draws", res.Items)
	}
	for _, item := range res.Items {
		if item != "sword" && item != "shield" {
			t.Fatalf("item %q is not on the boss table", item)
		}
	}
	trace := r.Explain("r1")
	if !trace.Rolled || trace.Seq != 1 || len(trace.Items) != 3 {
		t.Fatalf("trace = %+v, want a stored roll with 3 items", trace)
	}
}

func TestRollIsDeterministicForSameSeed(t *testing.T) {
	a := impl.NewDropRoller(baseTables(), 42)
	b := impl.NewDropRoller(baseTables(), 42)
	first, err := a.Roll(rollReq("r1", "boss", "enc-1", 2))
	if err != nil {
		t.Fatalf("roll a: %v", err)
	}
	second, err := b.Roll(rollReq("r1", "boss", "enc-1", 2))
	if err != nil {
		t.Fatalf("roll b: %v", err)
	}
	if len(first.Items) != 2 || len(second.Items) != 2 {
		t.Fatalf("items = %v / %v, want two draws each", first.Items, second.Items)
	}
	for i := range first.Items {
		if first.Items[i] != second.Items[i] {
			t.Fatalf("draw %d = %q vs %q, want identical draws for the same seed", i, first.Items[i], second.Items[i])
		}
	}
}

func TestRollReplaysSameRollID(t *testing.T) {
	r := impl.NewDropRoller(baseTables(), 9)
	first, err := r.Roll(rollReq("r1", "boss", "enc-1", 2))
	if err != nil {
		t.Fatalf("first roll: %v", err)
	}
	second, err := r.Roll(rollReq("r1", "boss", "enc-1", 2))
	if err != nil {
		t.Fatalf("replayed roll: %v", err)
	}
	if second.Seq != first.Seq {
		t.Fatalf("seq = %d, want the original %d", second.Seq, first.Seq)
	}
	if len(second.Items) != len(first.Items) {
		t.Fatalf("items = %v, want the original %v", second.Items, first.Items)
	}
	for i := range first.Items {
		if second.Items[i] != first.Items[i] {
			t.Fatalf("item %d = %q, want the original %q", i, second.Items[i], first.Items[i])
		}
	}
	if got := r.Seq(); got != 1 {
		t.Fatalf("stream steps = %d, want 1", got)
	}
	if got := r.ScopeCount("enc-1"); got != 1 {
		t.Fatalf("scope count = %d, want 1", got)
	}
}

func TestRollRejectsUnknownTable(t *testing.T) {
	r := impl.NewDropRoller(baseTables(), 3)
	if _, err := r.Roll(rollReq("bad", "no-such-table", "enc-1", 1)); !errors.Is(err, impl.ErrUnknownTable) {
		t.Fatalf("unknown table: want ErrUnknownTable, got %v", err)
	}
	res, err := r.Roll(rollReq("good", "rare", "enc-1", 1))
	if err != nil {
		t.Fatalf("good roll: %v", err)
	}
	if res.Seq != 1 {
		t.Fatalf("seq = %d, want 1 because the failed request must not consume the stream", res.Seq)
	}
}

func TestRollRejectsBadRequest(t *testing.T) {
	r := impl.NewDropRoller(baseTables(), 3)
	if _, err := r.Roll(rollReq("r1", "boss", "enc-1", 0)); !errors.Is(err, impl.ErrBadRequest) {
		t.Fatalf("zero count: want ErrBadRequest, got %v", err)
	}
	if _, err := r.Roll(rollReq("r2", "boss", "enc-1", -1)); !errors.Is(err, impl.ErrBadRequest) {
		t.Fatalf("negative count: want ErrBadRequest, got %v", err)
	}
	if _, err := r.Roll(rollReq("", "boss", "enc-1", 1)); !errors.Is(err, impl.ErrBadRequest) {
		t.Fatalf("empty roll id: want ErrBadRequest, got %v", err)
	}
	if got := r.Seq(); got != 0 {
		t.Fatalf("stream steps = %d, want 0", got)
	}
}

func TestRollRejectsRollIDConflict(t *testing.T) {
	r := impl.NewDropRoller(baseTables(), 11)
	first, err := r.Roll(rollReq("r1", "boss", "enc-1", 1))
	if err != nil {
		t.Fatalf("first roll: %v", err)
	}
	if _, err := r.Roll(rollReq("r1", "rare", "enc-1", 1)); !errors.Is(err, impl.ErrRollIDConflict) {
		t.Fatalf("conflicting request: want ErrRollIDConflict, got %v", err)
	}
	trace := r.Explain("r1")
	if !trace.Rolled || len(trace.Items) != 1 || trace.Items[0] != first.Items[0] {
		t.Fatalf("trace = %+v, want the original result preserved", trace)
	}
	if got := r.ScopeCount("enc-1"); got != 1 {
		t.Fatalf("scope count = %d, want 1", got)
	}
}

func TestZeroWeightNeverDrops(t *testing.T) {
	tables := []impl.DropTable{{
		ID: "mixed",
		Entries: []impl.DropEntry{
			{Item: "cursed", Weight: 0},
			{Item: "common", Weight: 100},
		},
	}}
	r := impl.NewDropRoller(tables, 5)
	for i := 0; i < 100; i++ {
		res, err := r.Roll(rollReq("w"+strconv.Itoa(i), "mixed", "enc", 1))
		if err != nil {
			t.Fatalf("roll %d: %v", i, err)
		}
		if len(res.Items) != 1 || res.Items[0] != "common" {
			t.Fatalf("roll %d items = %v, want the positive weight item", i, res.Items)
		}
	}
	if got := r.Seq(); got != 100 {
		t.Fatalf("stream steps = %d, want 100", got)
	}
}

func TestGroupExclusiveAtMostOne(t *testing.T) {
	tables := []impl.DropTable{{
		ID: "trinkets",
		Entries: []impl.DropEntry{
			{Item: "amulet", Weight: 50, Group: "trinket"},
			{Item: "charm", Weight: 50, Group: "trinket"},
			{Item: "coin", Weight: 50},
		},
	}}
	r := impl.NewDropRoller(tables, 13)
	for i := 0; i < 50; i++ {
		res, err := r.Roll(rollReq("g"+strconv.Itoa(i), "trinkets", "enc", 3))
		if err != nil {
			t.Fatalf("roll %d: %v", i, err)
		}
		if len(res.Items) != 3 {
			t.Fatalf("roll %d items = %v, want 3 draws", i, res.Items)
		}
		groupHits := 0
		coinHits := 0
		for _, item := range res.Items {
			switch item {
			case "amulet", "charm":
				groupHits++
			case "coin":
				coinHits++
			default:
				t.Fatalf("roll %d produced unknown item %q", i, item)
			}
		}
		if groupHits != 1 || coinHits != 2 {
			t.Fatalf("roll %d group=%d coin=%d, want one group item and two coins", i, groupHits, coinHits)
		}
	}
}

func TestGroupAllZeroWeightsSkipped(t *testing.T) {
	tables := []impl.DropTable{{
		ID: "skewed",
		Entries: []impl.DropEntry{
			{Item: "phantom", Weight: 0, Group: "ghost-group"},
			{Item: "wisp", Weight: 0, Group: "ghost-group"},
			{Item: "gold", Weight: 10},
		},
	}}
	r := impl.NewDropRoller(tables, 17)
	res, err := r.Roll(rollReq("r1", "skewed", "enc", 1))
	if err != nil {
		t.Fatalf("roll: %v", err)
	}
	if len(res.Items) != 1 || res.Items[0] != "gold" {
		t.Fatalf("items = %v, want only gold", res.Items)
	}
	trace := r.Explain("r1")
	found := false
	for _, group := range trace.SkippedGroups {
		if group == "ghost-group" {
			found = true
		}
	}
	if !found {
		t.Fatalf("skipped groups = %v, want ghost-group recorded", trace.SkippedGroups)
	}
}

func TestRollBatchReturnsAll(t *testing.T) {
	r := impl.NewDropRoller(baseTables(), 21)
	reqs := []impl.RollRequest{
		rollReq("b1", "boss", "enc-1", 1),
		rollReq("b2", "rare", "enc-1", 1),
		rollReq("b3", "boss", "enc-2", 2),
		rollReq("b4", "rare", "enc-2", 1),
	}
	results, err := r.RollBatch(reqs)
	if err != nil {
		t.Fatalf("batch: %v", err)
	}
	if len(results) != len(reqs) {
		t.Fatalf("results = %d, want %d", len(results), len(reqs))
	}
	for i, res := range results {
		if res.RollID != reqs[i].RollID {
			t.Fatalf("result %d id = %q, want %q in request order", i, res.RollID, reqs[i].RollID)
		}
		if res.Seq != uint64(i+1) {
			t.Fatalf("result %d seq = %d, want %d", i, res.Seq, i+1)
		}
	}
	if got := r.Seq(); got != 4 {
		t.Fatalf("stream steps = %d, want 4", got)
	}
}

func TestRollBatchRejectsOverLimit(t *testing.T) {
	r := impl.NewDropRoller(baseTables(), 23)
	reqs := make([]impl.RollRequest, 0, impl.MaxBatchSize+1)
	for i := 0; i < impl.MaxBatchSize+1; i++ {
		reqs = append(reqs, impl.RollRequest{
			RollID:  impl.RollID("over" + strconv.Itoa(i)),
			TableID: "boss",
			Scope:   "enc",
			Count:   1,
		})
	}
	if _, err := r.RollBatch(reqs); !errors.Is(err, impl.ErrBatchTooLarge) {
		t.Fatalf("oversized batch: want ErrBatchTooLarge, got %v", err)
	}
	if got := r.Seq(); got != 0 {
		t.Fatalf("stream steps = %d, want 0", got)
	}
	if _, err := r.Roll(rollReq("after", "boss", "enc", 1)); err != nil {
		t.Fatalf("roll after the rejected batch: %v", err)
	}
}

func TestRollBatchAtomicOnBadRequest(t *testing.T) {
	r := impl.NewDropRoller(baseTables(), 29)
	reqs := []impl.RollRequest{
		rollReq("ok1", "boss", "enc", 1),
		rollReq("ok2", "missing-table", "enc", 1),
	}
	if _, err := r.RollBatch(reqs); !errors.Is(err, impl.ErrUnknownTable) {
		t.Fatalf("batch with an unknown table: want ErrUnknownTable, got %v", err)
	}
	if got := r.Seq(); got != 0 {
		t.Fatalf("stream steps = %d, want 0 after a rejected batch", got)
	}
	if trace := r.Explain("ok1"); trace.Rolled {
		t.Fatalf("trace = %+v, want no stored roll from the rejected batch", trace)
	}
}

func TestApplyGuaranteeCounter(t *testing.T) {
	r := impl.NewDropRoller(baseTables(), 31)
	if got := r.ApplyGuarantee("pity", 5); got != 5 {
		t.Fatalf("counter = %d, want 5", got)
	}
	if got := r.Guarantee("pity"); got != 5 {
		t.Fatalf("stored counter = %d, want 5", got)
	}
	if got := r.ApplyGuarantee("pity", -3); got != 0 {
		t.Fatalf("negative counter = %d, want 0", got)
	}
	if got := r.Guarantee("pity"); got != 0 {
		t.Fatalf("stored counter = %d, want 0", got)
	}
}

func TestVerifyChecksStoredResult(t *testing.T) {
	r := impl.NewDropRoller(baseTables(), 37)
	res, err := r.Roll(rollReq("r1", "boss", "enc", 2))
	if err != nil {
		t.Fatalf("roll: %v", err)
	}
	if err := r.Verify(res); err != nil {
		t.Fatalf("verify stored result: %v", err)
	}
	tampered := impl.RollResult{
		RollID:  res.RollID,
		TableID: res.TableID,
		Scope:   res.Scope,
		Items:   []impl.ItemID{"ghost"},
		Seq:     res.Seq,
	}
	if err := r.Verify(tampered); !errors.Is(err, impl.ErrVerifyFailed) {
		t.Fatalf("tampered result: want ErrVerifyFailed, got %v", err)
	}
	if err := r.Verify(impl.RollResult{RollID: "never-rolled"}); !errors.Is(err, impl.ErrUnknownRoll) {
		t.Fatalf("unknown roll: want ErrUnknownRoll, got %v", err)
	}
}

func TestResetClearsScope(t *testing.T) {
	r := impl.NewDropRoller(baseTables(), 41)
	if _, err := r.Roll(rollReq("r1", "boss", "enc-1", 1)); err != nil {
		t.Fatalf("roll: %v", err)
	}
	if got := r.ScopeCount("enc-1"); got != 1 {
		t.Fatalf("scope count = %d, want 1", got)
	}
	if err := r.Reset("enc-1"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if got := r.ScopeCount("enc-1"); got != 0 {
		t.Fatalf("scope count = %d, want 0 after the reset", got)
	}
	if trace := r.Explain("r1"); trace.Rolled {
		t.Fatalf("trace = %+v, want the reset to drop it", trace)
	}
	res, err := r.Roll(rollReq("r1", "boss", "enc-1", 1))
	if err != nil {
		t.Fatalf("roll after reset: %v", err)
	}
	if res.Seq != 2 {
		t.Fatalf("seq = %d, want 2 because the stream does not rewind", res.Seq)
	}
	if err := r.Reset("never-used"); err != nil {
		t.Fatalf("reset of an unused scope: %v", err)
	}
}

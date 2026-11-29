package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-a-08"
)

func seasonCfg() impl.SeasonConfig {
	return impl.SeasonConfig{
		Season:     "s1",
		WinPoints:  20,
		LossPoints: -20,
		Protection: 3,
		Tiers:      []int{0, 100, 250, 450},
	}
}

func mustWin(t *testing.T, ledger *impl.SeasonLedger, id string, player impl.PlayerID) impl.RatingDelta {
	t.Helper()
	delta, err := ledger.ApplyMatch(impl.MatchResult{MatchID: impl.MatchID(id), Player: player, Win: true, At: 1000})
	if err != nil {
		t.Fatalf("apply win %s: %v", id, err)
	}
	return delta
}

func TestApplyMatchRejectsInvalidResult(t *testing.T) {
	ledger := impl.NewSeasonLedger(seasonCfg())
	if _, err := ledger.ApplyMatch(impl.MatchResult{Player: "p1", Win: true}); !errors.Is(err, impl.ErrInvalidMatch) {
		t.Fatalf("missing match id: want ErrInvalidMatch, got %v", err)
	}
	if _, err := ledger.ApplyMatch(impl.MatchResult{MatchID: "m1", Win: true}); !errors.Is(err, impl.ErrInvalidMatch) {
		t.Fatalf("missing player: want ErrInvalidMatch, got %v", err)
	}
	if got := ledger.Matches("p1"); got != 0 {
		t.Fatalf("matches = %d, want 0", got)
	}
}

func TestApplyMatchWinGrantsBasePoints(t *testing.T) {
	ledger := impl.NewSeasonLedger(seasonCfg())
	delta := mustWin(t, ledger, "m1", "p1")
	if !delta.Applied {
		t.Fatalf("delta must be marked applied: %+v", delta)
	}
	if delta.Before != 0 || delta.After != 20 {
		t.Fatalf("rating %d -> %d, want 0 -> 20", delta.Before, delta.After)
	}
	if delta.TierBefore != 0 || delta.TierAfter != 0 {
		t.Fatalf("tier %d -> %d, want 0 -> 0", delta.TierBefore, delta.TierAfter)
	}
	if got := ledger.Rating("p1"); got != 20 {
		t.Fatalf("rating = %d, want 20", got)
	}
	if got := ledger.Matches("p1"); got != 1 {
		t.Fatalf("matches = %d, want 1", got)
	}
}

func TestApplyMatchIsIdempotentByMatchID(t *testing.T) {
	ledger := impl.NewSeasonLedger(seasonCfg())
	first := mustWin(t, ledger, "m1", "p1")
	replay, err := ledger.ApplyMatch(impl.MatchResult{MatchID: "m1", Player: "p1", Win: false, At: 9999})
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if replay.Applied {
		t.Fatal("replayed match must not be applied again")
	}
	if replay.Before != first.Before || replay.After != first.After {
		t.Fatalf("replay delta %d -> %d, want %d -> %d", replay.Before, replay.After, first.Before, first.After)
	}
	if got := ledger.Rating("p1"); got != 20 {
		t.Fatalf("rating after replay = %d, want 20", got)
	}
	if got := ledger.Matches("p1"); got != 1 {
		t.Fatalf("matches after replay = %d, want 1", got)
	}
}

func TestApplyMatchUsesTierCoefficient(t *testing.T) {
	ledger := impl.NewSeasonLedger(seasonCfg())
	for _, id := range []string{"m1", "m2", "m3", "m4", "m5"} {
		mustWin(t, ledger, id, "p1")
	}
	if got := ledger.Rating("p1"); got != 100 {
		t.Fatalf("rating = %d, want 100", got)
	}
	ok, err := ledger.Promote("p1", 2000)
	if err != nil || !ok {
		t.Fatalf("promote: ok=%v err=%v", ok, err)
	}
	delta := mustWin(t, ledger, "m6", "p1")
	if delta.Before != 100 || delta.After != 140 {
		t.Fatalf("rating %d -> %d, want 100 -> 140", delta.Before, delta.After)
	}
	if delta.TierBefore != 1 {
		t.Fatalf("tier before = %d, want 1", delta.TierBefore)
	}
}

func TestApplyMatchLossSubtractsPoints(t *testing.T) {
	ledger := impl.NewSeasonLedger(seasonCfg())
	mustWin(t, ledger, "m1", "p1")
	delta, err := ledger.ApplyMatch(impl.MatchResult{MatchID: "m2", Player: "p1", Win: false, At: 1100})
	if err != nil {
		t.Fatalf("apply loss: %v", err)
	}
	if delta.Before != 20 || delta.After != 0 {
		t.Fatalf("rating %d -> %d, want 20 -> 0", delta.Before, delta.After)
	}
	if got := ledger.Rating("p1"); got != 0 {
		t.Fatalf("rating = %d, want 0", got)
	}
	if got := ledger.Matches("p1"); got != 2 {
		t.Fatalf("matches = %d, want 2", got)
	}
}

func TestPromoteRequiresPointsAndNoProtection(t *testing.T) {
	ledger := impl.NewSeasonLedger(seasonCfg())
	for _, id := range []string{"m1", "m2", "m3", "m4"} {
		mustWin(t, ledger, id, "p1")
	}
	ok, err := ledger.Promote("p1", 2000)
	if err != nil {
		t.Fatalf("promote: %v", err)
	}
	if ok {
		t.Fatal("promote must fail below the next tier threshold")
	}
	if got := ledger.Tier("p1"); got != 0 {
		t.Fatalf("tier = %d, want 0", got)
	}
	mustWin(t, ledger, "m5", "p1")
	ok, err = ledger.Promote("p1", 2000)
	if err != nil || !ok {
		t.Fatalf("promote at threshold: ok=%v err=%v", ok, err)
	}
	if got := ledger.Tier("p1"); got != 1 {
		t.Fatalf("tier = %d, want 1", got)
	}
}

func TestPromoteAtTopTierRejected(t *testing.T) {
	cfg := seasonCfg()
	cfg.Tiers = []int{0, 20}
	ledger := impl.NewSeasonLedger(cfg)
	mustWin(t, ledger, "m1", "p1")
	ok, err := ledger.Promote("p1", 2000)
	if err != nil || !ok {
		t.Fatalf("promote to top: ok=%v err=%v", ok, err)
	}
	if got := ledger.Tier("p1"); got != 1 {
		t.Fatalf("tier = %d, want 1", got)
	}
	if _, err := ledger.Promote("p1", 2100); !errors.Is(err, impl.ErrTierBoundary) {
		t.Fatalf("promote beyond top: want ErrTierBoundary, got %v", err)
	}
	if got := ledger.Tier("p1"); got != 1 {
		t.Fatalf("tier after rejection = %d, want 1", got)
	}
}

func TestSettleReturnsAwardsAndIsSingleShot(t *testing.T) {
	ledger := impl.NewSeasonLedger(seasonCfg())
	for _, id := range []string{"m1", "m2", "m3", "m4", "m5"} {
		mustWin(t, ledger, id, "p1")
	}
	mustWin(t, ledger, "m6", "p2")
	mustWin(t, ledger, "m7", "p2")
	awards, err := ledger.Settle("s1")
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if len(awards) != 2 {
		t.Fatalf("awards = %d, want 2", len(awards))
	}
	var p1 *impl.SeasonAward
	for i := range awards {
		if awards[i].Player == "p1" {
			p1 = &awards[i]
		}
	}
	if p1 == nil {
		t.Fatal("award for p1 missing")
	}
	if p1.Points != 100 || p1.Tier != 0 || p1.BestTier != 0 || p1.Season != "s1" {
		t.Fatalf("p1 award = %+v", *p1)
	}
	if _, err := ledger.Settle("s1"); !errors.Is(err, impl.ErrSeasonSettled) {
		t.Fatalf("second settle: want ErrSeasonSettled, got %v", err)
	}
}

func TestSettleBeforeAnyMatchReturnsEmpty(t *testing.T) {
	ledger := impl.NewSeasonLedger(seasonCfg())
	awards, err := ledger.Settle("s1")
	if err != nil {
		t.Fatalf("settle empty season: %v", err)
	}
	if len(awards) != 0 {
		t.Fatalf("awards = %d, want 0", len(awards))
	}
}

func TestResetRequiresSettledSeason(t *testing.T) {
	ledger := impl.NewSeasonLedger(seasonCfg())
	if err := ledger.Reset("s1"); !errors.Is(err, impl.ErrSeasonOpen) {
		t.Fatalf("reset before settle: want ErrSeasonOpen, got %v", err)
	}
	mustWin(t, ledger, "m1", "p1")
	if _, err := ledger.Settle("s1"); err != nil {
		t.Fatalf("settle: %v", err)
	}
	if err := ledger.Reset("s1"); err != nil {
		t.Fatalf("reset after settle: %v", err)
	}
}

func TestResetIsIdempotentAndKeepsBestTier(t *testing.T) {
	ledger := impl.NewSeasonLedger(seasonCfg())
	for _, id := range []string{"m1", "m2", "m3", "m4", "m5"} {
		mustWin(t, ledger, id, "p1")
	}
	if ok, err := ledger.Promote("p1", 2000); err != nil || !ok {
		t.Fatalf("promote: ok=%v err=%v", ok, err)
	}
	if _, err := ledger.Settle("s1"); err != nil {
		t.Fatalf("settle: %v", err)
	}
	if err := ledger.Reset("s1"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if got := ledger.Rating("p1"); got != 0 {
		t.Fatalf("rating after reset = %d, want 0", got)
	}
	if got := ledger.Tier("p1"); got != 0 {
		t.Fatalf("tier after reset = %d, want 0", got)
	}
	if got := ledger.Best("p1"); got != 1 {
		t.Fatalf("best tier after reset = %d, want 1", got)
	}
	if err := ledger.Reset("s1"); err != nil {
		t.Fatalf("second reset: %v", err)
	}
	if got := ledger.Best("p1"); got != 1 {
		t.Fatalf("best tier after second reset = %d, want 1", got)
	}
}

func TestSeasonAndMatchesTrackPlayer(t *testing.T) {
	ledger := impl.NewSeasonLedger(seasonCfg())
	mustWin(t, ledger, "m1", "p1")
	mustWin(t, ledger, "m2", "p1")
	if got := ledger.Season("p1"); got != impl.SeasonID("s1") {
		t.Fatalf("season = %q, want s1", got)
	}
	if got := ledger.Matches("p1"); got != 2 {
		t.Fatalf("matches = %d, want 2", got)
	}
}

func TestSettleAwardsSortedByPlayerID(t *testing.T) {
	ledger := impl.NewSeasonLedger(seasonCfg())
	mustWin(t, ledger, "m1", "p2")
	mustWin(t, ledger, "m2", "p1")
	awards, err := ledger.Settle("s1")
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if len(awards) != 2 {
		t.Fatalf("awards = %d, want 2", len(awards))
	}
	if awards[0].Player != "p1" || awards[1].Player != "p2" {
		t.Fatalf("awards order = %q, %q", awards[0].Player, awards[1].Player)
	}
}

func TestApplyMatchIsolatedPerPlayer(t *testing.T) {
	ledger := impl.NewSeasonLedger(seasonCfg())
	mustWin(t, ledger, "m1", "p1")
	mustWin(t, ledger, "m2", "p1")
	mustWin(t, ledger, "m3", "p2")
	if got := ledger.Rating("p1"); got != 40 {
		t.Fatalf("p1 rating = %d, want 40", got)
	}
	if got := ledger.Rating("p2"); got != 20 {
		t.Fatalf("p2 rating = %d, want 20", got)
	}
	if got := ledger.Matches("p2"); got != 1 {
		t.Fatalf("p2 matches = %d, want 1", got)
	}
}

func TestAwardsPersistAfterSettle(t *testing.T) {
	ledger := impl.NewSeasonLedger(seasonCfg())
	for _, id := range []string{"m1", "m2", "m3", "m4", "m5"} {
		mustWin(t, ledger, id, "p1")
	}
	mustWin(t, ledger, "m6", "p2")
	if _, err := ledger.Settle("s1"); err != nil {
		t.Fatalf("settle: %v", err)
	}
	awards := ledger.Awards("s1")
	if len(awards) != 2 {
		t.Fatalf("stored awards = %d, want 2", len(awards))
	}
	if awards[0].Points != 100 || awards[1].Points != 20 {
		t.Fatalf("stored awards = %+v", awards)
	}
	if got := len(ledger.Awards("s9")); got != 0 {
		t.Fatalf("unknown season awards = %d, want 0", got)
	}
}

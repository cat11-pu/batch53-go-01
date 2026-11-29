package task

import (
	"errors"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-a-17"
)

func newBoard(capacity int) *impl.Board {
	return impl.NewLeaderboard(impl.BoardConfig{Capacity: capacity, MaxSnapshots: 4})
}

func mustSubmit(t *testing.T, board *impl.Board, player string, value, at int64) impl.RankChange {
	t.Helper()
	change, err := board.Submit(impl.Score{Player: impl.PlayerID(player), Value: value, At: impl.UnixMilli(at)})
	if err != nil {
		t.Fatalf("submit %s=%d: %v", player, value, err)
	}
	return change
}

func TestSubmitRanksFirstEntry(t *testing.T) {
	board := newBoard(8)
	change := mustSubmit(t, board, "p1", 120, 1000)
	if change.Current != 1 || change.Previous != 0 || !change.Entered || change.Best != 120 {
		t.Fatalf("change = %+v, want current 1 previous 0 entered true best 120", change)
	}
	rank, ok := board.RankOf("p1")
	if !ok || rank != 1 {
		t.Fatalf("rank = %d ok = %v, want 1 true", rank, ok)
	}
	rows := board.Top(5)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if rows[0].Player != "p1" || rows[0].Best != 120 || rows[0].AchievedAt != 1000 || rows[0].Rank != 1 {
		t.Fatalf("row = %+v, want p1 best 120 at 1000 rank 1", rows[0])
	}
}

func TestRankOfTracksKnownAndUnknownPlayers(t *testing.T) {
	board := newBoard(8)
	mustSubmit(t, board, "p1", 100, 1000)
	mustSubmit(t, board, "p2", 90, 2000)
	if rank, ok := board.RankOf("p1"); !ok || rank != 1 {
		t.Fatalf("p1 rank = %d ok = %v, want 1 true", rank, ok)
	}
	if rank, ok := board.RankOf("p2"); !ok || rank != 2 {
		t.Fatalf("p2 rank = %d ok = %v, want 2 true", rank, ok)
	}
	if rank, ok := board.RankOf("ghost"); ok || rank != 0 {
		t.Fatalf("ghost rank = %d ok = %v, want 0 false", rank, ok)
	}
	if best, ok := board.Best("ghost"); ok || best != 0 {
		t.Fatalf("ghost best = %d ok = %v, want 0 false", best, ok)
	}
}

func TestTiesShareRankAndCompress(t *testing.T) {
	board := newBoard(8)
	mustSubmit(t, board, "p1", 100, 1000)
	mustSubmit(t, board, "p2", 100, 2000)
	mustSubmit(t, board, "p3", 90, 3000)
	rows := board.Top(3)
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	if rows[0].Rank != 1 || rows[1].Rank != 1 || rows[2].Rank != 3 {
		t.Fatalf("ranks = %d %d %d, want 1 1 3", rows[0].Rank, rows[1].Rank, rows[2].Rank)
	}
	if rows[0].Player != "p1" || rows[1].Player != "p2" || rows[2].Player != "p3" {
		t.Fatalf("players = %s %s %s, want p1 p2 p3", rows[0].Player, rows[1].Player, rows[2].Player)
	}
}

func TestTieBreakByAchievedTimeThenPlayerID(t *testing.T) {
	board := newBoard(8)
	mustSubmit(t, board, "p-b", 100, 5000)
	mustSubmit(t, board, "p-a", 100, 5000)
	mustSubmit(t, board, "p-c", 100, 4000)
	rows := board.Top(3)
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	want := []impl.PlayerID{"p-c", "p-a", "p-b"}
	for i, player := range want {
		if rows[i].Player != player {
			t.Fatalf("row %d player = %s, want %s", i, rows[i].Player, player)
		}
	}
}

func TestLowerSubmitKeepsBest(t *testing.T) {
	board := newBoard(8)
	mustSubmit(t, board, "p1", 50, 1000)
	mustSubmit(t, board, "p2", 40, 2000)
	change := mustSubmit(t, board, "p1", 45, 3000)
	if change.Best != 50 || change.Current != 1 || change.Previous != 1 {
		t.Fatalf("change = %+v, want best 50 rank 1 to 1", change)
	}
	if best, ok := board.Best("p1"); !ok || best != 50 {
		t.Fatalf("best = %d ok = %v, want 50 true", best, ok)
	}
}

func TestHigherSubmitImprovesRank(t *testing.T) {
	board := newBoard(8)
	mustSubmit(t, board, "p1", 50, 1000)
	mustSubmit(t, board, "p2", 80, 2000)
	change := mustSubmit(t, board, "p1", 90, 3000)
	if change.Current != 1 || change.Previous != 2 || change.Entered {
		t.Fatalf("change = %+v, want current 1 previous 2 entered false", change)
	}
	if rank, ok := board.RankOf("p2"); !ok || rank != 2 {
		t.Fatalf("p2 rank = %d ok = %v, want 2 true", rank, ok)
	}
}

func TestTopLimitsRows(t *testing.T) {
	board := newBoard(8)
	mustSubmit(t, board, "p1", 500, 1000)
	mustSubmit(t, board, "p2", 400, 2000)
	mustSubmit(t, board, "p3", 300, 3000)
	mustSubmit(t, board, "p4", 200, 4000)
	mustSubmit(t, board, "p5", 100, 5000)
	rows := board.Top(2)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[0].Player != "p1" || rows[1].Player != "p2" {
		t.Fatalf("players = %s %s, want p1 p2", rows[0].Player, rows[1].Player)
	}
	all := board.Top(50)
	if len(all) != 5 {
		t.Fatalf("all rows = %d, want 5", len(all))
	}
}

func TestCapacityDropsLowestScore(t *testing.T) {
	board := newBoard(3)
	mustSubmit(t, board, "p1", 100, 1000)
	mustSubmit(t, board, "p2", 90, 2000)
	mustSubmit(t, board, "p3", 80, 3000)
	if rank, ok := board.RankOf("p3"); !ok || rank != 3 {
		t.Fatalf("p3 rank = %d ok = %v, want 3 true", rank, ok)
	}
	change := mustSubmit(t, board, "p4", 70, 4000)
	if change.Entered {
		t.Fatalf("change = %+v, want entered false", change)
	}
	if rank, ok := board.RankOf("p4"); ok || rank != 0 {
		t.Fatalf("p4 rank = %d ok = %v, want 0 false", rank, ok)
	}
	if best, ok := board.Best("p4"); !ok || best != 70 {
		t.Fatalf("p4 best = %d ok = %v, want 70 true", best, ok)
	}
	mustSubmit(t, board, "p5", 95, 5000)
	if rank, ok := board.RankOf("p3"); ok || rank != 0 {
		t.Fatalf("p3 rank = %d ok = %v, want 0 false after eviction", rank, ok)
	}
	if best, ok := board.Best("p3"); !ok || best != 80 {
		t.Fatalf("p3 best = %d ok = %v, want 80 true", best, ok)
	}
}

func TestTrimKeepsTopN(t *testing.T) {
	board := newBoard(10)
	mustSubmit(t, board, "p1", 500, 1000)
	mustSubmit(t, board, "p2", 400, 2000)
	mustSubmit(t, board, "p3", 300, 3000)
	mustSubmit(t, board, "p4", 200, 4000)
	mustSubmit(t, board, "p5", 100, 5000)
	if removed := board.Trim(2); removed != 3 {
		t.Fatalf("removed = %d, want 3", removed)
	}
	if size := board.Size(); size != 2 {
		t.Fatalf("size = %d, want 2", size)
	}
	if rank, ok := board.RankOf("p2"); !ok || rank != 2 {
		t.Fatalf("p2 rank = %d ok = %v, want 2 true", rank, ok)
	}
	if rank, ok := board.RankOf("p3"); ok || rank != 0 {
		t.Fatalf("p3 rank = %d ok = %v, want 0 false", rank, ok)
	}
	if best, ok := board.Best("p3"); !ok || best != 300 {
		t.Fatalf("p3 best = %d ok = %v, want 300 true", best, ok)
	}
}

func TestSnapshotPagesWithoutDuplicates(t *testing.T) {
	board := newBoard(8)
	mustSubmit(t, board, "p1", 500, 1000)
	mustSubmit(t, board, "p2", 400, 2000)
	mustSubmit(t, board, "p3", 300, 3000)
	mustSubmit(t, board, "p4", 200, 4000)
	mustSubmit(t, board, "p5", 100, 5000)
	snapshot := board.Snapshot(1)
	if snapshot.Gen != 1 || len(snapshot.Rows) != 5 {
		t.Fatalf("snapshot gen = %d rows = %d, want gen 1 rows 5", snapshot.Gen, len(snapshot.Rows))
	}
	cursor := impl.Cursor{Gen: 1}
	seen := make(map[impl.PlayerID]bool, 5)
	total := 0
	for round := 0; round < 8; round++ {
		page, err := board.Page(cursor, 2)
		if err != nil {
			t.Fatalf("page %d: %v", round, err)
		}
		if page.Gen != 1 {
			t.Fatalf("page gen = %d, want 1", page.Gen)
		}
		for _, row := range page.Rows {
			if seen[row.Player] {
				t.Fatalf("duplicate player %s across pages", row.Player)
			}
			seen[row.Player] = true
			total++
			if row.Rank != impl.Rank(total) {
				t.Fatalf("row rank = %d, want %d", row.Rank, total)
			}
		}
		if !page.HasMore {
			break
		}
		cursor = page.Next
	}
	if total != 5 {
		t.Fatalf("total rows = %d, want 5", total)
	}
}

func TestPageRejectsNonPositiveSize(t *testing.T) {
	board := newBoard(8)
	mustSubmit(t, board, "p1", 100, 1000)
	if _, err := board.Page(impl.Cursor{}, 0); !errors.Is(err, impl.ErrInvalidPageSize) {
		t.Fatalf("size 0 err = %v, want ErrInvalidPageSize", err)
	}
	if _, err := board.Page(impl.Cursor{}, -3); !errors.Is(err, impl.ErrInvalidPageSize) {
		t.Fatalf("size -3 err = %v, want ErrInvalidPageSize", err)
	}
}

func TestPageKeepsSnapshotStableAcrossUpdates(t *testing.T) {
	board := newBoard(8)
	mustSubmit(t, board, "p1", 300, 1000)
	mustSubmit(t, board, "p2", 200, 2000)
	mustSubmit(t, board, "p3", 100, 3000)
	board.Snapshot(7)
	mustSubmit(t, board, "p9", 999, 4000)
	top := board.Top(1)
	if len(top) != 1 || top[0].Player != "p9" {
		t.Fatalf("top = %+v, want p9 first", top)
	}
	page, err := board.Page(impl.Cursor{Gen: 7}, 10)
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if len(page.Rows) != 3 {
		t.Fatalf("snapshot rows = %d, want 3", len(page.Rows))
	}
	for _, row := range page.Rows {
		if row.Player == "p9" {
			t.Fatal("snapshot page leaked a newer submission")
		}
	}
	if page.HasMore {
		t.Fatal("has more = true, want false")
	}
}

func TestGenerationAdvancesOnChange(t *testing.T) {
	board := newBoard(8)
	if gen := board.Gen(); gen != 0 {
		t.Fatalf("initial gen = %d, want 0", gen)
	}
	mustSubmit(t, board, "p1", 100, 1000)
	mustSubmit(t, board, "p2", 90, 2000)
	if gen := board.Gen(); gen != 2 {
		t.Fatalf("gen = %d, want 2", gen)
	}
	if removed := board.Trim(1); removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if gen := board.Gen(); gen != 3 {
		t.Fatalf("gen = %d, want 3", gen)
	}
}

func TestConcurrentSubmitKeepsStableRanks(t *testing.T) {
	board := newBoard(32)
	const workers = 20
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			_, errs[slot] = board.Submit(impl.Score{
				Player: impl.PlayerID("p" + strconv.Itoa(slot)),
				Value:  int64(slot + 1),
				At:     impl.UnixMilli(1000 + slot),
			})
		}(i)
	}
	wg.Wait()
	for slot, err := range errs {
		if err != nil {
			t.Fatalf("submit %d: %v", slot, err)
		}
	}
	if size := board.Size(); size != workers {
		t.Fatalf("size = %d, want %d", size, workers)
	}
	rows := board.Top(workers)
	if len(rows) != workers {
		t.Fatalf("rows = %d, want %d", len(rows), workers)
	}
	players := make(map[impl.PlayerID]bool, workers)
	for i, row := range rows {
		if row.Rank != impl.Rank(i+1) {
			t.Fatalf("row %d rank = %d, want %d", i, row.Rank, i+1)
		}
		if i > 0 && rows[i-1].Best <= row.Best {
			t.Fatalf("rows not strictly descending at %d: %d <= %d", i, rows[i-1].Best, row.Best)
		}
		if players[row.Player] {
			t.Fatalf("duplicate player %s", row.Player)
		}
		players[row.Player] = true
	}
}

func TestRankChangeReportsMovement(t *testing.T) {
	board := newBoard(8)
	first := mustSubmit(t, board, "p-a", 100, 1000)
	if first.Current != 1 || first.Previous != 0 || !first.Entered {
		t.Fatalf("first change = %+v, want current 1 previous 0 entered true", first)
	}
	mustSubmit(t, board, "p-b", 300, 2000)
	change := mustSubmit(t, board, "p-a", 400, 3000)
	if change.Current != 1 || change.Previous != 2 || change.Entered {
		t.Fatalf("change = %+v, want current 1 previous 2 entered false", change)
	}
	if change.Best != 400 {
		t.Fatalf("best = %d, want 400", change.Best)
	}
}

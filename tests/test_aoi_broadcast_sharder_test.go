package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-a-11"
)

func newShard() *impl.AoiShard {
	return impl.NewAoiShard(impl.AoiConfig{
		CellSize:          10,
		Budget:            4,
		MaxEntitiesPerKey: 8,
		TeleportCells:     3,
	})
}

func wantViewers(t *testing.T, got, want []impl.ViewerID) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("viewers = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("viewers = %v, want %v", got, want)
		}
	}
}

func wantEntities(t *testing.T, got, want []impl.EntityID) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("entities = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("entities = %v, want %v", got, want)
		}
	}
}

func TestKeyOfFloorsCellCoords(t *testing.T) {
	s := newShard()
	cases := []struct {
		pos  impl.Vec2
		want impl.ShardKey
	}{
		{impl.Vec2{X: 0.5, Y: 9.9}, impl.ShardKey{X: 0, Y: 0}},
		{impl.Vec2{X: 10, Y: -0.5}, impl.ShardKey{X: 1, Y: -1}},
		{impl.Vec2{X: -25, Y: 30}, impl.ShardKey{X: -3, Y: 3}},
	}
	for _, c := range cases {
		if got := s.KeyOf(c.pos); got != c.want {
			t.Fatalf("KeyOf(%v) = %v, want %v", c.pos, got, c.want)
		}
	}
}

func TestEnterQueuesEnterBroadcast(t *testing.T) {
	s := newShard()
	key, err := s.Enter(7, impl.Vec2{X: 15, Y: 5})
	if err != nil {
		t.Fatalf("Enter: %v", err)
	}
	if want := (impl.ShardKey{X: 1, Y: 0}); key != want {
		t.Fatalf("key = %v, want %v", key, want)
	}
	if sh, ok := s.ShardOf(7); !ok || sh != key {
		t.Fatalf("ShardOf = %v,%v, want %v,true", sh, ok, key)
	}
	p := s.Pending()
	if len(p) != 1 {
		t.Fatalf("pending = %d, want 1", len(p))
	}
	if p[0].Op != impl.OpEnter || p[0].Ent != 7 || p[0].To != key {
		t.Fatalf("broadcast = %+v", p[0])
	}
	if p[0].From != (impl.ShardKey{}) {
		t.Fatalf("enter from = %v, want zero shard", p[0].From)
	}
}

func TestEnterDuplicateIsRejected(t *testing.T) {
	s := newShard()
	if _, err := s.Enter(7, impl.Vec2{X: 5, Y: 5}); err != nil {
		t.Fatalf("first Enter: %v", err)
	}
	if _, err := s.Enter(7, impl.Vec2{X: 25, Y: 5}); !errors.Is(err, impl.ErrEntityExists) {
		t.Fatalf("want ErrEntityExists, got %v", err)
	}
	if sh, ok := s.ShardOf(7); !ok || sh != (impl.ShardKey{X: 0, Y: 0}) {
		t.Fatalf("ShardOf after duplicate = %v,%v", sh, ok)
	}
}

func TestMoveUnknownEntityIsRejected(t *testing.T) {
	s := newShard()
	if _, err := s.Move(42, impl.Vec2{X: 1, Y: 1}); !errors.Is(err, impl.ErrEntityUnknown) {
		t.Fatalf("want ErrEntityUnknown, got %v", err)
	}
}

func TestMoveInsideCellQueuesNothing(t *testing.T) {
	s := newShard()
	if _, err := s.Enter(1, impl.Vec2{X: 5, Y: 5}); err != nil {
		t.Fatalf("Enter: %v", err)
	}
	if n := s.Flush(1000); n != 1 {
		t.Fatalf("flush = %d, want 1", n)
	}
	d, err := s.Move(1, impl.Vec2{X: 5.5, Y: 9.5})
	if err != nil {
		t.Fatalf("Move: %v", err)
	}
	if d.Changed {
		t.Fatalf("same-cell move reported changed: %+v", d)
	}
	if d.Merged != 1 {
		t.Fatalf("merged = %d, want 1", d.Merged)
	}
	if p := s.Pending(); len(p) != 0 {
		t.Fatalf("pending = %+v, want empty", p)
	}
}

func TestMoveAcrossCellsQueuesDelta(t *testing.T) {
	s := newShard()
	if _, err := s.Enter(1, impl.Vec2{X: 5, Y: 5}); err != nil {
		t.Fatalf("Enter: %v", err)
	}
	if n := s.Flush(1000); n != 1 {
		t.Fatalf("flush = %d, want 1", n)
	}
	d, err := s.Move(1, impl.Vec2{X: 12.5, Y: 5})
	if err != nil {
		t.Fatalf("Move: %v", err)
	}
	if !d.Changed || d.Teleport {
		t.Fatalf("delta = %+v", d)
	}
	if d.From != (impl.ShardKey{X: 0, Y: 0}) || d.To != (impl.ShardKey{X: 1, Y: 0}) {
		t.Fatalf("from/to = %v/%v", d.From, d.To)
	}
	p := s.Pending()
	if len(p) != 1 {
		t.Fatalf("pending = %d, want 1", len(p))
	}
	if p[0].Op != impl.OpMove || p[0].Ent != 1 || p[0].From != d.From || p[0].To != d.To || p[0].Merged != 1 {
		t.Fatalf("broadcast = %+v", p[0])
	}
	if n := s.Flush(2000); n != 1 {
		t.Fatalf("flush = %d, want 1", n)
	}
	if p := s.Pending(); len(p) != 0 {
		t.Fatalf("pending after flush = %+v", p)
	}
}

func TestSameTickMovesMergeIntoOneBroadcast(t *testing.T) {
	s := impl.NewAoiShard(impl.AoiConfig{
		CellSize:          10,
		Budget:            8,
		MaxEntitiesPerKey: 8,
		TeleportCells:     6,
	})
	if _, err := s.Enter(1, impl.Vec2{X: 5, Y: 5}); err != nil {
		t.Fatalf("Enter: %v", err)
	}
	if n := s.Flush(1000); n != 1 {
		t.Fatalf("flush = %d, want 1", n)
	}
	if _, err := s.Move(1, impl.Vec2{X: 12.5, Y: 5}); err != nil {
		t.Fatalf("move 1: %v", err)
	}
	if _, err := s.Move(1, impl.Vec2{X: 25, Y: 5}); err != nil {
		t.Fatalf("move 2: %v", err)
	}
	d, err := s.Move(1, impl.Vec2{X: 25, Y: 15})
	if err != nil {
		t.Fatalf("move 3: %v", err)
	}
	p := s.Pending()
	if len(p) != 1 {
		t.Fatalf("pending = %+v, want one merged entry", p)
	}
	if p[0].Op != impl.OpMove || p[0].Merged != 3 {
		t.Fatalf("broadcast = %+v", p[0])
	}
	if p[0].From != (impl.ShardKey{X: 0, Y: 0}) || p[0].To != (impl.ShardKey{X: 2, Y: 1}) {
		t.Fatalf("from/to = %v/%v", p[0].From, p[0].To)
	}
	if d.Merged != 3 {
		t.Fatalf("delta merged = %d, want 3", d.Merged)
	}
}

func TestFlushRespectsBroadcastBudget(t *testing.T) {
	s := impl.NewAoiShard(impl.AoiConfig{
		CellSize:          10,
		Budget:            2,
		MaxEntitiesPerKey: 8,
		TeleportCells:     3,
	})
	for _, ent := range []impl.EntityID{1, 2, 3} {
		if _, err := s.Enter(ent, impl.Vec2{X: 5, Y: 5}); err != nil {
			t.Fatalf("Enter(%d): %v", ent, err)
		}
	}
	if n := s.Flush(1); n != 2 {
		t.Fatalf("flush = %d, want 2", n)
	}
	if p := s.Pending(); len(p) != 1 {
		t.Fatalf("pending = %d, want 1", len(p))
	}
	if !s.Lagged(3) {
		t.Fatalf("entity 3 should be lagged")
	}
	if s.Lagged(1) || s.Lagged(2) {
		t.Fatalf("entities 1 and 2 should not be lagged")
	}
	if n := s.Flush(2); n != 1 {
		t.Fatalf("second flush = %d, want 1", n)
	}
	if s.Lagged(3) {
		t.Fatalf("entity 3 still lagged after second flush")
	}
}

func TestTeleportSplitsIntoLeaveAndEnter(t *testing.T) {
	s := newShard()
	if _, err := s.Enter(5, impl.Vec2{X: 5, Y: 5}); err != nil {
		t.Fatalf("Enter: %v", err)
	}
	if n := s.Flush(1); n != 1 {
		t.Fatalf("flush = %d, want 1", n)
	}
	d, err := s.Move(5, impl.Vec2{X: 55, Y: 55})
	if err != nil {
		t.Fatalf("Move: %v", err)
	}
	if !d.Teleport {
		t.Fatalf("teleport flag missing: %+v", d)
	}
	if d.To != (impl.ShardKey{X: 5, Y: 5}) {
		t.Fatalf("to = %v", d.To)
	}
	p := s.Pending()
	if len(p) != 2 {
		t.Fatalf("pending = %+v, want leave+enter", p)
	}
	if p[0].Op != impl.OpLeave || p[0].From != (impl.ShardKey{X: 0, Y: 0}) {
		t.Fatalf("first entry = %+v", p[0])
	}
	if p[1].Op != impl.OpEnter || p[1].To != (impl.ShardKey{X: 5, Y: 5}) {
		t.Fatalf("second entry = %+v", p[1])
	}
	if sh, ok := s.ShardOf(5); !ok || sh != (impl.ShardKey{X: 5, Y: 5}) {
		t.Fatalf("ShardOf = %v,%v", sh, ok)
	}
}

func TestLeaveReturnsSortedViewersAndQueuesLeave(t *testing.T) {
	s := newShard()
	key := impl.ShardKey{X: 0, Y: 0}
	s.Subscribe(9, key)
	s.Subscribe(3, key)
	s.Subscribe(5, key)
	if _, err := s.Enter(11, impl.Vec2{X: 5, Y: 5}); err != nil {
		t.Fatalf("Enter: %v", err)
	}
	if n := s.Flush(1); n != 1 {
		t.Fatalf("flush = %d, want 1", n)
	}
	wantViewers(t, s.Leave(11), []impl.ViewerID{3, 5, 9})
	p := s.Pending()
	if len(p) != 1 || p[0].Op != impl.OpLeave || p[0].From != key || p[0].Ent != 11 {
		t.Fatalf("pending = %+v", p)
	}
	if _, ok := s.ShardOf(11); ok {
		t.Fatalf("entity 11 still registered")
	}
}

func TestSubscribeIsIdempotentAndBumpsVersion(t *testing.T) {
	s := newShard()
	key := impl.ShardKey{X: 2, Y: 2}
	v0 := s.Version(key)
	if err := s.Subscribe(1, key); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	v1 := s.Version(key)
	if v1 != v0+1 {
		t.Fatalf("version = %d, want %d", v1, v0+1)
	}
	wantViewers(t, s.Subscribers(key), []impl.ViewerID{1})
	if err := s.Subscribe(1, key); err != nil {
		t.Fatalf("second Subscribe: %v", err)
	}
	if got := s.Version(key); got != v1 {
		t.Fatalf("version after duplicate subscribe = %d, want %d", got, v1)
	}
	wantViewers(t, s.Subscribers(key), []impl.ViewerID{1})
}

func TestStaleVersionBroadcastsAreDropped(t *testing.T) {
	s := newShard()
	key := impl.ShardKey{X: 1, Y: 0}
	if err := s.Subscribe(1, key); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if _, err := s.Enter(4, impl.Vec2{X: 5, Y: 5}); err != nil {
		t.Fatalf("Enter: %v", err)
	}
	if n := s.Flush(1); n != 1 {
		t.Fatalf("flush = %d, want 1", n)
	}
	if _, err := s.Move(4, impl.Vec2{X: 15, Y: 5}); err != nil {
		t.Fatalf("Move: %v", err)
	}
	if p := s.Pending(); len(p) != 1 {
		t.Fatalf("pending = %d, want 1", len(p))
	}
	if err := s.Subscribe(2, key); err != nil {
		t.Fatalf("Subscribe second viewer: %v", err)
	}
	if n := s.Flush(2); n != 0 {
		t.Fatalf("flush = %d, want 0 after version change", n)
	}
	if p := s.Pending(); len(p) != 0 {
		t.Fatalf("pending = %+v, want dropped", p)
	}
	if s.Lagged(4) {
		t.Fatalf("entity 4 should not be lagged")
	}
}

func TestVisibleToUnionsSubscribedKeys(t *testing.T) {
	s := newShard()
	if err := s.Subscribe(4, impl.ShardKey{X: 0, Y: 0}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if err := s.Subscribe(4, impl.ShardKey{X: 1, Y: 0}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	for _, e := range []struct {
		ent impl.EntityID
		pos impl.Vec2
	}{
		{1, impl.Vec2{X: 1, Y: 1}},
		{2, impl.Vec2{X: 15, Y: 1}},
		{3, impl.Vec2{X: 25, Y: 1}},
	} {
		if _, err := s.Enter(e.ent, e.pos); err != nil {
			t.Fatalf("Enter(%d): %v", e.ent, err)
		}
	}
	wantEntities(t, s.VisibleTo(4), []impl.EntityID{1, 2})
}

func TestUnsubscribeStopsVisibility(t *testing.T) {
	s := newShard()
	if err := s.Subscribe(8, impl.ShardKey{X: 0, Y: 0}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if err := s.Subscribe(8, impl.ShardKey{X: 1, Y: 0}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if _, err := s.Enter(1, impl.Vec2{X: 1, Y: 1}); err != nil {
		t.Fatalf("Enter: %v", err)
	}
	if _, err := s.Enter(2, impl.Vec2{X: 15, Y: 1}); err != nil {
		t.Fatalf("Enter: %v", err)
	}
	if err := s.Unsubscribe(8, impl.ShardKey{X: 1, Y: 0}); err != nil {
		t.Fatalf("Unsubscribe: %v", err)
	}
	wantEntities(t, s.VisibleTo(8), []impl.EntityID{1})
	if err := s.Unsubscribe(8, impl.ShardKey{X: 3, Y: 3}); !errors.Is(err, impl.ErrNotSubscribed) {
		t.Fatalf("want ErrNotSubscribed, got %v", err)
	}
}

func TestEnterRespectsShardEntityCap(t *testing.T) {
	s := impl.NewAoiShard(impl.AoiConfig{
		CellSize:          10,
		Budget:            4,
		MaxEntitiesPerKey: 2,
		TeleportCells:     3,
	})
	if _, err := s.Enter(1, impl.Vec2{X: 5, Y: 5}); err != nil {
		t.Fatalf("Enter(1): %v", err)
	}
	if _, err := s.Enter(2, impl.Vec2{X: 6, Y: 6}); err != nil {
		t.Fatalf("Enter(2): %v", err)
	}
	if _, err := s.Enter(3, impl.Vec2{X: 7, Y: 7}); !errors.Is(err, impl.ErrShardFull) {
		t.Fatalf("want ErrShardFull, got %v", err)
	}
	if _, ok := s.ShardOf(3); ok {
		t.Fatalf("entity 3 registered despite cap")
	}
}

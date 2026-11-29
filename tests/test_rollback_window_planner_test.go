package task

import (
	"errors"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-a-02"
)

func windowCfg() impl.WindowConfig {
	return impl.WindowConfig{
		MaxRollback:       8,
		MaxInputsPerFrame: 4,
		Quota:             3,
		SnapshotEvery:     4,
	}
}

func openSession(t *testing.T, id string) *impl.Session {
	t.Helper()
	s, err := impl.OpenSession(impl.SessionID(id), windowCfg())
	if err != nil {
		t.Fatalf("open session %q: %v", id, err)
	}
	if s == nil {
		t.Fatalf("open session %q returned nil", id)
	}
	return s
}

func cmd(op string, value int) impl.Command {
	return impl.Command{Op: op, Value: value}
}

func TestOpenSessionValidatesConfig(t *testing.T) {
	good := windowCfg()
	if _, err := impl.OpenSession("", good); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("empty id: want ErrBadConfig, got %v", err)
	}
	bad := good
	bad.MaxRollback = 0
	if _, err := impl.OpenSession("s-x", bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("zero MaxRollback: want ErrBadConfig, got %v", err)
	}
	bad = good
	bad.MaxInputsPerFrame = 0
	if _, err := impl.OpenSession("s-x", bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("zero MaxInputsPerFrame: want ErrBadConfig, got %v", err)
	}
	bad = good
	bad.Quota = -1
	if _, err := impl.OpenSession("s-x", bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("negative Quota: want ErrBadConfig, got %v", err)
	}
	bad = good
	bad.SnapshotEvery = -1
	if _, err := impl.OpenSession("s-x", bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("negative SnapshotEvery: want ErrBadConfig, got %v", err)
	}
	s := openSession(t, "s1")
	if got := s.ID(); got != "s1" {
		t.Fatalf("id = %q, want s1", got)
	}
	if got := s.State(); got != impl.StateCollecting {
		t.Fatalf("state = %q, want collecting", got)
	}
	if got := s.Confirmed(); got != 0 {
		t.Fatalf("confirmed = %d, want 0", got)
	}
	if got := s.QuotaLeft(); got != 3 {
		t.Fatalf("quota = %d, want 3", got)
	}
	if got := s.InputCount(0); got != 0 {
		t.Fatalf("input count = %d, want 0", got)
	}
}

func TestPushInputStoresCommand(t *testing.T) {
	s := openSession(t, "s1")
	if err := s.PushInput(5, "p1", cmd("move", 2)); err != nil {
		t.Fatalf("push input: %v", err)
	}
	if got := s.InputCount(5); got != 1 {
		t.Fatalf("input count = %d, want 1", got)
	}
	if got := s.Digest(5); got == 0 {
		t.Fatal("digest of a frame with an input is zero")
	}
	if got := s.State(); got != impl.StateCollecting {
		t.Fatalf("state = %q, want collecting", got)
	}
}

func TestPushInputRejectsConfirmedFrame(t *testing.T) {
	s := openSession(t, "s1")
	if got := s.Confirm(5); got != 5 {
		t.Fatalf("confirm(5) = %d, want 5", got)
	}
	if err := s.PushInput(5, "p1", cmd("attack", 1)); !errors.Is(err, impl.ErrFrameConfirmed) {
		t.Fatalf("frame 5: want ErrFrameConfirmed, got %v", err)
	}
	if err := s.PushInput(4, "p1", cmd("attack", 1)); !errors.Is(err, impl.ErrFrameConfirmed) {
		t.Fatalf("frame 4: want ErrFrameConfirmed, got %v", err)
	}
	if got := s.InputCount(5); got != 0 {
		t.Fatalf("input count = %d, want 0", got)
	}
}

func TestPushInputRejectsFrameOverflow(t *testing.T) {
	cfg := windowCfg()
	cfg.MaxInputsPerFrame = 2
	s, err := impl.OpenSession("s1", cfg)
	if err != nil {
		t.Fatalf("open session: %v", err)
	}
	if err := s.PushInput(7, "p1", cmd("move", 1)); err != nil {
		t.Fatalf("first input: %v", err)
	}
	if err := s.PushInput(7, "p2", cmd("move", 2)); err != nil {
		t.Fatalf("second input: %v", err)
	}
	if err := s.PushInput(7, "p3", cmd("move", 3)); !errors.Is(err, impl.ErrFrameFull) {
		t.Fatalf("third input: want ErrFrameFull, got %v", err)
	}
	if got := s.InputCount(7); got != 2 {
		t.Fatalf("input count = %d, want 2", got)
	}
}

func TestPushInputRejectsConflictingRewrite(t *testing.T) {
	s := openSession(t, "s1")
	if err := s.PushInput(7, "p1", cmd("move", 1)); err != nil {
		t.Fatalf("first input: %v", err)
	}
	if err := s.PushInput(7, "p1", cmd("dash", 9)); !errors.Is(err, impl.ErrInputConflict) {
		t.Fatalf("rewrite: want ErrInputConflict, got %v", err)
	}
	if got := s.InputCount(7); got != 1 {
		t.Fatalf("input count = %d, want 1", got)
	}
}

func TestConfirmAdvancesAndCounts(t *testing.T) {
	s := openSession(t, "s1")
	if got := s.Confirm(3); got != 3 {
		t.Fatalf("first confirm = %d, want 3", got)
	}
	if got := s.State(); got != impl.StateConfirmed {
		t.Fatalf("state = %q, want confirmed", got)
	}
	if got := s.Confirmed(); got != 3 {
		t.Fatalf("confirmed = %d, want 3", got)
	}
	if got := s.Confirm(3); got != 0 {
		t.Fatalf("repeated confirm = %d, want 0", got)
	}
	if got := s.Confirm(2); got != 0 {
		t.Fatalf("backward confirm = %d, want 0", got)
	}
	if got := s.Confirmed(); got != 3 {
		t.Fatalf("confirmed moved backwards to %d", got)
	}
}

func TestPlanRollbackProducesPlan(t *testing.T) {
	s := openSession(t, "s1")
	if got := s.Confirm(10); got != 10 {
		t.Fatalf("confirm = %d, want 10", got)
	}
	plan, ok := s.PlanRollback(7)
	if !ok {
		t.Fatal("PlanRollback(7) reported no rollback")
	}
	if plan.From != 7 || plan.To != 10 || plan.Radius != 3 || plan.Degraded {
		t.Fatalf("plan = %+v, want 7..10 radius 3 without degradation", plan)
	}
	if got := s.State(); got != impl.StateRollingBack {
		t.Fatalf("state = %q, want rolling_back", got)
	}
	if got := s.QuotaLeft(); got != 2 {
		t.Fatalf("quota = %d, want 2", got)
	}
}

func TestPlanRollbackDegradesAndStopsOnQuota(t *testing.T) {
	narrow := windowCfg()
	narrow.MaxRollback = 3
	a, err := impl.OpenSession("s-a", narrow)
	if err != nil {
		t.Fatalf("open degraded session: %v", err)
	}
	a.Confirm(10)
	plan, ok := a.PlanRollback(2)
	if !ok {
		t.Fatal("degraded PlanRollback(2) reported no rollback")
	}
	if !plan.Degraded || plan.Radius != 8 || plan.To != 5 {
		t.Fatalf("plan = %+v, want degraded radius 8 ending at frame 5", plan)
	}
	if got := a.QuotaLeft(); got != 2 {
		t.Fatalf("quota = %d, want 2", got)
	}

	single := windowCfg()
	single.MaxRollback = 32
	single.Quota = 1
	b, err := impl.OpenSession("s-b", single)
	if err != nil {
		t.Fatalf("open single-quota session: %v", err)
	}
	b.Confirm(10)
	first, ok := b.PlanRollback(6)
	if !ok {
		t.Fatal("first PlanRollback(6) reported no rollback")
	}
	if err := b.Replay(first.From, first.To, func(impl.FrameNo) error { return nil }); err != nil {
		t.Fatalf("replay: %v", err)
	}
	second, ok := b.PlanRollback(5)
	if ok {
		t.Fatalf("PlanRollback after the quota was spent returned %+v", second)
	}
	if second.Reason != impl.ReasonQuotaExhausted {
		t.Fatalf("reason = %q, want %q", second.Reason, impl.ReasonQuotaExhausted)
	}
	if got := b.QuotaLeft(); got != 0 {
		t.Fatalf("quota = %d, want 0", got)
	}
}

func TestReplayAppliesFramesInOrder(t *testing.T) {
	s := openSession(t, "s1")
	s.Confirm(5)
	if _, ok := s.PlanRollback(4); !ok {
		t.Fatal("PlanRollback(4) reported no rollback")
	}
	applied := make([]impl.FrameNo, 0, 2)
	err := s.Replay(4, 5, func(frame impl.FrameNo) error {
		applied = append(applied, frame)
		return nil
	})
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if len(applied) != 2 || applied[0] != 4 || applied[1] != 5 {
		t.Fatalf("applied frames = %v, want [4 5]", applied)
	}
	if got := s.State(); got != impl.StateConfirmed {
		t.Fatalf("state = %q, want confirmed after replay", got)
	}
}

func TestReplayRejectsBadRange(t *testing.T) {
	s := openSession(t, "s1")
	s.Confirm(5)
	s.PlanRollback(4)
	if err := s.Replay(5, 3, func(impl.FrameNo) error { return nil }); !errors.Is(err, impl.ErrBadRange) {
		t.Fatalf("reversed range: want ErrBadRange, got %v", err)
	}
	if err := s.Replay(3, 9, func(impl.FrameNo) error { return nil }); !errors.Is(err, impl.ErrBadRange) {
		t.Fatalf("range past the confirmed frame: want ErrBadRange, got %v", err)
	}
}

func TestReplayMergesBufferedInputs(t *testing.T) {
	s := openSession(t, "s1")
	s.Confirm(5)
	if _, ok := s.PlanRollback(4); !ok {
		t.Fatal("PlanRollback(4) reported no rollback")
	}
	var pushErr error
	err := s.Replay(4, 5, func(frame impl.FrameNo) error {
		if frame == 4 {
			pushErr = s.PushInput(10, "p9", cmd("ult", 3))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if pushErr != nil {
		t.Fatalf("buffered push during replay: %v", pushErr)
	}
	if got := s.InputCount(10); got != 1 {
		t.Fatalf("input count = %d, want 1 after the merge", got)
	}
	if got := s.Digest(10); got == 0 {
		t.Fatal("digest of the merged frame is zero")
	}
	if got := s.State(); got != impl.StateConfirmed {
		t.Fatalf("state = %q, want confirmed", got)
	}
}

func TestDigestIsStableForSameInputs(t *testing.T) {
	a := openSession(t, "s-a")
	b := openSession(t, "s-b")
	for i := 1; i <= 3; i++ {
		player := impl.PlayerID("p" + strconv.Itoa(i))
		if err := a.PushInput(impl.FrameNo(i), player, cmd("move", i)); err != nil {
			t.Fatalf("a push %d: %v", i, err)
		}
		if err := b.PushInput(impl.FrameNo(i), player, cmd("move", i)); err != nil {
			t.Fatalf("b push %d: %v", i, err)
		}
	}
	a.Confirm(3)
	b.Confirm(3)
	if a.Digest(3) == 0 {
		t.Fatal("digest of a confirmed frame is zero")
	}
	if a.Digest(3) != b.Digest(3) {
		t.Fatalf("digests differ for identical inputs: %d vs %d", a.Digest(3), b.Digest(3))
	}
	if err := b.PushInput(4, "p4", cmd("dash", 7)); err != nil {
		t.Fatalf("b push frame 4: %v", err)
	}
	b.Confirm(4)
	if b.Digest(4) == a.Digest(3) {
		t.Fatal("new input did not change the digest")
	}
}

func TestSnapshotRestoreKeepsDigest(t *testing.T) {
	s := openSession(t, "s1")
	for i := 1; i <= 3; i++ {
		if err := s.PushInput(impl.FrameNo(i), "p1", cmd("move", i)); err != nil {
			t.Fatalf("push %d: %v", i, err)
		}
	}
	s.Confirm(3)
	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if snap.Session != "s1" || snap.Frame != 3 {
		t.Fatalf("snapshot = %+v, want session s1 at frame 3", snap)
	}
	if snap.Digest == 0 || snap.QuotaLeft != 3 {
		t.Fatalf("snapshot digest=%d quota=%d, want a digest and quota 3", snap.Digest, snap.QuotaLeft)
	}
	restored, err := impl.OpenSession("s1", windowCfg())
	if err != nil {
		t.Fatalf("open restored session: %v", err)
	}
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := restored.Confirmed(); got != 3 {
		t.Fatalf("confirmed = %d, want 3", got)
	}
	if got := restored.Digest(3); got != snap.Digest {
		t.Fatalf("digest = %d, want the snapshot value %d", got, snap.Digest)
	}
	if got := restored.QuotaLeft(); got != snap.QuotaLeft {
		t.Fatalf("quota = %d, want %d", got, snap.QuotaLeft)
	}
	if got := restored.State(); got != impl.StateConfirmed {
		t.Fatalf("state = %q, want confirmed", got)
	}
	if got := restored.InputCount(2); got != 1 {
		t.Fatalf("input count at frame 2 = %d, want 1", got)
	}
}

func TestSnapshotRejectsForeignSession(t *testing.T) {
	s := openSession(t, "s1")
	s.PushInput(1, "p1", cmd("move", 1))
	s.Confirm(1)
	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	other := openSession(t, "s2")
	if err := other.Restore(snap); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("foreign snapshot: want ErrBadSnapshot, got %v", err)
	}
	tampered := impl.Snapshot{
		Session:   snap.Session,
		Frame:     snap.Frame,
		Digest:    snap.Digest,
		State:     snap.State,
		QuotaLeft: snap.QuotaLeft,
		Inputs:    []impl.InputRecord{{Frame: snap.Frame + 5, Player: "p1", Cmd: cmd("move", 1)}},
	}
	if err := other.Restore(tampered); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("input past the snapshot frame: want ErrBadSnapshot, got %v", err)
	}
}

func TestConcurrentPushInputIsAtomic(t *testing.T) {
	cfg := windowCfg()
	cfg.MaxInputsPerFrame = 64
	s, err := impl.OpenSession("s1", cfg)
	if err != nil {
		t.Fatalf("open session: %v", err)
	}
	const workers = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	failures := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			err := s.PushInput(6, impl.PlayerID("c"+strconv.Itoa(i)), cmd("move", i))
			if err != nil {
				mu.Lock()
				failures++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if failures != 0 {
		t.Fatalf("failed pushes = %d, want 0", failures)
	}
	if got := s.InputCount(6); got != workers {
		t.Fatalf("input count = %d, want %d", got, workers)
	}
}

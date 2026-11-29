package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-22"
)

var beatBase = time.Unix(1732000000, 0)

func judgeLimits() impl.JudgeLimits {
	return impl.JudgeLimits{
		Interval:     10 * time.Second,
		SuspectAfter: 2,
		FailAfter:    4,
		RecoverBeats: 2,
		MaxPeers:     8,
	}
}

func TestRegisterPeerStartsSuspect(t *testing.T) {
	j := impl.NewJudge(judgeLimits())
	if err := j.Register("peer-a"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if got := j.State("peer-a"); got != impl.StateSuspect {
		t.Fatalf("state = %q, want suspect", got)
	}
	if !j.Suspect("peer-a") || j.Fail("peer-a") {
		t.Fatalf("fresh peer must be suspect and not dead")
	}
	peers := j.Peers()
	if len(peers) != 1 || peers[0] != "peer-a" {
		t.Fatalf("peers = %v, want [peer-a]", peers)
	}
	if !impl.StateLive.Valid() || impl.LivenessState("zombie").Valid() || impl.LivenessState("").Valid() {
		t.Fatalf("state validation is wrong")
	}
}

func TestRegisterRejectsDuplicateAndEmpty(t *testing.T) {
	j := impl.NewJudge(judgeLimits())
	if err := j.Register(""); !errors.Is(err, impl.ErrBadPeer) {
		t.Fatalf("empty peer must report ErrBadPeer, got %v", err)
	}
	if err := j.Register("peer-a"); err != nil {
		t.Fatalf("first register: %v", err)
	}
	if err := j.Register("peer-a"); !errors.Is(err, impl.ErrPeerExists) {
		t.Fatalf("duplicate register must report ErrPeerExists, got %v", err)
	}
	if got := len(j.Peers()); got != 1 {
		t.Fatalf("peer count = %d, want 1", got)
	}
}

func TestBeatFirstHeartbeatGoesLive(t *testing.T) {
	j := impl.NewJudge(judgeLimits())
	if err := j.Register("peer-a"); err != nil {
		t.Fatalf("register: %v", err)
	}
	state, err := j.Beat("peer-a", 7, beatBase)
	if err != nil {
		t.Fatalf("beat: %v", err)
	}
	if state != impl.StateLive {
		t.Fatalf("state = %q, want live", state)
	}
	if got := j.IntervalSince("peer-a", beatBase); got != 0 {
		t.Fatalf("interval since the beat = %v, want 0", got)
	}
	if state, err := j.Beat("peer-a", 8, beatBase.Add(time.Second)); err != nil || state != impl.StateLive {
		t.Fatalf("second beat: state = %q err = %v", state, err)
	}
}

func TestBeatRejectsStaleSequence(t *testing.T) {
	j := impl.NewJudge(judgeLimits())
	if err := j.Register("peer-a"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := j.Beat("peer-a", 10, beatBase); err != nil {
		t.Fatalf("first beat: %v", err)
	}
	if _, err := j.Beat("peer-a", 10, beatBase.Add(time.Second)); !errors.Is(err, impl.ErrStaleSeq) {
		t.Fatalf("repeated sequence must report ErrStaleSeq, got %v", err)
	}
	if _, err := j.Beat("peer-a", 9, beatBase.Add(2*time.Second)); !errors.Is(err, impl.ErrStaleSeq) {
		t.Fatalf("older sequence must report ErrStaleSeq, got %v", err)
	}
	if got := j.State("peer-a"); got != impl.StateLive {
		t.Fatalf("state = %q, want live", got)
	}
	if err := j.Register("peer-b"); err != nil {
		t.Fatalf("register b: %v", err)
	}
	if _, err := j.Beat("peer-b", 1, beatBase); err != nil {
		t.Fatalf("beat b: %v", err)
	}
}

func TestEvaluateMovesToSuspect(t *testing.T) {
	j := impl.NewJudge(judgeLimits())
	if err := j.Register("peer-a"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := j.Beat("peer-a", 1, beatBase); err != nil {
		t.Fatalf("beat: %v", err)
	}
	if got := j.Evaluate("peer-a", beatBase.Add(15*time.Second)); got != impl.StateLive {
		t.Fatalf("state after one missed interval = %q, want live", got)
	}
	if got := j.Evaluate("peer-a", beatBase.Add(35*time.Second)); got != impl.StateSuspect {
		t.Fatalf("state after three missed intervals = %q, want suspect", got)
	}
	if !j.Suspect("peer-a") || j.Fail("peer-a") {
		t.Fatalf("peer must be suspect and not dead")
	}
}

func TestEvaluateMovesToDead(t *testing.T) {
	j := impl.NewJudge(judgeLimits())
	if err := j.Register("peer-a"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := j.Beat("peer-a", 1, beatBase); err != nil {
		t.Fatalf("beat: %v", err)
	}
	if got := j.Evaluate("peer-a", beatBase.Add(55*time.Second)); got != impl.StateDead {
		t.Fatalf("state after five missed intervals = %q, want dead", got)
	}
	if !j.Fail("peer-a") || j.Suspect("peer-a") {
		t.Fatalf("peer must be dead and not suspect")
	}
}

func TestEvaluateUnknownPeerIsDead(t *testing.T) {
	j := impl.NewJudge(judgeLimits())
	if got := j.Evaluate("peer-zz", beatBase); got != impl.StateDead {
		t.Fatalf("unknown peer state = %q, want dead", got)
	}
	if got := j.State("peer-zz"); got != impl.StateDead {
		t.Fatalf("unknown peer state = %q, want dead", got)
	}
	if got := j.IntervalSince("peer-zz", beatBase); got != 0 {
		t.Fatalf("unknown peer interval = %v, want 0", got)
	}
	if err := j.Register("peer-a"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if got := j.IntervalSince("peer-a", beatBase); got != 0 {
		t.Fatalf("peer without heartbeats must report a zero interval, got %v", got)
	}
}

func TestBeatClearsSuspect(t *testing.T) {
	j := impl.NewJudge(judgeLimits())
	if err := j.Register("peer-a"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := j.Beat("peer-a", 1, beatBase); err != nil {
		t.Fatalf("beat: %v", err)
	}
	if got := j.Evaluate("peer-a", beatBase.Add(35*time.Second)); got != impl.StateSuspect {
		t.Fatalf("state = %q, want suspect", got)
	}
	state, err := j.Beat("peer-a", 2, beatBase.Add(37*time.Second))
	if err != nil {
		t.Fatalf("beat while suspect: %v", err)
	}
	if state != impl.StateLive {
		t.Fatalf("state = %q, want live", state)
	}
	if j.Suspect("peer-a") {
		t.Fatalf("a newer heartbeat must clear the suspect state")
	}
}

func TestRecoverNeedsStreak(t *testing.T) {
	lim := judgeLimits()
	lim.SuspectAfter = 1
	lim.FailAfter = 2
	j := impl.NewJudge(lim)
	if err := j.Register("peer-a"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := j.Beat("peer-a", 1, beatBase); err != nil {
		t.Fatalf("beat: %v", err)
	}
	if got := j.Evaluate("peer-a", beatBase.Add(35*time.Second)); got != impl.StateDead {
		t.Fatalf("state = %q, want dead", got)
	}
	state, err := j.Beat("peer-a", 2, beatBase.Add(40*time.Second))
	if err != nil {
		t.Fatalf("beat after death: %v", err)
	}
	if state != impl.StateDead {
		t.Fatalf("state = %q, want it to stay dead for one heartbeat", state)
	}
	if j.Recover("peer-a") {
		t.Fatalf("one heartbeat must not satisfy the recovery streak")
	}
	state, err = j.Beat("peer-a", 3, beatBase.Add(45*time.Second))
	if err != nil {
		t.Fatalf("second beat after death: %v", err)
	}
	if state != impl.StateLive {
		t.Fatalf("state = %q, want live after the recovery streak", state)
	}
	if !j.Recover("peer-a") {
		t.Fatalf("recovered peer must report Recover true")
	}
}

func TestIntervalSinceReportsElapsed(t *testing.T) {
	j := impl.NewJudge(judgeLimits())
	if err := j.Register("peer-a"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := j.Beat("peer-a", 1, beatBase); err != nil {
		t.Fatalf("beat: %v", err)
	}
	if got := j.IntervalSince("peer-a", beatBase.Add(7*time.Second)); got != 7*time.Second {
		t.Fatalf("interval = %v, want 7s", got)
	}
	if _, err := j.Beat("peer-a", 2, beatBase.Add(9*time.Second)); err != nil {
		t.Fatalf("second beat: %v", err)
	}
	if got := j.IntervalSince("peer-a", beatBase.Add(12*time.Second)); got != 3*time.Second {
		t.Fatalf("interval after the second beat = %v, want 3s", got)
	}
}

func TestTableEvictsOldestPeer(t *testing.T) {
	lim := judgeLimits()
	lim.MaxPeers = 2
	j := impl.NewJudge(lim)
	if err := j.Register("peer-a"); err != nil {
		t.Fatalf("register a: %v", err)
	}
	if err := j.Register("peer-b"); err != nil {
		t.Fatalf("register b: %v", err)
	}
	if _, err := j.Beat("peer-a", 1, beatBase); err != nil {
		t.Fatalf("beat a: %v", err)
	}
	if _, err := j.Beat("peer-b", 1, beatBase.Add(5*time.Second)); err != nil {
		t.Fatalf("beat b: %v", err)
	}
	if err := j.Register("peer-c"); err != nil {
		t.Fatalf("register c: %v", err)
	}
	peers := j.Peers()
	if len(peers) != 2 || peers[0] != "peer-b" || peers[1] != "peer-c" {
		t.Fatalf("peers = %v, want [peer-b peer-c]", peers)
	}
	if got := j.Evicted(); got != 1 {
		t.Fatalf("evicted = %d, want 1", got)
	}
	if got := j.State("peer-a"); got != impl.StateDead {
		t.Fatalf("evicted peer state = %q, want dead", got)
	}
}

func TestDropRemovesPeer(t *testing.T) {
	j := impl.NewJudge(judgeLimits())
	if err := j.Register("peer-a"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := j.Beat("peer-a", 1, beatBase); err != nil {
		t.Fatalf("beat: %v", err)
	}
	if !j.Drop("peer-a") {
		t.Fatalf("drop of a registered peer must report true")
	}
	if j.Drop("peer-a") {
		t.Fatalf("second drop must report false")
	}
	if got := j.State("peer-a"); got != impl.StateDead {
		t.Fatalf("state after drop = %q, want dead", got)
	}
	if got := len(j.Peers()); got != 0 {
		t.Fatalf("peer count = %d, want 0", got)
	}
	if _, err := j.Beat("peer-a", 2, beatBase); !errors.Is(err, impl.ErrUnknownPeer) {
		t.Fatalf("beat after drop must report ErrUnknownPeer, got %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	j := impl.NewJudge(judgeLimits())
	for _, peer := range []impl.PeerID{"peer-a", "peer-b"} {
		if err := j.Register(peer); err != nil {
			t.Fatalf("register %s: %v", peer, err)
		}
	}
	if _, err := j.Beat("peer-a", 3, beatBase); err != nil {
		t.Fatalf("beat a: %v", err)
	}
	if _, err := j.Beat("peer-b", 4, beatBase); err != nil {
		t.Fatalf("beat b: %v", err)
	}
	if got := j.Evaluate("peer-b", beatBase.Add(35*time.Second)); got != impl.StateSuspect {
		t.Fatalf("state = %q, want suspect", got)
	}
	snap, err := j.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snap) != 2 {
		t.Fatalf("snapshot peers = %d, want 2", len(snap))
	}
	clone := impl.NewJudge(judgeLimits())
	if err := clone.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := clone.State("peer-a"); got != impl.StateLive {
		t.Fatalf("restored state a = %q, want live", got)
	}
	if got := clone.State("peer-b"); got != impl.StateSuspect {
		t.Fatalf("restored state b = %q, want suspect", got)
	}
	if got := clone.IntervalSince("peer-a", beatBase.Add(5*time.Second)); got != 5*time.Second {
		t.Fatalf("restored interval = %v, want 5s", got)
	}
	if _, err := clone.Beat("peer-a", 4, beatBase.Add(6*time.Second)); err != nil {
		t.Fatalf("beat after restore: %v", err)
	}
	dup := []impl.PeerLiveness{
		{Peer: "peer-a", State: impl.StateLive, LastSeq: 4},
		{Peer: "peer-a", State: impl.StateLive, LastSeq: 5},
	}
	if err := clone.Restore(dup); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("duplicate snapshot must report ErrBadSnapshot, got %v", err)
	}
	if got := len(clone.Peers()); got != 2 {
		t.Fatalf("peer count after a rejected restore = %d, want 2", got)
	}
}

func TestSnapshotReturnsIndependentCopy(t *testing.T) {
	j := impl.NewJudge(judgeLimits())
	if err := j.Register("peer-a"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := j.Beat("peer-a", 1, beatBase); err != nil {
		t.Fatalf("beat: %v", err)
	}
	snap, err := j.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snap) != 1 {
		t.Fatalf("snapshot peers = %d, want 1", len(snap))
	}
	snap[0].State = impl.StateDead
	snap[0].LastSeq = 99
	if got := j.State("peer-a"); got != impl.StateLive {
		t.Fatalf("state = %q, want live", got)
	}
	if _, err := j.Beat("peer-a", 2, beatBase.Add(time.Second)); err != nil {
		t.Fatalf("beat after mutating the snapshot: %v", err)
	}
}

func TestConcurrentBeatsAcceptOneSequence(t *testing.T) {
	j := impl.NewJudge(judgeLimits())
	if err := j.Register("peer-a"); err != nil {
		t.Fatalf("register: %v", err)
	}
	const workers = 30
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted := 0
	stale := 0
	other := []error{}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := j.Beat("peer-a", 42, beatBase)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				accepted++
			case errors.Is(err, impl.ErrStaleSeq):
				stale++
			default:
				other = append(other, err)
			}
		}()
	}
	wg.Wait()
	if len(other) != 0 {
		t.Fatalf("unexpected errors: %v", other)
	}
	if accepted != 1 || stale != workers-1 {
		t.Fatalf("accepted = %d stale = %d, want 1 and %d", accepted, stale, workers-1)
	}
	snap, err := j.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snap) != 1 || snap[0].LastSeq != 42 {
		t.Fatalf("snapshot = %+v, want last seq 42", snap)
	}
	if _, err := j.Beat("peer-a", 43, beatBase.Add(time.Second)); err != nil {
		t.Fatalf("newer beat after the race: %v", err)
	}
}

package task

import (
	"errors"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-c-18"
)

func permitRule(addr string, plen, minLen, maxLen int) impl.PrefixRule {
	return impl.PrefixRule{
		Prefix: impl.Prefix{Addr: addr, Length: plen},
		MinLen: minLen,
		MaxLen: maxLen,
		Action: impl.ActionPermit,
	}
}

func denyRule(addr string, plen, minLen, maxLen int) impl.PrefixRule {
	return impl.PrefixRule{
		Prefix: impl.Prefix{Addr: addr, Length: plen},
		MinLen: minLen,
		MaxLen: maxLen,
		Action: impl.ActionDeny,
	}
}

func newPolicy(maxPrefixes, maxRules int) *impl.Filter {
	return impl.NewFilter(impl.FilterLimits{
		MaxPrefixes:   maxPrefixes,
		MaxRules:      maxRules,
		DefaultAction: impl.ActionDeny,
	})
}

func TestAddRuleStoresRuleAndBumpsRevision(t *testing.T) {
	p := newPolicy(100, 8)
	if err := p.AddRule("peer-a", permitRule("10.0.0.0", 8, 16, 24)); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	if got := p.RuleCount("peer-a"); got != 1 {
		t.Fatalf("rule count = %d, want 1", got)
	}
	if got := p.RuleRevision("peer-a"); got != 1 {
		t.Fatalf("rule revision = %d, want 1", got)
	}
	peers := p.Peers()
	if len(peers) != 1 || peers[0] != "peer-a" {
		t.Fatalf("peers = %v, want [peer-a]", peers)
	}
}

func TestAddRuleRejectsInvalidRule(t *testing.T) {
	p := newPolicy(100, 8)
	if err := p.AddRule("peer-a", permitRule("10.0.0.0", 8, 16, 24)); err != nil {
		t.Fatalf("baseline rule must be accepted, got %v", err)
	}
	bad := permitRule("10.0.0.0", 8, 20, 16)
	if err := p.AddRule("peer-a", bad); !errors.Is(err, impl.ErrBadRule) {
		t.Fatalf("min longer than max must report ErrBadRule, got %v", err)
	}
	tagged := permitRule("10.0.0.0", 8, 16, 24)
	tagged.Action = "tag"
	if err := p.AddRule("peer-a", tagged); !errors.Is(err, impl.ErrBadRule) {
		t.Fatalf("unknown action must report ErrBadRule, got %v", err)
	}
	broken := permitRule("10.0.300.0", 8, 16, 24)
	if err := p.AddRule("peer-a", broken); !errors.Is(err, impl.ErrBadRule) {
		t.Fatalf("broken rule prefix must report ErrBadRule, got %v", err)
	}
	if got := p.RuleCount("peer-a"); got != 1 {
		t.Fatalf("rejected rules must not be stored, count = %d", got)
	}
}

func TestAddRuleStopsAtRuleLimit(t *testing.T) {
	p := newPolicy(100, 2)
	if err := p.AddRule("peer-a", permitRule("10.0.0.0", 8, 16, 24)); err != nil {
		t.Fatalf("first rule: %v", err)
	}
	if err := p.AddRule("peer-a", permitRule("172.16.0.0", 12, 16, 24)); err != nil {
		t.Fatalf("second rule: %v", err)
	}
	err := p.AddRule("peer-a", permitRule("192.168.0.0", 16, 16, 24))
	if !errors.Is(err, impl.ErrRuleLimit) {
		t.Fatalf("third rule must report ErrRuleLimit, got %v", err)
	}
	if got := p.RuleCount("peer-a"); got != 2 {
		t.Fatalf("rule count = %d, want 2", got)
	}
}

func TestAdmitPermitsMatchingPrefix(t *testing.T) {
	p := newPolicy(100, 8)
	rule := permitRule("10.0.0.0", 8, 16, 24)
	rule.AllowOrigin = []uint32{65001, 65002}
	if err := p.AddRule("peer-a", rule); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	attrs := impl.Attrs{Origin: 65002, ASPath: []uint32{64512, 65002}}
	dec, err := p.Admit("peer-a", impl.Prefix{Addr: "10.1.32.0", Length: 20}, attrs)
	if err != nil {
		t.Fatalf("admit: %v", err)
	}
	if !dec.Admitted || dec.Reason != "admitted" {
		t.Fatalf("decision = %+v, want admitted", dec)
	}
	if dec.Rule != 0 || dec.Count != 1 {
		t.Fatalf("rule = %d count = %d, want 0 and 1", dec.Rule, dec.Count)
	}
	state, ok := p.Stats("peer-a")
	if !ok || state.Count != 1 || state.OverLimit {
		t.Fatalf("state = %+v ok = %v, want count 1 not over limit", state, ok)
	}
}

func TestAdmitDeniesByMatchingDenyRule(t *testing.T) {
	p := newPolicy(100, 8)
	if err := p.AddRule("peer-a", denyRule("10.9.0.0", 16, 16, 24)); err != nil {
		t.Fatalf("deny rule: %v", err)
	}
	if err := p.AddRule("peer-a", permitRule("10.0.0.0", 8, 8, 24)); err != nil {
		t.Fatalf("permit rule: %v", err)
	}
	dec, err := p.Admit("peer-a", impl.Prefix{Addr: "10.9.4.0", Length: 22}, impl.Attrs{Origin: 64512})
	if err != nil {
		t.Fatalf("deny must not report an error, got %v", err)
	}
	if dec.Admitted || dec.Reason != "denied" {
		t.Fatalf("decision = %+v, want denied", dec)
	}
	if dec.Rule != 0 || dec.Count != 0 {
		t.Fatalf("rule = %d count = %d, want 0 and 0", dec.Rule, dec.Count)
	}
	allowed, err := p.Admit("peer-a", impl.Prefix{Addr: "10.4.8.0", Length: 22}, impl.Attrs{Origin: 64512})
	if err != nil {
		t.Fatalf("permit path: %v", err)
	}
	if !allowed.Admitted || allowed.Rule != 1 || allowed.Count != 1 {
		t.Fatalf("decision = %+v, want admitted by rule 1 with count 1", allowed)
	}
}

func TestAdmitFallsThroughOutsideLengthWindow(t *testing.T) {
	p := newPolicy(100, 8)
	if err := p.AddRule("peer-a", permitRule("10.0.0.0", 8, 16, 20)); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	dec, err := p.Admit("peer-a", impl.Prefix{Addr: "10.4.0.0", Length: 24}, impl.Attrs{Origin: 64512})
	if err != nil {
		t.Fatalf("unmatched announcement must not report an error, got %v", err)
	}
	if dec.Admitted || dec.Reason != "no_match" || dec.Rule != -1 {
		t.Fatalf("decision = %+v, want no_match with rule -1", dec)
	}
	short, err := p.Admit("peer-a", impl.Prefix{Addr: "10.0.0.0", Length: 12}, impl.Attrs{Origin: 64512})
	if err != nil {
		t.Fatalf("short prefix: %v", err)
	}
	if short.Admitted || short.Reason != "no_match" {
		t.Fatalf("short prefix decision = %+v, want no_match", short)
	}
}

func TestAdmitFallsThroughOnOriginMismatch(t *testing.T) {
	p := newPolicy(100, 8)
	first := permitRule("10.0.0.0", 8, 16, 24)
	first.AllowOrigin = []uint32{65001}
	if err := p.AddRule("peer-a", first); err != nil {
		t.Fatalf("first rule: %v", err)
	}
	if err := p.AddRule("peer-a", permitRule("10.0.0.0", 8, 16, 24)); err != nil {
		t.Fatalf("second rule: %v", err)
	}
	attrs := impl.Attrs{Origin: 65009, ASPath: []uint32{64512, 65009}}
	dec, err := p.Admit("peer-a", impl.Prefix{Addr: "10.2.0.0", Length: 18}, attrs)
	if err != nil {
		t.Fatalf("admit: %v", err)
	}
	if !dec.Admitted || dec.Rule != 1 {
		t.Fatalf("decision = %+v, want admitted by rule 1", dec)
	}
}

func TestAdmitRequiresAllCommunities(t *testing.T) {
	p := newPolicy(100, 8)
	rule := permitRule("10.0.0.0", 8, 16, 24)
	rule.RequireCommunities = []string{"no-export", "cust-9"}
	if err := p.AddRule("peer-a", rule); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	partial, err := p.Admit("peer-a", impl.Prefix{Addr: "10.3.0.0", Length: 20}, impl.Attrs{
		Origin:      64512,
		Communities: []string{"no-export"},
	})
	if err != nil {
		t.Fatalf("partial communities: %v", err)
	}
	if partial.Admitted || partial.Reason != "no_match" {
		t.Fatalf("partial communities decision = %+v, want no_match", partial)
	}
	full, err := p.Admit("peer-a", impl.Prefix{Addr: "10.3.0.0", Length: 20}, impl.Attrs{
		Origin:      64512,
		Communities: []string{"cust-9", "no-export"},
	})
	if err != nil {
		t.Fatalf("full communities: %v", err)
	}
	if !full.Admitted || full.Count != 1 {
		t.Fatalf("full communities decision = %+v, want admitted with count 1", full)
	}
}

func TestAdmitRejectsEmptyPeerAndBadPrefix(t *testing.T) {
	p := newPolicy(100, 8)
	if err := p.AddRule("peer-a", permitRule("10.0.0.0", 8, 16, 24)); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	if _, err := p.Admit("", impl.Prefix{Addr: "10.0.0.0", Length: 20}, impl.Attrs{}); !errors.Is(err, impl.ErrBadPeer) {
		t.Fatalf("empty peer must report ErrBadPeer, got %v", err)
	}
	if _, err := p.Admit("peer-a", impl.Prefix{Addr: "10.0.0.0", Length: 33}, impl.Attrs{}); !errors.Is(err, impl.ErrBadPrefix) {
		t.Fatalf("length 33 must report ErrBadPrefix, got %v", err)
	}
	if _, err := p.Admit("peer-a", impl.Prefix{Addr: "10.0.0", Length: 20}, impl.Attrs{}); !errors.Is(err, impl.ErrBadPrefix) {
		t.Fatalf("three part address must report ErrBadPrefix, got %v", err)
	}
	state, ok := p.Stats("peer-a")
	if !ok || state.Count != 0 {
		t.Fatalf("rejected announcements must not be counted, state = %+v", state)
	}
}

func TestAdmitEnforcesMaxPrefixes(t *testing.T) {
	p := newPolicy(2, 8)
	if err := p.AddRule("peer-a", permitRule("10.0.0.0", 8, 8, 24)); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	for _, addr := range []string{"10.1.0.0", "10.2.0.0"} {
		if _, err := p.Admit("peer-a", impl.Prefix{Addr: addr, Length: 16}, impl.Attrs{Origin: 64512}); err != nil {
			t.Fatalf("admit %s: %v", addr, err)
		}
	}
	_, err := p.Admit("peer-a", impl.Prefix{Addr: "10.3.0.0", Length: 16}, impl.Attrs{Origin: 64512})
	if !errors.Is(err, impl.ErrPeerOverLimit) {
		t.Fatalf("prefix beyond the ceiling must report ErrPeerOverLimit, got %v", err)
	}
	state, ok := p.Stats("peer-a")
	if !ok || !state.OverLimit || state.Count != 2 {
		t.Fatalf("state = %+v, want over limit with count 2", state)
	}
}

func TestCommitReportsDeltaSinceLastCommit(t *testing.T) {
	p := newPolicy(100, 8)
	if err := p.AddRule("peer-a", permitRule("10.0.0.0", 8, 8, 24)); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	for _, addr := range []string{"10.1.0.0", "10.2.0.0"} {
		if _, err := p.Admit("peer-a", impl.Prefix{Addr: addr, Length: 16}, impl.Attrs{Origin: 64512}); err != nil {
			t.Fatalf("admit %s: %v", addr, err)
		}
	}
	first, err := p.Commit("peer-a")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if first != 2 {
		t.Fatalf("first commit = %d, want 2", first)
	}
	second, err := p.Commit("peer-a")
	if err != nil {
		t.Fatalf("second commit: %v", err)
	}
	if second != 0 {
		t.Fatalf("second commit = %d, want 0", second)
	}
	if _, err := p.Commit("peer-zz"); !errors.Is(err, impl.ErrUnknownPeer) {
		t.Fatalf("unknown peer commit must report ErrUnknownPeer, got %v", err)
	}
}

func TestWithdrawOnlyCountsKnownPrefix(t *testing.T) {
	p := newPolicy(100, 8)
	if err := p.AddRule("peer-a", permitRule("10.0.0.0", 8, 8, 24)); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	for _, addr := range []string{"10.1.0.0", "10.2.0.0"} {
		if _, err := p.Admit("peer-a", impl.Prefix{Addr: addr, Length: 16}, impl.Attrs{Origin: 64512}); err != nil {
			t.Fatalf("admit %s: %v", addr, err)
		}
	}
	if got := p.Withdraw("peer-a", impl.Prefix{Addr: "10.1.0.0", Length: 16}); got != 1 {
		t.Fatalf("withdraw known prefix = %d, want 1", got)
	}
	if got := p.Withdraw("peer-a", impl.Prefix{Addr: "10.1.0.0", Length: 16}); got != 1 {
		t.Fatalf("repeat withdraw = %d, want 1", got)
	}
	if got := p.Withdraw("peer-a", impl.Prefix{Addr: "10.9.0.0", Length: 16}); got != 1 {
		t.Fatalf("withdraw unknown prefix = %d, want 1", got)
	}
	state, _ := p.Stats("peer-a")
	if state.Count != 1 {
		t.Fatalf("count after withdraw = %d, want 1", state.Count)
	}
}

func TestResetClearsCountersButKeepsRules(t *testing.T) {
	p := newPolicy(1, 8)
	if err := p.AddRule("peer-a", permitRule("10.0.0.0", 8, 8, 24)); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	if _, err := p.Admit("peer-a", impl.Prefix{Addr: "10.1.0.0", Length: 16}, impl.Attrs{Origin: 64512}); err != nil {
		t.Fatalf("admit: %v", err)
	}
	if _, err := p.Admit("peer-a", impl.Prefix{Addr: "10.2.0.0", Length: 16}, impl.Attrs{Origin: 64512}); !errors.Is(err, impl.ErrPeerOverLimit) {
		t.Fatalf("want ErrPeerOverLimit first, got %v", err)
	}
	if err := p.Reset("peer-a"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	state, ok := p.Stats("peer-a")
	if !ok {
		t.Fatalf("peer must stay configured after reset")
	}
	if state.Count != 0 || state.OverLimit {
		t.Fatalf("state after reset = %+v, want empty and not over limit", state)
	}
	if got := p.RuleCount("peer-a"); got != 1 {
		t.Fatalf("rule count after reset = %d, want 1", got)
	}
	if err := p.Reset("peer-zz"); !errors.Is(err, impl.ErrUnknownPeer) {
		t.Fatalf("reset of unknown peer must report ErrUnknownPeer, got %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	p := newPolicy(100, 8)
	if err := p.AddRule("peer-a", permitRule("10.0.0.0", 8, 8, 24)); err != nil {
		t.Fatalf("add rule a: %v", err)
	}
	if err := p.AddRule("peer-b", permitRule("172.16.0.0", 12, 16, 24)); err != nil {
		t.Fatalf("add rule b: %v", err)
	}
	if _, err := p.Admit("peer-a", impl.Prefix{Addr: "10.1.0.0", Length: 16}, impl.Attrs{Origin: 64512}); err != nil {
		t.Fatalf("admit a: %v", err)
	}
	if _, err := p.Admit("peer-b", impl.Prefix{Addr: "172.16.4.0", Length: 22}, impl.Attrs{Origin: 64513}); err != nil {
		t.Fatalf("admit b: %v", err)
	}
	snap, err := p.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snap) != 2 {
		t.Fatalf("snapshot peers = %d, want 2", len(snap))
	}
	clone := newPolicy(100, 8)
	if err := clone.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	stateA, okA := clone.Stats("peer-a")
	stateB, okB := clone.Stats("peer-b")
	if !okA || !okB {
		t.Fatalf("restored peers missing: a=%v b=%v", okA, okB)
	}
	if stateA.Count != 1 || stateB.Count != 1 {
		t.Fatalf("restored counts = %d/%d, want 1/1", stateA.Count, stateB.Count)
	}
	broken := append([]impl.PeerState(nil), snap...)
	broken[0].Count = 9
	if err := clone.Restore(broken); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("inconsistent snapshot must report ErrBadSnapshot, got %v", err)
	}
	stateA, _ = clone.Stats("peer-a")
	if stateA.Count != 1 {
		t.Fatalf("failed restore must keep the old state, count = %d", stateA.Count)
	}
}

func TestAdmitUnderConcurrencyCountsEveryPrefixOnce(t *testing.T) {
	p := newPolicy(100, 8)
	if err := p.AddRule("peer-a", permitRule("10.0.0.0", 8, 16, 24)); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	const workers = 40
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			pfx := impl.Prefix{Addr: "10." + strconv.Itoa(n) + ".0.0", Length: 16}
			if _, err := p.Admit("peer-a", pfx, impl.Attrs{Origin: 64512}); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent admit failed: %v", err)
	}
	state, ok := p.Stats("peer-a")
	if !ok || state.Count != workers {
		t.Fatalf("state = %+v, want count %d", state, workers)
	}
}

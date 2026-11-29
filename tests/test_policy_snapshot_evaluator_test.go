package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-a-08"
)

func policyConfig() impl.EvalConfig {
	return impl.EvalConfig{MaxRulesPerBundle: 16, MaxAttrLookups: 1000, CacheSize: 32}
}

func allowRule(id, action, resource string, priority int, require ...string) impl.Rule {
	return impl.Rule{ID: id, Effect: impl.EffectAllow, Action: action, Resource: resource, Require: require, Priority: priority}
}

func denyRule(id, action, resource string, priority int, require ...string) impl.Rule {
	return impl.Rule{ID: id, Effect: impl.EffectDeny, Action: action, Resource: resource, Require: require, Priority: priority}
}

func bundleOf(rules ...impl.Rule) impl.PolicyBundle {
	return impl.PolicyBundle{Rules: rules}
}

func readReq(attrs map[string]string) impl.EvalRequest {
	return impl.EvalRequest{Subject: "alice@corp.example", Action: "read", Resource: "docs/1", Attrs: attrs}
}

func TestNewPolicySetHasNoActiveVersion(t *testing.T) {
	p := impl.NewPolicySet(policyConfig())
	if got := p.Current(); got != 0 {
		t.Fatalf("current version = %d, want 0 before any publish", got)
	}
	if got := p.History(); len(got) != 0 {
		t.Fatalf("history = %v, want empty", got)
	}
	if _, err := p.Evaluate(readReq(nil)); !errors.Is(err, impl.ErrNoPolicy) {
		t.Fatalf("evaluate without a policy = %v, want ErrNoPolicy", err)
	}
}

func TestPublishReturnsMonotonicVersions(t *testing.T) {
	p := impl.NewPolicySet(policyConfig())
	v1, err := p.Publish(bundleOf(allowRule("r1", "read", "docs/1", 10)))
	if err != nil {
		t.Fatalf("first publish: %v", err)
	}
	if v1 != 1 {
		t.Fatalf("first version = %d, want 1", v1)
	}
	v2, err := p.Publish(bundleOf(denyRule("r2", "read", "docs/1", 10)))
	if err != nil {
		t.Fatalf("second publish: %v", err)
	}
	if v2 != 2 {
		t.Fatalf("second version = %d, want 2", v2)
	}
	if got := p.Current(); got != v2 {
		t.Fatalf("current version = %d, want %d", got, v2)
	}
	hist := p.History()
	if len(hist) != 2 || hist[0] != 1 || hist[1] != 2 {
		t.Fatalf("history = %v, want [1 2]", hist)
	}
}

func TestPublishRejectsEmptyRuleID(t *testing.T) {
	p := impl.NewPolicySet(policyConfig())
	_, err := p.Publish(bundleOf(impl.Rule{ID: "   ", Effect: impl.EffectAllow, Action: "read", Resource: "*", Priority: 1}))
	if !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("publish with a blank rule id = %v, want ErrInvalidRule", err)
	}
	if got := p.Current(); got != 0 {
		t.Fatalf("current version after rejected publish = %d, want 0", got)
	}
	if _, err := p.Publish(bundleOf(allowRule("r1", "read", "*", 1))); err != nil {
		t.Fatalf("publish after rejection: %v", err)
	}
}

func TestPublishRejectsDuplicateRuleIDs(t *testing.T) {
	p := impl.NewPolicySet(policyConfig())
	_, err := p.Publish(bundleOf(
		allowRule("r-dup", "read", "*", 1),
		denyRule("r-dup", "write", "*", 2),
	))
	if !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("publish with repeated rule ids = %v, want ErrInvalidRule", err)
	}
	if got := p.Current(); got != 0 {
		t.Fatalf("current version after rejected publish = %d, want 0", got)
	}
}

func TestEvaluateAllowsMatchingRule(t *testing.T) {
	p := impl.NewPolicySet(policyConfig())
	if _, err := p.Publish(bundleOf(allowRule("r1", "read", "docs/1", 10))); err != nil {
		t.Fatalf("publish: %v", err)
	}
	d, err := p.Evaluate(readReq(nil))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if d != impl.DecisionAllow {
		t.Fatalf("decision = %q, want allow", d)
	}
	if got := p.Hits("r1"); got != 1 {
		t.Fatalf("rule r1 hits = %d, want 1", got)
	}
}

func TestEvaluateWithoutMatchIsIndeterminate(t *testing.T) {
	p := impl.NewPolicySet(policyConfig())
	if _, err := p.Publish(bundleOf(allowRule("r1", "read", "docs/1", 10))); err != nil {
		t.Fatalf("publish: %v", err)
	}
	req := impl.EvalRequest{Subject: "alice@corp.example", Action: "write", Resource: "docs/1"}
	d, err := p.Evaluate(req)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if d != impl.DecisionIndeterminate {
		t.Fatalf("decision without a matching rule = %q, want indeterminate", d)
	}
	if got := p.Hits("r1"); got != 0 {
		t.Fatalf("rule r1 hits = %d, want 0", got)
	}
}

func TestDenyBeatsAllow(t *testing.T) {
	p := impl.NewPolicySet(policyConfig())
	if _, err := p.Publish(bundleOf(
		allowRule("r-allow", "read", "*", 1),
		denyRule("r-deny", "read", "*", 2),
	)); err != nil {
		t.Fatalf("publish: %v", err)
	}
	d, err := p.Evaluate(readReq(nil))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if d != impl.DecisionDeny {
		t.Fatalf("decision with an allow and a deny match = %q, want deny", d)
	}
	if p.Hits("r-allow") != 1 || p.Hits("r-deny") != 1 {
		t.Fatalf("hits allow=%d deny=%d, want 1 and 1", p.Hits("r-allow"), p.Hits("r-deny"))
	}
}

func TestMissingRequiredAttrIsIndeterminate(t *testing.T) {
	p := impl.NewPolicySet(policyConfig())
	if _, err := p.Publish(bundleOf(allowRule("r1", "read", "*", 1, "dept"))); err != nil {
		t.Fatalf("publish: %v", err)
	}
	d, err := p.Evaluate(readReq(nil))
	if err != nil {
		t.Fatalf("evaluate without the required attribute: %v", err)
	}
	if d != impl.DecisionIndeterminate {
		t.Fatalf("decision without the required attribute = %q, want indeterminate", d)
	}
	if got := p.Hits("r1"); got != 0 {
		t.Fatalf("rule r1 hits after an indeterminate evaluation = %d, want 0", got)
	}
	d, err = p.Evaluate(readReq(map[string]string{"dept": "hr"}))
	if err != nil {
		t.Fatalf("evaluate with the required attribute: %v", err)
	}
	if d != impl.DecisionAllow {
		t.Fatalf("decision with the required attribute = %q, want allow", d)
	}
	d, err = p.Evaluate(readReq(map[string]string{"dept": ""}))
	if err != nil {
		t.Fatalf("evaluate with a blank required attribute: %v", err)
	}
	if d != impl.DecisionIndeterminate {
		t.Fatalf("decision with a blank required attribute = %q, want indeterminate", d)
	}
	if got := p.Hits("r1"); got != 1 {
		t.Fatalf("rule r1 hits = %d, want only the completed evaluation counted", got)
	}
}

func TestWildcardActionAndResourceMatch(t *testing.T) {
	p := impl.NewPolicySet(policyConfig())
	if _, err := p.Publish(bundleOf(allowRule("r1", "*", "*", 1))); err != nil {
		t.Fatalf("publish: %v", err)
	}
	req := impl.EvalRequest{Subject: "bob@corp.example", Action: "delete", Resource: "buckets/finance"}
	d, err := p.Evaluate(req)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if d != impl.DecisionAllow {
		t.Fatalf("decision under a wildcard rule = %q, want allow", d)
	}
}

func TestRollbackActivatesEarlierVersion(t *testing.T) {
	p := impl.NewPolicySet(policyConfig())
	v1, err := p.Publish(bundleOf(allowRule("r-allow", "read", "*", 1)))
	if err != nil {
		t.Fatalf("publish allow: %v", err)
	}
	if _, err := p.Publish(bundleOf(denyRule("r-deny", "read", "*", 1))); err != nil {
		t.Fatalf("publish deny: %v", err)
	}
	d, err := p.Evaluate(readReq(nil))
	if err != nil || d != impl.DecisionDeny {
		t.Fatalf("decision before rollback = (%q, %v), want deny", d, err)
	}
	if err := p.Rollback(v1); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if got := p.Current(); got != v1 {
		t.Fatalf("current version after rollback = %d, want %d", got, v1)
	}
	d, err = p.Evaluate(readReq(nil))
	if err != nil {
		t.Fatalf("evaluate after rollback: %v", err)
	}
	if d != impl.DecisionAllow {
		t.Fatalf("decision after rollback = %q, want allow", d)
	}
}

func TestRollbackUnknownVersionRejected(t *testing.T) {
	p := impl.NewPolicySet(policyConfig())
	v1, err := p.Publish(bundleOf(allowRule("r1", "read", "*", 1)))
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if err := p.Rollback(v1 + 7); !errors.Is(err, impl.ErrUnknownVersion) {
		t.Fatalf("rollback to an unpublished version = %v, want ErrUnknownVersion", err)
	}
	if err := p.Rollback(0); !errors.Is(err, impl.ErrUnknownVersion) {
		t.Fatalf("rollback to version zero = %v, want ErrUnknownVersion", err)
	}
	if got := p.Current(); got != v1 {
		t.Fatalf("current version after rejected rollbacks = %d, want %d", got, v1)
	}
}

func TestExplainReportsMatchedRulesInPriorityOrder(t *testing.T) {
	p := impl.NewPolicySet(policyConfig())
	if _, err := p.Publish(bundleOf(
		allowRule("r-allow", "read", "*", 5),
		allowRule("r-unrelated", "write", "*", 2),
		denyRule("r-deny", "read", "*", 1),
	)); err != nil {
		t.Fatalf("publish: %v", err)
	}
	hits := p.Explain(readReq(nil))
	if len(hits) != 2 {
		t.Fatalf("explain returned %d hits, want 2: %+v", len(hits), hits)
	}
	if hits[0].RuleID != "r-deny" || hits[1].RuleID != "r-allow" {
		t.Fatalf("hit order = %q then %q, want r-deny then r-allow", hits[0].RuleID, hits[1].RuleID)
	}
	if !hits[0].Matched || !hits[1].Matched {
		t.Fatalf("hits = %+v, want both rules marked as matched", hits)
	}
	if hits[0].Effect != impl.EffectDeny || hits[1].Effect != impl.EffectAllow {
		t.Fatalf("hit effects = %q and %q, want deny and allow", hits[0].Effect, hits[1].Effect)
	}
}

func TestShadowReportsDecisionChangeWithoutPublishing(t *testing.T) {
	p := impl.NewPolicySet(policyConfig())
	v1, err := p.Publish(bundleOf(allowRule("r-allow", "read", "*", 1)))
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	diff, err := p.Shadow(bundleOf(denyRule("r-deny", "read", "*", 1)), readReq(nil))
	if err != nil {
		t.Fatalf("shadow: %v", err)
	}
	if diff.Before != impl.DecisionAllow || diff.After != impl.DecisionDeny {
		t.Fatalf("diff = %+v, want before allow and after deny", diff)
	}
	if !diff.Changed {
		t.Fatalf("diff does not report the decision change: %+v", diff)
	}
	if got := p.Current(); got != v1 {
		t.Fatalf("current version after shadow = %d, want %d", got, v1)
	}
	d, err := p.Evaluate(readReq(nil))
	if err != nil {
		t.Fatalf("evaluate after shadow: %v", err)
	}
	if d != impl.DecisionAllow {
		t.Fatalf("live decision after shadow = %q, want allow", d)
	}
}

func TestConcurrentEvaluateAndPublishStaysConsistent(t *testing.T) {
	p := impl.NewPolicySet(policyConfig())
	if _, err := p.Publish(bundleOf(allowRule("r-allow", "*", "*", 1))); err != nil {
		t.Fatalf("publish allow: %v", err)
	}
	const workers = 8
	const loops = 25
	results := make([][]impl.Decision, workers)
	errs := make([][]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			decisions := make([]impl.Decision, loops)
			failures := make([]error, loops)
			for j := 0; j < loops; j++ {
				d, err := p.Evaluate(readReq(nil))
				decisions[j] = d
				failures[j] = err
			}
			results[slot] = decisions
			errs[slot] = failures
		}(i)
	}
	denyVersion, err := p.Publish(bundleOf(denyRule("r-deny", "*", "*", 1)))
	if err != nil {
		t.Fatalf("publish deny while evaluating: %v", err)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		for j := 0; j < loops; j++ {
			if errs[i][j] != nil {
				t.Fatalf("evaluation %d/%d failed: %v", i, j, errs[i][j])
			}
			d := results[i][j]
			if d != impl.DecisionAllow && d != impl.DecisionDeny {
				t.Fatalf("evaluation %d/%d returned %q, want a single version decision", i, j, d)
			}
		}
	}
	if got := p.Current(); got != denyVersion {
		t.Fatalf("current version = %d, want %d", got, denyVersion)
	}
	d, err := p.Evaluate(readReq(nil))
	if err != nil || d != impl.DecisionDeny {
		t.Fatalf("final decision = (%q, %v), want deny", d, err)
	}
}

func TestSnapshotRestoreRoundTripAndRejectsCorrupt(t *testing.T) {
	p := impl.NewPolicySet(policyConfig())
	if _, err := p.Publish(bundleOf(allowRule("r-allow", "read", "*", 1))); err != nil {
		t.Fatalf("publish allow: %v", err)
	}
	v2, err := p.Publish(bundleOf(denyRule("r-deny", "read", "*", 1)))
	if err != nil {
		t.Fatalf("publish deny: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("snapshot returned an empty payload")
	}
	fresh := impl.NewPolicySet(policyConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := fresh.Current(); got != v2 {
		t.Fatalf("restored current version = %d, want %d", got, v2)
	}
	d, err := fresh.Evaluate(readReq(nil))
	if err != nil {
		t.Fatalf("evaluate after restore: %v", err)
	}
	if d != impl.DecisionDeny {
		t.Fatalf("decision after restore = %q, want deny", d)
	}
	bad := append([]byte(nil), data...)
	bad[len(bad)/2] ^= 0xff
	broken := impl.NewPolicySet(policyConfig())
	if err := broken.Restore(bad); !errors.Is(err, impl.ErrSnapshotCorrupt) {
		t.Fatalf("restore of a tampered payload = %v, want ErrSnapshotCorrupt", err)
	}
	if got := broken.Current(); got != 0 {
		t.Fatalf("current version after rejected restore = %d, want 0", got)
	}
}

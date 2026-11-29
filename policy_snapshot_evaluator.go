// Package task publishes versioned attribute policies and evaluates access
// requests against one fixed version: three valued decisions, deny ahead of
// allow, immutable published versions and a snapshot round trip.
package task

import "errors"

// errNotImplemented marks behaviour that still needs to be written.
var errNotImplemented = errors.New("not implemented")

// Errors returned by the policy set.
var (
	ErrInvalidRule       = errors.New("rule is invalid")
	ErrEmptyBundle       = errors.New("bundle carries no rule")
	ErrTooManyRules      = errors.New("bundle exceeds the rule budget")
	ErrNoPolicy          = errors.New("no policy version is active")
	ErrUnknownVersion    = errors.New("version was never published")
	ErrVersionSuperseded = errors.New("version was already superseded")
	ErrLookupBudget      = errors.New("attribute lookup budget exhausted")
	ErrSnapshotCorrupt   = errors.New("snapshot payload is invalid")
	ErrClosed            = errors.New("policy set is closed")
)

// Version is the monotonic number of one published policy set.
type Version int64

// Decision is the three valued result of one evaluation.
type Decision string

// Decisions an evaluation can return.
const (
	DecisionAllow         Decision = "allow"
	DecisionDeny          Decision = "deny"
	DecisionIndeterminate Decision = "indeterminate"
)

// Effect is what a single rule contributes when it matches.
type Effect string

// Effects a rule can carry.
const (
	EffectAllow Effect = "allow"
	EffectDeny  Effect = "deny"
)

// Rule is one attribute policy rule. Action and Resource accept "*" as a
// wildcard; Require lists the attributes that must be present before the rule
// contributes its effect.
type Rule struct {
	ID       string   `json:"id"`
	Effect   Effect   `json:"effect"`
	Action   string   `json:"action"`
	Resource string   `json:"resource"`
	Require  []string `json:"require,omitempty"`
	Priority int      `json:"priority"`
}

// PolicyBundle is one complete set of rules published as a unit.
type PolicyBundle struct {
	Rules []Rule `json:"rules"`
}

// EvalRequest is one access decision request.
type EvalRequest struct {
	Subject  string            `json:"subject"`
	Action   string            `json:"action"`
	Resource string            `json:"resource"`
	Attrs    map[string]string `json:"attrs,omitempty"`
}

// RuleHit explains how one matching rule took part in an evaluation.
type RuleHit struct {
	RuleID  string   `json:"rule_id"`
	Effect  Effect   `json:"effect"`
	Matched bool     `json:"matched"`
	Missing []string `json:"missing,omitempty"`
}

// Diff is the outcome of a shadow evaluation against a candidate bundle.
type Diff struct {
	Before  Decision `json:"before"`
	After   Decision `json:"after"`
	Changed bool     `json:"changed"`
}

// EvalConfig bounds the rule budget, the attribute lookups and the cache.
type EvalConfig struct {
	MaxRulesPerBundle int `json:"max_rules_per_bundle"`
	MaxAttrLookups    int `json:"max_attr_lookups"`
	CacheSize         int `json:"cache_size"`
}

// PolicySet owns the published versions, the active version and the counters.
type PolicySet struct {
	cfg EvalConfig
}

// NewPolicySet builds an empty policy set with the given bounds.
func NewPolicySet(cfg EvalConfig) *PolicySet {
	return &PolicySet{cfg: cfg}
}

// Publish activates a new bundle atomically and returns its version.
func (p *PolicySet) Publish(bundle PolicyBundle) (Version, error) {
	return 0, errNotImplemented
}

// Evaluate decides one request against the version active at call start.
func (p *PolicySet) Evaluate(req EvalRequest) (Decision, error) {
	return "", errNotImplemented
}

// Rollback switches evaluation back to a retained version.
func (p *PolicySet) Rollback(version Version) error {
	return errNotImplemented
}

// Shadow evaluates a sample request against a candidate bundle without
// publishing it.
func (p *PolicySet) Shadow(candidate PolicyBundle, sample EvalRequest) (Diff, error) {
	return Diff{}, errNotImplemented
}

// Explain reports the matching rules of one request in evaluation order.
func (p *PolicySet) Explain(req EvalRequest) []RuleHit {
	return nil
}

// Snapshot serialises the published versions, the active version and the
// publish counter.
func (p *PolicySet) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (p *PolicySet) Restore(data []byte) error {
	return errNotImplemented
}

// Current reports the active version, zero when nothing was published.
func (p *PolicySet) Current() Version {
	return 0
}

// History reports the retained versions in ascending order.
func (p *PolicySet) History() []Version {
	return nil
}

// Hits reports how often a rule took part in an evaluation.
func (p *PolicySet) Hits(ruleID string) int {
	return 0
}

// Close seals the policy set against further writes.
func (p *PolicySet) Close() error {
	return errNotImplemented
}

// Package task publishes versioned attribute policies and evaluates access
// requests against one fixed version: three valued decisions, deny ahead of
// allow, immutable published versions and a snapshot round trip.
package task

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
)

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
	mu sync.RWMutex

	cfg            EvalConfig
	active         *policyVersion
	versions       map[Version]*policyVersion
	publishCounter Version
	hits           map[string]int
	cache          *decisionCache
	closed         bool
}

// policyVersion is immutable once it has been installed in a PolicySet.
type policyVersion struct {
	version    Version
	rules      []Rule
	superseded bool
}

// evalResult is the cacheable part of one successful evaluation.
type evalResult struct {
	decision Decision
	hits     []string
}

// NewPolicySet builds an empty policy set with the given bounds.
func NewPolicySet(cfg EvalConfig) *PolicySet {
	return &PolicySet{
		cfg:      cfg,
		versions: make(map[Version]*policyVersion),
		hits:     make(map[string]int),
		cache:    newDecisionCache(cfg.CacheSize),
	}
}

// Publish activates a new bundle atomically and returns its version.
func (p *PolicySet) Publish(bundle PolicyBundle) (Version, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed {
		return 0, ErrClosed
	}
	rules, err := normalizeBundle(bundle, p.cfg.MaxRulesPerBundle)
	if err != nil {
		return 0, err
	}

	version := p.publishCounter + 1
	state := &policyVersion{version: version, rules: rules}
	p.publishCounter = version
	p.versions[version] = state
	p.active = state
	p.cache.clear()
	return version, nil
}

// Evaluate decides one request against the version active at call start.
func (p *PolicySet) Evaluate(req EvalRequest) (Decision, error) {
	p.mu.RLock()
	active := p.active
	cfg := p.cfg
	cache := p.cache
	p.mu.RUnlock()

	if active == nil {
		return "", ErrNoPolicy
	}

	key := makeCacheKey(active.version, req)
	if result, ok := cache.get(key); ok {
		p.recordHits(result.hits)
		return result.decision, nil
	}

	decision, ruleHits, _, err := evaluateVersion(active.rules, req, cfg.MaxAttrLookups, false)
	if err != nil {
		return "", err
	}
	result := evalResult{decision: decision, hits: ruleHits}
	cache.put(key, result)
	p.recordHits(result.hits)
	return decision, nil
}

// Rollback switches evaluation back to a retained version.
func (p *PolicySet) Rollback(version Version) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed {
		return ErrClosed
	}
	target, ok := p.versions[version]
	if !ok {
		return ErrUnknownVersion
	}
	if target.superseded {
		return ErrVersionSuperseded
	}
	if p.active == target {
		return nil
	}
	for version, state := range p.versions {
		if version > target.version {
			state.superseded = true
		}
	}
	p.active = target
	p.cache.clear()
	return nil
}

// Shadow evaluates a sample request against a candidate bundle without
// publishing it.
func (p *PolicySet) Shadow(candidate PolicyBundle, sample EvalRequest) (Diff, error) {
	p.mu.RLock()
	active := p.active
	cfg := p.cfg
	p.mu.RUnlock()

	rules, err := normalizeBundle(candidate, cfg.MaxRulesPerBundle)
	if err != nil {
		return Diff{}, err
	}

	before := DecisionIndeterminate
	if active != nil {
		decision, _, _, err := evaluateVersion(active.rules, sample, cfg.MaxAttrLookups, false)
		if err != nil {
			return Diff{}, err
		}
		before = decision
	}
	after, _, _, err := evaluateVersion(rules, sample, cfg.MaxAttrLookups, false)
	if err != nil {
		return Diff{}, err
	}
	return Diff{Before: before, After: after, Changed: before != after}, nil
}

// Explain reports the matching rules of one request in evaluation order.
func (p *PolicySet) Explain(req EvalRequest) []RuleHit {
	p.mu.RLock()
	active := p.active
	p.mu.RUnlock()

	if active == nil {
		return []RuleHit{}
	}
	_, _, hits, _ := evaluateVersion(active.rules, req, 0, true)
	return hits
}

// Snapshot serialises the published versions, the active version and the
// publish counter.
func (p *PolicySet) Snapshot() ([]byte, error) {
	p.mu.RLock()
	doc := snapshotDoc{
		Format:         snapshotFormat,
		Active:         activeVersion(p.active),
		PublishCounter: p.publishCounter,
		Config:         p.cfg,
		Versions:       make([]snapshotVersion, 0, len(p.versions)),
		Hits:           make(map[string]int, len(p.hits)),
	}
	for version, state := range p.versions {
		doc.Versions = append(doc.Versions, snapshotVersion{
			Version:    version,
			Superseded: state.superseded,
			Rules:      cloneRules(state.rules),
		})
	}
	for id, count := range p.hits {
		doc.Hits[id] = count
	}
	p.mu.RUnlock()

	sort.Slice(doc.Versions, func(i, j int) bool {
		return doc.Versions[i].Version < doc.Versions[j].Version
	})
	if len(doc.Hits) == 0 {
		doc.Hits = nil
	}

	payload, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	body := make([]byte, 0, len(snapshotMagic)+len(payload)+sha256.Size)
	body = append(body, snapshotMagic...)
	body = append(body, payload...)
	sum := sha256.Sum256(body)
	return append(body, sum[:]...), nil
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (p *PolicySet) Restore(data []byte) error {
	p.mu.RLock()
	closed := p.closed
	p.mu.RUnlock()
	if closed {
		return ErrClosed
	}

	doc, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	versions := make(map[Version]*policyVersion, len(doc.Versions))
	var highest Version
	for _, item := range doc.Versions {
		if item.Version <= 0 {
			return ErrSnapshotCorrupt
		}
		if _, exists := versions[item.Version]; exists {
			return ErrSnapshotCorrupt
		}
		rules, err := normalizeBundle(PolicyBundle{Rules: item.Rules}, doc.Config.MaxRulesPerBundle)
		if err != nil {
			return ErrSnapshotCorrupt
		}
		versions[item.Version] = &policyVersion{
			version:    item.Version,
			rules:      rules,
			superseded: item.Superseded,
		}
		if item.Version > highest {
			highest = item.Version
		}
	}
	if doc.Active != 0 {
		active, ok := versions[doc.Active]
		if !ok || active.superseded {
			return ErrSnapshotCorrupt
		}
	} else if len(versions) != 0 {
		return ErrSnapshotCorrupt
	}
	if doc.PublishCounter < highest {
		return ErrSnapshotCorrupt
	}
	for id, count := range doc.Hits {
		if id == "" || count < 0 {
			return ErrSnapshotCorrupt
		}
	}

	hits := make(map[string]int, len(doc.Hits))
	for id, count := range doc.Hits {
		hits[id] = count
	}
	var active *policyVersion
	if doc.Active != 0 {
		active = versions[doc.Active]
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return ErrClosed
	}
	p.cfg = doc.Config
	p.active = active
	p.versions = versions
	p.publishCounter = doc.PublishCounter
	p.hits = hits
	p.cache = newDecisionCache(doc.Config.CacheSize)
	return nil
}

// Current reports the active version, zero when nothing was published.
func (p *PolicySet) Current() Version {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return activeVersion(p.active)
}

// History reports the retained versions in ascending order.
func (p *PolicySet) History() []Version {
	p.mu.RLock()
	defer p.mu.RUnlock()

	history := make([]Version, 0, len(p.versions))
	for version, state := range p.versions {
		if !state.superseded {
			history = append(history, version)
		}
	}
	sort.Slice(history, func(i, j int) bool {
		return history[i] < history[j]
	})
	return history
}

// Hits reports how often a rule took part in an evaluation.
func (p *PolicySet) Hits(ruleID string) int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.hits[ruleID]
}

// Close seals the policy set against further writes.
func (p *PolicySet) Close() error {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	return nil
}

func (p *PolicySet) recordHits(ids []string) {
	if len(ids) == 0 {
		return
	}
	p.mu.Lock()
	for _, id := range ids {
		p.hits[id]++
	}
	p.mu.Unlock()
}

func activeVersion(state *policyVersion) Version {
	if state == nil {
		return 0
	}
	return state.version
}

// normalizeBundle validates a whole bundle and returns an immutable copy
// sorted in explanation order.
func normalizeBundle(bundle PolicyBundle, maxRules int) ([]Rule, error) {
	if len(bundle.Rules) == 0 {
		return nil, ErrEmptyBundle
	}
	if len(bundle.Rules) > maxRules {
		return nil, ErrTooManyRules
	}

	seen := make(map[string]struct{}, len(bundle.Rules))
	rules := make([]Rule, 0, len(bundle.Rules))
	for _, source := range bundle.Rules {
		id := strings.TrimSpace(source.ID)
		if id == "" {
			return nil, ErrInvalidRule
		}
		if _, exists := seen[id]; exists {
			return nil, ErrInvalidRule
		}
		seen[id] = struct{}{}

		if source.Effect != EffectAllow && source.Effect != EffectDeny {
			return nil, ErrInvalidRule
		}
		action := strings.TrimSpace(source.Action)
		resource := strings.TrimSpace(source.Resource)
		if action == "" || resource == "" {
			return nil, ErrInvalidRule
		}

		require := make([]string, 0, len(source.Require))
		seenAttrs := make(map[string]struct{}, len(source.Require))
		for _, rawAttr := range source.Require {
			attr := strings.TrimSpace(rawAttr)
			if _, exists := seenAttrs[attr]; exists {
				continue
			}
			seenAttrs[attr] = struct{}{}
			require = append(require, attr)
		}

		rules = append(rules, Rule{
			ID:       id,
			Effect:   source.Effect,
			Action:   action,
			Resource: resource,
			Require:  require,
			Priority: source.Priority,
		})
	}

	sort.Slice(rules, func(i, j int) bool {
		if rules[i].Priority != rules[j].Priority {
			return rules[i].Priority < rules[j].Priority
		}
		return rules[i].ID < rules[j].ID
	})
	return rules, nil
}

func cloneRules(rules []Rule) []Rule {
	cloned := make([]Rule, len(rules))
	for i, rule := range rules {
		cloned[i] = rule
		if rule.Require != nil {
			cloned[i].Require = append([]string(nil), rule.Require...)
		}
	}
	return cloned
}

// evaluateVersion evaluates one immutable rule set. explain mode collects all
// matching rules and ignores the lookup budget because Explain cannot report
// an error.
func evaluateVersion(rules []Rule, req EvalRequest, maxLookups int, explain bool) (Decision, []string, []RuleHit, error) {
	hasAllow := false
	hasDeny := false
	hasIndeterminate := false
	matchedRules := make([]string, 0)
	explained := make([]RuleHit, 0)
	lookups := 0

	for _, rule := range rules {
		if !wildcardMatch(rule.Action, req.Action) || !wildcardMatch(rule.Resource, req.Resource) {
			continue
		}

		complete := true
		var missing []string
		for _, attr := range rule.Require {
			if !explain {
				if lookups >= maxLookups {
					return "", nil, nil, ErrLookupBudget
				}
				lookups++
			}
			value, ok := req.Attrs[attr]
			if !ok || strings.TrimSpace(value) == "" {
				complete = false
				missing = append(missing, attr)
			}
		}

		if complete {
			matchedRules = append(matchedRules, rule.ID)
			if rule.Effect == EffectDeny {
				hasDeny = true
			} else {
				hasAllow = true
			}
		} else {
			hasIndeterminate = true
		}

		if explain {
			explained = append(explained, RuleHit{
				RuleID:  rule.ID,
				Effect:  rule.Effect,
				Matched: complete,
				Missing: missing,
			})
		}
	}

	decision := DecisionIndeterminate
	switch {
	case hasDeny:
		decision = DecisionDeny
	case hasIndeterminate:
		decision = DecisionIndeterminate
	case hasAllow:
		decision = DecisionAllow
	}
	return decision, matchedRules, explained, nil
}

// wildcardMatch matches a field pattern where '*' stands for any sequence
// (including the empty sequence). All other bytes are literal.
func wildcardMatch(pattern, value string) bool {
	if pattern == "*" {
		return true
	}
	if !strings.Contains(pattern, "*") {
		return pattern == value
	}

	patternIndex, valueIndex := 0, 0
	starIndex, starValueIndex := -1, 0
	for valueIndex < len(value) {
		switch {
		case patternIndex < len(pattern) && pattern[patternIndex] == value[valueIndex]:
			patternIndex++
			valueIndex++
		case patternIndex < len(pattern) && pattern[patternIndex] == '*':
			starIndex = patternIndex
			starValueIndex = valueIndex
			patternIndex++
		case starIndex >= 0:
			patternIndex = starIndex + 1
			starValueIndex++
			valueIndex = starValueIndex
		default:
			return false
		}
	}
	for patternIndex < len(pattern) && pattern[patternIndex] == '*' {
		patternIndex++
	}
	return patternIndex == len(pattern)
}

func makeCacheKey(version Version, req EvalRequest) string {
	payload, _ := json.Marshal(struct {
		Version  Version           `json:"version"`
		Subject  string            `json:"subject"`
		Action   string            `json:"action"`
		Resource string            `json:"resource"`
		Attrs    map[string]string `json:"attrs,omitempty"`
	}{
		Version:  version,
		Subject:  req.Subject,
		Action:   req.Action,
		Resource: req.Resource,
		Attrs:    req.Attrs,
	})
	return strconv.FormatInt(int64(version), 10) + ":" + string(payload)
}

type cacheEntry struct {
	key    string
	result evalResult
}

// decisionCache is a bounded LRU cache. It stores successful decisions only,
// so it can change timing but never the evaluated result.
type decisionCache struct {
	mu       sync.Mutex
	capacity int
	order    *list.List
	items    map[string]*list.Element
}

func newDecisionCache(capacity int) *decisionCache {
	if capacity < 0 {
		capacity = 0
	}
	return &decisionCache{
		capacity: capacity,
		order:    list.New(),
		items:    make(map[string]*list.Element),
	}
}

func (c *decisionCache) get(key string) (evalResult, bool) {
	if c == nil || c.capacity <= 0 {
		return evalResult{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	element, ok := c.items[key]
	if !ok {
		return evalResult{}, false
	}
	c.order.MoveToFront(element)
	return element.Value.(*cacheEntry).result, true
}

func (c *decisionCache) put(key string, result evalResult) {
	if c == nil || c.capacity <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if element, ok := c.items[key]; ok {
		element.Value.(*cacheEntry).result = result
		c.order.MoveToFront(element)
		return
	}
	for c.order.Len() >= c.capacity {
		back := c.order.Back()
		if back == nil {
			break
		}
		entry := back.Value.(*cacheEntry)
		delete(c.items, entry.key)
		c.order.Remove(back)
	}
	entry := &cacheEntry{key: key, result: result}
	c.items[key] = c.order.PushFront(entry)
}

func (c *decisionCache) clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.order.Init()
	c.items = make(map[string]*list.Element)
	c.mu.Unlock()
}

const snapshotFormat = 1

var snapshotMagic = []byte("PSE1")

type snapshotDoc struct {
	Format         int               `json:"format"`
	Active         Version           `json:"active"`
	PublishCounter Version           `json:"publish_counter"`
	Config         EvalConfig        `json:"config"`
	Versions       []snapshotVersion `json:"versions"`
	Hits           map[string]int    `json:"hits,omitempty"`
}

type snapshotVersion struct {
	Version    Version `json:"version"`
	Superseded bool    `json:"superseded,omitempty"`
	Rules      []Rule  `json:"rules"`
}

func decodeSnapshot(data []byte) (snapshotDoc, error) {
	var doc snapshotDoc
	minimum := len(snapshotMagic) + sha256.Size
	if len(data) < minimum {
		return doc, ErrSnapshotCorrupt
	}
	if !bytes.HasPrefix(data, snapshotMagic) {
		return doc, ErrSnapshotCorrupt
	}

	body := data[:len(data)-sha256.Size]
	checksum := data[len(data)-sha256.Size:]
	actual := sha256.Sum256(body)
	if !bytes.Equal(actual[:], checksum) {
		return doc, ErrSnapshotCorrupt
	}

	payload := body[len(snapshotMagic):]
	if len(payload) == 0 {
		return doc, ErrSnapshotCorrupt
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&doc); err != nil {
		return doc, ErrSnapshotCorrupt
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return doc, ErrSnapshotCorrupt
	}
	if doc.Format != snapshotFormat {
		return doc, ErrSnapshotCorrupt
	}
	return doc, nil
}

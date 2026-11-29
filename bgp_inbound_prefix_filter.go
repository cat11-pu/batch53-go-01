// Package task screens inbound BGP announcements against per-peer policy rules
// and enforces the max-prefix ceiling of every neighbour session.
package task

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Actions a prefix rule can carry.
const (
	ActionPermit = "permit"
	ActionDeny   = "deny"
)

// Errors reported by PrefixPolicy.
var (
	ErrBadPeer       = errors.New("peer id is empty")
	ErrUnknownPeer   = errors.New("peer is not configured")
	ErrBadPrefix     = errors.New("prefix is invalid")
	ErrBadRule       = errors.New("prefix rule is invalid")
	ErrRuleLimit     = errors.New("peer rule limit reached")
	ErrPeerOverLimit = errors.New("peer exceeded the max-prefix limit")
	ErrBadLimit      = errors.New("max-prefix limit is not positive")
	ErrBadSnapshot   = errors.New("peer state snapshot is invalid")
)

// PeerID identifies one BGP neighbour session.
type PeerID string

// Prefix is an IPv4 prefix written as a dotted quad plus its length.
type Prefix struct {
	Addr   string `json:"addr"`
	Length int    `json:"length"`
}

// Attrs carries the attributes of one announced prefix.
type Attrs struct {
	Origin      uint32   `json:"origin"`
	ASPath      []uint32 `json:"as_path"`
	Communities []string `json:"communities"`
}

// PrefixRule is one ordered inbound policy entry of a peer.
type PrefixRule struct {
	Prefix             Prefix   `json:"prefix"`
	MinLen             int      `json:"min_len"`
	MaxLen             int      `json:"max_len"`
	AllowOrigin        []uint32 `json:"allow_origin"`
	RequireCommunities []string `json:"require_communities"`
	Action             string   `json:"action"`
}

// FilterLimits configures one policy instance.
type FilterLimits struct {
	MaxPrefixes   int    `json:"max_prefixes"`
	MaxRules      int    `json:"max_rules"`
	DefaultAction string `json:"default_action"`
}

// Decision is the outcome of one Admit call.
type Decision struct {
	Admitted bool   `json:"admitted"`
	Reason   string `json:"reason"`
	Rule     int    `json:"rule"`
	Count    int    `json:"count"`
}

// PeerState is the restorable state of one peer.
type PeerState struct {
	Peer        PeerID       `json:"peer"`
	Accepted    []Prefix     `json:"accepted"`
	Rules       []PrefixRule `json:"rules"`
	Count       int          `json:"count"`
	OverLimit   bool         `json:"over_limit"`
	MaxPrefixes int          `json:"max_prefixes"`
	Revision    int          `json:"revision"`
}

// PrefixPolicy holds the inbound rules and accepted prefixes of every peer.
type PrefixPolicy struct {
	mu    sync.RWMutex
	cfg   FilterLimits
	peers map[PeerID]*peerState
}

// Filter is the exported name PrefixPolicy is published under.
type Filter = PrefixPolicy

type prefixKey struct {
	addr   uint32
	length int
}

type peerState struct {
	rules       []PrefixRule
	accepted    map[prefixKey]struct{}
	pending     int
	overLimit   bool
	maxPrefixes int
	revision    int
}

// NewFilter builds a policy instance with the given limits.
func NewFilter(cfg FilterLimits) *Filter {
	return &PrefixPolicy{
		cfg:   cfg,
		peers: make(map[PeerID]*peerState),
	}
}

// AddRule appends one inbound rule for a peer.
func (p *PrefixPolicy) AddRule(peer PeerID, rule PrefixRule) error {
	if peer == "" {
		return ErrBadPeer
	}
	if !validRule(rule) {
		return ErrBadRule
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.peers == nil {
		p.peers = make(map[PeerID]*peerState)
	}
	st := p.peers[peer]
	ruleCount := 0
	if st != nil {
		ruleCount = len(st.rules)
	}
	if ruleCount >= p.cfg.MaxRules {
		return ErrRuleLimit
	}
	if st == nil {
		st = newPeerState(p.cfg.MaxPrefixes)
		p.peers[peer] = st
	}

	st.rules = append(st.rules, cloneRule(rule))
	st.revision++
	return nil
}

// ReplaceRules swaps the whole rule list of a peer.
func (p *PrefixPolicy) ReplaceRules(peer PeerID, rules []PrefixRule) error {
	if peer == "" {
		return ErrBadPeer
	}
	for _, rule := range rules {
		if !validRule(rule) {
			return ErrBadRule
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if len(rules) > p.cfg.MaxRules {
		return ErrRuleLimit
	}
	if p.peers == nil {
		p.peers = make(map[PeerID]*peerState)
	}
	st := p.peers[peer]
	if st == nil {
		st = newPeerState(p.cfg.MaxPrefixes)
		p.peers[peer] = st
	}

	st.rules = cloneRules(rules)
	st.revision++
	return nil
}

// RuleCount reports how many rules a peer currently has.
func (p *PrefixPolicy) RuleCount(peer PeerID) int {
	p.mu.RLock()
	defer p.mu.RUnlock()

	st := p.peers[peer]
	if st == nil {
		return 0
	}
	return len(st.rules)
}

// RuleRevision reports the revision counter of a peer rule set.
func (p *PrefixPolicy) RuleRevision(peer PeerID) int {
	p.mu.RLock()
	defer p.mu.RUnlock()

	st := p.peers[peer]
	if st == nil {
		return 0
	}
	return st.revision
}

// Admit judges one announcement of a peer.
func (p *PrefixPolicy) Admit(peer PeerID, pfx Prefix, attrs Attrs) (Decision, error) {
	if peer == "" {
		return Decision{}, ErrBadPeer
	}
	key, ok := parsePrefix(pfx)
	if !ok {
		return Decision{}, ErrBadPrefix
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	st := p.peers[peer]
	if st == nil {
		return Decision{}, ErrUnknownPeer
	}

	_, alreadyAccepted := st.accepted[key]
	count := len(st.accepted)
	if st.overLimit && !alreadyAccepted {
		return Decision{Reason: "over_limit", Rule: -1, Count: count}, ErrPeerOverLimit
	}

	ruleIndex := -1
	action := p.cfg.DefaultAction
	for i := range st.rules {
		if ruleMatches(st.rules[i], key, attrs) {
			ruleIndex = i
			action = st.rules[i].Action
			break
		}
	}

	switch action {
	case ActionDeny:
		reason := "no_match"
		if ruleIndex >= 0 {
			reason = "denied"
		}
		return Decision{Reason: reason, Rule: ruleIndex, Count: count}, nil
	case ActionPermit:
		if alreadyAccepted {
			return Decision{Admitted: true, Reason: "admitted", Rule: ruleIndex, Count: count}, nil
		}
		if st.overLimit || (st.maxPrefixes > 0 && count >= st.maxPrefixes) {
			st.overLimit = true
			return Decision{Reason: "over_limit", Rule: ruleIndex, Count: count}, ErrPeerOverLimit
		}

		st.accepted[key] = struct{}{}
		st.pending++
		count++
		if st.maxPrefixes > 0 && count >= st.maxPrefixes {
			st.overLimit = true
		}
		return Decision{Admitted: true, Reason: "admitted", Rule: ruleIndex, Count: count}, nil
	default:
		return Decision{Reason: "no_match", Rule: ruleIndex, Count: count}, nil
	}
}

// Commit reports and clears the newly accepted prefix count of a peer.
func (p *PrefixPolicy) Commit(peer PeerID) (int, error) {
	if peer == "" {
		return 0, ErrBadPeer
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	st := p.peers[peer]
	if st == nil {
		return 0, ErrUnknownPeer
	}
	delta := st.pending
	st.pending = 0
	return delta, nil
}

// Withdraw removes one accepted prefix and returns the remaining count.
func (p *PrefixPolicy) Withdraw(peer PeerID, pfx Prefix) int {
	p.mu.Lock()
	defer p.mu.Unlock()

	st := p.peers[peer]
	if st == nil {
		return 0
	}
	key, ok := parsePrefix(pfx)
	if !ok {
		return len(st.accepted)
	}
	delete(st.accepted, key)
	return len(st.accepted)
}

// Reset clears the accepted prefixes and the over-limit flag of a peer.
func (p *PrefixPolicy) Reset(peer PeerID) error {
	if peer == "" {
		return ErrBadPeer
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	st := p.peers[peer]
	if st == nil {
		return ErrUnknownPeer
	}
	st.accepted = make(map[prefixKey]struct{})
	st.pending = 0
	st.overLimit = false
	return nil
}

// Stats reads a copy of one peer state.
func (p *PrefixPolicy) Stats(peer PeerID) (PeerState, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	st := p.peers[peer]
	if st == nil {
		return PeerState{}, false
	}
	return p.peerStateLocked(peer, st), true
}

// Peers lists the configured peer ids.
func (p *PrefixPolicy) Peers() []PeerID {
	p.mu.RLock()
	defer p.mu.RUnlock()

	peers := make([]PeerID, 0, len(p.peers))
	for peer := range p.peers {
		peers = append(peers, peer)
	}
	sort.Slice(peers, func(i, j int) bool {
		return peers[i] < peers[j]
	})
	return peers
}

// SetMaxPrefixes changes the max-prefix limit of one peer.
func (p *PrefixPolicy) SetMaxPrefixes(peer PeerID, n int) error {
	if peer == "" {
		return ErrBadPeer
	}
	if n <= 0 {
		return ErrBadLimit
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	st := p.peers[peer]
	if st == nil {
		return ErrUnknownPeer
	}
	st.maxPrefixes = n
	if len(st.accepted) >= n {
		st.overLimit = true
	}
	return nil
}

// Limits returns the limits this policy was built with.
func (p *PrefixPolicy) Limits() FilterLimits {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cfg
}

// Snapshot copies the state of every peer.
func (p *PrefixPolicy) Snapshot() ([]PeerState, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	peers := make([]PeerID, 0, len(p.peers))
	for peer := range p.peers {
		peers = append(peers, peer)
	}
	sort.Slice(peers, func(i, j int) bool {
		return peers[i] < peers[j]
	})

	states := make([]PeerState, 0, len(peers))
	for _, peer := range peers {
		states = append(states, p.peerStateLocked(peer, p.peers[peer]))
	}
	return states, nil
}

// Restore replaces the whole policy state with a snapshot, all or nothing.
func (p *PrefixPolicy) Restore(states []PeerState) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	restored := make(map[PeerID]*peerState, len(states))
	for _, state := range states {
		if state.Peer == "" || state.Count != len(state.Accepted) {
			return ErrBadSnapshot
		}
		if _, exists := restored[state.Peer]; exists {
			return ErrBadSnapshot
		}
		for _, rule := range state.Rules {
			if !validRule(rule) {
				return ErrBadSnapshot
			}
		}

		accepted := make(map[prefixKey]struct{}, len(state.Accepted))
		for _, pfx := range state.Accepted {
			key, ok := parsePrefix(pfx)
			if !ok {
				return ErrBadSnapshot
			}
			if _, exists := accepted[key]; exists {
				return ErrBadSnapshot
			}
			accepted[key] = struct{}{}
		}
		if len(accepted) != state.Count {
			return ErrBadSnapshot
		}

		restored[state.Peer] = &peerState{
			rules:       cloneRules(state.Rules),
			accepted:    accepted,
			overLimit:   state.OverLimit,
			maxPrefixes: state.MaxPrefixes,
			revision:    state.Revision,
		}
	}

	p.peers = restored
	return nil
}

func newPeerState(maxPrefixes int) *peerState {
	return &peerState{
		accepted:    make(map[prefixKey]struct{}),
		maxPrefixes: maxPrefixes,
	}
}

func validRule(rule PrefixRule) bool {
	if rule.Action != ActionPermit && rule.Action != ActionDeny {
		return false
	}
	if rule.MinLen < 0 || rule.MaxLen > 32 || rule.MinLen > rule.MaxLen {
		return false
	}
	_, ok := parsePrefix(rule.Prefix)
	return ok
}

func parsePrefix(pfx Prefix) (prefixKey, bool) {
	if pfx.Length < 0 || pfx.Length > 32 {
		return prefixKey{}, false
	}
	parts := strings.Split(pfx.Addr, ".")
	if len(parts) != 4 {
		return prefixKey{}, false
	}

	var addr uint32
	for _, part := range parts {
		if part == "" {
			return prefixKey{}, false
		}
		for i := 0; i < len(part); i++ {
			if part[i] < '0' || part[i] > '9' {
				return prefixKey{}, false
			}
		}
		octet, err := strconv.ParseUint(part, 10, 8)
		if err != nil || octet > 255 {
			return prefixKey{}, false
		}
		addr = addr<<8 | uint32(octet)
	}
	return prefixKey{addr: addr, length: pfx.Length}, true
}

func ruleMatches(rule PrefixRule, pfx prefixKey, attrs Attrs) bool {
	if pfx.length < rule.Prefix.Length {
		return false
	}
	if pfx.length < rule.MinLen || pfx.length > rule.MaxLen {
		return false
	}

	rulePrefix, ok := parsePrefix(rule.Prefix)
	if !ok || !hasPrefix(pfx.addr, rulePrefix.addr, rule.Prefix.Length) {
		return false
	}
	if !originAllowed(rule.AllowOrigin, attrs) {
		return false
	}
	return communitiesPresent(rule.RequireCommunities, attrs.Communities)
}

func hasPrefix(addr, ruleAddr uint32, bits int) bool {
	if bits == 0 {
		return true
	}
	mask := ^uint32(0) << (32 - bits)
	return addr&mask == ruleAddr&mask
}

func originAllowed(allowed []uint32, attrs Attrs) bool {
	if len(allowed) == 0 {
		return true
	}
	origin := attrs.Origin
	if len(attrs.ASPath) > 0 {
		origin = attrs.ASPath[len(attrs.ASPath)-1]
	}
	for _, candidate := range allowed {
		if candidate == origin {
			return true
		}
	}
	return false
}

func communitiesPresent(required, present []string) bool {
	if len(required) == 0 {
		return true
	}
	have := make(map[string]struct{}, len(present))
	for _, community := range present {
		have[community] = struct{}{}
	}
	for _, community := range required {
		if _, ok := have[community]; !ok {
			return false
		}
	}
	return true
}

func cloneRule(rule PrefixRule) PrefixRule {
	rule.AllowOrigin = append([]uint32(nil), rule.AllowOrigin...)
	rule.RequireCommunities = append([]string(nil), rule.RequireCommunities...)
	return rule
}

func cloneRules(rules []PrefixRule) []PrefixRule {
	if rules == nil {
		return nil
	}
	cloned := make([]PrefixRule, len(rules))
	for i, rule := range rules {
		cloned[i] = cloneRule(rule)
	}
	return cloned
}

func (p *PrefixPolicy) peerStateLocked(peer PeerID, st *peerState) PeerState {
	keys := make([]prefixKey, 0, len(st.accepted))
	for key := range st.accepted {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].addr != keys[j].addr {
			return keys[i].addr < keys[j].addr
		}
		return keys[i].length < keys[j].length
	})

	accepted := make([]Prefix, len(keys))
	for i, key := range keys {
		accepted[i] = key.prefix()
	}
	return PeerState{
		Peer:        peer,
		Accepted:    accepted,
		Rules:       cloneRules(st.rules),
		Count:       len(st.accepted),
		OverLimit:   st.overLimit,
		MaxPrefixes: st.maxPrefixes,
		Revision:    st.revision,
	}
}

func (key prefixKey) prefix() Prefix {
	return Prefix{
		Addr: fmt.Sprintf(
			"%d.%d.%d.%d",
			byte(key.addr>>24),
			byte(key.addr>>16),
			byte(key.addr>>8),
			byte(key.addr),
		),
		Length: key.length,
	}
}

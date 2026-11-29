// Package task screens inbound BGP announcements against per-peer policy rules
// and enforces the max-prefix ceiling of every neighbour session.
package task

import "errors"

// errNotImplemented marks behaviour that is still missing.
var errNotImplemented = errors.New("not implemented")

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
	cfg FilterLimits
}

// Filter is the exported name PrefixPolicy is published under.
type Filter = PrefixPolicy

// NewFilter builds a policy instance with the given limits.
func NewFilter(cfg FilterLimits) *Filter {
	return &PrefixPolicy{cfg: cfg}
}

// AddRule appends one inbound rule for a peer.
func (p *PrefixPolicy) AddRule(peer PeerID, rule PrefixRule) error {
	return errNotImplemented
}

// ReplaceRules swaps the whole rule list of a peer.
func (p *PrefixPolicy) ReplaceRules(peer PeerID, rules []PrefixRule) error {
	return errNotImplemented
}

// RuleCount reports how many rules a peer currently has.
func (p *PrefixPolicy) RuleCount(peer PeerID) int {
	return 0
}

// RuleRevision reports the revision counter of a peer rule set.
func (p *PrefixPolicy) RuleRevision(peer PeerID) int {
	return 0
}

// Admit judges one announcement of a peer.
func (p *PrefixPolicy) Admit(peer PeerID, pfx Prefix, attrs Attrs) (Decision, error) {
	return Decision{}, errNotImplemented
}

// Commit reports and clears the newly accepted prefix count of a peer.
func (p *PrefixPolicy) Commit(peer PeerID) (int, error) {
	return 0, errNotImplemented
}

// Withdraw removes one accepted prefix and returns the remaining count.
func (p *PrefixPolicy) Withdraw(peer PeerID, pfx Prefix) int {
	return 0
}

// Reset clears the accepted prefixes and the over-limit flag of a peer.
func (p *PrefixPolicy) Reset(peer PeerID) error {
	return errNotImplemented
}

// Stats reads a copy of one peer state.
func (p *PrefixPolicy) Stats(peer PeerID) (PeerState, bool) {
	return PeerState{}, false
}

// Peers lists the configured peer ids.
func (p *PrefixPolicy) Peers() []PeerID {
	return nil
}

// SetMaxPrefixes changes the max-prefix limit of one peer.
func (p *PrefixPolicy) SetMaxPrefixes(peer PeerID, n int) error {
	return errNotImplemented
}

// Limits returns the limits this policy was built with.
func (p *PrefixPolicy) Limits() FilterLimits {
	return FilterLimits{}
}

// Snapshot copies the state of every peer.
func (p *PrefixPolicy) Snapshot() ([]PeerState, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole policy state with a snapshot, all or nothing.
func (p *PrefixPolicy) Restore(states []PeerState) error {
	return errNotImplemented
}

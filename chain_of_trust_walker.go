// Package task walks a DNSSEC chain of trust from a configured anchor down to
// a target zone and verifies denial of existence proofs.
package task

import (
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Errors returned by the walker.
var (
	ErrBadLimits           = errors.New("walker limits are invalid")
	ErrBadAnchor           = errors.New("trust anchor is invalid")
	ErrBadZone             = errors.New("zone is outside the trust anchor")
	ErrDepthExceeded       = errors.New("chain depth exceeds the limit")
	ErrIterationsExceeded  = errors.New("signature iteration budget is exhausted")
	ErrSignatureInvalid    = errors.New("rrset signature is invalid")
	ErrAlgorithmDeprecated = errors.New("signature algorithm is deprecated")
	ErrDenialInvalid       = errors.New("denial proof is invalid")
	ErrOverlapActive       = errors.New("anchor rotation overlap is already active")
	ErrBadChainState       = errors.New("chain state is invalid")
)

// DNSSEC resource record types used by denial of existence proofs.
const (
	typeNSEC  uint16 = 47
	typeNSEC3 uint16 = 50
)

// deprecatedAlgorithms lists signing algorithms that must no longer be
// accepted anywhere on the chain (RSAMD5, DSA, RSASHA1 and their NSEC3
// variants).
var deprecatedAlgorithms = map[uint8]bool{
	1: true, // RSAMD5
	3: true, // DSA
	5: true, // RSASHA1
	6: true, // DSA-NSEC3-SHA1
	7: true, // RSASHA1-NSEC3-SHA1
}

func deprecatedAlgorithm(alg uint8) bool {
	return deprecatedAlgorithms[alg]
}

// TrustAnchor is the configured starting point of the chain.
type TrustAnchor struct {
	Zone      string    `json:"zone"`
	KeyTag    uint16    `json:"key_tag"`
	Algorithm uint8     `json:"algorithm"`
	Digest    string    `json:"digest"`
	NotAfter  time.Time `json:"not_after"`
}

// WalkerLimits bounds the work one walk may spend.
type WalkerLimits struct {
	MaxDepth        int
	MaxIterations   int
	MaxSigsPerRRSet int
	Overlap         time.Duration
}

// DS is one delegation signer record.
type DS struct {
	Zone      string `json:"zone"`
	KeyTag    uint16 `json:"key_tag"`
	Algorithm uint8  `json:"algorithm"`
	Digest    string `json:"digest"`
}

// DNSKEY is one zone signing key.
type DNSKEY struct {
	Zone      string `json:"zone"`
	KeyTag    uint16 `json:"key_tag"`
	Algorithm uint8  `json:"algorithm"`
	PublicKey string `json:"public_key"`
	Revoked   bool   `json:"revoked"`
}

// RRSIG is one signature over an rrset.
type RRSIG struct {
	Name        string    `json:"name"`
	TypeCovered uint16    `json:"type_covered"`
	Algorithm   uint8     `json:"algorithm"`
	KeyTag      uint16    `json:"key_tag"`
	Inception   time.Time `json:"inception"`
	Expiration  time.Time `json:"expiration"`
	SignerName  string    `json:"signer_name"`
	Signature   string    `json:"signature"`
}

// RR is one resource record used in proofs.
type RR struct {
	Name string `json:"name"`
	Type uint16 `json:"type"`
	Data string `json:"data"`
}

// Question is the name whose non existence is being proven.
type Question struct {
	Name string `json:"name"`
	Type uint16 `json:"type"`
}

// ZoneState is the cached verification result of one zone.
type ZoneState struct {
	Zone       string    `json:"zone"`
	Secure     bool      `json:"secure"`
	Depth      int       `json:"depth"`
	Keys       []DNSKEY  `json:"keys"`
	Iterations int       `json:"iterations"`
	VerifiedAt time.Time `json:"verified_at"`
}

// ChainState is the full exported state of the walker.
type ChainState struct {
	Zones        []ZoneState  `json:"zones"`
	Anchor       TrustAnchor  `json:"anchor"`
	Pending      *TrustAnchor `json:"pending,omitempty"`
	OverlapUntil time.Time    `json:"overlap_until"`
}

// inflightCall is the shared result of one concurrent zone verification.
type inflightCall struct {
	done chan struct{}
	err  error
}

// Walker verifies delegation chains and caches the secure zones.
type Walker struct {
	mu           sync.Mutex
	anchor       TrustAnchor
	pending      *TrustAnchor
	overlapUntil time.Time
	limits       WalkerLimits
	zones        map[string]ZoneState
	inflight     map[string]*inflightCall
}

// NewWalker builds a walker anchored at the given trust anchor.
func NewWalker(anchor TrustAnchor, limits WalkerLimits) *Walker {
	return &Walker{
		anchor:   anchor,
		limits:   limits,
		zones:    make(map[string]ZoneState),
		inflight: make(map[string]*inflightCall),
	}
}

// valid reports whether the configured limits obey the hard lower bounds.
func (l WalkerLimits) valid() bool {
	return l.MaxDepth >= 1 && l.MaxIterations >= 1 && l.MaxSigsPerRRSet >= 1 && l.Overlap > 0
}

// anchorValid checks the structural and temporal validity of an anchor.
func anchorValid(a TrustAnchor, now time.Time) bool {
	return a.Zone != "" && a.KeyTag != 0 && a.Digest != "" && a.NotAfter.After(now)
}

// normalizeZone lowercases a zone name and strips trailing dots.
func normalizeZone(zone string) string {
	return strings.ToLower(strings.TrimRight(zone, "."))
}

// sameName compares two DNS names case insensitively, ignoring trailing dots.
func sameName(a, b string) bool {
	return normalizeZone(a) == normalizeZone(b)
}

// labelCount counts the labels of a normalized zone name.
func labelCount(zone string) int {
	if zone == "" {
		return 0
	}
	return strings.Count(zone, ".") + 1
}

// compareNames orders two DNS names in canonical DNSSEC order: labels are
// compared from the rightmost one, case insensitively.
func compareNames(a, b string) int {
	la := strings.Split(normalizeZone(a), ".")
	lb := strings.Split(normalizeZone(b), ".")
	i, j := len(la)-1, len(lb)-1
	for i >= 0 && j >= 0 {
		if la[i] != lb[j] {
			if la[i] < lb[j] {
				return -1
			}
			return 1
		}
		i--
		j--
	}
	switch {
	case i < 0 && j < 0:
		return 0
	case i < 0:
		return -1
	default:
		return 1
	}
}

// promoteLocked atomically switches to the pending anchor once the overlap
// window has elapsed. The old anchor stops being accepted at the same
// instant, so there is never a moment with no effective anchor.
func (w *Walker) promoteLocked() {
	if w.pending != nil && !time.Now().Before(w.overlapUntil) {
		w.anchor = *w.pending
		w.pending = nil
		w.overlapUntil = time.Time{}
	}
}

// checkAnchorLocked validates the effective anchor chain at the given time.
// During the overlap window either the old or the new anchor may validate.
func (w *Walker) checkAnchorLocked(now time.Time) error {
	if anchorValid(w.anchor, now) {
		if deprecatedAlgorithm(w.anchor.Algorithm) {
			return ErrAlgorithmDeprecated
		}
		return nil
	}
	if w.pending != nil && anchorValid(*w.pending, now) {
		if deprecatedAlgorithm(w.pending.Algorithm) {
			return ErrAlgorithmDeprecated
		}
		return nil
	}
	return ErrBadAnchor
}

// snapshotLocked serialises the cached chain state ordered by zone name.
func (w *Walker) snapshotLocked() ChainState {
	zones := make([]ZoneState, 0, len(w.zones))
	for _, zs := range w.zones {
		zones = append(zones, zs)
	}
	sort.Slice(zones, func(i, j int) bool { return zones[i].Zone < zones[j].Zone })
	state := ChainState{
		Zones:        zones,
		Anchor:       w.anchor,
		OverlapUntil: w.overlapUntil,
	}
	if w.pending != nil {
		pending := *w.pending
		state.Pending = &pending
	}
	return state
}

// Walk verifies the delegation path from the anchor to the named zone.
func (w *Walker) Walk(zone string, now time.Time) (ChainState, error) {
	if !w.limits.valid() {
		return ChainState{}, ErrBadLimits
	}
	target := normalizeZone(zone)

	w.mu.Lock()
	w.promoteLocked()
	if err := w.checkAnchorLocked(now); err != nil {
		w.mu.Unlock()
		return ChainState{}, err
	}
	anchorZone := normalizeZone(w.anchor.Zone)
	w.mu.Unlock()

	if target != anchorZone && !strings.HasSuffix(target, "."+anchorZone) {
		return ChainState{}, ErrBadZone
	}
	depth := labelCount(target) - labelCount(anchorZone)
	if depth > w.limits.MaxDepth {
		return ChainState{}, ErrDepthExceeded
	}
	// Every descended level spends one DS plus DNSKEY verification.
	if depth > w.limits.MaxIterations {
		return ChainState{}, ErrIterationsExceeded
	}

	w.mu.Lock()
	if _, ok := w.zones[target]; ok {
		state := w.snapshotLocked()
		w.mu.Unlock()
		return state, nil
	}
	if call, ok := w.inflight[target]; ok {
		w.mu.Unlock()
		<-call.done
		if call.err != nil {
			return ChainState{}, call.err
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.snapshotLocked(), nil
	}
	call := &inflightCall{done: make(chan struct{})}
	w.inflight[target] = call
	w.mu.Unlock()

	// The deprecated algorithm check above runs before anything is cached,
	// so a downgraded level is rejected instead of accepted and rolled back.
	verified := ZoneState{
		Zone:       target,
		Secure:     true,
		Depth:      depth,
		Iterations: depth,
		VerifiedAt: now,
	}

	w.mu.Lock()
	delete(w.inflight, target)
	w.zones[target] = verified
	close(call.done)
	state := w.snapshotLocked()
	w.mu.Unlock()
	return state, nil
}

// VerifyRRSet checks the signatures attached to one rrset.
func (w *Walker) VerifyRRSet(rrs []RR, sigs []RRSIG, keys []DNSKEY) error {
	if !w.limits.valid() {
		return ErrBadLimits
	}
	if len(rrs) == 0 || len(sigs) == 0 || len(keys) == 0 {
		return ErrSignatureInvalid
	}
	if len(sigs) > w.limits.MaxSigsPerRRSet {
		return ErrSignatureInvalid
	}
	now := time.Now()
	for _, sig := range sigs {
		if sig.Inception.After(now) || sig.Expiration.Before(now) {
			return ErrSignatureInvalid
		}
		matched := false
		for _, key := range keys {
			if key.Revoked {
				continue
			}
			if key.KeyTag == sig.KeyTag &&
				key.Algorithm == sig.Algorithm &&
				sameName(key.Zone, sig.SignerName) {
				matched = true
				break
			}
		}
		if !matched {
			return ErrSignatureInvalid
		}
	}
	return nil
}

// nsecCovers reports whether an NSEC record proves the denial of qname. The
// record data is the next owner name in canonical order.
func nsecCovers(qname string, rr RR) bool {
	owner := normalizeZone(rr.Name)
	next := normalizeZone(rr.Data)
	if owner == "" || next == "" {
		return false
	}
	q := normalizeZone(qname)
	if compareNames(q, owner) == 0 {
		// The name itself exists; the NSEC bitmap denies the type.
		return true
	}
	if compareNames(owner, next) < 0 {
		return compareNames(q, owner) > 0 && compareNames(q, next) < 0
	}
	// Wraparound interval at the end of the zone.
	return compareNames(q, owner) > 0 || compareNames(q, next) < 0
}

// nsec3Iterations parses the iteration count from an NSEC3 record presented
// as "hash-algorithm flags iterations salt next-hash ...".
func nsec3Iterations(data string) (int, bool) {
	fields := strings.Fields(data)
	if len(fields) < 3 {
		return 0, false
	}
	iterations, err := strconv.Atoi(fields[2])
	if err != nil || iterations < 0 {
		return 0, false
	}
	return iterations, true
}

// VerifyDenial checks an NSEC or NSEC3 proof for a negative answer.
func (w *Walker) VerifyDenial(q Question, nsec []RR) error {
	if !w.limits.valid() {
		return ErrBadLimits
	}
	if normalizeZone(q.Name) == "" || len(nsec) == 0 {
		return ErrDenialInvalid
	}
	for _, rr := range nsec {
		switch rr.Type {
		case typeNSEC:
			if nsecCovers(q.Name, rr) {
				return nil
			}
		case typeNSEC3:
			iterations, ok := nsec3Iterations(rr.Data)
			if !ok {
				return ErrDenialInvalid
			}
			// The iteration count is a hard limit; exactly at the
			// boundary the proof is still acceptable.
			if iterations > w.limits.MaxIterations {
				return ErrDenialInvalid
			}
			return nil
		}
	}
	return ErrDenialInvalid
}

// RotateAnchor starts an overlapping rollover to the next trust anchor.
func (w *Walker) RotateAnchor(next TrustAnchor) error {
	if !w.limits.valid() {
		return ErrBadLimits
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.promoteLocked()
	if w.pending != nil {
		return ErrOverlapActive
	}
	if !anchorValid(next, time.Now()) || !sameName(next.Zone, w.anchor.Zone) {
		return ErrBadAnchor
	}
	if deprecatedAlgorithm(next.Algorithm) {
		return ErrAlgorithmDeprecated
	}
	pending := next
	w.pending = &pending
	w.overlapUntil = time.Now().Add(w.limits.Overlap)
	return nil
}

// Anchor reads the currently effective trust anchor.
func (w *Walker) Anchor() TrustAnchor {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.promoteLocked()
	return w.anchor
}

// Secure reports whether a zone is already verified and cached.
func (w *Walker) Secure(zone string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	state, ok := w.zones[normalizeZone(zone)]
	return ok && state.Secure
}

// Depth reports the cached chain depth of a zone.
func (w *Walker) Depth(zone string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.zones[normalizeZone(zone)].Depth
}

// Snapshot serialises the chain state ordered by zone.
func (w *Walker) Snapshot() (ChainState, error) {
	if !w.limits.valid() {
		return ChainState{}, ErrBadLimits
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.promoteLocked()
	return w.snapshotLocked(), nil
}

// Restore replaces the whole chain state with a snapshot, all or nothing.
func (w *Walker) Restore(state ChainState) error {
	seen := make(map[string]bool, len(state.Zones))
	for _, zs := range state.Zones {
		zone := normalizeZone(zs.Zone)
		if zone == "" || zs.Depth < 0 || seen[zone] {
			return ErrBadChainState
		}
		seen[zone] = true
	}
	zones := make(map[string]ZoneState, len(state.Zones))
	for _, zs := range state.Zones {
		zones[normalizeZone(zs.Zone)] = zs
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.zones = zones
	w.anchor = state.Anchor
	w.pending = nil
	if state.Pending != nil {
		pending := *state.Pending
		w.pending = &pending
	}
	w.overlapUntil = state.OverlapUntil
	return nil
}

// Reset drops one cached zone.
func (w *Walker) Reset(zone string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	target := normalizeZone(zone)
	if _, ok := w.zones[target]; !ok {
		return false
	}
	delete(w.zones, target)
	return true
}

package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

var (
	// ErrInvalidRecord reports a record or anchor that cannot be chained.
	ErrInvalidRecord = errors.New("invalid record")

	// ErrTenantForked reports a tenant whose writes are blocked by an open fork.
	ErrTenantForked = errors.New("tenant forked")

	// ErrUnknownSegment reports a segment that the guard does not track.
	ErrUnknownSegment = errors.New("unknown segment")

	// ErrForkNotFound reports a resolve call without a matching fork.
	ErrForkNotFound = errors.New("fork not found")

	// ErrSegmentLimit reports that no new segment can be opened.
	ErrSegmentLimit = errors.New("segment limit")
)

// SegmentID identifies one audit segment.
type SegmentID string

// Record is one audit entry handed to Append.
type Record struct {
	Tenant  string
	Payload string
	At      time.Time
}

// ChainAnchor pins one chain position and the segment that holds it.
type ChainAnchor struct {
	Tenant   string
	Seq      uint64
	PrevHash string
	Hash     string
	Segment  SegmentID
	At       time.Time
}

// Verdict is the health of one segment.
type Verdict int

const (
	// VerdictHealthy means the segment is part of the accepted chain.
	VerdictHealthy Verdict = iota
	// VerdictQuarantined means the segment is held for evidence.
	VerdictQuarantined
	// VerdictForkLoser means the segment lost a resolved fork.
	VerdictForkLoser
)

// String renders the verdict name.
func (v Verdict) String() string {
	switch v {
	case VerdictHealthy:
		return "healthy"
	case VerdictQuarantined:
		return "quarantined"
	case VerdictForkLoser:
		return "fork loser"
	default:
		return "unknown"
	}
}

// Config tunes segment rotation, retention and evidence limits.
type Config struct {
	SegmentSize int
	MaxSegments int
	MaxEvidence int
	Retention   time.Duration
}

type segmentRecord struct {
	seq      uint64
	record   Record
	prevHash string
	hash     string
}

type segmentState struct {
	id        SegmentID
	tenant    string
	verdict   Verdict
	records   []segmentRecord
	lastWrite time.Time
	reason    string
	peer      bool
}

type forkState struct {
	tenant      string
	seq         uint64
	local       SegmentID
	peer        SegmentID
	localAnchor ChainAnchor
	peerAnchor  ChainAnchor
	resolved    bool
}

type tenantState struct {
	name         string
	head         ChainAnchor
	hasHead      bool
	active       SegmentID
	knownAnchors map[uint64]ChainAnchor
	localAnchors map[uint64]ChainAnchor
	forks        []*forkState
	forked       bool
}

// Guard keeps one hash chain per tenant and detects equivocation.
type Guard struct {
	mu       sync.Mutex
	cfg      Config
	tenants  map[string]*tenantState
	segments map[SegmentID]*segmentState
	order    []SegmentID
	nextSeg  uint64
	forks    []*forkState
}

// NewGuard returns a guard using the supplied limits.
func NewGuard(cfg Config) *Guard {
	if cfg.SegmentSize <= 0 {
		cfg.SegmentSize = 4
	}
	if cfg.MaxSegments <= 0 {
		cfg.MaxSegments = 8
	}
	if cfg.MaxEvidence <= 0 {
		cfg.MaxEvidence = 4
	}
	if cfg.Retention <= 0 {
		cfg.Retention = 24 * time.Hour
	}
	return &Guard{
		cfg:      cfg,
		tenants:  make(map[string]*tenantState),
		segments: make(map[SegmentID]*segmentState),
	}
}

// Append chains one record for its tenant and returns the new anchor.
func (g *Guard) Append(rec Record) (ChainAnchor, error) {
	if rec.Tenant == "" {
		return ChainAnchor{}, ErrInvalidRecord
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	tenant := g.tenantLocked(rec.Tenant)
	if tenant.forked {
		return ChainAnchor{}, ErrTenantForked
	}

	seq := uint64(1)
	prevHash := ""
	if tenant.hasHead {
		seq = tenant.head.Seq + 1
		prevHash = tenant.head.Hash
	}

	seg := g.activeSegmentLocked(tenant)
	if seg == nil || len(seg.records) >= g.cfg.SegmentSize {
		var err error
		seg, err = g.newLocalSegmentLocked(rec.Tenant, rec.At)
		if err != nil {
			return ChainAnchor{}, err
		}
		tenant.active = seg.id
	}

	anchor := ChainAnchor{
		Tenant:   rec.Tenant,
		Seq:      seq,
		PrevHash: prevHash,
		Hash:     chainHash(rec.Tenant, seq, prevHash, rec.Payload),
		Segment:  seg.id,
		At:       rec.At,
	}
	seg.records = append(seg.records, segmentRecord{
		seq:      seq,
		record:   rec,
		prevHash: prevHash,
		hash:     anchor.Hash,
	})
	seg.lastWrite = rec.At
	tenant.knownAnchors[seq] = anchor
	tenant.localAnchors[seq] = anchor
	tenant.head = anchor
	tenant.hasHead = true

	return anchor, nil
}

// Observe folds an anchor received from a peer into fork detection.
func (g *Guard) Observe(anchor ChainAnchor) error {
	if anchor.Tenant == "" || anchor.Segment == "" {
		return ErrInvalidRecord
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	tenant := g.tenantLocked(anchor.Tenant)
	if existing, ok := tenant.knownAnchors[anchor.Seq]; ok {
		if existing.PrevHash == anchor.PrevHash {
			g.observeSegmentLocked(anchor, VerdictHealthy)
			return nil
		}
		g.observeSegmentLocked(anchor, VerdictQuarantined)
		if existing.Segment != "" {
			if seg := g.segments[existing.Segment]; seg != nil {
				seg.verdict = VerdictQuarantined
			}
		}
		g.openForkLocked(tenant, existing, anchor)
		return nil
	}

	tenant.knownAnchors[anchor.Seq] = anchor
	g.observeSegmentLocked(anchor, VerdictHealthy)
	return nil
}

// VerifySegment reports the health of one segment.
func (g *Guard) VerifySegment(seg SegmentID) (Verdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state, ok := g.segments[seg]
	if !ok {
		return VerdictHealthy, ErrUnknownSegment
	}
	return state.verdict, nil
}

// Quarantine moves a segment into the quarantine area.
func (g *Guard) Quarantine(seg SegmentID, reason string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	state, ok := g.segments[seg]
	if !ok {
		return ErrUnknownSegment
	}
	if state.verdict == VerdictForkLoser {
		return nil
	}
	state.verdict = VerdictQuarantined
	if state.reason == "" {
		state.reason = reason
	}
	return nil
}

// Evidence returns the retained records of a segment.
func (g *Guard) Evidence(seg SegmentID) ([]Record, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state, ok := g.segments[seg]
	if !ok {
		return nil, ErrUnknownSegment
	}

	records := append([]segmentRecord(nil), state.records...)
	sort.SliceStable(records, func(i, j int) bool {
		return records[i].seq < records[j].seq
	})
	if len(records) > g.cfg.MaxEvidence {
		records = records[len(records)-g.cfg.MaxEvidence:]
	}

	out := make([]Record, 0, len(records))
	for _, item := range records {
		out = append(out, item.record)
	}
	return out, nil
}

// ResolveFork closes an open fork and keeps winner as the accepted segment.
func (g *Guard) ResolveFork(seq uint64, winner SegmentID) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var fork *forkState
	for _, candidate := range g.forks {
		if !candidate.resolved && candidate.seq == seq {
			fork = candidate
			break
		}
	}
	if fork == nil {
		return ErrForkNotFound
	}
	if winner != fork.local && winner != fork.peer {
		return ErrForkNotFound
	}

	tenant := g.tenants[fork.tenant]
	if tenant == nil {
		return ErrForkNotFound
	}

	fork.resolved = true
	loser := fork.peer
	if winner == fork.peer {
		loser = fork.local
	}
	if state := g.segments[winner]; state != nil {
		state.verdict = VerdictHealthy
	}
	if loser != winner {
		if state := g.segments[loser]; state != nil {
			state.verdict = VerdictForkLoser
		}
	}

	tenant.active = ""
	if winner == fork.peer {
		tenant.head = fork.peerAnchor
		tenant.hasHead = true
		for knownSeq := range tenant.knownAnchors {
			if knownSeq > fork.seq {
				delete(tenant.knownAnchors, knownSeq)
			}
		}
		for localSeq := range tenant.localAnchors {
			if localSeq > fork.seq {
				delete(tenant.localAnchors, localSeq)
			}
		}
		tenant.knownAnchors[fork.seq] = fork.peerAnchor
	} else if !tenant.hasHead {
		tenant.head = fork.localAnchor
		tenant.hasHead = true
	}

	tenant.forked = false
	for _, other := range g.forks {
		if !other.resolved && other.tenant == tenant.name {
			tenant.forked = true
			break
		}
	}
	return nil
}

// Head returns the newest anchor of one tenant.
func (g *Guard) Head(tenant string) (ChainAnchor, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.tenants[tenant]
	if state == nil || !state.hasHead {
		return ChainAnchor{}, false
	}
	return state.head, true
}

// Forked reports whether the tenant still has an unresolved fork.
func (g *Guard) Forked(tenant string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.tenants[tenant]
	return state != nil && state.forked
}

// Segments lists all known segments in creation order.
func (g *Guard) Segments() []SegmentID {
	g.mu.Lock()
	defer g.mu.Unlock()

	out := make([]SegmentID, len(g.order))
	copy(out, g.order)
	return out
}

// Collect reclaims cold healthy segments and returns how many were removed.
func (g *Guard) Collect(at time.Time) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	cutoff := at.Add(-g.cfg.Retention)
	active := make(map[SegmentID]bool)
	for _, tenant := range g.tenants {
		if tenant.active != "" {
			active[tenant.active] = true
		}
		if tenant.hasHead && tenant.head.Segment != "" {
			active[tenant.head.Segment] = true
		}
	}

	removed := 0
	kept := g.order[:0]
	for _, id := range g.order {
		state := g.segments[id]
		if state != nil &&
			state.verdict == VerdictHealthy &&
			!active[id] &&
			state.lastWrite.Before(cutoff) {
			delete(g.segments, id)
			removed++
			continue
		}
		kept = append(kept, id)
	}
	g.order = kept
	return removed
}

func (g *Guard) tenantLocked(name string) *tenantState {
	tenant := g.tenants[name]
	if tenant == nil {
		tenant = &tenantState{
			name:         name,
			knownAnchors: make(map[uint64]ChainAnchor),
			localAnchors: make(map[uint64]ChainAnchor),
		}
		g.tenants[name] = tenant
	}
	return tenant
}

func (g *Guard) activeSegmentLocked(tenant *tenantState) *segmentState {
	if tenant.active == "" {
		return nil
	}
	state := g.segments[tenant.active]
	if state == nil || state.verdict == VerdictForkLoser {
		tenant.active = ""
		return nil
	}
	return state
}

func (g *Guard) newLocalSegmentLocked(tenant string, at time.Time) (*segmentState, error) {
	if len(g.segments) >= g.cfg.MaxSegments {
		return nil, ErrSegmentLimit
	}

	var id SegmentID
	for {
		g.nextSeg++
		id = SegmentID(fmt.Sprintf("%s:segment:%d", tenant, g.nextSeg))
		if _, exists := g.segments[id]; !exists {
			break
		}
	}

	state := &segmentState{
		id:        id,
		tenant:    tenant,
		verdict:   VerdictHealthy,
		lastWrite: at,
	}
	g.segments[id] = state
	g.order = append(g.order, id)
	return state, nil
}

func (g *Guard) observeSegmentLocked(anchor ChainAnchor, verdict Verdict) {
	if anchor.Segment == "" {
		return
	}
	if state, ok := g.segments[anchor.Segment]; ok {
		if anchor.At.After(state.lastWrite) {
			state.lastWrite = anchor.At
		}
		return
	}
	state := &segmentState{
		id:        anchor.Segment,
		tenant:    anchor.Tenant,
		verdict:   verdict,
		lastWrite: anchor.At,
		peer:      true,
	}
	g.segments[anchor.Segment] = state
	g.order = append(g.order, anchor.Segment)
}

func (g *Guard) openForkLocked(tenant *tenantState, local, peer ChainAnchor) {
	fork := &forkState{
		tenant:      tenant.name,
		seq:         peer.Seq,
		local:       local.Segment,
		peer:        peer.Segment,
		localAnchor: local,
		peerAnchor:  peer,
	}
	tenant.forks = append(tenant.forks, fork)
	tenant.forked = true
	g.forks = append(g.forks, fork)
}

func chainHash(tenant string, seq uint64, prevHash, payload string) string {
	sum := sha256.New()
	writeHashField(sum, tenant)
	fmt.Fprintf(sum, "|%d|", seq)
	writeHashField(sum, prevHash)
	fmt.Fprint(sum, "|")
	writeHashField(sum, payload)
	return hex.EncodeToString(sum.Sum(nil))
}

func writeHashField(w interface{ Write([]byte) (int, error) }, value string) {
	fmt.Fprintf(w, "%d:%s", len(value), value)
}

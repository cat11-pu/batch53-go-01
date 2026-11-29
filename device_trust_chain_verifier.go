// Package task keeps a device trust delegation chain: it issues delegation hops
// from a trusted root device, verifies one hop against its whole ancestor path,
// revokes a hop together with every descendant, rebinds a device under a new
// parent and snapshots the chain state for a restart.
package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Capability is one delegated permission carried by a trust link.
type Capability string

// Capabilities understood by the verifier.
const (
	CapSign   Capability = "sign"
	CapEnroll Capability = "enroll"
	CapAttest Capability = "attest"
	CapRevoke Capability = "revoke"
	CapAudit  Capability = "audit"
)

// Errors returned by the verifier.
var (
	ErrNotRoot       = errors.New("parent link does not start at a trusted root")
	ErrUnknownLink   = errors.New("trust link is unknown")
	ErrUnknownDevice = errors.New("device has no active trust link")
	ErrDepthExceeded = errors.New("trust chain depth limit exceeded")
	ErrCapWidening   = errors.New("capability set widens the parent link")
	ErrChildLimit    = errors.New("child link limit reached for the issuing device")
	ErrExpired       = errors.New("trust link has expired")
	ErrRevoked       = errors.New("trust link has been revoked")
	ErrSuperseded    = errors.New("trust link has been superseded by a rebind")
	ErrBadLink       = errors.New("trust link request is invalid")
	ErrBadSnapshot   = errors.New("snapshot payload is invalid")
)

// DeviceID identifies a device inside the delegation chain.
type DeviceID string

// TrustLink is one hop of the delegation chain.
type TrustLink struct {
	ID         string       `json:"id"`
	ParentID   string       `json:"parent_id"`
	Issuer     DeviceID     `json:"issuer"`
	Subject    DeviceID     `json:"subject"`
	Caps       []Capability `json:"caps"`
	IssuedAt   time.Time    `json:"issued_at"`
	ExpiresAt  time.Time    `json:"expires_at"`
	Depth      int          `json:"depth"`
	Revoked    bool         `json:"revoked"`
	Superseded bool         `json:"superseded"`
}

// TrustDecision is the outcome of verifying one link.
type TrustDecision struct {
	LinkID    string       `json:"link_id"`
	Subject   DeviceID     `json:"subject"`
	Chain     []string     `json:"chain"`
	Caps      []Capability `json:"caps"`
	ExpiresAt time.Time    `json:"expires_at"`
	Depth     int          `json:"depth"`
}

// VerifierConfig bounds the shape of the chain.
type VerifierConfig struct {
	MaxDepth             int `json:"max_depth"`
	MaxChildrenPerDevice int `json:"max_children_per_device"`
}

// DeviceTrustChainVerifier owns roots, links and revocation marks.
type DeviceTrustChainVerifier struct {
	mu    sync.RWMutex
	cfg   VerifierConfig
	roots map[DeviceID]struct{}
	links map[string]*linkRecord
}

type linkRecord struct {
	link TrustLink
}

// NewDeviceTrustChainVerifier builds a verifier with the given bounds.
func NewDeviceTrustChainVerifier(cfg VerifierConfig) *DeviceTrustChainVerifier {
	return &DeviceTrustChainVerifier{
		cfg:   cfg,
		roots: make(map[DeviceID]struct{}),
		links: make(map[string]*linkRecord),
	}
}

// RegisterRoot trusts one device as the start of a delegation chain.
func (v *DeviceTrustChainVerifier) RegisterRoot(deviceID DeviceID, caps []Capability, ttl time.Duration) (TrustLink, error) {
	if deviceID == "" || ttl <= 0 {
		return TrustLink{}, ErrBadLink
	}

	now := time.Now()
	link := TrustLink{
		ID:        newLinkID(),
		Issuer:    deviceID,
		Subject:   deviceID,
		Caps:      normalizeCaps(caps),
		IssuedAt:  now,
		ExpiresAt: now.Add(ttl),
		Depth:     0,
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	v.initLocked()
	v.links[link.ID] = &linkRecord{link: cloneLink(link)}
	v.roots[deviceID] = struct{}{}
	return cloneLink(link), nil
}

// Issue delegates a subset of the parent capabilities to a child device.
func (v *DeviceTrustChainVerifier) Issue(parent TrustLink, child DeviceID, caps []Capability, ttl time.Duration) (TrustLink, error) {
	if parent.ID == "" {
		return TrustLink{}, ErrNotRoot
	}

	now := time.Now()
	v.mu.Lock()
	defer v.mu.Unlock()
	v.initLocked()

	parentRec, ok := v.links[parent.ID]
	if !ok {
		return TrustLink{}, ErrNotRoot
	}
	if child == "" || len(caps) == 0 || ttl <= 0 {
		return TrustLink{}, ErrBadLink
	}
	chain, err := v.chainLocked(parent.ID)
	if err != nil {
		return TrustLink{}, ErrNotRoot
	}
	if err := v.checkChainLocked(chain, now); err != nil {
		return TrustLink{}, err
	}

	childCaps := normalizeCaps(caps)
	if !capsSubset(childCaps, parentRec.link.Caps) {
		return TrustLink{}, ErrCapWidening
	}

	depth := parentRec.link.Depth + 1
	if depth > v.cfg.MaxDepth {
		return TrustLink{}, ErrDepthExceeded
	}
	if v.childCountLocked(parentRec.link.Subject, now, "") >= v.cfg.MaxChildrenPerDevice {
		return TrustLink{}, ErrChildLimit
	}

	expiresAt := now.Add(ttl)
	if parentRec.link.ExpiresAt.Before(expiresAt) {
		expiresAt = parentRec.link.ExpiresAt
	}
	link := TrustLink{
		ID:        newLinkID(),
		ParentID:  parentRec.link.ID,
		Issuer:    parentRec.link.Subject,
		Subject:   child,
		Caps:      childCaps,
		IssuedAt:  now,
		ExpiresAt: expiresAt,
		Depth:     depth,
	}
	v.links[link.ID] = &linkRecord{link: cloneLink(link)}
	return cloneLink(link), nil
}

// Rebind moves a device under a new parent, keeping or narrowing its capabilities.
func (v *DeviceTrustChainVerifier) Rebind(deviceID string, newParent TrustLink) (TrustLink, error) {
	return v.rebind(deviceID, newParent, nil, false)
}

// RebindWith moves a device under a new parent and asks for an explicit capability set.
func (v *DeviceTrustChainVerifier) RebindWith(deviceID string, newParent TrustLink, caps []Capability) (TrustLink, error) {
	return v.rebind(deviceID, newParent, caps, true)
}

// Verify checks one link and its whole ancestor path at the given moment.
func (v *DeviceTrustChainVerifier) Verify(link TrustLink, now time.Time) (TrustDecision, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()

	rec, ok := v.links[link.ID]
	if !ok {
		return TrustDecision{}, ErrUnknownLink
	}
	chain, err := v.chainLocked(link.ID)
	if err != nil {
		return TrustDecision{}, ErrUnknownLink
	}
	if err := v.checkChainLocked(chain, now); err != nil {
		return TrustDecision{}, err
	}

	ids := make([]string, 0, len(chain))
	expiresAt := rec.link.ExpiresAt
	for _, ancestor := range chain {
		ids = append(ids, ancestor.link.ID)
		if ancestor.link.ExpiresAt.Before(expiresAt) {
			expiresAt = ancestor.link.ExpiresAt
		}
	}
	return TrustDecision{
		LinkID:    rec.link.ID,
		Subject:   rec.link.Subject,
		Chain:     ids,
		Caps:      cloneCaps(rec.link.Caps),
		ExpiresAt: expiresAt,
		Depth:     rec.link.Depth,
	}, nil
}

// Revoke invalidates one link together with every descendant.
func (v *DeviceTrustChainVerifier) Revoke(linkID string) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if _, ok := v.links[linkID]; !ok {
		return ErrUnknownLink
	}

	visited := make(map[string]struct{})
	stack := []string{linkID}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if _, seen := visited[id]; seen {
			continue
		}
		visited[id] = struct{}{}

		rec, ok := v.links[id]
		if !ok {
			continue
		}
		rec.link.Revoked = true
		for childID, child := range v.links {
			if child.link.ParentID == id {
				stack = append(stack, childID)
			}
		}
	}
	return nil
}

// Descendants lists the still active links below one link.
func (v *DeviceTrustChainVerifier) Descendants(linkID string) []TrustLink {
	v.mu.RLock()
	defer v.mu.RUnlock()

	if _, ok := v.links[linkID]; !ok {
		return nil
	}

	now := time.Now()
	visited := map[string]struct{}{linkID: {}}
	stack := []string{linkID}
	out := make([]TrustLink, 0)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for childID, child := range v.links {
			if child.link.ParentID != id {
				continue
			}
			if _, seen := visited[childID]; seen {
				continue
			}
			visited[childID] = struct{}{}
			stack = append(stack, childID)
			if v.linkActiveLocked(childID, now) {
				out = append(out, cloneLink(child.link))
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Link reads one registered link.
func (v *DeviceTrustChainVerifier) Link(linkID string) (TrustLink, bool) {
	v.mu.RLock()
	defer v.mu.RUnlock()

	rec, ok := v.links[linkID]
	if !ok {
		return TrustLink{}, false
	}
	return cloneLink(rec.link), true
}

// LinksOf lists the active links a device holds as subject.
func (v *DeviceTrustChainVerifier) LinksOf(deviceID DeviceID) []TrustLink {
	v.mu.RLock()
	defer v.mu.RUnlock()

	now := time.Now()
	out := make([]TrustLink, 0)
	for id, rec := range v.links {
		if rec.link.Subject == deviceID && v.linkActiveLocked(id, now) {
			out = append(out, cloneLink(rec.link))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Depth reports how many hops a link sits below its root.
func (v *DeviceTrustChainVerifier) Depth(linkID string) (int, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()

	rec, ok := v.links[linkID]
	if !ok {
		return 0, ErrUnknownLink
	}
	return rec.link.Depth, nil
}

// Roots lists the trusted root devices.
func (v *DeviceTrustChainVerifier) Roots() []DeviceID {
	v.mu.RLock()
	defer v.mu.RUnlock()

	out := make([]DeviceID, 0, len(v.roots))
	for id := range v.roots {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Snapshot serialises roots, links and revocation marks.
func (v *DeviceTrustChainVerifier) Snapshot() ([]byte, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()

	roots := make([]DeviceID, 0, len(v.roots))
	for id := range v.roots {
		roots = append(roots, id)
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i] < roots[j] })

	links := make([]TrustLink, 0, len(v.links))
	for _, rec := range v.links {
		links = append(links, cloneLink(rec.link))
	}
	sort.Slice(links, func(i, j int) bool { return links[i].ID < links[j].ID })

	return json.Marshal(snapshotPayload{
		Version: snapshotVersion,
		Roots:   roots,
		Links:   links,
	})
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (v *DeviceTrustChainVerifier) Restore(data []byte) error {
	payload, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	roots, links, err := buildSnapshotState(payload)
	if err != nil {
		return ErrBadSnapshot
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	v.roots = roots
	v.links = links
	return nil
}

const snapshotVersion = 1

type snapshotPayload struct {
	Version int         `json:"version"`
	Roots   []DeviceID  `json:"roots"`
	Links   []TrustLink `json:"links"`
}

var linkSequence atomic.Uint64

func newLinkID() string {
	return fmt.Sprintf("link-%x-%d", time.Now().UnixNano(), linkSequence.Add(1))
}

func (v *DeviceTrustChainVerifier) initLocked() {
	if v.roots == nil {
		v.roots = make(map[DeviceID]struct{})
	}
	if v.links == nil {
		v.links = make(map[string]*linkRecord)
	}
}

func cloneLink(link TrustLink) TrustLink {
	link.Caps = cloneCaps(link.Caps)
	return link
}

func cloneCaps(caps []Capability) []Capability {
	if len(caps) == 0 {
		return nil
	}
	return append([]Capability(nil), caps...)
}

func normalizeCaps(caps []Capability) []Capability {
	if len(caps) == 0 {
		return nil
	}
	cp := append([]Capability(nil), caps...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	out := cp[:0]
	for _, cap := range cp {
		if len(out) == 0 || out[len(out)-1] != cap {
			out = append(out, cap)
		}
	}
	return out
}

func capsSubset(subset, superset []Capability) bool {
	all := make(map[Capability]struct{}, len(superset))
	for _, cap := range superset {
		all[cap] = struct{}{}
	}
	for _, cap := range subset {
		if _, ok := all[cap]; !ok {
			return false
		}
	}
	return true
}

func intersectCaps(left, right []Capability) []Capability {
	rightSet := make(map[Capability]struct{}, len(right))
	for _, cap := range right {
		rightSet[cap] = struct{}{}
	}
	out := make([]Capability, 0)
	for _, cap := range left {
		if _, ok := rightSet[cap]; ok {
			out = append(out, cap)
		}
	}
	return normalizeCaps(out)
}

func (v *DeviceTrustChainVerifier) chainLocked(linkID string) ([]*linkRecord, error) {
	rec, ok := v.links[linkID]
	if !ok {
		return nil, ErrUnknownLink
	}

	reversed := make([]*linkRecord, 0, rec.link.Depth+1)
	seen := make(map[string]struct{})
	for {
		if _, ok := seen[rec.link.ID]; ok {
			return nil, ErrUnknownLink
		}
		seen[rec.link.ID] = struct{}{}
		reversed = append(reversed, rec)
		if rec.link.ParentID == "" {
			break
		}
		parent, ok := v.links[rec.link.ParentID]
		if !ok {
			return nil, ErrUnknownLink
		}
		rec = parent
	}

	for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
		reversed[i], reversed[j] = reversed[j], reversed[i]
	}
	return reversed, nil
}

func (v *DeviceTrustChainVerifier) checkChainLocked(chain []*linkRecord, now time.Time) error {
	for _, rec := range chain {
		if rec.link.Revoked {
			return ErrRevoked
		}
	}
	for _, rec := range chain {
		if rec.link.Superseded {
			return ErrSuperseded
		}
	}
	for _, rec := range chain {
		if !now.Before(rec.link.ExpiresAt) {
			return ErrExpired
		}
	}
	return nil
}

func (v *DeviceTrustChainVerifier) linkActiveLocked(linkID string, now time.Time) bool {
	chain, err := v.chainLocked(linkID)
	if err != nil {
		return false
	}
	return v.checkChainLocked(chain, now) == nil
}

func (v *DeviceTrustChainVerifier) childCountLocked(issuer DeviceID, now time.Time, exclude string) int {
	count := 0
	for id, rec := range v.links {
		if id == exclude || rec.link.ParentID == "" || rec.link.Issuer != issuer {
			continue
		}
		if v.linkActiveLocked(id, now) {
			count++
		}
	}
	return count
}

func (v *DeviceTrustChainVerifier) activeLinksOfSubjectLocked(deviceID DeviceID, now time.Time) []*linkRecord {
	out := make([]*linkRecord, 0)
	for id, rec := range v.links {
		if rec.link.Subject != deviceID {
			continue
		}
		if v.linkActiveLocked(id, now) {
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].link.IssuedAt.Equal(out[j].link.IssuedAt) {
			return out[i].link.ID < out[j].link.ID
		}
		return out[i].link.IssuedAt.Before(out[j].link.IssuedAt)
	})
	return out
}

func (v *DeviceTrustChainVerifier) rebind(deviceID string, newParent TrustLink, requested []Capability, explicit bool) (TrustLink, error) {
	now := time.Now()

	v.mu.Lock()
	defer v.mu.Unlock()
	v.initLocked()

	oldLinks := v.activeLinksOfSubjectLocked(DeviceID(deviceID), now)
	if len(oldLinks) == 0 {
		return TrustLink{}, ErrUnknownDevice
	}

	if newParent.ID == "" {
		return TrustLink{}, ErrNotRoot
	}
	parentRec, ok := v.links[newParent.ID]
	if !ok {
		return TrustLink{}, ErrNotRoot
	}
	parentChain, err := v.chainLocked(parentRec.link.ID)
	if err != nil {
		return TrustLink{}, ErrNotRoot
	}
	if err := v.checkChainLocked(parentChain, now); err != nil {
		return TrustLink{}, err
	}

	oldIDs := make(map[string]struct{}, len(oldLinks))
	for _, rec := range oldLinks {
		oldIDs[rec.link.ID] = struct{}{}
	}
	for _, rec := range parentChain {
		if _, cycle := oldIDs[rec.link.ID]; cycle {
			return TrustLink{}, ErrBadLink
		}
	}

	depth := parentRec.link.Depth + 1
	if depth > v.cfg.MaxDepth {
		return TrustLink{}, ErrDepthExceeded
	}
	count := 0
	for id, rec := range v.links {
		if rec.link.ParentID == "" || rec.link.Issuer != parentRec.link.Subject {
			continue
		}
		if _, replaced := oldIDs[id]; replaced {
			continue
		}
		if v.linkActiveLocked(id, now) {
			count++
		}
	}
	if count >= v.cfg.MaxChildrenPerDevice {
		return TrustLink{}, ErrChildLimit
	}

	oldCaps := cloneCaps(oldLinks[0].link.Caps)
	expiresAt := oldLinks[0].link.ExpiresAt
	for _, rec := range oldLinks[1:] {
		oldCaps = intersectCaps(oldCaps, rec.link.Caps)
		if rec.link.ExpiresAt.Before(expiresAt) {
			expiresAt = rec.link.ExpiresAt
		}
	}
	if parentRec.link.ExpiresAt.Before(expiresAt) {
		expiresAt = parentRec.link.ExpiresAt
	}

	var nextCaps []Capability
	if explicit {
		nextCaps = normalizeCaps(requested)
		if !capsSubset(nextCaps, oldCaps) || !capsSubset(nextCaps, parentRec.link.Caps) {
			return TrustLink{}, ErrCapWidening
		}
	} else {
		nextCaps = intersectCaps(oldCaps, parentRec.link.Caps)
	}

	link := TrustLink{
		ID:        newLinkID(),
		ParentID:  parentRec.link.ID,
		Issuer:    parentRec.link.Subject,
		Subject:   DeviceID(deviceID),
		Caps:      nextCaps,
		IssuedAt:  now,
		ExpiresAt: expiresAt,
		Depth:     depth,
	}
	for _, rec := range oldLinks {
		rec.link.Superseded = true
	}
	v.links[link.ID] = &linkRecord{link: cloneLink(link)}
	return cloneLink(link), nil
}

func decodeSnapshot(data []byte) (snapshotPayload, error) {
	var payload snapshotPayload
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return snapshotPayload{}, err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return snapshotPayload{}, ErrBadSnapshot
	}
	if payload.Version != snapshotVersion || payload.Roots == nil || payload.Links == nil {
		return snapshotPayload{}, ErrBadSnapshot
	}
	return payload, nil
}

func buildSnapshotState(payload snapshotPayload) (map[DeviceID]struct{}, map[string]*linkRecord, error) {
	roots := make(map[DeviceID]struct{}, len(payload.Roots))
	for _, root := range payload.Roots {
		if root == "" {
			return nil, nil, ErrBadSnapshot
		}
		if _, duplicate := roots[root]; duplicate {
			return nil, nil, ErrBadSnapshot
		}
		roots[root] = struct{}{}
	}

	links := make(map[string]*linkRecord, len(payload.Links))
	for _, link := range payload.Links {
		if link.ID == "" {
			return nil, nil, ErrBadSnapshot
		}
		if _, duplicate := links[link.ID]; duplicate {
			return nil, nil, ErrBadSnapshot
		}
		links[link.ID] = &linkRecord{link: cloneLink(link)}
	}

	rootLinks := make(map[DeviceID]struct{})
	for id, rec := range links {
		link := rec.link
		if link.ParentID == "" {
			if link.Depth != 0 || link.Issuer != link.Subject {
				return nil, nil, ErrBadSnapshot
			}
			if _, ok := roots[link.Subject]; !ok {
				return nil, nil, ErrBadSnapshot
			}
			rootLinks[link.Subject] = struct{}{}
			continue
		}

		parent, ok := links[link.ParentID]
		if !ok {
			return nil, nil, ErrBadSnapshot
		}
		if link.Depth != parent.link.Depth+1 || link.Issuer != parent.link.Subject {
			return nil, nil, ErrBadSnapshot
		}
		if !capsSubset(link.Caps, parent.link.Caps) {
			return nil, nil, ErrBadSnapshot
		}

		steps := 0
		seen := make(map[string]struct{})
		cursor := id
		for {
			if _, duplicate := seen[cursor]; duplicate {
				return nil, nil, ErrBadSnapshot
			}
			seen[cursor] = struct{}{}
			current := links[cursor]
			if current.link.ParentID == "" {
				break
			}
			cursor = current.link.ParentID
			steps++
		}
		if steps != link.Depth {
			return nil, nil, ErrBadSnapshot
		}
	}

	for root := range roots {
		if _, ok := rootLinks[root]; !ok {
			return nil, nil, ErrBadSnapshot
		}
	}
	return roots, links, nil
}

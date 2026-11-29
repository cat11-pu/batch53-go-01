// Package task keeps a local directory in step with SCIM delta changes pulled
// from an identity provider: a staging queue for inbound changes, a watermark
// that advances in the same commit as the applied changes, and a full rebuild
// path for snapshot replays.
package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors returned by the cursor.
var (
	ErrInvalidChange   = errors.New("change is invalid")
	ErrBadLimit        = errors.New("pull limit is out of range")
	ErrCacheFull       = errors.New("staging queue is full")
	ErrAckRegression   = errors.New("ack would move the watermark backwards")
	ErrResetInProgress = errors.New("full rebuild is in progress")
	ErrSnapshotDup     = errors.New("snapshot repeats a resource id")
	ErrSnapshotCorrupt = errors.New("snapshot payload is invalid")
	ErrClosed          = errors.New("cursor is closed")
)

// ChangeKind is the operation carried by one delta change.
type ChangeKind string

// Operations a delta change can carry.
const (
	KindCreate ChangeKind = "create"
	KindUpdate ChangeKind = "update"
	KindDelete ChangeKind = "delete"
)

// Change is one versioned change pulled from the identity provider.
type Change struct {
	Version int64             `json:"version"`
	ID      string            `json:"id"`
	Kind    ChangeKind        `json:"kind"`
	Attrs   map[string]string `json:"attrs,omitempty"`
}

// Batch is the slice of changes handed to Apply together with the watermark
// the batch reaches.
type Batch struct {
	Changes []Change `json:"changes"`
	After   int64    `json:"after"`
}

// Resource is one directory entry with the version that produced it.
type Resource struct {
	ID      string            `json:"id"`
	Version int64             `json:"version"`
	Attrs   map[string]string `json:"attrs,omitempty"`
}

// ApplyResult reports what one batch did.
type ApplyResult struct {
	Applied   int   `json:"applied"`
	Stale     int   `json:"stale"`
	Watermark int64 `json:"watermark"`
}

// CursorStatus is the observable state of the cursor.
type CursorStatus struct {
	Watermark int64 `json:"watermark"`
	Resources int   `json:"resources"`
	Pending   int   `json:"pending"`
}

// CursorConfig bounds the batch size and the staging queue.
type CursorConfig struct {
	MaxBatch   int `json:"max_batch"`
	MaxPending int `json:"max_pending"`
}

// directoryEntry is either a live resource or a deletion tombstone. Tombstones
// are retained so that an old create/update cannot resurrect a deleted
// resource, and so their versions still take part in ordering.
type directoryEntry struct {
	version int64
	attrs   map[string]string
	deleted bool
}

type snapshotEntry struct {
	ID      string            `json:"id"`
	Version int64             `json:"version"`
	Attrs   map[string]string `json:"attrs,omitempty"`
	Deleted bool              `json:"deleted,omitempty"`
}

type snapshotState struct {
	Watermark int64           `json:"watermark"`
	Entries   []snapshotEntry `json:"entries"`
	Pending   []Change        `json:"pending"`
}

const snapshotMagic = "SCIMDC1"

// DeltaCursor owns the staged changes, the applied directory and the watermark.
type DeltaCursor struct {
	cfg CursorConfig

	mu        sync.RWMutex
	rebuildMu sync.Mutex

	watermark int64
	entries   map[string]directoryEntry
	pending   []Change
	resetting bool
	closed    bool
}

// NewDeltaCursor builds an empty cursor with the given bounds.
func NewDeltaCursor(cfg CursorConfig) *DeltaCursor {
	if cfg.MaxBatch < 0 {
		cfg.MaxBatch = 0
	}
	if cfg.MaxPending < 0 {
		cfg.MaxPending = 0
	}
	return &DeltaCursor{
		cfg:     cfg,
		entries: make(map[string]directoryEntry),
	}
}

// Stage puts the changes pulled from the provider into the staging queue.
func (c *DeltaCursor) Stage(changes []Change) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return ErrClosed
	}
	for _, change := range changes {
		if !validChange(change) {
			return ErrInvalidChange
		}
	}
	if len(changes) > c.cfg.MaxPending-len(c.pending) {
		return ErrCacheFull
	}

	for _, change := range changes {
		c.pending = append(c.pending, cloneChange(change))
	}
	return nil
}

// Pull takes at most limit staged changes newer than after, oldest first.
func (c *DeltaCursor) Pull(after int64, limit int) (Batch, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return Batch{}, ErrClosed
	}
	if limit < 1 || limit > c.cfg.MaxBatch {
		return Batch{}, ErrBadLimit
	}

	sortChanges(c.pending)

	pulled := make([]Change, 0, limit)
	remaining := make([]Change, 0, len(c.pending))
	for _, change := range c.pending {
		if len(pulled) < limit && change.Version > after {
			pulled = append(pulled, cloneChange(change))
			continue
		}
		remaining = append(remaining, change)
	}
	c.pending = remaining

	batchAfter := after
	if len(pulled) > 0 {
		batchAfter = pulled[len(pulled)-1].Version
	}
	return Batch{Changes: pulled, After: batchAfter}, nil
}

// Apply applies one batch and advances the watermark in the same commit.
func (c *DeltaCursor) Apply(batch Batch) (ApplyResult, error) {
	changes := make([]Change, len(batch.Changes))
	for i, change := range batch.Changes {
		changes[i] = cloneChange(change)
	}
	sortChanges(changes)

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return ApplyResult{}, ErrClosed
	}
	if c.resetting {
		return ApplyResult{}, ErrResetInProgress
	}
	if len(changes) > c.cfg.MaxBatch {
		return ApplyResult{}, ErrBadLimit
	}
	for _, change := range changes {
		if !validChange(change) {
			return ApplyResult{}, ErrInvalidChange
		}
	}

	baseWatermark := c.watermark
	applied := 0
	stale := 0
	maxApplied := int64(0)

	for _, change := range changes {
		// Equal versions are stale as well: replaying the same delta must be
		// idempotent even when the watermark was advanced by Ack.
		if change.Version <= baseWatermark {
			stale++
			continue
		}

		current, exists := c.entries[change.ID]
		if exists && current.version >= change.Version {
			stale++
			continue
		}

		if change.Kind == KindDelete {
			c.entries[change.ID] = directoryEntry{version: change.Version, deleted: true}
		} else {
			c.entries[change.ID] = directoryEntry{
				version: change.Version,
				attrs:   cloneAttrs(change.Attrs),
			}
		}
		applied++
		if change.Version > maxApplied {
			maxApplied = change.Version
		}
	}

	if applied > 0 && maxApplied > c.watermark {
		c.watermark = maxApplied
	}
	return ApplyResult{Applied: applied, Stale: stale, Watermark: c.watermark}, nil
}

// Ack moves the watermark forward to an externally confirmed version.
func (c *DeltaCursor) Ack(version int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return ErrClosed
	}
	if version < c.watermark {
		return ErrAckRegression
	}
	if version > c.watermark {
		c.watermark = version
	}
	return nil
}

// Reset rebuilds the whole directory from a full snapshot.
func (c *DeltaCursor) Reset(snapshot []Resource) error {
	c.rebuildMu.Lock()
	defer c.rebuildMu.Unlock()

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrClosed
	}
	c.resetting = true
	c.mu.Unlock()

	entries := make(map[string]directoryEntry, len(snapshot))
	watermark := int64(0)
	duplicate := false
	for i, resource := range snapshot {
		if _, exists := entries[resource.ID]; exists {
			duplicate = true
			break
		}
		entries[resource.ID] = directoryEntry{
			version: resource.Version,
			attrs:   cloneAttrs(resource.Attrs),
		}
		if i == 0 || resource.Version > watermark {
			watermark = resource.Version
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if duplicate {
		c.resetting = false
		return ErrSnapshotDup
	}
	if c.closed {
		c.resetting = false
		return ErrClosed
	}

	c.entries = entries
	c.watermark = watermark
	c.pending = nil
	c.resetting = false
	return nil
}

// Status reports the watermark, the number of resources and the queue depth.
func (c *DeltaCursor) Status() CursorStatus {
	c.mu.RLock()
	defer c.mu.RUnlock()

	resources := 0
	for _, entry := range c.entries {
		if !entry.deleted {
			resources++
		}
	}
	return CursorStatus{
		Watermark: c.watermark,
		Resources: resources,
		Pending:   len(c.pending),
	}
}

// Resource reads one directory entry.
func (c *DeltaCursor) Resource(id string) (Resource, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	entry, exists := c.entries[id]
	if !exists || entry.deleted {
		return Resource{}, false
	}
	return Resource{
		ID:      id,
		Version: entry.version,
		Attrs:   cloneAttrs(entry.attrs),
	}, true
}

// Snapshot serialises the watermark, the directory and the staging queue.
func (c *DeltaCursor) Snapshot() ([]byte, error) {
	c.mu.RLock()
	state := c.snapshotStateLocked()
	c.mu.RUnlock()

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}

	body := make([]byte, 0, len(snapshotMagic)+len(payload)+sha256.Size)
	body = append(body, snapshotMagic...)
	body = append(body, payload...)
	sum := sha256.Sum256(body)
	body = append(body, sum[:]...)
	return body, nil
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (c *DeltaCursor) Restore(data []byte) error {
	state, err := decodeSnapshot(data)
	if err != nil {
		return ErrSnapshotCorrupt
	}

	entries := make(map[string]directoryEntry, len(state.Entries))
	for _, entry := range state.Entries {
		if _, exists := entries[entry.ID]; exists {
			return ErrSnapshotCorrupt
		}
		entries[entry.ID] = directoryEntry{
			version: entry.Version,
			attrs:   cloneAttrs(entry.Attrs),
			deleted: entry.Deleted,
		}
	}

	c.rebuildMu.Lock()
	defer c.rebuildMu.Unlock()

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}

	c.entries = entries
	c.watermark = state.Watermark
	c.pending = cloneChanges(state.Pending)
	c.resetting = false
	return nil
}

// Watermark reports the highest applied version.
func (c *DeltaCursor) Watermark() int64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.watermark
}

// Pending reports how many changes are waiting in the staging queue.
func (c *DeltaCursor) Pending() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.pending)
}

// Close seals the cursor against further writes.
func (c *DeltaCursor) Close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	return nil
}

func (c *DeltaCursor) snapshotStateLocked() snapshotState {
	ids := make([]string, 0, len(c.entries))
	for id := range c.entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	entries := make([]snapshotEntry, 0, len(ids))
	for _, id := range ids {
		entry := c.entries[id]
		entries = append(entries, snapshotEntry{
			ID:      id,
			Version: entry.version,
			Attrs:   cloneAttrs(entry.attrs),
			Deleted: entry.deleted,
		})
	}
	return snapshotState{
		Watermark: c.watermark,
		Entries:   entries,
		Pending:   cloneChanges(c.pending),
	}
}

func decodeSnapshot(data []byte) (snapshotState, error) {
	var state snapshotState
	if len(data) < len(snapshotMagic)+sha256.Size {
		return state, ErrSnapshotCorrupt
	}

	body := data[:len(data)-sha256.Size]
	want := data[len(data)-sha256.Size:]
	if string(body[:len(snapshotMagic)]) != snapshotMagic {
		return state, ErrSnapshotCorrupt
	}
	sum := sha256.Sum256(body)
	if subtle.ConstantTimeCompare(sum[:], want) != 1 {
		return state, ErrSnapshotCorrupt
	}
	if err := json.Unmarshal(body[len(snapshotMagic):], &state); err != nil {
		return state, ErrSnapshotCorrupt
	}
	for _, change := range state.Pending {
		if !validChange(change) {
			return snapshotState{}, ErrSnapshotCorrupt
		}
	}
	return state, nil
}

func validChange(change Change) bool {
	switch change.Kind {
	case KindCreate, KindUpdate, KindDelete:
		return change.Version > 0 && change.ID != ""
	default:
		return false
	}
}

func sortChanges(changes []Change) {
	sort.SliceStable(changes, func(i, j int) bool {
		left, right := changes[i], changes[j]
		if left.Version != right.Version {
			return left.Version < right.Version
		}
		if left.ID != right.ID {
			return left.ID < right.ID
		}
		return kindOrder(left.Kind) < kindOrder(right.Kind)
	})
}

func kindOrder(kind ChangeKind) int {
	switch kind {
	case KindDelete:
		return 0
	case KindUpdate:
		return 1
	case KindCreate:
		return 2
	default:
		return 3
	}
}

func cloneChange(change Change) Change {
	change.Attrs = cloneAttrs(change.Attrs)
	return change
}

func cloneChanges(changes []Change) []Change {
	if changes == nil {
		return nil
	}
	cloned := make([]Change, len(changes))
	for i, change := range changes {
		cloned[i] = cloneChange(change)
	}
	return cloned
}

func cloneAttrs(attrs map[string]string) map[string]string {
	if attrs == nil {
		return nil
	}
	cloned := make(map[string]string, len(attrs))
	for key, value := range attrs {
		cloned[key] = value
	}
	return cloned
}

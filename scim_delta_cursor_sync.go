// Package task keeps a local directory in step with SCIM delta changes pulled
// from an identity provider: a staging queue for inbound changes, a watermark
// that advances in the same commit as the applied changes, and a full rebuild
// path for snapshot replays.
package task

import "errors"

// errNotImplemented marks behaviour that still needs to be written.
var errNotImplemented = errors.New("not implemented")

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

// DeltaCursor owns the staged changes, the applied directory and the watermark.
type DeltaCursor struct {
	cfg CursorConfig
}

// NewDeltaCursor builds an empty cursor with the given bounds.
func NewDeltaCursor(cfg CursorConfig) *DeltaCursor {
	return &DeltaCursor{cfg: cfg}
}

// Stage puts the changes pulled from the provider into the staging queue.
func (c *DeltaCursor) Stage(changes []Change) error {
	return errNotImplemented
}

// Pull takes at most limit staged changes newer than after, oldest first.
func (c *DeltaCursor) Pull(after int64, limit int) (Batch, error) {
	return Batch{}, errNotImplemented
}

// Apply applies one batch and advances the watermark in the same commit.
func (c *DeltaCursor) Apply(batch Batch) (ApplyResult, error) {
	return ApplyResult{}, errNotImplemented
}

// Ack moves the watermark forward to an externally confirmed version.
func (c *DeltaCursor) Ack(version int64) error {
	return errNotImplemented
}

// Reset rebuilds the whole directory from a full snapshot.
func (c *DeltaCursor) Reset(snapshot []Resource) error {
	return errNotImplemented
}

// Status reports the watermark, the number of resources and the queue depth.
func (c *DeltaCursor) Status() CursorStatus {
	return CursorStatus{}
}

// Resource reads one directory entry.
func (c *DeltaCursor) Resource(id string) (Resource, bool) {
	return Resource{}, false
}

// Snapshot serialises the watermark, the directory and the staging queue.
func (c *DeltaCursor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (c *DeltaCursor) Restore(data []byte) error {
	return errNotImplemented
}

// Watermark reports the highest applied version.
func (c *DeltaCursor) Watermark() int64 {
	return 0
}

// Pending reports how many changes are waiting in the staging queue.
func (c *DeltaCursor) Pending() int {
	return 0
}

// Close seals the cursor against further writes.
func (c *DeltaCursor) Close() error {
	return errNotImplemented
}

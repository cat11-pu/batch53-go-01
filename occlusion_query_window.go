// Package task manages the submission and read-back window of occlusion
// queries: every object owns a small ring of in-flight queries, late results
// are dropped by generation, and the visible bit flips with hysteresis.
package task

import "errors"

// errNotImplemented marks behaviour that is still missing.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the query window.
var (
	ErrInvalidBounds      = errors.New("bounds are invalid")
	ErrWindowFull         = errors.New("per-object query window is full")
	ErrPoolExhausted      = errors.New("query pool is exhausted")
	ErrFrameQuotaExceeded = errors.New("frame submit quota is exceeded")
	ErrStaleTicket        = errors.New("query ticket is stale")
	ErrUnknownObject      = errors.New("object is not tracked")
	ErrBadSnapshot        = errors.New("query snapshot is invalid")
)

// Bounds is the world-space sphere tested against the depth buffer.
type Bounds struct {
	CenterX float64
	CenterY float64
	CenterZ float64
	Radius  float64
}

// QueryTicket identifies one in-flight occlusion query.
type QueryTicket struct {
	ObjID uint32
	Gen   uint64
	Frame uint64
}

// QueryCaps bounds one query window.
type QueryCaps struct {
	MaxInFlight        int
	PerObject          int
	MaxSubmitsPerFrame int
	Hysteresis         int
}

// ObjectState is the tracked visibility state of one object.
type ObjectState struct {
	ObjID        uint32
	Visible      bool
	Streak       int
	Conservative bool
	InFlight     int
	Gen          uint64
	LastFrame    uint64
}

// QuerySnapshot is an independent copy of the query window state.
type QuerySnapshot struct {
	Frame    uint64
	Objects  []ObjectState
	Pending  []QueryTicket
	Resolved []QueryTicket
}

// QueryStats reports query window occupancy.
type QueryStats struct {
	Objects      int
	InFlight     int
	Submitted    int
	Resolved     int
	Stale        int
	Conservative int
}

// Window owns the occlusion query pool of one renderer.
type Window struct {
	caps QueryCaps
}

// NewWindow returns a window bounded by caps.
func NewWindow(caps QueryCaps) *Window {
	return &Window{caps: caps}
}

// BeginFrame advances the frame counter and resets the per-frame counters.
func (w *Window) BeginFrame(frameID uint64) {}

// Submit starts one occlusion query for an object.
func (w *Window) Submit(objID uint32, bounds Bounds) (QueryTicket, error) {
	return QueryTicket{}, errNotImplemented
}

// Resolve delivers the read-back result of one query ticket.
func (w *Window) Resolve(ticket QueryTicket, visible bool) error {
	return errNotImplemented
}

// Visible reports the current visibility bit of one object.
func (w *Window) Visible(objID uint32) bool {
	return false
}

// Pending reports the number of in-flight queries.
func (w *Window) Pending() int {
	return 0
}

// Snapshot returns a deep copy of the query window state.
func (w *Window) Snapshot() QuerySnapshot {
	return QuerySnapshot{}
}

// Restore replaces the query window state with a snapshot.
func (w *Window) Restore(snap QuerySnapshot) error {
	return errNotImplemented
}

// Stats reports query window occupancy.
func (w *Window) Stats() QueryStats {
	return QueryStats{}
}

// Retire forgets one object and drops its in-flight queries.
func (w *Window) Retire(objID uint32) error {
	return errNotImplemented
}

// Frame reports the current frame id.
func (w *Window) Frame() uint64 {
	return 0
}

// InFlight reports the number of in-flight queries of one object.
func (w *Window) InFlight(objID uint32) int {
	return 0
}

// Ticket returns the newest in-flight ticket of one object.
func (w *Window) Ticket(objID uint32) (QueryTicket, bool) {
	return QueryTicket{}, false
}

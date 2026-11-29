// Package task manages the submission and read-back window of occlusion
// queries: every object owns a small ring of in-flight queries, late results
// are dropped by generation, and the visible bit flips with hysteresis.
package task

import (
	"errors"
	"math"
	"sort"
	"sync"
)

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
	mu   sync.Mutex
	caps QueryCaps

	frame        uint64
	frameSubmits int

	objects map[uint32]*ObjectState

	inFlight map[QueryTicket]uint32
	resolved map[QueryTicket]struct{}

	submitted int
	resolvedN int
	stale     int
}

// NewWindow returns a window bounded by caps.
func NewWindow(caps QueryCaps) *Window {
	if caps.MaxInFlight <= 0 {
		caps.MaxInFlight = 64
	}
	if caps.PerObject <= 0 {
		caps.PerObject = 3
	}
	if caps.MaxSubmitsPerFrame <= 0 {
		caps.MaxSubmitsPerFrame = 32
	}
	if caps.Hysteresis <= 0 {
		caps.Hysteresis = 2
	}
	return &Window{
		caps:     caps,
		objects:  make(map[uint32]*ObjectState),
		inFlight: make(map[QueryTicket]uint32),
		resolved: make(map[QueryTicket]struct{}),
	}
}

// BeginFrame advances the frame counter and resets the per-frame counters.
func (w *Window) BeginFrame(frameID uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if frameID <= w.frame {
		return
	}
	w.frame = frameID
	w.frameSubmits = 0
	w.resolved = make(map[QueryTicket]struct{})
}

// Submit starts one occlusion query for an object.
func (w *Window) Submit(objID uint32, bounds Bounds) (ticket QueryTicket, err error) {
	if !validBounds(bounds) {
		return QueryTicket{}, ErrInvalidBounds
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	obj, known := w.objects[objID]

	if w.frameSubmits >= w.caps.MaxSubmitsPerFrame {
		if !known {
			obj = newObjectState(objID, w.frame)
			w.objects[objID] = obj
		}
		obj.Conservative = true
		return QueryTicket{}, ErrFrameQuotaExceeded
	}

	if known && obj.InFlight >= w.caps.PerObject {
		return QueryTicket{}, ErrWindowFull
	}

	if len(w.inFlight) >= w.caps.MaxInFlight {
		return QueryTicket{}, ErrPoolExhausted
	}

	if !known {
		obj = newObjectState(objID, w.frame)
		w.objects[objID] = obj
	}

	obj.Gen++
	obj.InFlight++
	obj.LastFrame = w.frame

	ticket = QueryTicket{ObjID: objID, Gen: obj.Gen, Frame: w.frame}
	w.inFlight[ticket] = objID
	w.frameSubmits++
	w.submitted++

	return ticket, nil
}

// Resolve delivers the read-back result of one query ticket.
func (w *Window) Resolve(ticket QueryTicket, visible bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if _, ok := w.resolved[ticket]; ok {
		return nil
	}

	objID, ok := w.inFlight[ticket]
	if !ok {
		w.stale++
		return ErrStaleTicket
	}

	obj := w.objects[objID]

	delete(w.inFlight, ticket)
	w.resolved[ticket] = struct{}{}
	obj.InFlight--
	w.resolvedN++
	obj.Conservative = false

	if visible == obj.Visible {
		obj.Streak = 0
	} else {
		obj.Streak++
		if obj.Streak >= w.caps.Hysteresis {
			obj.Visible = visible
			obj.Streak = 0
		}
	}

	return nil
}

// Visible reports the current visibility bit of one object.
func (w *Window) Visible(objID uint32) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	obj, ok := w.objects[objID]
	return ok && obj.Visible
}

// Pending reports the number of in-flight queries.
func (w *Window) Pending() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.inFlight)
}

// Snapshot returns a deep copy of the query window state.
func (w *Window) Snapshot() QuerySnapshot {
	w.mu.Lock()
	defer w.mu.Unlock()

	snap := QuerySnapshot{Frame: w.frame}

	ids := make([]uint32, 0, len(w.objects))
	for id := range w.objects {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	snap.Objects = make([]ObjectState, 0, len(ids))
	for _, id := range ids {
		snap.Objects = append(snap.Objects, *w.objects[id])
	}

	pending := make([]QueryTicket, 0, len(w.inFlight))
	for ticket := range w.inFlight {
		pending = append(pending, ticket)
	}
	sort.Slice(pending, func(i, j int) bool {
		return ticketLess(pending[i], pending[j])
	})
	snap.Pending = pending

	resolved := make([]QueryTicket, 0, len(w.resolved))
	for ticket := range w.resolved {
		resolved = append(resolved, ticket)
	}
	sort.Slice(resolved, func(i, j int) bool {
		return ticketLess(resolved[i], resolved[j])
	})
	snap.Resolved = resolved

	return snap
}

// Restore replaces the query window state with a snapshot.
func (w *Window) Restore(snap QuerySnapshot) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	objects := make(map[uint32]*ObjectState, len(snap.Objects))
	for i := range snap.Objects {
		state := snap.Objects[i]
		if _, dup := objects[state.ObjID]; dup {
			return ErrBadSnapshot
		}
		if state.InFlight < 0 || state.InFlight > w.caps.PerObject {
			return ErrBadSnapshot
		}
		if state.Streak < 0 || state.Streak > w.caps.Hysteresis {
			return ErrBadSnapshot
		}
		copyState := state
		objects[state.ObjID] = &copyState
	}

	pending := make(map[QueryTicket]uint32, len(snap.Pending))
	counts := make(map[uint32]int)
	for _, ticket := range snap.Pending {
		if _, dup := pending[ticket]; dup {
			return ErrBadSnapshot
		}
		obj, ok := objects[ticket.ObjID]
		if !ok {
			return ErrBadSnapshot
		}
		if ticket.Gen != obj.Gen {
			return ErrBadSnapshot
		}
		pending[ticket] = ticket.ObjID
		counts[ticket.ObjID]++
	}

	if len(pending) > w.caps.MaxInFlight {
		return ErrBadSnapshot
	}

	for id, count := range counts {
		if count != objects[id].InFlight {
			return ErrBadSnapshot
		}
	}
	for id, obj := range objects {
		if count, ok := counts[id]; !ok && obj.InFlight != 0 {
			return ErrBadSnapshot
		} else if count > w.caps.PerObject {
			return ErrBadSnapshot
		}
	}

	resolved := make(map[QueryTicket]struct{}, len(snap.Resolved))
	for _, ticket := range snap.Resolved {
		if _, dup := resolved[ticket]; dup {
			return ErrBadSnapshot
		}
		if _, ok := pending[ticket]; ok {
			return ErrBadSnapshot
		}
		if _, ok := objects[ticket.ObjID]; !ok {
			return ErrBadSnapshot
		}
		resolved[ticket] = struct{}{}
	}

	w.frame = snap.Frame
	w.objects = objects
	w.inFlight = pending
	w.resolved = resolved
	w.frameSubmits = 0

	return nil
}

// Stats reports query window occupancy.
func (w *Window) Stats() QueryStats {
	w.mu.Lock()
	defer w.mu.Unlock()

	conservative := 0
	for _, obj := range w.objects {
		if obj.Conservative {
			conservative++
		}
	}
	return QueryStats{
		Objects:      len(w.objects),
		InFlight:     len(w.inFlight),
		Submitted:    w.submitted,
		Resolved:     w.resolvedN,
		Stale:        w.stale,
		Conservative: conservative,
	}
}

// Retire forgets one object and drops its in-flight queries.
func (w *Window) Retire(objID uint32) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if _, ok := w.objects[objID]; !ok {
		return nil
	}

	for ticket, id := range w.inFlight {
		if id == objID {
			delete(w.inFlight, ticket)
		}
	}
	for ticket := range w.resolved {
		if ticket.ObjID == objID {
			delete(w.resolved, ticket)
		}
	}

	delete(w.objects, objID)

	return nil
}

// Frame reports the current frame id.
func (w *Window) Frame() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.frame
}

// InFlight reports the number of in-flight queries of one object.
func (w *Window) InFlight(objID uint32) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if obj, ok := w.objects[objID]; ok {
		return obj.InFlight
	}
	return 0
}

// Ticket returns the newest in-flight ticket of one object.
func (w *Window) Ticket(objID uint32) (QueryTicket, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	var newest QueryTicket
	found := false
	for ticket, id := range w.inFlight {
		if id != objID {
			continue
		}
		if !found || ticket.Gen > newest.Gen {
			newest = ticket
			found = true
		}
	}
	return newest, found
}

func newObjectState(objID uint32, frame uint64) *ObjectState {
	return &ObjectState{
		ObjID:     objID,
		Visible:   true,
		LastFrame: frame,
	}
}

func validBounds(bounds Bounds) bool {
	if !(bounds.Radius > 0) {
		return false
	}
	return isFinite(bounds.CenterX) &&
		isFinite(bounds.CenterY) &&
		isFinite(bounds.CenterZ) &&
		isFinite(bounds.Radius)
}

func isFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func ticketLess(a, b QueryTicket) bool {
	if a.ObjID != b.ObjID {
		return a.ObjID < b.ObjID
	}
	if a.Gen != b.Gen {
		return a.Gen < b.Gen
	}
	return a.Frame < b.Frame
}

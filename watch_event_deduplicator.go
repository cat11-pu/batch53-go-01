package task

import (
	"errors"
	"sort"
	"sync"
	"time"
)

// Errors reported by the deduplicator.
var (
	ErrWatchUnknown   = errors.New("watch unknown")
	ErrPairUnknown    = errors.New("rename cookie unknown")
	ErrPairMismatch   = errors.New("rename half mismatch")
	ErrPairOutOfOrder = errors.New("rename pairing time precedes an observed half")
	ErrCookieRetired  = errors.New("rename cookie already paired")
	ErrStateInvalid   = errors.New("state invalid")
)

// Event type bits carried by WatchEvent.Mask.
const (
	MaskCreate   uint32 = 1 << 0
	MaskDelete   uint32 = 1 << 1
	MaskModify   uint32 = 1 << 2
	MaskMoveFrom uint32 = 1 << 3
	MaskMoveTo   uint32 = 1 << 4
	MaskOverflow uint32 = 1 << 5
)

// EventKind is the normalised type of a dispatched event.
type EventKind string

// Normalised event kinds.
const (
	KindCreate EventKind = "create"
	KindDelete EventKind = "delete"
	KindModify EventKind = "modify"
	KindMoved  EventKind = "moved"
)

// WatchEvent is one raw inotify event read from the kernel queue.
type WatchEvent struct {
	Wd     int
	Mask   uint32
	Path   string
	Cookie uint32
	At     time.Time
}

// Emit is one deduplicated event handed to the downstream consumer.
type Emit struct {
	Wd    int
	Path  string
	From  string
	Kind  EventKind
	Count int
}

// Orphan is a rename half that could not be paired in time.
type Orphan struct {
	Wd        int
	Cookie    uint32
	Path      string
	Kind      EventKind
	ExpiredAt time.Time
}

// Stats counts everything the deduplicator has seen and done.
type Stats struct {
	Observed   int
	Emitted    int
	Suppressed int
	Throttled  int
	Dropped    int
	Coalesced  int
}

// Config bounds the per-watch window, rate limit and rename grace period.
type Config struct {
	Window      time.Duration
	MaxWindow   int
	Burst       int
	Refill      time.Duration
	RenameGrace time.Duration
}

// WindowEntry is one deduplicated key inside a watch window.
type WindowEntry struct {
	Path  string
	Kind  EventKind
	First time.Time
	Count int
}

// State is the portable form of the deduplicator.
type State struct {
	Windows map[int][]WindowEntry
	Pending map[int][]WatchEvent
	Rescan  []int
	Stats   Stats
	Renames []Emit
}

// tokenBucket is the per-watch rate limiter.
type tokenBucket struct {
	tokens int
	last   time.Time
	primed bool
}

// consume refills the bucket when a full Refill period elapsed and then
// tries to take one token.
func (b *tokenBucket) consume(now time.Time, cfg Config) bool {
	if !b.primed {
		b.primed = true
		b.last = now
		b.tokens = cfg.Burst
	} else if cfg.Refill <= 0 || now.Sub(b.last) >= cfg.Refill {
		b.tokens = cfg.Burst
		b.last = now
	}
	if b.tokens <= 0 {
		return false
	}
	b.tokens--
	return true
}

// watchState holds the per-watch deduplication window, ledger and bucket.
type watchState struct {
	window  []WindowEntry
	pending []WatchEvent
	bucket  tokenBucket
}

func (ws *watchState) findEntry(path string, kind EventKind) int {
	for i, e := range ws.window {
		if e.Path == path && e.Kind == kind {
			return i
		}
	}
	return -1
}

func (ws *watchState) removeEntry(i int) {
	ws.window = append(ws.window[:i], ws.window[i+1:]...)
}

func (ws *watchState) evictOldest() {
	oldest := 0
	for i := range ws.window {
		if ws.window[i].First.Before(ws.window[oldest].First) {
			oldest = i
		}
	}
	ws.removeEntry(oldest)
}

// renameHalf is one observed side of a rename.
type renameHalf struct {
	set  bool
	wd   int
	path string
	at   time.Time
}

// renamePair tracks the two halves observed under one cookie.
type renamePair struct {
	from renameHalf
	to   renameHalf
}

// Deduper coalesces and rate limits the events of every watched path.
type Deduper struct {
	cfg     Config
	mu      sync.Mutex
	watches map[int]*watchState
	rescan  map[int]bool
	pairs   map[uint32]*renamePair
	retired map[uint32]bool
	renames []Emit
	stats   Stats
}

// NewDeduper creates an empty deduplicator.
func NewDeduper(cfg Config) *Deduper {
	return &Deduper{
		cfg:     cfg,
		watches: make(map[int]*watchState),
		rescan:  make(map[int]bool),
		pairs:   make(map[uint32]*renamePair),
		retired: make(map[uint32]bool),
	}
}

func normalizeKind(mask uint32) EventKind {
	switch {
	case mask&MaskCreate != 0:
		return KindCreate
	case mask&MaskDelete != 0:
		return KindDelete
	default:
		return KindModify
	}
}

func (d *Deduper) watch(wd int) *watchState {
	ws, ok := d.watches[wd]
	if !ok {
		ws = &watchState{}
		d.watches[wd] = ws
	}
	return ws
}

// Observe feeds one raw event into the deduplicator.
func (d *Deduper) Observe(ev WatchEvent) (Emit, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if ev.Mask&MaskOverflow != 0 {
		d.markOverflowLocked(ev.Wd)
		return Emit{}, false
	}
	ws := d.watch(ev.Wd)
	d.stats.Observed++
	if d.rescan[ev.Wd] {
		ws.pending = append(ws.pending, ev)
		return Emit{}, false
	}
	if ev.Mask&(MaskMoveFrom|MaskMoveTo) != 0 {
		d.recordHalfLocked(ev)
		return Emit{}, false
	}
	kind := normalizeKind(ev.Mask)
	if idx := ws.findEntry(ev.Path, kind); idx >= 0 {
		entry := &ws.window[idx]
		if ev.At.Sub(entry.First) < d.cfg.Window {
			entry.Count++
			d.stats.Suppressed++
			return Emit{Wd: ev.Wd, Path: ev.Path, Kind: entry.Kind, Count: entry.Count}, false
		}
		ws.removeEntry(idx)
	}
	if kind == KindCreate || kind == KindDelete {
		opposite := KindDelete
		if kind == KindDelete {
			opposite = KindCreate
		}
		if idx := ws.findEntry(ev.Path, opposite); idx >= 0 {
			entry := &ws.window[idx]
			if ev.At.Sub(entry.First) < d.cfg.Window {
				entry.Kind = KindModify
				entry.Count++
				d.stats.Suppressed++
				return Emit{Wd: ev.Wd, Path: ev.Path, Kind: KindModify, Count: entry.Count}, false
			}
			ws.removeEntry(idx)
		}
	}
	if !ws.bucket.consume(ev.At, d.cfg) {
		ws.pending = append(ws.pending, ev)
		d.stats.Throttled++
		return Emit{}, false
	}
	if d.cfg.MaxWindow > 0 && len(ws.window) >= d.cfg.MaxWindow {
		ws.evictOldest()
		d.stats.Dropped++
	}
	ws.window = append(ws.window, WindowEntry{Path: ev.Path, Kind: kind, First: ev.At, Count: 1})
	d.stats.Emitted++
	return Emit{Wd: ev.Wd, Path: ev.Path, Kind: kind, Count: 1}, true
}

func (d *Deduper) recordHalfLocked(ev WatchEvent) {
	pair, ok := d.pairs[ev.Cookie]
	if !ok {
		pair = &renamePair{}
		d.pairs[ev.Cookie] = pair
	}
	half := renameHalf{set: true, wd: ev.Wd, path: ev.Path, at: ev.At}
	if ev.Mask&MaskMoveFrom != 0 {
		pair.from = half
	} else {
		pair.to = half
	}
}

// PairRename merges the two halves of one rename into a single emit.
func (d *Deduper) PairRename(cookie uint32, from, to string, at time.Time) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.retired[cookie] {
		return ErrCookieRetired
	}
	pair, ok := d.pairs[cookie]
	if !ok {
		return ErrPairUnknown
	}
	if !pair.from.set || !pair.to.set || pair.from.path != from || pair.to.path != to {
		return ErrPairMismatch
	}
	if at.Before(pair.from.at) || at.Before(pair.to.at) {
		return ErrPairOutOfOrder
	}
	d.renames = append(d.renames, Emit{Wd: pair.from.wd, Path: to, From: from, Kind: KindMoved, Count: 1})
	d.stats.Coalesced++
	delete(d.pairs, cookie)
	d.retired[cookie] = true
	return nil
}

// SweepExpired downgrades rename halves that waited longer than the grace period.
func (d *Deduper) SweepExpired(now time.Time) []Orphan {
	d.mu.Lock()
	defer d.mu.Unlock()

	cookies := make([]uint32, 0, len(d.pairs))
	for cookie := range d.pairs {
		cookies = append(cookies, cookie)
	}
	sort.Slice(cookies, func(i, j int) bool { return cookies[i] < cookies[j] })
	var orphans []Orphan
	for _, cookie := range cookies {
		pair := d.pairs[cookie]
		expired := (pair.from.set && now.Sub(pair.from.at) > d.cfg.RenameGrace) ||
			(pair.to.set && now.Sub(pair.to.at) > d.cfg.RenameGrace)
		if !expired {
			continue
		}
		if pair.from.set {
			orphans = append(orphans, Orphan{Wd: pair.from.wd, Cookie: cookie, Path: pair.from.path, Kind: KindDelete, ExpiredAt: now})
		}
		if pair.to.set {
			orphans = append(orphans, Orphan{Wd: pair.to.wd, Cookie: cookie, Path: pair.to.path, Kind: KindCreate, ExpiredAt: now})
		}
		delete(d.pairs, cookie)
	}
	return orphans
}

// MarkOverflow puts a watch into rescan mode after a queue overflow.
func (d *Deduper) MarkOverflow(wd int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.markOverflowLocked(wd)
	return nil
}

func (d *Deduper) markOverflowLocked(wd int) {
	d.watch(wd)
	d.rescan[wd] = true
}

// Pending returns the accounted but undispatched events of one watch.
func (d *Deduper) Pending(wd int) []WatchEvent {
	d.mu.Lock()
	defer d.mu.Unlock()
	ws, ok := d.watches[wd]
	if !ok {
		return nil
	}
	return append([]WatchEvent(nil), ws.pending...)
}

// Reset clears the accounting of one watch and leaves rescan mode.
func (d *Deduper) Reset(wd int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	ws, ok := d.watches[wd]
	if !ok {
		return ErrWatchUnknown
	}
	ws.pending = nil
	ws.window = nil
	delete(d.rescan, wd)
	ws.bucket = tokenBucket{tokens: d.cfg.Burst, primed: true}
	return nil
}

// Stats reports the cumulative counters.
func (d *Deduper) Stats() Stats {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stats
}

// Watches lists the registered watch descriptors in ascending order.
func (d *Deduper) Watches() []int {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]int, 0, len(d.watches))
	for wd := range d.watches {
		out = append(out, wd)
	}
	sort.Ints(out)
	return out
}

// Renames lists the emitted rename pairs in pairing order.
func (d *Deduper) Renames() []Emit {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Emit(nil), d.renames...)
}

// Snapshot captures the whole deduplicator state.
func (d *Deduper) Snapshot() State {
	d.mu.Lock()
	defer d.mu.Unlock()
	state := State{
		Windows: make(map[int][]WindowEntry),
		Pending: make(map[int][]WatchEvent),
		Stats:   d.stats,
	}
	for wd, ws := range d.watches {
		if len(ws.window) > 0 {
			state.Windows[wd] = append([]WindowEntry(nil), ws.window...)
		}
		if len(ws.pending) > 0 {
			state.Pending[wd] = append([]WatchEvent(nil), ws.pending...)
		}
	}
	for wd := range d.rescan {
		state.Rescan = append(state.Rescan, wd)
	}
	sort.Ints(state.Rescan)
	state.Renames = append([]Emit(nil), d.renames...)
	return state
}

// Restore replaces the deduplicator state with a snapshot.
func (d *Deduper) Restore(s State) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	st := s.Stats
	if st.Observed < 0 || st.Emitted < 0 || st.Suppressed < 0 ||
		st.Throttled < 0 || st.Dropped < 0 || st.Coalesced < 0 {
		return ErrStateInvalid
	}
	for _, entries := range s.Windows {
		for _, entry := range entries {
			switch entry.Kind {
			case KindCreate, KindDelete, KindModify:
			default:
				return ErrStateInvalid
			}
		}
	}

	watches := make(map[int]*watchState)
	rescan := make(map[int]bool)
	watchOf := func(wd int) *watchState {
		ws, ok := watches[wd]
		if !ok {
			// Token balances cannot be serialised; restored buckets start
			// empty so a migration never loosens the rate limit.
			ws = &watchState{bucket: tokenBucket{primed: true, last: time.Now()}}
			watches[wd] = ws
		}
		return ws
	}
	for wd, entries := range s.Windows {
		watchOf(wd).window = append([]WindowEntry(nil), entries...)
	}
	for wd, pending := range s.Pending {
		watchOf(wd).pending = append([]WatchEvent(nil), pending...)
	}
	for _, wd := range s.Rescan {
		watchOf(wd)
		rescan[wd] = true
	}
	for _, emit := range s.Renames {
		watchOf(emit.Wd)
	}
	d.watches = watches
	d.rescan = rescan
	d.pairs = make(map[uint32]*renamePair)
	d.retired = make(map[uint32]bool)
	d.renames = append([]Emit(nil), s.Renames...)
	d.stats = s.Stats
	return nil
}

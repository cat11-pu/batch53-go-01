package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

var (
	ErrInvalidInput       = errors.New("invalid input")
	ErrQuotaExceeded      = errors.New("project byte quota exceeded")
	ErrInodeExhausted     = errors.New("project inode quota exhausted")
	ErrUnknownReservation = errors.New("unknown reservation")
	ErrReservationClosed  = errors.New("reservation already closed")
	ErrUnknownPath        = errors.New("path not observed")
	ErrTooManyPending     = errors.New("too many pending reservations")
)

// ReservationState describes the lifecycle stage of one reservation.
type ReservationState int

const (
	ReservationPending ReservationState = iota
	ReservationCommitted
	ReservationReleased
)

// String returns the canonical name of the state.
func (s ReservationState) String() string {
	switch s {
	case ReservationPending:
		return "pending"
	case ReservationCommitted:
		return "committed"
	case ReservationReleased:
		return "released"
	default:
		return "unknown"
	}
}

// QuotaPolicy carries the default limits applied to projects.
type QuotaPolicy struct {
	DefaultBytes  int64
	DefaultInodes int
	MaxPending    int
	MaxObserved   int
}

// Reservation is one pending or committed quota hold.
type Reservation struct {
	ID      string
	Project string
	Path    string
	Bytes   int64
	Inodes  int
	State   ReservationState
}

// FileRef is the stat-derived identity of one observed file.
type FileRef struct {
	Dev    uint64
	Ino    uint64
	Path   string
	Size   int64
	Blocks int64
	Links  int
}

// Usage is the accounted usage of one project.
type Usage struct {
	Bytes          int64
	Inodes         int
	Files          int
	ReservedBytes  int64
	ReservedInodes int
	Pending        int
}

// QuotaStats counts accounting activity.
type QuotaStats struct {
	Reservations uint64
	Commits      uint64
	Releases     uint64
	Rejects      uint64
	Projects     int
}

type inodeKey struct {
	dev uint64
	ino uint64
}

type pathRecord struct {
	project string
	bytes   int64
	inodes  int
	files   int
}

type projectState struct {
	limitBytes     int64
	limitInodes    int
	usedBytes      int64
	usedInodes     int
	files          int
	reservedBytes  int64
	reservedInodes int
	pending        int
}

func (p *projectState) usage() Usage {
	return Usage{
		Bytes:          p.usedBytes,
		Inodes:         p.usedInodes,
		Files:          p.files,
		ReservedBytes:  p.reservedBytes,
		ReservedInodes: p.reservedInodes,
		Pending:        p.pending,
	}
}

// QuotaEscapeWatch enforces per-project byte and inode budgets.
type QuotaEscapeWatch struct {
	mu           sync.Mutex
	cfg          QuotaPolicy
	projects     map[string]*projectState
	reservations map[string]*Reservation
	paths        map[string]pathRecord
	inodes       map[string]map[inodeKey]int64
	pendingTotal int
	nextID       uint64
	stats        QuotaStats
}

// NewQuotaEscapeWatch builds a watch with the given policy.
func NewQuotaEscapeWatch(cfg QuotaPolicy) *QuotaEscapeWatch {
	return &QuotaEscapeWatch{
		cfg:          cfg,
		projects:     make(map[string]*projectState),
		reservations: make(map[string]*Reservation),
		paths:        make(map[string]pathRecord),
		inodes:       make(map[string]map[inodeKey]int64),
	}
}

// projectLocked returns the state of a project, creating it with the
// default limits from the policy when it does not exist yet.
func (w *QuotaEscapeWatch) projectLocked(name string) *projectState {
	p, ok := w.projects[name]
	if !ok {
		p = &projectState{
			limitBytes:  w.cfg.DefaultBytes,
			limitInodes: w.cfg.DefaultInodes,
		}
		w.projects[name] = p
	}
	return p
}

// Reserve books a pending quota hold for a new write.
func (w *QuotaEscapeWatch) Reserve(project, path string, bytes int64, inodes int) (Reservation, error) {
	if project == "" || path == "" || bytes < 0 || inodes < 0 {
		return Reservation{}, ErrInvalidInput
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cfg.MaxPending > 0 && w.pendingTotal >= w.cfg.MaxPending {
		w.stats.Rejects++
		return Reservation{}, ErrTooManyPending
	}
	p := w.projectLocked(project)
	if p.usedBytes+p.reservedBytes+bytes > p.limitBytes {
		w.stats.Rejects++
		return Reservation{}, ErrQuotaExceeded
	}
	if p.usedInodes+p.reservedInodes+inodes > p.limitInodes {
		w.stats.Rejects++
		return Reservation{}, ErrInodeExhausted
	}
	w.nextID++
	res := Reservation{
		ID:      fmt.Sprintf("rsv-%d", w.nextID),
		Project: project,
		Path:    path,
		Bytes:   bytes,
		Inodes:  inodes,
		State:   ReservationPending,
	}
	stored := res
	w.reservations[res.ID] = &stored
	p.reservedBytes += bytes
	p.reservedInodes += inodes
	p.pending++
	w.pendingTotal++
	w.stats.Reservations++
	return res, nil
}

// Commit turns a pending hold into accounted usage.
func (w *QuotaEscapeWatch) Commit(res Reservation, actualBytes int64, actualInodes int) error {
	if actualBytes < 0 || actualInodes < 0 {
		return ErrInvalidInput
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	stored, ok := w.reservations[res.ID]
	if !ok {
		return ErrUnknownReservation
	}
	if stored.State != ReservationPending {
		return ErrReservationClosed
	}
	p := w.projects[stored.Project]
	extraBytes := actualBytes - stored.Bytes
	extraInodes := actualInodes - stored.Inodes
	if extraBytes > 0 && p.usedBytes+p.reservedBytes+extraBytes > p.limitBytes {
		w.stats.Rejects++
		return ErrQuotaExceeded
	}
	if extraInodes > 0 && p.usedInodes+p.reservedInodes+extraInodes > p.limitInodes {
		w.stats.Rejects++
		return ErrInodeExhausted
	}
	p.usedBytes += actualBytes
	p.usedInodes += actualInodes
	p.reservedBytes -= stored.Bytes
	p.reservedInodes -= stored.Inodes
	p.pending--
	w.pendingTotal--
	stored.State = ReservationCommitted
	w.stats.Commits++
	return nil
}

// Release drops a pending hold and returns its quota.
func (w *QuotaEscapeWatch) Release(res Reservation) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	stored, ok := w.reservations[res.ID]
	if !ok {
		return ErrUnknownReservation
	}
	switch stored.State {
	case ReservationCommitted:
		return ErrReservationClosed
	case ReservationReleased:
		return nil
	}
	p := w.projects[stored.Project]
	p.reservedBytes -= stored.Bytes
	p.reservedInodes -= stored.Inodes
	p.pending--
	w.pendingTotal--
	stored.State = ReservationReleased
	w.stats.Releases++
	return nil
}

// Observe records one file identity reported by the filesystem driver.
func (w *QuotaEscapeWatch) Observe(project string, ref FileRef) (Usage, error) {
	if project == "" || ref.Path == "" || ref.Blocks < 0 || ref.Size < 0 {
		return Usage{}, ErrInvalidInput
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, seen := w.paths[ref.Path]; seen {
		return w.projects[project].usage(), nil
	}
	if w.cfg.MaxObserved > 0 && len(w.paths) >= w.cfg.MaxObserved {
		return Usage{}, ErrTooManyPending
	}
	p := w.projectLocked(project)
	rec := pathRecord{project: project, files: 1}
	projInodes, ok := w.inodes[project]
	if !ok {
		projInodes = make(map[inodeKey]int64)
		w.inodes[project] = projInodes
	}
	key := inodeKey{dev: ref.Dev, ino: ref.Ino}
	if _, seen := projInodes[key]; !seen {
		bytes := ref.Blocks * 512
		projInodes[key] = bytes
		p.usedBytes += bytes
		p.usedInodes++
		rec.bytes = bytes
		rec.inodes = 1
	}
	p.files++
	w.paths[ref.Path] = rec
	return p.usage(), nil
}

// Scan returns the accounted usage of one observed path.
func (w *QuotaEscapeWatch) Scan(path string) (Usage, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	rec, ok := w.paths[path]
	if !ok {
		return Usage{}, ErrUnknownPath
	}
	return Usage{Bytes: rec.bytes, Inodes: rec.inodes, Files: rec.files}, nil
}

// SetLimit overrides the byte and inode limits of a project.
func (w *QuotaEscapeWatch) SetLimit(project string, bytes int64, inodes int) error {
	if project == "" || bytes < 0 || inodes < 0 {
		return ErrInvalidInput
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.projectLocked(project)
	p.limitBytes = bytes
	p.limitInodes = inodes
	return nil
}

// Usage returns the current byte and inode usage of a project.
func (w *QuotaEscapeWatch) Usage(project string) (Usage, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p, ok := w.projects[project]
	if !ok {
		return Usage{}, nil
	}
	return p.usage(), nil
}

type snapshotProject struct {
	LimitBytes     int64 `json:"limitBytes"`
	LimitInodes    int   `json:"limitInodes"`
	UsedBytes      int64 `json:"usedBytes"`
	UsedInodes     int   `json:"usedInodes"`
	Files          int   `json:"files"`
	ReservedBytes  int64 `json:"reservedBytes"`
	ReservedInodes int   `json:"reservedInodes"`
	Pending        int   `json:"pending"`
}

type snapshotPath struct {
	Project string `json:"project"`
	Bytes   int64  `json:"bytes"`
	Inodes  int    `json:"inodes"`
	Files   int    `json:"files"`
}

type snapshotInode struct {
	Dev   uint64 `json:"dev"`
	Ino   uint64 `json:"ino"`
	Bytes int64  `json:"bytes"`
}

type snapshotState struct {
	Config       QuotaPolicy                `json:"config"`
	Projects     map[string]snapshotProject `json:"projects"`
	Reservations []Reservation              `json:"reservations"`
	Paths        map[string]snapshotPath    `json:"paths"`
	Inodes       map[string][]snapshotInode `json:"inodes"`
	PendingTotal int                        `json:"pendingTotal"`
	NextID       uint64                     `json:"nextId"`
	Stats        QuotaStats                 `json:"stats"`
}

// Snapshot serialises the whole accounting state.
func (w *QuotaEscapeWatch) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	snap := snapshotState{
		Config:       w.cfg,
		Projects:     make(map[string]snapshotProject, len(w.projects)),
		Reservations: make([]Reservation, 0, len(w.reservations)),
		Paths:        make(map[string]snapshotPath, len(w.paths)),
		Inodes:       make(map[string][]snapshotInode, len(w.inodes)),
		PendingTotal: w.pendingTotal,
		NextID:       w.nextID,
		Stats:        w.stats,
	}
	for name, p := range w.projects {
		snap.Projects[name] = snapshotProject{
			LimitBytes:     p.limitBytes,
			LimitInodes:    p.limitInodes,
			UsedBytes:      p.usedBytes,
			UsedInodes:     p.usedInodes,
			Files:          p.files,
			ReservedBytes:  p.reservedBytes,
			ReservedInodes: p.reservedInodes,
			Pending:        p.pending,
		}
	}
	for _, res := range w.reservations {
		snap.Reservations = append(snap.Reservations, *res)
	}
	for path, rec := range w.paths {
		snap.Paths[path] = snapshotPath{
			Project: rec.project,
			Bytes:   rec.bytes,
			Inodes:  rec.inodes,
			Files:   rec.files,
		}
	}
	for project, set := range w.inodes {
		list := make([]snapshotInode, 0, len(set))
		for key, bytes := range set {
			list = append(list, snapshotInode{Dev: key.dev, Ino: key.ino, Bytes: bytes})
		}
		snap.Inodes[project] = list
	}
	return json.Marshal(snap)
}

// Restore loads a previously captured state.
func (w *QuotaEscapeWatch) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidInput
	}
	var snap snapshotState
	if err := json.Unmarshal(data, &snap); err != nil {
		return fmt.Errorf("restore snapshot: %w", err)
	}
	projects := make(map[string]*projectState, len(snap.Projects))
	for name, sp := range snap.Projects {
		projects[name] = &projectState{
			limitBytes:     sp.LimitBytes,
			limitInodes:    sp.LimitInodes,
			usedBytes:      sp.UsedBytes,
			usedInodes:     sp.UsedInodes,
			files:          sp.Files,
			reservedBytes:  sp.ReservedBytes,
			reservedInodes: sp.ReservedInodes,
			pending:        sp.Pending,
		}
	}
	reservations := make(map[string]*Reservation, len(snap.Reservations))
	for _, res := range snap.Reservations {
		stored := res
		reservations[res.ID] = &stored
	}
	paths := make(map[string]pathRecord, len(snap.Paths))
	for path, sp := range snap.Paths {
		paths[path] = pathRecord{
			project: sp.Project,
			bytes:   sp.Bytes,
			inodes:  sp.Inodes,
			files:   sp.Files,
		}
	}
	inodes := make(map[string]map[inodeKey]int64, len(snap.Inodes))
	for project, list := range snap.Inodes {
		set := make(map[inodeKey]int64, len(list))
		for _, si := range list {
			set[inodeKey{dev: si.Dev, ino: si.Ino}] = si.Bytes
		}
		inodes[project] = set
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cfg = snap.Config
	w.projects = projects
	w.reservations = reservations
	w.paths = paths
	w.inodes = inodes
	w.pendingTotal = snap.PendingTotal
	w.nextID = snap.NextID
	w.stats = snap.Stats
	return nil
}

// Stats returns a copy of the counters.
func (w *QuotaEscapeWatch) Stats() QuotaStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	stats := w.stats
	stats.Projects = len(w.projects)
	return stats
}

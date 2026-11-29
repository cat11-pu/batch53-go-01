package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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
func (s ReservationState) String() string { return "" }

// QuotaPolicy carries the default limits applied to projects.
type QuotaPolicy struct {
	DefaultBytes  int64
	DefaultInodes int
	MaxPending    int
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

// QuotaEscapeWatch enforces per-project byte and inode budgets.
type QuotaEscapeWatch struct {
	cfg QuotaPolicy
}

// NewQuotaEscapeWatch builds a watch with the given policy.
func NewQuotaEscapeWatch(cfg QuotaPolicy) *QuotaEscapeWatch { return &QuotaEscapeWatch{cfg: cfg} }

// Reserve books a pending quota hold for a new write.
func (w *QuotaEscapeWatch) Reserve(project, path string, bytes int64, inodes int) (Reservation, error) {
	return Reservation{}, errNotImplemented
}

// Commit turns a pending hold into accounted usage.
func (w *QuotaEscapeWatch) Commit(res Reservation, actualBytes int64, actualInodes int) error {
	return errNotImplemented
}

// Release drops a pending hold and returns its quota.
func (w *QuotaEscapeWatch) Release(res Reservation) error { return errNotImplemented }

// Observe records one file identity reported by the filesystem driver.
func (w *QuotaEscapeWatch) Observe(project string, ref FileRef) (Usage, error) {
	return Usage{}, errNotImplemented
}

// Scan returns the accounted usage of one observed path.
func (w *QuotaEscapeWatch) Scan(path string) (Usage, error) { return Usage{}, errNotImplemented }

// SetLimit overrides the byte and inode limits of a project.
func (w *QuotaEscapeWatch) SetLimit(project string, bytes int64, inodes int) error {
	return errNotImplemented
}

// Usage returns the current byte and inode usage of a project.
func (w *QuotaEscapeWatch) Usage(project string) (Usage, error) {
	return Usage{}, errNotImplemented
}

// Snapshot serialises the whole accounting state.
func (w *QuotaEscapeWatch) Snapshot() ([]byte, error) { return nil, errNotImplemented }

// Restore loads a previously captured state.
func (w *QuotaEscapeWatch) Restore(data []byte) error { return errNotImplemented }

// Stats returns a copy of the counters.
func (w *QuotaEscapeWatch) Stats() QuotaStats { return QuotaStats{} }

package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the auditor.
var (
	ErrNoRoot          = errors.New("audit root is empty")
	ErrNoShards        = errors.New("no shards declared")
	ErrShardDuplicate  = errors.New("duplicate or empty shard name")
	ErrShardUnknown    = errors.New("shard not declared for the scan")
	ErrScanIDEmpty     = errors.New("scan id is empty")
	ErrScanExists      = errors.New("scan already started")
	ErrScanUnknown     = errors.New("scan unknown")
	ErrScanIncomplete  = errors.New("scan incomplete")
	ErrNotFinalized    = errors.New("scan not finalized")
	ErrPathOutsideRoot = errors.New("record path outside the audit root")
	ErrBadIdentity     = errors.New("device or inode is zero")
	ErrBadMode         = errors.New("mode bits out of range")
	ErrBadPath         = errors.New("path is not absolute")
	ErrExemptInvalid   = errors.New("exemption needs a reason")
	ErrExemptExpired   = errors.New("exemption deadline is not in the future")
	ErrStateInvalid    = errors.New("state invalid")
)

// Permission bits the audit looks at.
const (
	ModeSetuid     uint32 = 0o4000
	ModeSetgid     uint32 = 0o2000
	ModeSticky     uint32 = 0o1000
	ModeGroupWrite uint32 = 0o0020
	ModeWorldWrite uint32 = 0o0002
	ModePermMask   uint32 = 0o7777
)

// Finding classes.
const (
	ClassWorldWritableFile = "world_writable_file"
	ClassWorldWritableDir  = "world_writable_dir_no_sticky"
	ClassSetuidFile        = "setuid_file"
	ClassSetgidFile        = "setgid_file"
	ClassSetgidDir         = "setgid_dir"
)

// Change kinds reported by Drift.
const (
	ChangeAdded       = "added"
	ChangeRemoved     = "removed"
	ChangeModeChanged = "mode_changed"
	ChangeReplaced    = "replaced"
)

// ModeRecord is one scanned file or directory.
type ModeRecord struct {
	Path  string
	Mode  uint32
	Dev   uint64
	Ino   uint64
	IsDir bool
}

// Shard is the result set reported by one scanner.
type Shard struct {
	Name    string
	Records []ModeRecord
}

// Finding is one classified permission problem.
type Finding struct {
	Path     string
	Class    string
	Severity int
}

// PrefixStat aggregates the records below one prefix.
type PrefixStat struct {
	Prefix        string
	Files         int
	Dirs          int
	WorldWritable int
	Findings      int
}

// Change is one difference between two scans.
type Change struct {
	Path string
	Kind string
	Prev uint32
	Cur  uint32
}

// Report is the outcome of one finalized scan.
type Report struct {
	ScanID      string
	GeneratedAt time.Time
	Records     int
	Shards      int
	Findings    []Finding
	Top         []PrefixStat
	Truncated   bool
	Complete    bool
}

// Config bounds the report size.
type Config struct {
	MaxFindings int
	MaxPrefixes int
	Now         func() time.Time
}

// Exemption keeps one path out of the report until a deadline.
type Exemption struct {
	Until  time.Time
	Reason string
}

// ScanState is the portable form of one started scan.
type ScanState struct {
	ScanID   string
	Shards   []string
	Reported map[string][]ModeRecord
}

// State is the portable form of the auditor.
type State struct {
	Scans      []ScanState
	Reports    map[string]Report
	Exemptions map[string]Exemption
	Baseline   []ModeRecord
}

// Auditor classifies permission bits over a sharded file tree.
type Auditor struct {
	cfg Config
	mu  sync.Mutex
}

// NewAuditor creates an auditor with the given report limits.
func NewAuditor(cfg Config) *Auditor { return &Auditor{cfg: cfg} }

// Start opens a scan session with its expected shard names.
func (a *Auditor) Start(scanID string, shards []string) error { return errNotImplemented }

// Scan merges the records reported by the scanners of one scan.
func (a *Auditor) Scan(root string, shards []Shard) ([]ModeRecord, error) {
	return nil, errNotImplemented
}

// Classify derives the findings of one record from its mode bits.
func (a *Auditor) Classify(rec ModeRecord) ([]Finding, error) {
	return nil, errNotImplemented
}

// Exempt keeps one path out of reports until the given deadline.
func (a *Auditor) Exempt(path string, until time.Time, reason string) error {
	return errNotImplemented
}

// Exemption reports the deadline of one exemption.
func (a *Auditor) Exemption(path string) (time.Time, bool) { return time.Time{}, false }

// Aggregate counts the merged records below one prefix.
func (a *Auditor) Aggregate(prefix string) PrefixStat { return PrefixStat{} }

// Finalize turns a fully reported scan into a report.
func (a *Auditor) Finalize(scanID string) (Report, error) { return Report{}, errNotImplemented }

// Drift compares two record sets path by path.
func (a *Auditor) Drift(prev, cur []ModeRecord) []Change { return nil }

// LoadBaseline adopts the records of a finalized scan as the baseline.
func (a *Auditor) LoadBaseline(scanID string) error { return errNotImplemented }

// Baseline returns the loaded baseline records sorted by path.
func (a *Auditor) Baseline() []ModeRecord { return nil }

// Fetch returns a stored report.
func (a *Auditor) Fetch(scanID string) (Report, bool) { return Report{}, false }

// Snapshot captures the whole auditor state.
func (a *Auditor) Snapshot() State { return State{} }

// Restore replaces the auditor state with a snapshot.
func (a *Auditor) Restore(s State) error { return errNotImplemented }

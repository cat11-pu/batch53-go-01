// Package task routes core dumps of crashing processes: it picks a destination
// from the configured rules, writes a fixed header before any payload, and
// keeps per process, global and dedupe quotas.
package task

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Errors reported by the router.
var (
	ErrBadRule          = errors.New("rule is not usable")
	ErrDuplicateRule    = errors.New("rule already exists")
	ErrNoRoute          = errors.New("no default route configured")
	ErrRouteDisabled    = errors.New("route is disabled")
	ErrBadRoute         = errors.New("route kind is unknown")
	ErrBadRequest       = errors.New("request is not usable")
	ErrHeaderMissing    = errors.New("dump header was not written")
	ErrWriterClosed     = errors.New("dump writer is closed")
	ErrThrottled        = errors.New("dump throttled for this process")
	ErrDuplicateRequest = errors.New("process instance was already handled")
	ErrQuotaExceeded    = errors.New("process dump quota exceeded")
	ErrGlobalQuota      = errors.New("global dump quota exceeded")
	ErrBadSize          = errors.New("dump size is not positive")
	ErrBadDigest        = errors.New("digest is empty")
	ErrClosed           = errors.New("router is closed")
)

// Destination kinds a route can carry.
const (
	RouteFile = "file"
	RoutePipe = "pipe"
	RouteNone = "none"
)

// Reason values reported by Decide and Explain.
const (
	ReasonPrivileged = "privileged process"
	ReasonUIDRule    = "uid rule"
	ReasonCgroupRule = "cgroup rule"
	ReasonDefault    = "default"
)

// Config bounds the destinations and the quotas.
type Config struct {
	DefaultPath    string
	MaxPerProcess  int64
	MaxGlobal      int64
	ThrottleWindow time.Duration
	DedupeWindow   time.Duration
	MaxCopies      int
}

// DumpRequest is one crashing process asking for a destination.
type DumpRequest struct {
	PID        uint32
	UID        uint32
	StartTime  uint64
	Signal     int
	Exe        string
	Cgroup     string
	Privileged bool
	Size       int64
	At         time.Time
}

// Rule sends the dumps of one account or one cgroup to a destination.
type Rule struct {
	UID      uint32
	Cgroup   string
	Kind     string
	Path     string
	MaxBytes int64
}

// Route is the destination chosen for one request.
type Route struct {
	Kind   string
	Path   string
	Reason string
}

// Header is the fixed record written before the dump payload.
type Header struct {
	PID    uint32
	UID    uint32
	Signal int
	At     time.Time
}

// Writer is the destination handle of one dump.
type Writer interface {
	WriteHeader(h Header) error
	Write(p []byte) (int, error)
	Commit() error
	Abort() error
	Bytes() []byte
}

// Stats reports the router counters.
type Stats struct {
	Requests int
	Bytes    int64
	Rejected int
	Dropped  int
}

type ruleKey struct {
	uid    uint32
	cgroup string
}

type instanceKey struct {
	pid       uint32
	startTime uint64
}

// Router owns the rules and the quotas.
type Router struct {
	mu sync.Mutex

	cfg    Config
	rules  []Rule
	closed bool

	instances map[instanceKey]struct{}
	usage     map[uint32]int64
	throttle  map[uint32]time.Time
	dedupe    map[string][]time.Time
	stats     Stats
}

// NewRouter builds a router with the given bounds.
func NewRouter(cfg Config) *Router {
	return &Router{
		cfg:       cfg,
		instances: make(map[instanceKey]struct{}),
		usage:     make(map[uint32]int64),
		throttle:  make(map[uint32]time.Time),
		dedupe:    make(map[string][]time.Time),
	}
}

// Policy replaces the whole rule set, all or nothing.
func (r *Router) Policy(rules []Rule) error {
	seen := make(map[ruleKey]struct{}, len(rules))
	for _, rule := range rules {
		switch rule.Kind {
		case RouteFile:
			if rule.Path == "" {
				return ErrBadRule
			}
		case RoutePipe, RouteNone:
		default:
			return ErrBadRule
		}
		if rule.UID == 0 && rule.Cgroup == "" {
			return ErrBadRule
		}
		key := ruleKey{uid: rule.UID, cgroup: rule.Cgroup}
		if _, ok := seen[key]; ok {
			return ErrDuplicateRule
		}
		seen[key] = struct{}{}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrClosed
	}
	r.rules = append([]Rule(nil), rules...)
	return nil
}

// Decide picks the destination for one crashed process.
func (r *Router) Decide(req DumpRequest) (Route, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return Route{}, ErrClosed
	}
	return r.decideLocked(req)
}

func (r *Router) decideLocked(req DumpRequest) (Route, error) {
	if req.Privileged {
		return Route{Kind: RouteNone, Reason: ReasonPrivileged}, nil
	}
	for _, rule := range r.rules {
		if rule.UID != 0 && rule.UID == req.UID {
			return Route{Kind: rule.Kind, Path: rule.Path, Reason: ReasonUIDRule}, nil
		}
	}
	for _, rule := range r.rules {
		if rule.Cgroup != "" && rule.Cgroup == req.Cgroup {
			return Route{Kind: rule.Kind, Path: rule.Path, Reason: ReasonCgroupRule}, nil
		}
	}
	if r.cfg.DefaultPath == "" {
		return Route{}, ErrNoRoute
	}
	return Route{Kind: RouteFile, Path: r.cfg.DefaultPath, Reason: ReasonDefault}, nil
}

// OpenWriter opens the destination of one dump.
func (r *Router) OpenWriter(route Route) (Writer, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, ErrClosed
	}
	switch route.Kind {
	case RouteNone:
		return nil, ErrRouteDisabled
	case RouteFile:
		if route.Path == "" {
			return nil, ErrBadRoute
		}
	case RoutePipe:
	default:
		return nil, ErrBadRoute
	}
	return &dumpWriter{}, nil
}

// Throttle records one dump attempt and rejects a second one inside the window.
func (r *Router) Throttle(pid uint32, at time.Time) error {
	if pid == 0 {
		return ErrBadRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrClosed
	}
	if r.cfg.ThrottleWindow <= 0 {
		return nil
	}
	if last, ok := r.throttle[pid]; ok {
		if at.Sub(last) < r.cfg.ThrottleWindow {
			return ErrThrottled
		}
	}
	r.throttle[pid] = at
	return nil
}

// Dedupe reports whether one binary must be skipped inside the dedupe window.
func (r *Router) Dedupe(digest string, at time.Time) (bool, error) {
	if digest == "" {
		return false, ErrBadDigest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false, ErrClosed
	}

	records := r.dedupe[digest]
	kept := records[:0]
	for _, seenAt := range records {
		if at.Sub(seenAt) >= r.cfg.DedupeWindow {
			continue
		}
		kept = append(kept, seenAt)
	}
	if len(kept) >= r.cfg.MaxCopies {
		r.dedupe[digest] = kept
		r.stats.Dropped++
		return true, nil
	}
	r.dedupe[digest] = append(kept, at)
	return false, nil
}

// Record charges one handled dump against the quotas.
func (r *Router) Record(req DumpRequest, size int64) error {
	if req.PID == 0 {
		return ErrBadRequest
	}
	if size <= 0 {
		return ErrBadSize
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrClosed
	}

	key := instanceKey{pid: req.PID, startTime: req.StartTime}
	if _, ok := r.instances[key]; ok {
		return ErrDuplicateRequest
	}
	used := r.usage[req.PID]
	if exceedsLimit(used, size, r.cfg.MaxPerProcess) {
		r.stats.Rejected++
		return ErrQuotaExceeded
	}
	if exceedsLimit(r.stats.Bytes, size, r.cfg.MaxGlobal) {
		r.stats.Rejected++
		return ErrGlobalQuota
	}

	r.instances[key] = struct{}{}
	r.usage[req.PID] = used + size
	r.stats.Bytes += size
	r.stats.Requests++
	return nil
}

func exceedsLimit(used, size, limit int64) bool {
	if limit <= 0 || used > limit {
		return true
	}
	return size > limit-used
}

// Explain reports how one request would be routed without charging anything.
func (r *Router) Explain(req DumpRequest) string {
	r.mu.Lock()
	route, err := r.decideLocked(req)
	r.mu.Unlock()

	if err != nil {
		return fmt.Sprintf("pid=%d signal=%d route=none error=%v", req.PID, req.Signal, err)
	}
	if route.Path == "" {
		return fmt.Sprintf("pid=%d signal=%d route=%s reason=%s", req.PID, req.Signal, route.Kind, route.Reason)
	}
	return fmt.Sprintf("pid=%d signal=%d route=%s path=%s reason=%s", req.PID, req.Signal, route.Kind, route.Path, route.Reason)
}

// Usage reports the bytes recorded for one process.
func (r *Router) Usage(pid uint32) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.usage[pid]
}

// Stats reports the counters.
func (r *Router) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

// Reset clears rules, quotas, windows and counters.
func (r *Router) Reset() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrClosed
	}
	r.rules = nil
	r.instances = make(map[instanceKey]struct{})
	r.usage = make(map[uint32]int64)
	r.throttle = make(map[uint32]time.Time)
	r.dedupe = make(map[string][]time.Time)
	r.stats = Stats{}
	return nil
}

// Close seals the router against further changes.
func (r *Router) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	return nil
}

type dumpWriter struct {
	mu            sync.Mutex
	buf           []byte
	headerWritten bool
	closed        bool
}

func (w *dumpWriter) WriteHeader(h Header) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return ErrWriterClosed
	}
	if w.headerWritten {
		return ErrBadRequest
	}

	header := make([]byte, 20)
	binary.BigEndian.PutUint32(header[0:4], h.PID)
	binary.BigEndian.PutUint32(header[4:8], h.UID)
	binary.BigEndian.PutUint32(header[8:12], uint32(h.Signal))
	binary.BigEndian.PutUint64(header[12:20], uint64(h.At.UnixNano()))
	w.buf = append(w.buf, header...)
	w.headerWritten = true
	return nil
}

func (w *dumpWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, ErrWriterClosed
	}
	if !w.headerWritten {
		return 0, ErrHeaderMissing
	}
	w.buf = append(w.buf, p...)
	return len(p), nil
}

func (w *dumpWriter) Commit() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return ErrWriterClosed
	}
	if !w.headerWritten {
		return ErrHeaderMissing
	}
	w.closed = true
	return nil
}

func (w *dumpWriter) Abort() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return ErrWriterClosed
	}
	w.closed = true
	w.buf = nil
	return nil
}

func (w *dumpWriter) Bytes() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]byte(nil), w.buf...)
}

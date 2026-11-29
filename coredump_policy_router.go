// Package task routes core dumps of crashing processes: it picks a destination
// from the configured rules, writes a fixed header before any payload, and
// keeps per process, global and dedupe quotas.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that still needs to be written.
var errNotImplemented = errors.New("not implemented")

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

// Router owns the rules and the quotas.
type Router struct {
	cfg Config
}

// NewRouter builds a router with the given bounds.
func NewRouter(cfg Config) *Router { return &Router{cfg: cfg} }

// Policy replaces the whole rule set, all or nothing.
func (r *Router) Policy(rules []Rule) error { return errNotImplemented }

// Decide picks the destination for one crashed process.
func (r *Router) Decide(req DumpRequest) (Route, error) { return Route{}, errNotImplemented }

// OpenWriter opens the destination of one dump.
func (r *Router) OpenWriter(route Route) (Writer, error) { return nil, errNotImplemented }

// Throttle records one dump attempt and rejects a second one inside the window.
func (r *Router) Throttle(pid uint32, at time.Time) error { return errNotImplemented }

// Dedupe reports whether one binary must be skipped inside the dedupe window.
func (r *Router) Dedupe(digest string, at time.Time) (bool, error) { return false, errNotImplemented }

// Record charges one handled dump against the quotas.
func (r *Router) Record(req DumpRequest, size int64) error { return errNotImplemented }

// Explain reports how one request would be routed without charging anything.
func (r *Router) Explain(req DumpRequest) string { return "" }

// Usage reports the bytes recorded for one process.
func (r *Router) Usage(pid uint32) int64 { return 0 }

// Stats reports the counters.
func (r *Router) Stats() Stats { return Stats{} }

// Reset clears rules, quotas, windows and counters.
func (r *Router) Reset() error { return errNotImplemented }

// Close seals the router against further changes.
func (r *Router) Close() error { return errNotImplemented }

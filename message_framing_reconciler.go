package task

import (
	"errors"
	"io"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrIncompleteHead      = errors.New("incomplete head")
	ErrBadRequestLine      = errors.New("bad request line")
	ErrMalformedHeader     = errors.New("malformed header")
	ErrHeaderTooLarge      = errors.New("header too large")
	ErrMissingHost         = errors.New("missing host header")
	ErrDuplicateHost       = errors.New("duplicate host header")
	ErrUnsupportedEncoding = errors.New("unsupported transfer encoding")
	ErrConflictingFraming  = errors.New("conflicting framing")
	ErrNoBoundary          = errors.New("no message boundary")
	ErrStaleGeneration     = errors.New("stale connection generation")
	ErrClosedConn          = errors.New("connection closed")
	ErrShortBody           = errors.New("short body")
	ErrChunkTooLarge       = errors.New("chunk too large")
	ErrTooManyChunks       = errors.New("too many chunks")
	ErrStaleState          = errors.New("stale connection state")
)

// Decision is the framing conclusion for one inbound message.
type Decision string

const (
	DecisionDelimited Decision = "delimited"
	DecisionAmbiguous Decision = "ambiguous"
	DecisionReject    Decision = "reject"
)

// Framing carries the header facts that decide where one message ends.
type Framing struct {
	Method           string
	Path             string
	Host             string
	HeaderBytes      int
	ContentLength    int64
	TransferEncoding []string
	Chunked          bool
	Conflict         bool
	Decision         Decision
	Generation       uint64
}

// Policy controls how a Content-Length and Transfer-Encoding clash is settled.
type Policy struct {
	Strict        bool
	PreferChunked bool
}

// ConnState is a point-in-time copy of one connection's framing counters.
type ConnState struct {
	Generation uint64
	Drained    int64
	Closed     bool
}

// Option configures a Reconciler.
type Option func(*reconConfig)

type reconConfig struct {
	maxHeaderBytes int
	maxChunkBytes  int64
	maxChunks      int
}

// Reconciler parses inbound heads, settles framing and drains bodies.
type Reconciler struct {
	cfg reconConfig
}

// NewReconciler builds a reconciler with the supplied options applied.
func NewReconciler(opts ...Option) *Reconciler {
	return &Reconciler{}
}

// WithMaxHeaderBytes bounds the raw head size accepted by Parse.
func WithMaxHeaderBytes(n int) Option {
	return func(c *reconConfig) {}
}

// WithMaxChunkBytes bounds the payload of a single chunk.
func WithMaxChunkBytes(n int64) Option {
	return func(c *reconConfig) {}
}

// WithMaxChunks bounds how many chunks one body may carry.
func WithMaxChunks(n int) Option {
	return func(c *reconConfig) {}
}

// Parse turns a raw request head into a Framing bound to the current generation.
func (r *Reconciler) Parse(head []byte) (Framing, error) {
	return Framing{}, errNotImplemented
}

// Reconcile settles a head whose Content-Length and Transfer-Encoding disagree.
func (r *Reconciler) Reconcile(f Framing, pol Policy) (Framing, error) {
	return Framing{}, errNotImplemented
}

// Boundary reports how many body bytes follow a delimited head.
func (r *Reconciler) Boundary(f Framing) (int64, error) {
	return 0, errNotImplemented
}

// Drain reads exactly one framed message from src.
func (r *Reconciler) Drain(src io.Reader, f Framing) (int64, error) {
	return 0, errNotImplemented
}

// Verdict reports how the framing was classified.
func (r *Reconciler) Verdict(f Framing) (Decision, error) {
	return "", errNotImplemented
}

// Snapshot copies the connection counters.
func (r *Reconciler) Snapshot() (ConnState, error) {
	return ConnState{}, errNotImplemented
}

// Restore replaces the connection counters with a previous snapshot.
func (r *Reconciler) Restore(st ConnState) error {
	return errNotImplemented
}

// Close marks the connection as unusable for further framing work.
func (r *Reconciler) Close() error {
	return errNotImplemented
}

// Generation reports the current connection generation.
func (r *Reconciler) Generation() uint64 {
	return 0
}

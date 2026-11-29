package task

import (
	"errors"
	"io"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrEmptyRecord     = errors.New("empty record")
	ErrFieldOverLimit  = errors.New("field over limit")
	ErrRecordOverLimit = errors.New("record over limit")
	ErrQueueOverflow   = errors.New("queue overflow")
	ErrUnsupportedSink = errors.New("unsupported sink")
	ErrUnsupportedType = errors.New("unsupported type")
	ErrTruncLimit      = errors.New("truncate limit too small")
	ErrInvalidState    = errors.New("invalid writer state")
	ErrNilDestination  = errors.New("nil destination")
)

// TruncationMarker marks a value cut down by Truncate.
const TruncationMarker = "..."

// Sink names the output encoding target.
type Sink int

const (
	SinkJSON Sink = iota + 1
	SinkText
	SinkSyslog
)

// String returns the canonical name of the sink.
func (s Sink) String() string { return "" }

// LogRecord is one structured audit record.
type LogRecord struct {
	Seq    uint64
	Sink   Sink
	Fields map[string]any
}

// NewRecord validates and copies the given fields.
func NewRecord(fields map[string]any) (LogRecord, error) { return LogRecord{}, errNotImplemented }

// Encode renders a record as one line for the given sink.
func Encode(r LogRecord, sink Sink) ([]byte, error) { return nil, errNotImplemented }

// Sanitize normalises a single value for the given sink.
func Sanitize(v any, sink Sink) (any, error) { return nil, errNotImplemented }

// Truncate shortens string fields so each stays within max bytes.
func Truncate(r LogRecord, max int) (LogRecord, error) { return LogRecord{}, errNotImplemented }

// ParseSink maps a sink name to its constant.
func ParseSink(name string) (Sink, error) { return 0, errNotImplemented }

// WriterConfig carries the hard limits of a Writer.
type WriterConfig struct {
	MaxFieldBytes  int
	MaxRecordBytes int
	QueueDepth     int
}

// Option adjusts a WriterConfig at construction time.
type Option func(*WriterConfig)

// WithMaxFieldBytes sets the per-field byte limit.
func WithMaxFieldBytes(n int) Option { return func(*WriterConfig) {} }

// WithMaxRecordBytes sets the per-record byte limit.
func WithMaxRecordBytes(n int) Option { return func(*WriterConfig) {} }

// WithQueueDepth sets the pending queue length.
func WithQueueDepth(n int) Option { return func(*WriterConfig) {} }

// WriterState is the recoverable state of a Writer.
type WriterState struct {
	Seq           uint64
	Dropped       uint64
	Pending       int
	MaxFieldBytes int
}

// Writer appends encoded records to a destination in order.
type Writer struct {
	cfg WriterConfig
}

// NewWriter builds a Writer with the given limits.
func NewWriter(cfg WriterConfig, opts ...Option) *Writer { return &Writer{cfg: cfg} }

// Enqueue adds a record to the pending queue.
func (w *Writer) Enqueue(r LogRecord) error { return errNotImplemented }

// Flush writes all pending records to dst.
func (w *Writer) Flush(dst io.Writer) (int, error) { return 0, errNotImplemented }

// Write enqueues and flushes a single record.
func (w *Writer) Write(dst io.Writer, r LogRecord) (int, error) { return 0, errNotImplemented }

// Pending reports the number of queued records.
func (w *Writer) Pending() int { return 0 }

// Dropped reports how many records were dropped.
func (w *Writer) Dropped() uint64 { return 0 }

// Snapshot captures the current counters and limits.
func (w *Writer) Snapshot() (WriterState, error) { return WriterState{}, errNotImplemented }

// Restore loads a previously captured state.
func (w *Writer) Restore(st WriterState) error { return errNotImplemented }

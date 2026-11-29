package task

import (
	"encoding/hex"
	"errors"
	"io"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

var (
	ErrEmptyRecord     = errors.New("empty record")
	ErrFieldOverLimit  = errors.New("field over limit")
	ErrRecordOverLimit = errors.New("record over limit")
	ErrQueueOverflow   = errors.New("queue overflow")
	ErrUnsupportedSink = errors.New("unsupported sink")
	ErrUnsupportedType = errors.New("unsupported type")
	ErrTruncLimit      = errors.New("truncate limit too small")
	ErrInvalidState    = errors.New("invalid writer state")
	ErrNilDestination  = errors.New("nil destination")

	errMaxDepth = errors.New("maximum nesting depth exceeded")
)

// TruncationMarker marks a value cut down by Truncate.
const TruncationMarker = "..."

const (
	defaultMaxFieldBytes  = 64 * 1024
	defaultMaxRecordBytes = 1024 * 1024
	defaultQueueDepth     = 256
	maxNestingDepth       = 8
)

// Sink names the output encoding target.
type Sink int

const (
	SinkJSON Sink = iota + 1
	SinkText
	SinkSyslog
)

// String returns the canonical name of the sink.
func (s Sink) String() string {
	switch s {
	case SinkJSON:
		return "json"
	case SinkText:
		return "text"
	case SinkSyslog:
		return "syslog"
	default:
		return ""
	}
}

// LogRecord is one structured audit record.
type LogRecord struct {
	Seq    uint64
	Sink   Sink
	Fields map[string]any
}

// NewRecord validates and copies the given fields.
func NewRecord(fields map[string]any) (LogRecord, error) {
	if len(fields) == 0 {
		return LogRecord{}, ErrEmptyRecord
	}
	copied := make(map[string]any, len(fields))
	for k, v := range fields {
		copied[k] = v
	}
	return LogRecord{Sink: SinkJSON, Fields: copied}, nil
}

// Encode renders a record as one line for the given sink.
func Encode(r LogRecord, sink Sink) ([]byte, error) {
	if !validSink(sink) {
		return nil, ErrUnsupportedSink
	}
	if len(r.Fields) == 0 {
		return nil, ErrEmptyRecord
	}

	normalized, err := Sanitize(r.Fields, sink)
	if err != nil {
		return nil, err
	}
	fields := normalized.(map[string]any)

	var line []byte
	if sink == SinkJSON {
		line, err = appendJSONValue(line, fields)
	} else {
		line, err = appendTextValue(line, fields, sink)
	}
	if err != nil {
		return nil, err
	}
	line = append(line, '\n')
	return line, nil
}

// Sanitize normalises a single value for the given sink.
func Sanitize(v any, sink Sink) (any, error) {
	if !validSink(sink) {
		return nil, ErrUnsupportedSink
	}
	return sanitizeValue(v, sink, 0)
}

// Truncate shortens string fields so each stays within max bytes.
func Truncate(r LogRecord, max int) (LogRecord, error) {
	if max < len(TruncationMarker) {
		return LogRecord{}, ErrTruncLimit
	}

	out := LogRecord{Seq: r.Seq, Sink: r.Sink}
	out.Fields = make(map[string]any, len(r.Fields))
	for k, v := range r.Fields {
		out.Fields[k] = truncateValue(v, max)
	}
	return out, nil
}

// ParseSink maps a sink name to its constant.
func ParseSink(name string) (Sink, error) {
	switch strings.TrimSpace(name) {
	case "json":
		return SinkJSON, nil
	case "text":
		return SinkText, nil
	case "syslog":
		return SinkSyslog, nil
	default:
		return 0, ErrUnsupportedSink
	}
}

// WriterConfig carries the hard limits of a Writer.
type WriterConfig struct {
	MaxFieldBytes  int
	MaxRecordBytes int
	QueueDepth     int
}

// Option adjusts a WriterConfig at construction time.
type Option func(*WriterConfig)

// WithMaxFieldBytes sets the per-field byte limit.
func WithMaxFieldBytes(n int) Option {
	return func(cfg *WriterConfig) {
		cfg.MaxFieldBytes = n
	}
}

// WithMaxRecordBytes sets the per-record byte limit.
func WithMaxRecordBytes(n int) Option {
	return func(cfg *WriterConfig) {
		cfg.MaxRecordBytes = n
	}
}

// WithQueueDepth sets the pending queue length.
func WithQueueDepth(n int) Option {
	return func(cfg *WriterConfig) {
		cfg.QueueDepth = n
	}
}

// WriterState is the recoverable state of a Writer.
type WriterState struct {
	Seq           uint64
	Dropped       uint64
	Pending       int
	MaxFieldBytes int
}

type pendingRecord struct {
	seq  uint64
	line []byte
}

// Writer appends encoded records to a destination in order.
type Writer struct {
	mu sync.Mutex

	cfg WriterConfig

	queue      []pendingRecord
	pendingSeq map[uint64]struct{}
	seenSeq    map[uint64]struct{}
	lastSeq    uint64
	dropped    uint64
}

// NewWriter builds a Writer with the given limits.
func NewWriter(cfg WriterConfig, opts ...Option) *Writer {
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.MaxFieldBytes <= 0 {
		cfg.MaxFieldBytes = defaultMaxFieldBytes
	}
	if cfg.MaxRecordBytes <= 0 {
		cfg.MaxRecordBytes = defaultMaxRecordBytes
	}
	if cfg.QueueDepth <= 0 {
		cfg.QueueDepth = defaultQueueDepth
	}
	return &Writer{
		cfg:        cfg,
		pendingSeq: make(map[uint64]struct{}),
		seenSeq:    make(map[uint64]struct{}),
	}
}

// Enqueue adds a record to the pending queue.
func (w *Writer) Enqueue(r LogRecord) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.enqueueLocked(r)
}

// Flush writes all pending records to dst.
func (w *Writer) Flush(dst io.Writer) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.flushLocked(dst)
}

// Write enqueues and flushes a single record.
func (w *Writer) Write(dst io.Writer, r LogRecord) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if isNilWriter(dst) {
		return 0, ErrNilDestination
	}
	if w.isDuplicateLocked(r.Seq) {
		return 0, nil
	}
	if err := w.enqueueLocked(r); err != nil {
		return 0, err
	}
	return w.flushLocked(dst)
}

// Pending reports the number of queued records.
func (w *Writer) Pending() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.queue)
}

// Dropped reports how many records were dropped.
func (w *Writer) Dropped() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.dropped
}

// Snapshot captures the current counters and limits.
func (w *Writer) Snapshot() (WriterState, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return WriterState{
		Seq:           w.lastSeq,
		Dropped:       w.dropped,
		Pending:       len(w.queue),
		MaxFieldBytes: w.cfg.MaxFieldBytes,
	}, nil
}

// Restore loads a previously captured state.
func (w *Writer) Restore(st WriterState) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if st.Pending != 0 {
		return ErrInvalidState
	}

	w.queue = nil
	w.pendingSeq = make(map[uint64]struct{})
	w.seenSeq = make(map[uint64]struct{})
	if st.Seq != 0 {
		w.seenSeq[st.Seq] = struct{}{}
	}
	w.lastSeq = st.Seq
	w.dropped = st.Dropped
	w.cfg.MaxFieldBytes = st.MaxFieldBytes
	return nil
}

func (w *Writer) enqueueLocked(r LogRecord) error {
	if w.isDuplicateLocked(r.Seq) {
		return nil
	}
	if len(w.queue) >= w.cfg.QueueDepth {
		w.dropped++
		return ErrQueueOverflow
	}
	if err := checkFieldSizes(r.Fields, w.cfg.MaxFieldBytes, 0); err != nil {
		w.dropped++
		return err
	}

	sink := r.Sink
	if sink == 0 {
		sink = SinkJSON
	}
	line, err := Encode(r, sink)
	if err != nil {
		return err
	}
	if len(line) > w.cfg.MaxRecordBytes {
		w.dropped++
		return ErrRecordOverLimit
	}

	w.queue = append(w.queue, pendingRecord{seq: r.Seq, line: line})
	if r.Seq != 0 {
		w.pendingSeq[r.Seq] = struct{}{}
	}
	return nil
}

func (w *Writer) flushLocked(dst io.Writer) (int, error) {
	if isNilWriter(dst) {
		return 0, ErrNilDestination
	}

	written := 0
	consumed := 0
	var flushErr error
	for _, item := range w.queue {
		n, err := dst.Write(item.line)
		written += n
		if err != nil {
			flushErr = err
			break
		}
		if n != len(item.line) {
			flushErr = io.ErrShortWrite
			break
		}

		consumed++
		if item.seq != 0 {
			delete(w.pendingSeq, item.seq)
			w.seenSeq[item.seq] = struct{}{}
			if item.seq > w.lastSeq {
				w.lastSeq = item.seq
			}
		}
	}

	if consumed > 0 {
		w.queue = append([]pendingRecord(nil), w.queue[consumed:]...)
	}
	if written < 0 {
		written = 0
	}
	return written, flushErr
}

func (w *Writer) isDuplicateLocked(seq uint64) bool {
	if seq == 0 {
		return false
	}
	if _, ok := w.seenSeq[seq]; ok {
		return true
	}
	_, ok := w.pendingSeq[seq]
	return ok
}

func validSink(sink Sink) bool {
	return sink == SinkJSON || sink == SinkText || sink == SinkSyslog
}

func sanitizeValue(v any, sink Sink, depth int) (any, error) {
	if v == nil {
		return nil, nil
	}

	switch x := v.(type) {
	case string:
		return sanitizeString(x, sink), nil
	case []byte:
		return sanitizeString(string(x), sink), nil
	case []rune:
		return sanitizeRunes(x, sink), nil
	case bool:
		return x, nil
	case int:
		return x, nil
	case int8:
		return x, nil
	case int16:
		return x, nil
	case int32:
		return x, nil
	case int64:
		return x, nil
	case uint:
		return x, nil
	case uint8:
		return x, nil
	case uint16:
		return x, nil
	case uint32:
		return x, nil
	case uint64:
		return x, nil
	case uintptr:
		return x, nil
	case float32:
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return nil, ErrUnsupportedType
		}
		return x, nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, ErrUnsupportedType
		}
		return x, nil
	}

	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, nil
		}
		rv = rv.Elem()
	}

	switch rv.Kind() {
	case reflect.String:
		return sanitizeString(rv.String(), sink), nil
	case reflect.Bool:
		return rv.Bool(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return rv.Uint(), nil
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, ErrUnsupportedType
		}
		return f, nil
	case reflect.Map:
		if depth >= maxNestingDepth {
			return nil, errMaxDepth
		}
		if rv.Type().Key().Kind() != reflect.String {
			return nil, ErrUnsupportedType
		}
		out := make(map[string]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			key := sanitizeString(iter.Key().String(), sink)
			value, err := sanitizeValue(iter.Value().Interface(), sink, depth+1)
			if err != nil {
				return nil, err
			}
			out[key] = value
		}
		return out, nil
	case reflect.Slice, reflect.Array:
		if depth >= maxNestingDepth {
			return nil, errMaxDepth
		}
		out := make([]any, 0, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			value, err := sanitizeValue(rv.Index(i).Interface(), sink, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, value)
		}
		return out, nil
	default:
		return nil, ErrUnsupportedType
	}
}

func sanitizeRunes(runes []rune, sink Sink) string {
	var b strings.Builder
	for _, r := range runes {
		if r < 0 || r > utf8.MaxRune || (r >= 0xd800 && r <= 0xdfff) {
			r = utf8.RuneError
		}
		appendEscapedRune(&b, r, sink)
	}
	return b.String()
}

func sanitizeString(s string, sink Sink) string {
	if !utf8.ValidString(s) {
		s = repairUTF8(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		appendEscapedRune(&b, r, sink)
	}
	return b.String()
}

func repairUTF8(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r != utf8.RuneError || size != 1 {
			b.WriteString(s[i : i+size])
			i += size
			continue
		}

		if i+2 < len(s) && s[i] == 0xed && s[i+1] >= 0xa0 && s[i+1] <= 0xbf &&
			s[i+2] >= 0x80 && s[i+2] <= 0xbf {
			b.WriteRune(utf8.RuneError)
			i += 3
			continue
		}

		b.WriteRune(utf8.RuneError)
		i++
	}
	return b.String()
}

func appendEscapedRune(b *strings.Builder, r rune, sink Sink) {
	switch r {
	case '\\':
		b.WriteString(`\\`)
		return
	case '\r':
		b.WriteString(`\r`)
		return
	case '\n':
		b.WriteString(`\n`)
		return
	case '\t':
		b.WriteString(`\t`)
		return
	}

	if sink == SinkJSON {
		switch r {
		case '"':
			b.WriteString(`\"`)
			return
		case '\b':
			b.WriteString(`\b`)
			return
		case '\f':
			b.WriteString(`\f`)
			return
		}
	}

	if unicode.IsControl(r) {
		if sink == SinkSyslog && r <= 0xff {
			b.WriteString(`\x`)
			writeHexByte(b, byte(r))
		} else {
			writeUnicodeEscape(b, r)
		}
		return
	}
	b.WriteRune(r)
}

func writeHexByte(b *strings.Builder, v byte) {
	var buf [2]byte
	hex.Encode(buf[:], []byte{v})
	b.Write(buf[:])
}

func writeUnicodeEscape(b *strings.Builder, r rune) {
	if r <= 0xffff {
		b.WriteString(`\u`)
		var buf [4]byte
		hex.Encode(buf[:], []byte{byte(r >> 8), byte(r)})
		b.Write(buf[:])
		return
	}
	b.WriteString(`\U`)
	var buf [8]byte
	hex.Encode(buf[:], []byte{
		byte(r >> 24), byte(r >> 16), byte(r >> 8), byte(r),
	})
	b.Write(buf[:])
}

func appendJSONValue(dst []byte, v any) ([]byte, error) {
	switch x := v.(type) {
	case nil:
		return append(dst, "null"...), nil
	case string:
		dst = append(dst, '"')
		dst = append(dst, x...)
		dst = append(dst, '"')
		return dst, nil
	case bool:
		if x {
			return append(dst, "true"...), nil
		}
		return append(dst, "false"...), nil
	case int:
		return strconv.AppendInt(dst, int64(x), 10), nil
	case int8:
		return strconv.AppendInt(dst, int64(x), 10), nil
	case int16:
		return strconv.AppendInt(dst, int64(x), 10), nil
	case int32:
		return strconv.AppendInt(dst, int64(x), 10), nil
	case int64:
		return strconv.AppendInt(dst, x, 10), nil
	case uint:
		return strconv.AppendUint(dst, uint64(x), 10), nil
	case uint8:
		return strconv.AppendUint(dst, uint64(x), 10), nil
	case uint16:
		return strconv.AppendUint(dst, uint64(x), 10), nil
	case uint32:
		return strconv.AppendUint(dst, uint64(x), 10), nil
	case uint64:
		return strconv.AppendUint(dst, x, 10), nil
	case uintptr:
		return strconv.AppendUint(dst, uint64(x), 10), nil
	case float32:
		return strconv.AppendFloat(dst, float64(x), 'g', -1, 32), nil
	case float64:
		return strconv.AppendFloat(dst, x, 'g', -1, 64), nil
	case []any:
		dst = append(dst, '[')
		for i, item := range x {
			if i > 0 {
				dst = append(dst, ',')
			}
			var err error
			dst, err = appendJSONValue(dst, item)
			if err != nil {
				return nil, err
			}
		}
		return append(dst, ']'), nil
	case map[string]any:
		keys := make([]string, 0, len(x))
		for key := range x {
			keys = append(keys, key)
		}
		sort.Strings(keys)

		dst = append(dst, '{')
		for i, key := range keys {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = append(dst, '"')
			dst = append(dst, key...)
			dst = append(dst, '"', ':')
			var err error
			dst, err = appendJSONValue(dst, x[key])
			if err != nil {
				return nil, err
			}
		}
		return append(dst, '}'), nil
	default:
		return nil, ErrUnsupportedType
	}
}

func appendTextValue(dst []byte, fields map[string]any, sink Sink) ([]byte, error) {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for i, key := range keys {
		if i > 0 {
			dst = append(dst, ' ')
		}
		dst = append(dst, key...)
		dst = append(dst, '=')
		var err error
		dst, err = appendTextScalar(dst, fields[key], sink)
		if err != nil {
			return nil, err
		}
	}
	return dst, nil
}

func appendTextScalar(dst []byte, v any, sink Sink) ([]byte, error) {
	switch x := v.(type) {
	case nil:
		return append(dst, "null"...), nil
	case string:
		return append(dst, x...), nil
	case bool:
		if x {
			return append(dst, "true"...), nil
		}
		return append(dst, "false"...), nil
	case map[string]any:
		return appendNestedTextValue(dst, x, sink)
	case []any:
		return appendNestedTextValue(dst, x, sink)
	default:
		return appendJSONValue(dst, x)
	}
}

func appendNestedTextValue(dst []byte, v any, sink Sink) ([]byte, error) {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for key := range x {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		dst = append(dst, '{')
		for i, key := range keys {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = append(dst, key...)
			dst = append(dst, '=')
			var err error
			dst, err = appendNestedTextValue(dst, x[key], sink)
			if err != nil {
				return nil, err
			}
		}
		return append(dst, '}'), nil
	case []any:
		dst = append(dst, '[')
		for i, item := range x {
			if i > 0 {
				dst = append(dst, ',')
			}
			var err error
			dst, err = appendNestedTextValue(dst, item, sink)
			if err != nil {
				return nil, err
			}
		}
		return append(dst, ']'), nil
	case string:
		return append(dst, x...), nil
	default:
		return appendJSONValue(dst, x)
	}
}

func checkFieldSizes(v any, max int, depth int) error {
	if max <= 0 || v == nil {
		return nil
	}
	if depth > maxNestingDepth {
		return nil
	}

	switch x := v.(type) {
	case string:
		if len(repairUTF8IfNeeded(x)) > max {
			return ErrFieldOverLimit
		}
		return nil
	case []byte:
		if len(x) > max {
			return ErrFieldOverLimit
		}
		return nil
	case map[string]any:
		for key, value := range x {
			if len(repairUTF8IfNeeded(key)) > max {
				return ErrFieldOverLimit
			}
			if err := checkFieldSizes(value, max, depth+1); err != nil {
				return err
			}
		}
		return nil
	case []any:
		for _, value := range x {
			if err := checkFieldSizes(value, max, depth+1); err != nil {
				return err
			}
		}
		return nil
	}

	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.String:
		if len(repairUTF8IfNeeded(rv.String())) > max {
			return ErrFieldOverLimit
		}
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return nil
		}
		iter := rv.MapRange()
		for iter.Next() {
			if len(repairUTF8IfNeeded(iter.Key().String())) > max {
				return ErrFieldOverLimit
			}
			if err := checkFieldSizes(iter.Value().Interface(), max, depth+1); err != nil {
				return err
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < rv.Len(); i++ {
			if err := checkFieldSizes(rv.Index(i).Interface(), max, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func repairUTF8IfNeeded(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return repairUTF8(s)
}

func truncateValue(v any, max int) any {
	switch x := v.(type) {
	case string:
		return truncateString(x, max)
	case []string:
		out := make([]string, len(x))
		for i, item := range x {
			out[i] = truncateString(item, max)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = truncateValue(item, max)
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(x))
		for key, item := range x {
			out[key] = truncateString(item, max)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for key, item := range x {
			out[key] = truncateValue(item, max)
		}
		return out
	default:
		return v
	}
}

func truncateString(s string, max int) string {
	s = repairUTF8IfNeeded(s)
	if len(s) <= max {
		return s
	}

	keep := max - len(TruncationMarker)
	var b strings.Builder
	b.Grow(max)
	for _, r := range s {
		size := utf8.RuneLen(r)
		if size < 0 || b.Len()+size > keep {
			break
		}
		b.WriteRune(r)
	}
	b.WriteString(TruncationMarker)
	return b.String()
}

func isNilWriter(w io.Writer) bool {
	if w == nil {
		return true
	}
	rv := reflect.ValueOf(w)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}

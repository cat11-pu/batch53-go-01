package task

import (
	"bytes"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
)

var (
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

	errLineTooLong = errors.New("line too long")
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
	headerBytesSet bool
	chunkBytesSet  bool
	chunksSet      bool
}

// Reconciler parses inbound heads, settles framing and drains bodies.
type Reconciler struct {
	mu         sync.Mutex
	cfg        reconConfig
	generation uint64
	drained    int64
	closed     bool
}

// NewReconciler builds a reconciler with the supplied options applied.
func NewReconciler(opts ...Option) *Reconciler {
	r := &Reconciler{}
	for _, opt := range opts {
		if opt != nil {
			opt(&r.cfg)
		}
	}
	return r
}

// WithMaxHeaderBytes bounds the raw head size accepted by Parse.
func WithMaxHeaderBytes(n int) Option {
	return func(c *reconConfig) {
		if n < 0 {
			n = 0
		}
		c.maxHeaderBytes = n
		c.headerBytesSet = true
	}
}

// WithMaxChunkBytes bounds the payload of a single chunk.
func WithMaxChunkBytes(n int64) Option {
	return func(c *reconConfig) {
		if n < 0 {
			n = 0
		}
		c.maxChunkBytes = n
		c.chunkBytesSet = true
	}
}

// WithMaxChunks bounds how many chunks one body may carry.
func WithMaxChunks(n int) Option {
	return func(c *reconConfig) {
		if n < 0 {
			n = 0
		}
		c.maxChunks = n
		c.chunksSet = true
	}
}

// Parse turns a raw request head into a Framing bound to the current generation.
func (r *Reconciler) Parse(head []byte) (Framing, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return Framing{}, ErrClosedConn
	}
	if r.cfg.headerBytesSet && len(head) > r.cfg.maxHeaderBytes {
		r.closed = true
		return Framing{}, ErrHeaderTooLarge
	}

	headerEnd, lines, ok := splitHead(head)
	if !ok {
		return Framing{}, ErrIncompleteHead
	}
	if len(lines) == 0 {
		return Framing{}, ErrBadRequestLine
	}

	parts := strings.Fields(string(lines[0]))
	if len(parts) != 3 || (parts[2] != "HTTP/1.1" && parts[2] != "HTTP/1.0") {
		return Framing{}, ErrBadRequestLine
	}

	var (
		host      string
		hostSeen  bool
		hasCL     bool
		clValue   int64
		clSeen    bool
		hasTE     bool
		encodings []string
	)

	for _, rawLine := range lines[1:] {
		line := string(rawLine)
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			return Framing{}, ErrMalformedHeader
		}
		name := line[:colon]
		value := strings.TrimSpace(line[colon+1:])
		if name == "" || strings.TrimSpace(name) != name || strings.ContainsAny(name, " \t") {
			return Framing{}, ErrMalformedHeader
		}

		switch strings.ToLower(name) {
		case "host":
			if hostSeen {
				return Framing{}, ErrDuplicateHost
			}
			hostSeen = true
			host = value
		case "content-length":
			n, err := parseContentLength(value)
			if err != nil {
				return Framing{}, ErrMalformedHeader
			}
			if clSeen && n != clValue {
				return Framing{}, ErrMalformedHeader
			}
			hasCL = true
			clSeen = true
			clValue = n
		case "transfer-encoding":
			hasTE = true
			for _, part := range strings.Split(value, ",") {
				encodings = append(encodings, strings.ToLower(strings.TrimSpace(part)))
			}
		}
	}

	if !hostSeen || host == "" {
		return Framing{}, ErrMissingHost
	}

	f := Framing{
		Method:      parts[0],
		Path:        parts[1],
		Host:        host,
		HeaderBytes: headerEnd,
		Generation:  r.generation,
	}

	if hasTE {
		f.TransferEncoding = append([]string(nil), encodings...)
		if len(encodings) == 0 || encodings[len(encodings)-1] != "chunked" {
			return Framing{}, ErrUnsupportedEncoding
		}
		f.Chunked = true
	}

	switch {
	case hasCL && hasTE:
		f.ContentLength = clValue
		f.Conflict = true
		f.Decision = DecisionAmbiguous
	case hasTE:
		f.ContentLength = -1
		f.Decision = DecisionDelimited
	case hasCL:
		f.ContentLength = clValue
		f.Decision = DecisionDelimited
	default:
		f.Decision = DecisionAmbiguous
	}

	return f, nil
}

// Reconcile settles a head whose Content-Length and Transfer-Encoding disagree.
func (r *Reconciler) Reconcile(f Framing, pol Policy) (Framing, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return f, ErrClosedConn
	}

	out := f
	if !out.Conflict {
		if out.Chunked {
			out.ContentLength = -1
			out.Decision = DecisionDelimited
		} else if hasDeclaredContentLength(out) {
			out.Decision = DecisionDelimited
		} else {
			out.Decision = DecisionAmbiguous
		}
		return out, nil
	}

	if pol.Strict {
		out.Decision = DecisionReject
		return out, ErrConflictingFraming
	}

	out.Conflict = false
	out.Decision = DecisionDelimited
	if pol.PreferChunked {
		out.Chunked = true
		out.ContentLength = -1
	} else {
		out.Chunked = false
	}
	return out, nil
}

// Boundary reports how many body bytes follow a delimited head.
func (r *Reconciler) Boundary(f Framing) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return 0, ErrClosedConn
	}
	if f.Generation != r.generation {
		return 0, ErrStaleGeneration
	}
	return boundaryFor(f)
}

// Drain reads exactly one framed message from src.
func (r *Reconciler) Drain(src io.Reader, f Framing) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return 0, ErrClosedConn
	}
	if f.Generation != r.generation {
		return 0, ErrStaleGeneration
	}
	if src == nil {
		return 0, ErrShortBody
	}

	n, chunked, err := classifyBoundary(f)
	if err != nil {
		return 0, err
	}

	var drained int64
	if chunked {
		drained, err = r.drainChunked(src)
	} else {
		drained, err = drainFixed(src, n)
	}
	r.drained += drained
	if err != nil {
		return drained, err
	}
	r.generation++
	return drained, nil
}

// Verdict reports how the framing was classified.
func (r *Reconciler) Verdict(f Framing) (Decision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return "", ErrClosedConn
	}
	if f.Generation != r.generation {
		return "", ErrStaleGeneration
	}

	if f.Decision == DecisionReject {
		return DecisionReject, nil
	}
	if f.Conflict {
		return DecisionAmbiguous, nil
	}
	if f.Chunked || hasDeclaredContentLength(f) {
		return DecisionDelimited, nil
	}
	return DecisionAmbiguous, nil
}

// Snapshot copies the connection counters.
func (r *Reconciler) Snapshot() (ConnState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	return ConnState{
		Generation: r.generation,
		Drained:    r.drained,
		Closed:     r.closed,
	}, nil
}

// Restore replaces the connection counters with a previous snapshot.
func (r *Reconciler) Restore(st ConnState) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if st.Generation > r.generation {
		return ErrStaleState
	}
	if r.closed && !st.Closed {
		return ErrClosedConn
	}

	r.generation = st.Generation
	r.drained = st.Drained
	r.closed = st.Closed
	return nil
}

// Close marks the connection as unusable for further framing work.
func (r *Reconciler) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.closed = true
	return nil
}

// Generation reports the current connection generation.
func (r *Reconciler) Generation() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.generation
}

func splitHead(head []byte) (int, [][]byte, bool) {
	var lines [][]byte
	lineStart := 0
	for lineStart <= len(head) {
		rel := bytes.IndexByte(head[lineStart:], '\n')
		if rel < 0 {
			return 0, nil, false
		}
		lineEnd := lineStart + rel
		line := head[lineStart:lineEnd]
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		if len(line) == 0 {
			return lineEnd + 1, lines, true
		}
		lines = append(lines, line)
		lineStart = lineEnd + 1
	}
	return 0, nil, false
}

func parseContentLength(value string) (int64, error) {
	if value == "" {
		return 0, ErrMalformedHeader
	}
	for _, ch := range value {
		if ch < '0' || ch > '9' {
			return 0, ErrMalformedHeader
		}
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n < 0 {
		return 0, ErrMalformedHeader
	}
	return n, nil
}

func hasDeclaredContentLength(f Framing) bool {
	if f.ContentLength > 0 {
		return true
	}
	return f.ContentLength == 0 && f.Decision == DecisionDelimited && !f.Conflict && !f.Chunked
}

func boundaryFor(f Framing) (int64, error) {
	n, chunked, err := classifyBoundary(f)
	if err != nil {
		return 0, err
	}
	if chunked {
		return -1, nil
	}
	return n, nil
}

func classifyBoundary(f Framing) (int64, bool, error) {
	if f.Conflict {
		return 0, false, ErrConflictingFraming
	}
	if f.Chunked {
		return -1, true, nil
	}
	if hasDeclaredContentLength(f) {
		return f.ContentLength, false, nil
	}
	return 0, false, ErrNoBoundary
}

func drainFixed(src io.Reader, n int64) (int64, error) {
	if n < 0 {
		return 0, ErrNoBoundary
	}
	read, err := readN(src, n)
	if err != nil || read < n {
		return read, ErrShortBody
	}
	return read, nil
}

func (r *Reconciler) drainChunked(src io.Reader) (int64, error) {
	var total int64
	chunks := 0

	for {
		line, err := readLine(src)
		if err != nil {
			if errors.Is(err, errLineTooLong) {
				return total, ErrMalformedHeader
			}
			return total, ErrShortBody
		}

		size, err := parseChunkSize(line)
		if err != nil {
			return total, err
		}
		if size == 0 {
			if err := consumeTrailers(src); err != nil {
				return total, err
			}
			return total, nil
		}

		if r.cfg.chunkBytesSet && size > r.cfg.maxChunkBytes {
			r.closed = true
			return total, ErrChunkTooLarge
		}
		if r.cfg.chunksSet && chunks+1 > r.cfg.maxChunks {
			r.closed = true
			return total, ErrTooManyChunks
		}
		chunks++

		read, err := readN(src, size)
		total += read
		if err != nil || read < size {
			return total, ErrShortBody
		}
		if err := consumeChunkTerminator(src); err != nil {
			return total, err
		}
	}
}

func parseChunkSize(line string) (int64, error) {
	sizePart := line
	if semicolon := strings.IndexByte(sizePart, ';'); semicolon >= 0 {
		sizePart = sizePart[:semicolon]
	}
	sizePart = strings.TrimSpace(sizePart)
	if sizePart == "" {
		return 0, ErrMalformedHeader
	}
	for _, ch := range sizePart {
		if !isHexDigit(ch) {
			return 0, ErrMalformedHeader
		}
	}
	size, err := strconv.ParseInt(sizePart, 16, 64)
	if err != nil || size < 0 {
		return 0, ErrMalformedHeader
	}
	return size, nil
}

func isHexDigit(ch rune) bool {
	return (ch >= '0' && ch <= '9') ||
		(ch >= 'a' && ch <= 'f') ||
		(ch >= 'A' && ch <= 'F')
}

func consumeChunkTerminator(src io.Reader) error {
	first, err := readOne(src)
	if err != nil {
		return ErrShortBody
	}
	switch first {
	case '\n':
		return nil
	case '\r':
		second, err := readOne(src)
		if err != nil {
			return ErrShortBody
		}
		if second != '\n' {
			return ErrMalformedHeader
		}
		return nil
	default:
		return ErrMalformedHeader
	}
}

func consumeTrailers(src io.Reader) error {
	for {
		line, err := readLine(src)
		if err != nil {
			if errors.Is(err, errLineTooLong) {
				return ErrMalformedHeader
			}
			return ErrShortBody
		}
		if line == "" {
			return nil
		}
		if strings.IndexByte(line, ':') < 0 {
			return ErrMalformedHeader
		}
	}
}

func readOne(src io.Reader) (byte, error) {
	var b [1]byte
	for i := 0; i < 100; i++ {
		n, err := src.Read(b[:])
		if n > 0 {
			return b[0], nil
		}
		if err != nil {
			return 0, err
		}
	}
	return 0, io.ErrNoProgress
}

func readN(src io.Reader, n int64) (int64, error) {
	if n <= 0 {
		return 0, nil
	}

	buf := make([]byte, 32*1024)
	var total int64
	emptyReads := 0

	for total < n {
		want := n - total
		if want > int64(len(buf)) {
			want = int64(len(buf))
		}
		read, err := src.Read(buf[:int(want)])
		if read > 0 {
			total += int64(read)
			emptyReads = 0
		} else if err == nil {
			emptyReads++
			if emptyReads >= 100 {
				return total, io.ErrNoProgress
			}
		}
		if err != nil {
			if total >= n {
				return total, nil
			}
			return total, err
		}
	}
	return total, nil
}

func readLine(src io.Reader) (string, error) {
	const maxLineBytes = 64 * 1024

	var buf []byte
	emptyReads := 0
	for {
		var b [1]byte
		read, err := src.Read(b[:])
		if read > 0 {
			emptyReads = 0
			if b[0] == '\n' {
				if len(buf) > 0 && buf[len(buf)-1] == '\r' {
					buf = buf[:len(buf)-1]
				}
				return string(buf), nil
			}
			buf = append(buf, b[0])
			if len(buf) > maxLineBytes {
				return "", errLineTooLong
			}
		} else if err == nil {
			emptyReads++
			if emptyReads >= 100 {
				return "", io.ErrNoProgress
			}
		}
		if err != nil {
			return "", err
		}
	}
}

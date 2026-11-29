package task

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-21"
)

func TestNewRecordCopiesFields(t *testing.T) {
	src := map[string]any{"b": "x", "a": 1}
	r, err := impl.NewRecord(src)
	if err != nil {
		t.Fatalf("NewRecord: %v", err)
	}
	src["a"] = 99
	src["c"] = "late"
	if len(r.Fields) != 2 {
		t.Fatalf("fields must be copied: want 2, got %d", len(r.Fields))
	}
	if r.Fields["a"] != 1 {
		t.Fatalf("field a changed with caller map: got %v", r.Fields["a"])
	}
	if r.Sink != impl.SinkJSON {
		t.Fatalf("default sink: want %v, got %v", impl.SinkJSON, r.Sink)
	}
}

func TestNewRecordRejectsEmptyFields(t *testing.T) {
	if _, err := impl.NewRecord(map[string]any{}); !errors.Is(err, impl.ErrEmptyRecord) {
		t.Fatalf("want ErrEmptyRecord, got %v", err)
	}
}

func TestEncodeJSONSortedKeys(t *testing.T) {
	r, err := impl.NewRecord(map[string]any{"b": "x", "a": 1})
	if err != nil {
		t.Fatalf("NewRecord: %v", err)
	}
	line, err := impl.Encode(r, impl.SinkJSON)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if want := "{\"a\":1,\"b\":\"x\"}\n"; string(line) != want {
		t.Fatalf("want %q, got %q", want, string(line))
	}
}

func TestEncodeTextEscapesNewline(t *testing.T) {
	r, err := impl.NewRecord(map[string]any{"msg": "a\nb"})
	if err != nil {
		t.Fatalf("NewRecord: %v", err)
	}
	line, err := impl.Encode(r, impl.SinkText)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	text := string(line)
	if !strings.HasSuffix(text, "\n") {
		t.Fatalf("line must end with a newline: %q", text)
	}
	if strings.Count(text, "\n") != 1 {
		t.Fatalf("line must contain exactly one newline: %q", text)
	}
	body := strings.TrimSuffix(text, "\n")
	if strings.ContainsAny(body, "\r\t") {
		t.Fatalf("body must not contain raw control bytes: %q", body)
	}
	if !strings.Contains(body, `a\nb`) {
		t.Fatalf("newline must be escaped in place: %q", body)
	}
}

func TestEncodeRejectsUnsupportedSink(t *testing.T) {
	r, err := impl.NewRecord(map[string]any{"a": "b"})
	if err != nil {
		t.Fatalf("NewRecord: %v", err)
	}
	if _, err := impl.Encode(r, impl.Sink(9)); !errors.Is(err, impl.ErrUnsupportedSink) {
		t.Fatalf("want ErrUnsupportedSink, got %v", err)
	}
}

func TestParseSinkNames(t *testing.T) {
	cases := []struct {
		name string
		want impl.Sink
	}{
		{"json", impl.SinkJSON},
		{"text", impl.SinkText},
		{"syslog", impl.SinkSyslog},
	}
	for _, c := range cases {
		got, err := impl.ParseSink(c.name)
		if err != nil {
			t.Fatalf("ParseSink(%q): %v", c.name, err)
		}
		if got != c.want {
			t.Fatalf("ParseSink(%q): want %v, got %v", c.name, c.want, got)
		}
	}
	if _, err := impl.ParseSink("csv"); !errors.Is(err, impl.ErrUnsupportedSink) {
		t.Fatalf("ParseSink(csv): want ErrUnsupportedSink, got %v", err)
	}
}

func TestTruncateKeepsLimitAndMarker(t *testing.T) {
	r, err := impl.NewRecord(map[string]any{"msg": "0123456789ABCDEF"})
	if err != nil {
		t.Fatalf("NewRecord: %v", err)
	}
	out, err := impl.Truncate(r, 10)
	if err != nil {
		t.Fatalf("Truncate: %v", err)
	}
	got, ok := out.Fields["msg"].(string)
	if !ok {
		t.Fatalf("truncated field must stay a string: %T", out.Fields["msg"])
	}
	if want := "0123456" + impl.TruncationMarker; got != want {
		t.Fatalf("want %q, got %q", want, got)
	}
	if len(got) > 10 {
		t.Fatalf("truncated value exceeds limit: %d bytes", len(got))
	}
}

func TestTruncateRejectsTinyMax(t *testing.T) {
	r, err := impl.NewRecord(map[string]any{"msg": "abcdef"})
	if err != nil {
		t.Fatalf("NewRecord: %v", err)
	}
	if _, err := impl.Truncate(r, 2); !errors.Is(err, impl.ErrTruncLimit) {
		t.Fatalf("want ErrTruncLimit, got %v", err)
	}
}

func TestSanitizeEscapesControlChars(t *testing.T) {
	v, err := impl.Sanitize("a\x00b", impl.SinkJSON)
	if err != nil {
		t.Fatalf("Sanitize: %v", err)
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("sanitized value must stay a string: %T", v)
	}
	if want := `a\u0000b`; s != want {
		t.Fatalf("want %q, got %q", want, s)
	}
}

func TestSanitizeRejectsUnsupportedType(t *testing.T) {
	if _, err := impl.Sanitize(make(chan int), impl.SinkJSON); !errors.Is(err, impl.ErrUnsupportedType) {
		t.Fatalf("want ErrUnsupportedType, got %v", err)
	}
}

func TestWriterRejectsOverLimitField(t *testing.T) {
	w := impl.NewWriter(impl.WriterConfig{}, impl.WithMaxFieldBytes(4))
	r, err := impl.NewRecord(map[string]any{"msg": "abcdefgh"})
	if err != nil {
		t.Fatalf("NewRecord: %v", err)
	}
	if err := w.Enqueue(r); !errors.Is(err, impl.ErrFieldOverLimit) {
		t.Fatalf("want ErrFieldOverLimit, got %v", err)
	}
	if w.Pending() != 0 {
		t.Fatalf("rejected record must not be queued: pending=%d", w.Pending())
	}
}

func TestWriterQueueOverflowDropsRecord(t *testing.T) {
	w := impl.NewWriter(impl.WriterConfig{QueueDepth: 1})
	first, err := impl.NewRecord(map[string]any{"a": "1"})
	if err != nil {
		t.Fatalf("NewRecord: %v", err)
	}
	first.Seq = 1
	second, err := impl.NewRecord(map[string]any{"a": "2"})
	if err != nil {
		t.Fatalf("NewRecord: %v", err)
	}
	second.Seq = 2
	if err := w.Enqueue(first); err != nil {
		t.Fatalf("first enqueue: %v", err)
	}
	if err := w.Enqueue(second); !errors.Is(err, impl.ErrQueueOverflow) {
		t.Fatalf("want ErrQueueOverflow, got %v", err)
	}
	if w.Pending() != 1 {
		t.Fatalf("pending: want 1, got %d", w.Pending())
	}
	if w.Dropped() != 1 {
		t.Fatalf("dropped: want 1, got %d", w.Dropped())
	}
}

func TestWriterFlushOrderAndSnapshot(t *testing.T) {
	w := impl.NewWriter(impl.WriterConfig{QueueDepth: 4})
	var buf bytes.Buffer
	for i := 1; i <= 3; i++ {
		r, err := impl.NewRecord(map[string]any{"n": i})
		if err != nil {
			t.Fatalf("NewRecord %d: %v", i, err)
		}
		r.Seq = uint64(i)
		n, err := w.Write(&buf, r)
		if err != nil {
			t.Fatalf("Write %d: %v", i, err)
		}
		if n <= 0 {
			t.Fatalf("Write %d: want positive byte count, got %d", i, n)
		}
	}
	lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("want 3 lines, got %d: %q", len(lines), buf.String())
	}
	want := []string{`{"n":1}`, `{"n":2}`, `{"n":3}`}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("line %d: want %q, got %q", i, want[i], lines[i])
		}
	}
	st, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if st.Seq != 3 || st.Pending != 0 || st.Dropped != 0 {
		t.Fatalf("unexpected snapshot: %+v", st)
	}
	w2 := impl.NewWriter(impl.WriterConfig{QueueDepth: 4})
	if err := w2.Restore(st); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	st2, err := w2.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after restore: %v", err)
	}
	if st2 != st {
		t.Fatalf("restored state mismatch: want %+v, got %+v", st, st2)
	}
}

func TestWriterDedupesRetriedSeq(t *testing.T) {
	w := impl.NewWriter(impl.WriterConfig{QueueDepth: 2})
	r, err := impl.NewRecord(map[string]any{"a": "retry"})
	if err != nil {
		t.Fatalf("NewRecord: %v", err)
	}
	r.Seq = 5
	var buf bytes.Buffer
	n, err := w.Write(&buf, r)
	if err != nil {
		t.Fatalf("first Write: %v", err)
	}
	if n <= 0 {
		t.Fatalf("first Write: want positive bytes, got %d", n)
	}
	again, err := w.Write(&buf, r)
	if err != nil {
		t.Fatalf("retried Write: %v", err)
	}
	if again != 0 {
		t.Fatalf("retried Write: want 0 bytes, got %d", again)
	}
	if strings.Count(buf.String(), "\n") != 1 {
		t.Fatalf("retry must not duplicate the line: %q", buf.String())
	}
}

func TestWriterConcurrentAppendKeepsLinesIntact(t *testing.T) {
	w := impl.NewWriter(impl.WriterConfig{QueueDepth: 64})
	var buf bytes.Buffer
	const n = 32
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r, err := impl.NewRecord(map[string]any{"n": i})
			if err != nil {
				errs[i] = err
				return
			}
			r.Seq = uint64(i + 1)
			_, errs[i] = w.Write(&buf, r)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: %v", i, err)
		}
	}
	text := strings.TrimSuffix(buf.String(), "\n")
	if text == "" {
		t.Fatalf("no output written")
	}
	lines := strings.Split(text, "\n")
	if len(lines) != n {
		t.Fatalf("want %d lines, got %d", n, len(lines))
	}
	seen := make(map[string]bool, n)
	for _, ln := range lines {
		if !strings.HasPrefix(ln, "{") || !strings.HasSuffix(ln, "}") {
			t.Fatalf("torn line: %q", ln)
		}
		seen[ln] = true
	}
	if len(seen) != n {
		t.Fatalf("want %d distinct lines, got %d", n, len(seen))
	}
}

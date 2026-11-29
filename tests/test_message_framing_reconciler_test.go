package task

import (
	"errors"
	"strings"
	"testing"

	impl "gsb/batch53-go-safety-b-12"
)

func headWith(extra ...string) []byte {
	lines := []string{"POST /upload HTTP/1.1", "Host: api.example.com"}
	lines = append(lines, extra...)
	return []byte(strings.Join(lines, "\r\n") + "\r\n\r\n")
}

func TestParseSingleContentLength(t *testing.T) {
	r := impl.NewReconciler()
	head := headWith("Content-Length: 5")
	f, err := r.Parse(head)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if f.Method != "POST" {
		t.Fatalf("want method POST, got %q", f.Method)
	}
	if f.Path != "/upload" {
		t.Fatalf("want path /upload, got %q", f.Path)
	}
	if f.ContentLength != 5 {
		t.Fatalf("want content length 5, got %d", f.ContentLength)
	}
	if f.Chunked {
		t.Fatalf("want not chunked")
	}
	if f.HeaderBytes != len(head) {
		t.Fatalf("want header bytes %d, got %d", len(head), f.HeaderBytes)
	}
}

func TestParseMissingHostRejected(t *testing.T) {
	r := impl.NewReconciler()
	_, err := r.Parse([]byte("GET / HTTP/1.1\r\n\r\n"))
	if !errors.Is(err, impl.ErrMissingHost) {
		t.Fatalf("want ErrMissingHost, got %v", err)
	}
}

func TestParseConflictingContentLengthRejected(t *testing.T) {
	r := impl.NewReconciler()
	_, err := r.Parse(headWith("Content-Length: 5", "Content-Length: 6"))
	if !errors.Is(err, impl.ErrMalformedHeader) {
		t.Fatalf("want ErrMalformedHeader, got %v", err)
	}
}

func TestParseHeaderTooLarge(t *testing.T) {
	r := impl.NewReconciler(impl.WithMaxHeaderBytes(64))
	head := headWith("X-Pad: " + strings.Repeat("a", 60))
	_, err := r.Parse(head)
	if !errors.Is(err, impl.ErrHeaderTooLarge) {
		t.Fatalf("want ErrHeaderTooLarge, got %v", err)
	}
}

func TestBoundaryChunkedUnknown(t *testing.T) {
	r := impl.NewReconciler()
	f, err := r.Parse(headWith("Transfer-Encoding: chunked"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !f.Chunked {
		t.Fatalf("want chunked framing")
	}
	if f.ContentLength != -1 {
		t.Fatalf("want content length -1, got %d", f.ContentLength)
	}
	n, err := r.Boundary(f)
	if err != nil {
		t.Fatalf("boundary: %v", err)
	}
	if n != -1 {
		t.Fatalf("want -1 for chunked framing, got %d", n)
	}
}

func TestReconcileRejectsCLTEConflict(t *testing.T) {
	r := impl.NewReconciler()
	f, err := r.Parse(headWith("Content-Length: 5", "Transfer-Encoding: chunked"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !f.Conflict {
		t.Fatalf("want conflict flagged")
	}
	out, err := r.Reconcile(f, impl.Policy{Strict: true})
	if !errors.Is(err, impl.ErrConflictingFraming) {
		t.Fatalf("want ErrConflictingFraming, got %v", err)
	}
	if out.Decision != impl.DecisionReject {
		t.Fatalf("want decision reject, got %q", out.Decision)
	}
}

func TestBoundaryFromContentLength(t *testing.T) {
	r := impl.NewReconciler()
	f, err := r.Parse(headWith("Content-Length: 5"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	n, err := r.Boundary(f)
	if err != nil {
		t.Fatalf("boundary: %v", err)
	}
	if n != 5 {
		t.Fatalf("want 5, got %d", n)
	}
}

func TestDrainContentLengthBody(t *testing.T) {
	r := impl.NewReconciler()
	f, err := r.Parse(headWith("Content-Length: 5"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	n, err := r.Drain(strings.NewReader("hello"), f)
	if err != nil {
		t.Fatalf("drain: %v", err)
	}
	if n != 5 {
		t.Fatalf("want 5 bytes, got %d", n)
	}
}

func TestDrainShortBodyFails(t *testing.T) {
	r := impl.NewReconciler()
	f, err := r.Parse(headWith("Content-Length: 5"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	n, err := r.Drain(strings.NewReader("abc"), f)
	if !errors.Is(err, impl.ErrShortBody) {
		t.Fatalf("want ErrShortBody, got %v", err)
	}
	if n != 3 {
		t.Fatalf("want 3 bytes read, got %d", n)
	}
}

func TestDrainChunkedBody(t *testing.T) {
	r := impl.NewReconciler()
	f, err := r.Parse(headWith("Transfer-Encoding: chunked"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	n, err := r.Drain(strings.NewReader("5\r\nhello\r\n0\r\n\r\n"), f)
	if err != nil {
		t.Fatalf("drain: %v", err)
	}
	if n != 5 {
		t.Fatalf("want 5 decoded bytes, got %d", n)
	}
}

func TestDrainChunkTooLarge(t *testing.T) {
	r := impl.NewReconciler(impl.WithMaxChunkBytes(2))
	f, err := r.Parse(headWith("Transfer-Encoding: chunked"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, err := r.Drain(strings.NewReader("5\r\nhello\r\n0\r\n\r\n"), f); !errors.Is(err, impl.ErrChunkTooLarge) {
		t.Fatalf("want ErrChunkTooLarge, got %v", err)
	}
}

func TestVerdictDelimited(t *testing.T) {
	r := impl.NewReconciler()
	f, err := r.Parse(headWith("Content-Length: 5"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	d, err := r.Verdict(f)
	if err != nil {
		t.Fatalf("verdict: %v", err)
	}
	if d != impl.DecisionDelimited {
		t.Fatalf("want delimited, got %q", d)
	}
}

func TestDrainRejectsStaleGeneration(t *testing.T) {
	r := impl.NewReconciler()
	f, err := r.Parse(headWith("Content-Length: 5"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, err := r.Drain(strings.NewReader("hello"), f); err != nil {
		t.Fatalf("first drain: %v", err)
	}
	if _, err := r.Drain(strings.NewReader("hello"), f); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("want ErrStaleGeneration, got %v", err)
	}
}

func TestDrainConcurrentSerialized(t *testing.T) {
	r := impl.NewReconciler()
	f, err := r.Parse(headWith("Content-Length: 5"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	const workers = 16
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		go func() {
			_, err := r.Drain(strings.NewReader("hello"), f)
			errs <- err
		}()
	}
	success, stale := 0, 0
	for i := 0; i < workers; i++ {
		switch err := <-errs; {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrStaleGeneration):
			stale++
		default:
			t.Fatalf("unexpected drain error: %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("want exactly 1 success, got %d", success)
	}
	if stale != workers-1 {
		t.Fatalf("want %d stale rejections, got %d", workers-1, stale)
	}
}

func TestSnapshotRestoreGeneration(t *testing.T) {
	r := impl.NewReconciler()
	f, err := r.Parse(headWith("Content-Length: 5"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	st, err := r.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if _, err := r.Drain(strings.NewReader("hello"), f); err != nil {
		t.Fatalf("drain: %v", err)
	}
	if err := r.Restore(st); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := r.Generation(); got != st.Generation {
		t.Fatalf("want generation %d after restore, got %d", st.Generation, got)
	}
	if _, err := r.Drain(strings.NewReader("hello"), f); err != nil {
		t.Fatalf("drain after restore: %v", err)
	}
}

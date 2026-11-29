package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-safety-b-11"
)

func TestIssueReturnsUniqueNonce(t *testing.T) {
	l := impl.NewNonceLedger(impl.WithCapacity(8))
	a, err := l.Issue("req-1")
	if err != nil {
		t.Fatalf("issue a: %v", err)
	}
	b, err := l.Issue("req-1")
	if err != nil {
		t.Fatalf("issue b: %v", err)
	}
	if a.Value == "" || b.Value == "" {
		t.Fatalf("want non-empty values, got %q and %q", a.Value, b.Value)
	}
	if a.Value == b.Value {
		t.Fatalf("want distinct values, both %q", a.Value)
	}
	if a.ReqID != "req-1" {
		t.Fatalf("want req id req-1, got %q", a.ReqID)
	}
	if a.State != impl.StateIssued {
		t.Fatalf("want state issued, got %q", a.State)
	}
}

func TestIssueRejectsEmptyRequestID(t *testing.T) {
	l := impl.NewNonceLedger()
	if _, err := l.Issue(""); !errors.Is(err, impl.ErrBadRequest) {
		t.Fatalf("want ErrBadRequest, got %v", err)
	}
}

func TestMarkRecordsSelector(t *testing.T) {
	l := impl.NewNonceLedger()
	n, err := l.Issue("req-2")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	marked, err := l.Mark(n, "inline-1")
	if err != nil {
		t.Fatalf("mark: %v", err)
	}
	if marked.State != impl.StateMarked {
		t.Fatalf("want state marked, got %q", marked.State)
	}
	if marked.Marker != "inline-1" {
		t.Fatalf("want marker inline-1, got %q", marked.Marker)
	}
	if marked.Value != n.Value {
		t.Fatalf("mark changed value: %q -> %q", n.Value, marked.Value)
	}
}

func TestMarkRejectsEmptySelector(t *testing.T) {
	l := impl.NewNonceLedger()
	n, err := l.Issue("req-3")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, err := l.Mark(n, ""); !errors.Is(err, impl.ErrBadSelector) {
		t.Fatalf("want ErrBadSelector, got %v", err)
	}
}

func TestMarkAfterConsumeFails(t *testing.T) {
	l := impl.NewNonceLedger()
	n, err := l.Issue("req-4")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, err := l.Consume(n); err != nil {
		t.Fatalf("consume: %v", err)
	}
	if _, err := l.Mark(n, "inline-2"); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("want ErrInvalidState, got %v", err)
	}
}

func TestConsumeAllowsOnce(t *testing.T) {
	l := impl.NewNonceLedger()
	n, err := l.Issue("req-5")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	v, err := l.Consume(n)
	if err != nil {
		t.Fatalf("first consume: %v", err)
	}
	if !v.Allowed {
		t.Fatalf("want allowed, got %+v", v)
	}
}

func TestConsumeReplayReturnsRecordedVerdict(t *testing.T) {
	l := impl.NewNonceLedger()
	n, err := l.Issue("req-6")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	first, err := l.Consume(n)
	if err != nil {
		t.Fatalf("first consume: %v", err)
	}
	second, err := l.Consume(n)
	if !errors.Is(err, impl.ErrNonceReused) {
		t.Fatalf("want ErrNonceReused, got %v", err)
	}
	if second != first {
		t.Fatalf("want recorded verdict %+v, got %+v", first, second)
	}
}

func TestConsumeUnknownRejected(t *testing.T) {
	l := impl.NewNonceLedger()
	v, err := l.Consume(impl.Nonce{Value: "not-registered"})
	if !errors.Is(err, impl.ErrUnknownNonce) {
		t.Fatalf("want ErrUnknownNonce, got %v", err)
	}
	if v.Allowed {
		t.Fatalf("want rejected, got %+v", v)
	}
}

func TestConsumeConcurrentOnlyOneSucceeds(t *testing.T) {
	l := impl.NewNonceLedger()
	n, err := l.Issue("req-7")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	const workers = 16
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		go func() {
			_, err := l.Consume(n)
			errs <- err
		}()
	}
	success, reuse := 0, 0
	for i := 0; i < workers; i++ {
		switch err := <-errs; {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrNonceReused):
			reuse++
		default:
			t.Fatalf("unexpected consume error: %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("want exactly 1 success, got %d", success)
	}
	if reuse != workers-1 {
		t.Fatalf("want %d replays, got %d", workers-1, reuse)
	}
}

func TestHeaderBuildsNonceDirective(t *testing.T) {
	l := impl.NewNonceLedger()
	n, err := l.Issue("req-8")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	h, err := l.Header(n)
	if err != nil {
		t.Fatalf("header: %v", err)
	}
	want := "script-src 'nonce-" + n.Value + "'"
	if h != want {
		t.Fatalf("want %q, got %q", want, h)
	}
}

func TestHeaderUnknownNonceFails(t *testing.T) {
	l := impl.NewNonceLedger()
	if _, err := l.Header(impl.Nonce{Value: "never-issued"}); !errors.Is(err, impl.ErrUnknownNonce) {
		t.Fatalf("want ErrUnknownNonce, got %v", err)
	}
}

func TestAuditFindsInlineNonce(t *testing.T) {
	l := impl.NewNonceLedger()
	n, err := l.Issue("req-9")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	body := `<html><script nonce="` + n.Value + `">go()</script></html>`
	v, err := l.Audit(body, n)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if !v.Allowed {
		t.Fatalf("want allowed, got %+v", v)
	}
	if v.Count != 1 {
		t.Fatalf("want count 1, got %d", v.Count)
	}
}

func TestAuditRejectsBodyWithoutNonce(t *testing.T) {
	l := impl.NewNonceLedger()
	n, err := l.Issue("req-10")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	v, err := l.Audit(`<html><script nonce="other">go()</script></html>`, n)
	if !errors.Is(err, impl.ErrNonceMismatch) {
		t.Fatalf("want ErrNonceMismatch, got %v", err)
	}
	if v.Allowed {
		t.Fatalf("want rejected, got %+v", v)
	}
}

func TestCapacityEvictsOldest(t *testing.T) {
	l := impl.NewNonceLedger(impl.WithCapacity(2))
	first, err := l.Issue("req-11")
	if err != nil {
		t.Fatalf("issue first: %v", err)
	}
	if _, err := l.Issue("req-12"); err != nil {
		t.Fatalf("issue second: %v", err)
	}
	third, err := l.Issue("req-13")
	if err != nil {
		t.Fatalf("issue third: %v", err)
	}
	if _, err := l.Consume(first); !errors.Is(err, impl.ErrUnknownNonce) {
		t.Fatalf("want evicted nonce unknown, got %v", err)
	}
	if _, err := l.Consume(third); err != nil {
		t.Fatalf("newest nonce must stay usable, got %v", err)
	}
}

func TestSnapshotRestoreDropsLaterNonces(t *testing.T) {
	l := impl.NewNonceLedger()
	kept, err := l.Issue("req-14")
	if err != nil {
		t.Fatalf("issue kept: %v", err)
	}
	st, err := l.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	later, err := l.Issue("req-15")
	if err != nil {
		t.Fatalf("issue later: %v", err)
	}
	if err := l.Restore(st); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := l.Consume(later); !errors.Is(err, impl.ErrUnknownNonce) {
		t.Fatalf("want later nonce dropped, got %v", err)
	}
	if _, err := l.Consume(kept); err != nil {
		t.Fatalf("want kept nonce usable, got %v", err)
	}
}

package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-08"
)

func newGuard() *impl.Guard {
	return impl.NewGuard(impl.Config{SegmentSize: 4, MaxSegments: 8, MaxEvidence: 4})
}

func TestAppendFirstRecordFields(t *testing.T) {
	g := newGuard()
	anchor, err := g.Append(impl.Record{Tenant: "t1", Payload: "boot", At: time.Unix(100, 0)})
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	if anchor.Seq != 1 {
		t.Fatalf("want seq 1, got %d", anchor.Seq)
	}
	if anchor.PrevHash != "" {
		t.Fatalf("first record must have empty prev hash, got %q", anchor.PrevHash)
	}
	if anchor.Hash == "" || anchor.Segment == "" || anchor.Tenant != "t1" {
		t.Fatalf("incomplete anchor: %+v", anchor)
	}
	head, ok := g.Head("t1")
	if !ok || head.Seq != 1 || head.Hash != anchor.Hash {
		t.Fatalf("head mismatch: %+v ok=%v", head, ok)
	}
}

func TestAppendLinksPrevHash(t *testing.T) {
	g := newGuard()
	first, err := g.Append(impl.Record{Tenant: "t1", Payload: "a", At: time.Unix(100, 0)})
	if err != nil {
		t.Fatalf("first append: %v", err)
	}
	second, err := g.Append(impl.Record{Tenant: "t1", Payload: "b", At: time.Unix(101, 0)})
	if err != nil {
		t.Fatalf("second append: %v", err)
	}
	if second.Seq != 2 {
		t.Fatalf("want seq 2, got %d", second.Seq)
	}
	if second.PrevHash != first.Hash {
		t.Fatalf("want prev %q, got %q", first.Hash, second.PrevHash)
	}
	if second.Hash == first.Hash {
		t.Fatalf("hash did not change between records")
	}
}

func TestAppendRejectsEmptyTenant(t *testing.T) {
	g := newGuard()
	if _, err := g.Append(impl.Record{Tenant: "", Payload: "x"}); !errors.Is(err, impl.ErrInvalidRecord) {
		t.Fatalf("want ErrInvalidRecord, got %v", err)
	}
}

func TestTenantsHaveIndependentChains(t *testing.T) {
	g := newGuard()
	a, err := g.Append(impl.Record{Tenant: "alpha", Payload: "x", At: time.Unix(100, 0)})
	if err != nil {
		t.Fatalf("append alpha: %v", err)
	}
	b, err := g.Append(impl.Record{Tenant: "beta", Payload: "x", At: time.Unix(100, 0)})
	if err != nil {
		t.Fatalf("append beta: %v", err)
	}
	if a.Seq != 1 || b.Seq != 1 {
		t.Fatalf("tenants must not share seq: %d/%d", a.Seq, b.Seq)
	}
	if a.Hash == b.Hash {
		t.Fatalf("different tenants produced identical hash")
	}
	if a.Segment == b.Segment {
		t.Fatalf("tenants must not share segments: %q", a.Segment)
	}
}

func TestObserveSameAnchorIsIdempotent(t *testing.T) {
	g := newGuard()
	anchor, err := g.Append(impl.Record{Tenant: "t1", Payload: "a", At: time.Unix(100, 0)})
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := g.Observe(anchor); err != nil {
		t.Fatalf("observe same anchor: %v", err)
	}
	if g.Forked("t1") {
		t.Fatalf("same anchor must not be a fork")
	}
	head, ok := g.Head("t1")
	if !ok || head.Seq != 1 {
		t.Fatalf("head changed after idempotent observe: %+v", head)
	}
}

func TestObserveForkQuarantinesAndBlocks(t *testing.T) {
	g := newGuard()
	anchor, err := g.Append(impl.Record{Tenant: "t1", Payload: "a", At: time.Unix(100, 0)})
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	foreign := impl.ChainAnchor{
		Tenant:   "t1",
		Seq:      anchor.Seq,
		PrevHash: "peer-prev",
		Hash:     "peer-hash",
		Segment:  "peer-1",
	}
	if err := g.Observe(foreign); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if !g.Forked("t1") {
		t.Fatalf("fork not flagged")
	}
	if _, err := g.Append(impl.Record{Tenant: "t1", Payload: "b", At: time.Unix(101, 0)}); !errors.Is(err, impl.ErrTenantForked) {
		t.Fatalf("want ErrTenantForked, got %v", err)
	}
	if v, err := g.VerifySegment(anchor.Segment); err != nil || v != impl.VerdictQuarantined {
		t.Fatalf("local segment: want quarantined, got %v err=%v", v, err)
	}
	if v, err := g.VerifySegment("peer-1"); err != nil || v != impl.VerdictQuarantined {
		t.Fatalf("peer segment: want quarantined, got %v err=%v", v, err)
	}
}

func TestVerifySegmentStates(t *testing.T) {
	g := newGuard()
	anchor, err := g.Append(impl.Record{Tenant: "t1", Payload: "a", At: time.Unix(100, 0)})
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	if v, err := g.VerifySegment(anchor.Segment); err != nil || v != impl.VerdictHealthy {
		t.Fatalf("want healthy, got %v err=%v", v, err)
	}
	if _, err := g.VerifySegment("missing"); !errors.Is(err, impl.ErrUnknownSegment) {
		t.Fatalf("want ErrUnknownSegment, got %v", err)
	}
}

func TestQuarantineIsIdempotent(t *testing.T) {
	g := newGuard()
	anchor, err := g.Append(impl.Record{Tenant: "t1", Payload: "a", At: time.Unix(100, 0)})
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := g.Quarantine(anchor.Segment, "suspect"); err != nil {
		t.Fatalf("quarantine: %v", err)
	}
	if err := g.Quarantine(anchor.Segment, "suspect again"); err != nil {
		t.Fatalf("second quarantine: %v", err)
	}
	if v, err := g.VerifySegment(anchor.Segment); err != nil || v != impl.VerdictQuarantined {
		t.Fatalf("want quarantined, got %v err=%v", v, err)
	}
	if _, err := g.Append(impl.Record{Tenant: "t1", Payload: "b", At: time.Unix(101, 0)}); err != nil {
		t.Fatalf("manual quarantine must not block writes: %v", err)
	}
}

func TestEvidenceReturnsOrderedRecords(t *testing.T) {
	g := newGuard()
	seg := impl.SegmentID("")
	for i := 0; i < 3; i++ {
		anchor, err := g.Append(impl.Record{Tenant: "t1", Payload: fmt.Sprintf("p%d", i), At: time.Unix(int64(100+i), 0)})
		if err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
		if i == 0 {
			seg = anchor.Segment
		}
	}
	records, err := g.Evidence(seg)
	if err != nil {
		t.Fatalf("evidence: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("want 3 records, got %d", len(records))
	}
	for i, rec := range records {
		if rec.Payload != fmt.Sprintf("p%d", i) {
			t.Fatalf("record %d out of order: %+v", i, rec)
		}
	}
}

func TestResolveForkReleasesTenant(t *testing.T) {
	g := newGuard()
	anchor, err := g.Append(impl.Record{Tenant: "t1", Payload: "a", At: time.Unix(100, 0)})
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	foreign := impl.ChainAnchor{
		Tenant:   "t1",
		Seq:      anchor.Seq,
		PrevHash: "peer-prev",
		Hash:     "peer-hash",
		Segment:  "peer-1",
	}
	if err := g.Observe(foreign); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if err := g.ResolveFork(anchor.Seq, anchor.Segment); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if g.Forked("t1") {
		t.Fatalf("fork still open after resolve")
	}
	if v, err := g.VerifySegment(anchor.Segment); err != nil || v != impl.VerdictHealthy {
		t.Fatalf("winner: want healthy, got %v err=%v", v, err)
	}
	if v, err := g.VerifySegment("peer-1"); err != nil || v != impl.VerdictForkLoser {
		t.Fatalf("loser: want fork loser, got %v err=%v", v, err)
	}
	next, err := g.Append(impl.Record{Tenant: "t1", Payload: "b", At: time.Unix(101, 0)})
	if err != nil {
		t.Fatalf("append after resolve: %v", err)
	}
	if next.Seq != 2 {
		t.Fatalf("want seq 2, got %d", next.Seq)
	}
	if next.Segment == anchor.Segment {
		t.Fatalf("writes must continue in a fresh segment, still %q", next.Segment)
	}
}

func TestResolveForkRejectsUnknownSeq(t *testing.T) {
	g := newGuard()
	if err := g.ResolveFork(99, "nope"); !errors.Is(err, impl.ErrForkNotFound) {
		t.Fatalf("want ErrForkNotFound, got %v", err)
	}
}

func TestHeadAndForkedAccessors(t *testing.T) {
	g := newGuard()
	if _, ok := g.Head("ghost"); ok {
		t.Fatalf("unknown tenant must not have a head")
	}
	if g.Forked("ghost") {
		t.Fatalf("unknown tenant must not be forked")
	}
	if _, err := g.Append(impl.Record{Tenant: "t9", Payload: "a", At: time.Unix(100, 0)}); err != nil {
		t.Fatalf("append: %v", err)
	}
	if head, ok := g.Head("t9"); !ok || head.Seq != 1 {
		t.Fatalf("want head seq 1, got %+v ok=%v", head, ok)
	}
}

func TestSegmentRotationRespectsMaxSegments(t *testing.T) {
	g := impl.NewGuard(impl.Config{SegmentSize: 2, MaxSegments: 2, MaxEvidence: 4})
	for i := 0; i < 4; i++ {
		if _, err := g.Append(impl.Record{Tenant: "t1", Payload: fmt.Sprintf("p%d", i), At: time.Unix(int64(100+i), 0)}); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	if got := len(g.Segments()); got != 2 {
		t.Fatalf("want 2 segments, got %d", got)
	}
	if _, err := g.Append(impl.Record{Tenant: "t1", Payload: "overflow", At: time.Unix(200, 0)}); !errors.Is(err, impl.ErrSegmentLimit) {
		t.Fatalf("want ErrSegmentLimit, got %v", err)
	}
	head, ok := g.Head("t1")
	if !ok || head.Seq != 4 {
		t.Fatalf("rejected append must not advance head: %+v", head)
	}
}

func TestCollectSparesQuarantinedAndActive(t *testing.T) {
	cfg := impl.Config{SegmentSize: 1, MaxSegments: 8, MaxEvidence: 4, Retention: time.Hour}
	t0 := time.Unix(1000, 0)

	quarantined := impl.NewGuard(cfg)
	q1, err := quarantined.Append(impl.Record{Tenant: "t1", Payload: "a", At: t0})
	if err != nil {
		t.Fatalf("append q1: %v", err)
	}
	if err := quarantined.Quarantine(q1.Segment, "hold"); err != nil {
		t.Fatalf("quarantine: %v", err)
	}
	if _, err := quarantined.Append(impl.Record{Tenant: "t1", Payload: "b", At: t0.Add(2 * time.Hour)}); err != nil {
		t.Fatalf("append q2: %v", err)
	}
	if removed := quarantined.Collect(t0.Add(48 * time.Hour)); removed != 0 {
		t.Fatalf("want 0 removed, got %d", removed)
	}
	if v, err := quarantined.VerifySegment(q1.Segment); err != nil || v != impl.VerdictQuarantined {
		t.Fatalf("quarantined segment lost: %v err=%v", v, err)
	}
	records, err := quarantined.Evidence(q1.Segment)
	if err != nil || len(records) != 1 {
		t.Fatalf("quarantined evidence lost: len=%d err=%v", len(records), err)
	}

	healthy := impl.NewGuard(cfg)
	h1, err := healthy.Append(impl.Record{Tenant: "t1", Payload: "a", At: t0})
	if err != nil {
		t.Fatalf("append h1: %v", err)
	}
	h2, err := healthy.Append(impl.Record{Tenant: "t1", Payload: "b", At: t0.Add(2 * time.Hour)})
	if err != nil {
		t.Fatalf("append h2: %v", err)
	}
	if removed := healthy.Collect(t0.Add(48 * time.Hour)); removed != 1 {
		t.Fatalf("want 1 removed, got %d", removed)
	}
	if _, err := healthy.VerifySegment(h1.Segment); !errors.Is(err, impl.ErrUnknownSegment) {
		t.Fatalf("cold segment should be gone, got %v", err)
	}
	if v, err := healthy.VerifySegment(h2.Segment); err != nil || v != impl.VerdictHealthy {
		t.Fatalf("active segment lost: %v err=%v", v, err)
	}
}

func TestConcurrentAppendSerialized(t *testing.T) {
	g := impl.NewGuard(impl.Config{SegmentSize: 10, MaxSegments: 100, MaxEvidence: 8})
	errs := make(chan error, 64)
	anchors := make(chan impl.ChainAnchor, 64)
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for round := 0; round < 5; round++ {
				anchor, err := g.Append(impl.Record{
					Tenant:  "shared",
					Payload: fmt.Sprintf("w%d-r%d", worker, round),
					At:      time.Unix(int64(1000+worker*10+round), 0),
				})
				if err != nil {
					errs <- err
					return
				}
				anchors <- anchor
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	close(anchors)
	for err := range errs {
		t.Fatalf("concurrent append: %v", err)
	}
	seqs := make(map[uint64]bool, 40)
	for anchor := range anchors {
		if seqs[anchor.Seq] {
			t.Fatalf("duplicate seq %d", anchor.Seq)
		}
		seqs[anchor.Seq] = true
	}
	if len(seqs) != 40 {
		t.Fatalf("want 40 distinct seqs, got %d", len(seqs))
	}
	head, ok := g.Head("shared")
	if !ok || head.Seq != 40 {
		t.Fatalf("want head seq 40, got %+v", head)
	}
	if g.Forked("shared") {
		t.Fatalf("serialized appends must not fork")
	}
}

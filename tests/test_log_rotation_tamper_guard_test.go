package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-r3"
)

var testBase = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func registerAll(t *testing.T, g *impl.LogRotationGuard, segs []impl.SegmentMeta) {
	t.Helper()
	for _, seg := range segs {
		if err := g.RegisterSegment(seg); err != nil {
			t.Fatalf("register %s: %v", seg.ID, err)
		}
	}
}

func TestRegisterSegmentAppendsToChain(t *testing.T) {
	g := impl.NewLogRotationGuard(impl.RetentionPolicy{MaxAgeDays: 30, MaxBytes: 1 << 20, MaxSegments: 10})
	registerAll(t, g, []impl.SegmentMeta{
		{ID: "s1", Path: "/log/s1", Bytes: 100, CreatedAt: testBase, Digest: "d1"},
		{ID: "s2", Path: "/log/s2", Bytes: 200, CreatedAt: testBase.Add(time.Hour), Digest: "d2", PrevDigest: "d1", Active: true},
	})
	segs := g.Segments()
	if len(segs) != 2 || segs[1].ID != "s2" || !segs[1].Active {
		t.Fatalf("segments = %+v", segs)
	}
	if st := g.Stats(); st.Segments != 2 {
		t.Fatalf("segments count = %d, want 2", st.Segments)
	}
	if got := g.ActiveSegment(); got != "s2" {
		t.Fatalf("active = %q, want s2", got)
	}
}

func TestRegisterSegmentRejectsDuplicateID(t *testing.T) {
	g := impl.NewLogRotationGuard(impl.RetentionPolicy{MaxAgeDays: 30, MaxBytes: 1 << 20, MaxSegments: 10})
	registerAll(t, g, []impl.SegmentMeta{{ID: "s1", Path: "/log/s1", Bytes: 100, CreatedAt: testBase, Digest: "d1"}})
	err := g.RegisterSegment(impl.SegmentMeta{ID: "s1", Path: "/log/other", Bytes: 1, CreatedAt: testBase, Digest: "dx"})
	if !errors.Is(err, impl.ErrDuplicateSegment) {
		t.Fatalf("err = %v, want ErrDuplicateSegment", err)
	}
	if len(g.Segments()) != 1 {
		t.Fatalf("duplicate segment was appended")
	}
}

func TestRegisterSegmentRejectsInvalidMeta(t *testing.T) {
	g := impl.NewLogRotationGuard(impl.RetentionPolicy{MaxAgeDays: 30, MaxBytes: 1 << 20, MaxSegments: 10})
	cases := []impl.SegmentMeta{
		{ID: "", Path: "/log/x", Bytes: 1, CreatedAt: testBase, Digest: "d"},
		{ID: "s1", Path: "", Bytes: 1, CreatedAt: testBase, Digest: "d"},
		{ID: "s1", Path: "/log/x", Bytes: -1, CreatedAt: testBase, Digest: "d"},
	}
	for i, seg := range cases {
		if err := g.RegisterSegment(seg); !errors.Is(err, impl.ErrInvalidSegment) {
			t.Fatalf("case %d err = %v, want ErrInvalidSegment", i, err)
		}
	}
	if len(g.Segments()) != 0 {
		t.Fatalf("invalid segments were appended")
	}
}

func TestRegisterSegmentRejectsSecondActive(t *testing.T) {
	g := impl.NewLogRotationGuard(impl.RetentionPolicy{MaxAgeDays: 30, MaxBytes: 1 << 20, MaxSegments: 10})
	registerAll(t, g, []impl.SegmentMeta{{ID: "s1", Path: "/log/s1", Bytes: 1, CreatedAt: testBase, Digest: "d1", Active: true}})
	err := g.RegisterSegment(impl.SegmentMeta{ID: "s2", Path: "/log/s2", Bytes: 1, CreatedAt: testBase, Digest: "d2", PrevDigest: "d1", Active: true})
	if !errors.Is(err, impl.ErrActiveExists) {
		t.Fatalf("err = %v, want ErrActiveExists", err)
	}
	if len(g.Segments()) != 1 {
		t.Fatalf("second active segment was appended")
	}
}

func TestRegisterSegmentRejectsBrokenPrevDigest(t *testing.T) {
	g := impl.NewLogRotationGuard(impl.RetentionPolicy{MaxAgeDays: 30, MaxBytes: 1 << 20, MaxSegments: 10})
	registerAll(t, g, []impl.SegmentMeta{{ID: "s1", Path: "/log/s1", Bytes: 1, CreatedAt: testBase, Digest: "d1"}})
	err := g.RegisterSegment(impl.SegmentMeta{ID: "s2", Path: "/log/s2", Bytes: 1, CreatedAt: testBase, Digest: "d2", PrevDigest: "wrong"})
	if !errors.Is(err, impl.ErrChainBroken) {
		t.Fatalf("err = %v, want ErrChainBroken", err)
	}
	if len(g.Segments()) != 1 {
		t.Fatalf("segment with broken link was appended")
	}
	if err := g.RegisterSegment(impl.SegmentMeta{ID: "s2", Path: "/log/s2", Bytes: 1, CreatedAt: testBase, Digest: "d2", PrevDigest: "d1"}); err != nil {
		t.Fatalf("valid segment rejected: %v", err)
	}
}

func TestVerifyAcceptsMatchingDigest(t *testing.T) {
	g := impl.NewLogRotationGuard(impl.RetentionPolicy{MaxAgeDays: 30, MaxBytes: 1 << 20, MaxSegments: 10})
	registerAll(t, g, []impl.SegmentMeta{{ID: "s1", Path: "/log/s1", Bytes: 1, CreatedAt: testBase, Digest: "d1"}})
	if err := g.Verify("s1", "d1"); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if st := g.Stats(); st.Verifications != 1 {
		t.Fatalf("verifications = %d, want 1", st.Verifications)
	}
}

func TestVerifyDetectsTamperedDigest(t *testing.T) {
	g := impl.NewLogRotationGuard(impl.RetentionPolicy{MaxAgeDays: 30, MaxBytes: 1 << 20, MaxSegments: 10})
	registerAll(t, g, []impl.SegmentMeta{{ID: "s1", Path: "/log/s1", Bytes: 1, CreatedAt: testBase, Digest: "d1"}})
	if err := g.Verify("s1", "evil"); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("err = %v, want ErrDigestMismatch", err)
	}
	if st := g.Stats(); st.TamperDetected != 1 {
		t.Fatalf("tamper count = %d, want 1", st.TamperDetected)
	}
	if segs := g.Segments(); !segs[0].Tampered {
		t.Fatalf("segment not marked tampered: %+v", segs[0])
	}
}

func TestVerifyRejectsUnknownSegment(t *testing.T) {
	g := impl.NewLogRotationGuard(impl.RetentionPolicy{MaxAgeDays: 30, MaxBytes: 1 << 20, MaxSegments: 10})
	if err := g.Verify("ghost", "d"); !errors.Is(err, impl.ErrUnknownSegment) {
		t.Fatalf("err = %v, want ErrUnknownSegment", err)
	}
}

func TestRotateDropsSegmentsOverCount(t *testing.T) {
	g := impl.NewLogRotationGuard(impl.RetentionPolicy{MaxAgeDays: 365, MaxBytes: 1 << 20, MaxSegments: 2})
	registerAll(t, g, []impl.SegmentMeta{
		{ID: "s1", Path: "/log/s1", Bytes: 100, CreatedAt: testBase, Digest: "d1"},
		{ID: "s2", Path: "/log/s2", Bytes: 100, CreatedAt: testBase.Add(time.Hour), Digest: "d2", PrevDigest: "d1"},
		{ID: "s3", Path: "/log/s3", Bytes: 100, CreatedAt: testBase.Add(2 * time.Hour), Digest: "d3", PrevDigest: "d2"},
		{ID: "s4", Path: "/log/s4", Bytes: 100, CreatedAt: testBase.Add(3 * time.Hour), Digest: "d4", PrevDigest: "d3", Active: true},
	})
	deleted, err := g.Rotate(testBase.Add(24 * time.Hour))
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if len(deleted) != 2 || deleted[0] != "s1" || deleted[1] != "s2" {
		t.Fatalf("deleted = %v, want [s1 s2]", deleted)
	}
	segs := g.Segments()
	if len(segs) != 2 || segs[0].ID != "s3" || segs[1].ID != "s4" {
		t.Fatalf("segments = %+v", segs)
	}
}

func TestRotateDropsSegmentsOverAge(t *testing.T) {
	g := impl.NewLogRotationGuard(impl.RetentionPolicy{MaxAgeDays: 7, MaxBytes: 1 << 20, MaxSegments: 10})
	registerAll(t, g, []impl.SegmentMeta{
		{ID: "s1", Path: "/log/s1", Bytes: 100, CreatedAt: testBase.Add(-10 * 24 * time.Hour), Digest: "d1"},
		{ID: "s2", Path: "/log/s2", Bytes: 100, CreatedAt: testBase, Digest: "d2", PrevDigest: "d1", Active: true},
	})
	deleted, err := g.Rotate(testBase)
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if len(deleted) != 1 || deleted[0] != "s1" {
		t.Fatalf("deleted = %v, want [s1]", deleted)
	}
}

func TestRotateDropsOldestUntilBytesUnderCap(t *testing.T) {
	g := impl.NewLogRotationGuard(impl.RetentionPolicy{MaxAgeDays: 365, MaxBytes: 250, MaxSegments: 10})
	registerAll(t, g, []impl.SegmentMeta{
		{ID: "s1", Path: "/log/s1", Bytes: 100, CreatedAt: testBase, Digest: "d1"},
		{ID: "s2", Path: "/log/s2", Bytes: 100, CreatedAt: testBase.Add(time.Hour), Digest: "d2", PrevDigest: "d1"},
		{ID: "s3", Path: "/log/s3", Bytes: 100, CreatedAt: testBase.Add(2 * time.Hour), Digest: "d3", PrevDigest: "d2"},
		{ID: "s4", Path: "/log/s4", Bytes: 100, CreatedAt: testBase.Add(3 * time.Hour), Digest: "d4", PrevDigest: "d3", Active: true},
	})
	deleted, err := g.Rotate(testBase.Add(24 * time.Hour))
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if len(deleted) != 2 || deleted[0] != "s1" || deleted[1] != "s2" {
		t.Fatalf("deleted = %v, want [s1 s2]", deleted)
	}
	if got := len(g.Segments()); got != 2 {
		t.Fatalf("segments = %d, want 2", got)
	}
}

func TestRotateRejectsWithoutActiveSegment(t *testing.T) {
	g := impl.NewLogRotationGuard(impl.RetentionPolicy{MaxAgeDays: 30, MaxBytes: 1 << 20, MaxSegments: 10})
	registerAll(t, g, []impl.SegmentMeta{{ID: "s1", Path: "/log/s1", Bytes: 100, CreatedAt: testBase, Digest: "d1"}})
	if _, err := g.Rotate(testBase.Add(time.Hour)); !errors.Is(err, impl.ErrNoActiveSegment) {
		t.Fatalf("err = %v, want ErrNoActiveSegment", err)
	}
	if len(g.Segments()) != 1 {
		t.Fatalf("segment deleted without rotation")
	}
}

func TestDeleteOnlyOldest(t *testing.T) {
	g := impl.NewLogRotationGuard(impl.RetentionPolicy{MaxAgeDays: 30, MaxBytes: 1 << 20, MaxSegments: 10})
	registerAll(t, g, []impl.SegmentMeta{
		{ID: "s1", Path: "/log/s1", Bytes: 100, CreatedAt: testBase, Digest: "d1"},
		{ID: "s2", Path: "/log/s2", Bytes: 100, CreatedAt: testBase.Add(time.Hour), Digest: "d2", PrevDigest: "d1"},
		{ID: "s3", Path: "/log/s3", Bytes: 100, CreatedAt: testBase.Add(2 * time.Hour), Digest: "d3", PrevDigest: "d2", Active: true},
	})
	if err := g.Delete("s2"); !errors.Is(err, impl.ErrNotOldest) {
		t.Fatalf("err = %v, want ErrNotOldest", err)
	}
	if err := g.Delete("s1"); err != nil {
		t.Fatalf("delete oldest: %v", err)
	}
	if got := len(g.Segments()); got != 2 {
		t.Fatalf("segments = %d, want 2", got)
	}
	if st := g.Stats(); st.Deleted != 1 {
		t.Fatalf("deleted count = %d, want 1", st.Deleted)
	}
}

func TestSnapshotRestorePreservesRetention(t *testing.T) {
	cfg := impl.RetentionPolicy{MaxAgeDays: 30, MaxBytes: 1 << 20, MaxSegments: 10}
	g := impl.NewLogRotationGuard(cfg)
	registerAll(t, g, []impl.SegmentMeta{
		{ID: "s1", Path: "/log/s1", Bytes: 100, CreatedAt: testBase, Digest: "d1"},
		{ID: "s2", Path: "/log/s2", Bytes: 100, CreatedAt: testBase.Add(time.Hour), Digest: "d2", PrevDigest: "d1", Active: true},
	})
	if err := g.SetRetention(30, 1000, 1); err != nil {
		t.Fatalf("set retention: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("snapshot is empty")
	}
	st1 := g.Stats()
	g2 := impl.NewLogRotationGuard(cfg)
	if err := g2.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if st2 := g2.Stats(); st2 != st1 {
		t.Fatalf("stats = %+v, want %+v", st2, st1)
	}
	if len(g2.Segments()) != 2 || g2.Segments()[1].ID != "s2" {
		t.Fatalf("restored segments = %+v", g2.Segments())
	}
	deleted, err := g2.Rotate(testBase.Add(2 * time.Hour))
	if err != nil {
		t.Fatalf("restored rotate: %v", err)
	}
	if len(deleted) != 1 || deleted[0] != "s1" {
		t.Fatalf("deleted = %v, want [s1]", deleted)
	}
}

func TestConcurrentDeleteOldestOnlyOnce(t *testing.T) {
	g := impl.NewLogRotationGuard(impl.RetentionPolicy{MaxAgeDays: 30, MaxBytes: 1 << 20, MaxSegments: 10})
	registerAll(t, g, []impl.SegmentMeta{
		{ID: "s1", Path: "/log/s1", Bytes: 100, CreatedAt: testBase, Digest: "d1"},
		{ID: "s2", Path: "/log/s2", Bytes: 100, CreatedAt: testBase.Add(time.Hour), Digest: "d2", PrevDigest: "d1"},
		{ID: "s3", Path: "/log/s3", Bytes: 100, CreatedAt: testBase.Add(2 * time.Hour), Digest: "d3", PrevDigest: "d2", Active: true},
	})
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := g.Delete("s1")
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
				return
			}
			if !errors.Is(err, impl.ErrUnknownSegment) {
				t.Errorf("err = %v, want ErrUnknownSegment", err)
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		t.Fatalf("successful deletes = %d, want 1", ok)
	}
	if got := len(g.Segments()); got != 2 {
		t.Fatalf("segments = %d, want 2", got)
	}
	if st := g.Stats(); st.Deleted != 1 {
		t.Fatalf("deleted count = %d, want 1", st.Deleted)
	}
}

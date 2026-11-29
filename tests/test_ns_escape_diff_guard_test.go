package task

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-11"
)

func testBase() time.Time {
	return time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)
}

func baseLinks(mnt string) []impl.NsLink {
	return []impl.NsLink{
		{Kind: impl.NsInit, Target: "ns:[4026531992]"},
		{Kind: impl.NsMnt, Target: mnt},
		{Kind: impl.NsPid, Target: "ns:[4026532001]"},
		{Kind: impl.NsUser, Target: "ns:[4026532002]"},
	}
}

func nsRoot(t *testing.T, cid string, links []impl.NsLink) string {
	t.Helper()
	root := t.TempDir()
	nsDir := filepath.Join(root, cid, "ns")
	if err := os.MkdirAll(nsDir, 0o755); err != nil {
		t.Fatalf("mkdir ns dir: %v", err)
	}
	for _, l := range links {
		if err := os.Symlink(l.Target, filepath.Join(nsDir, string(l.Kind))); err != nil {
			t.Fatalf("symlink %s: %v", l.Kind, err)
		}
	}
	return root
}

func newFixedGuard(root string, limit int) *impl.Guard {
	base := testBase()
	return impl.NewGuard(impl.Config{
		Root:         root,
		HistoryLimit: limit,
		Now:          func() time.Time { return base },
	})
}

func TestCaptureRejectsEmptyRoot(t *testing.T) {
	g := impl.NewGuard(impl.Config{HistoryLimit: 4})
	if _, err := g.Capture("c1"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("want ErrInvalidConfig, got %v", err)
	}
}

func TestCaptureReadsFourNamespaceLinks(t *testing.T) {
	links := baseLinks("mnt:[4026532010]")
	g := newFixedGuard(nsRoot(t, "c1", links), 4)
	snap, err := g.Capture("c1")
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	if snap.Container != "c1" || snap.Seq != 1 {
		t.Fatalf("want c1 seq 1, got %q seq %d", snap.Container, snap.Seq)
	}
	if !snap.TakenAt.Equal(testBase()) {
		t.Fatalf("want taken at %v, got %v", testBase(), snap.TakenAt)
	}
	want := []impl.NsKind{impl.NsInit, impl.NsMnt, impl.NsPid, impl.NsUser}
	if len(snap.Links) != len(want) {
		t.Fatalf("want %d links, got %d", len(want), len(snap.Links))
	}
	for i, k := range want {
		if snap.Links[i].Kind != k {
			t.Fatalf("link %d want kind %s, got %s", i, k, snap.Links[i].Kind)
		}
	}
	target, ok := snap.Link(impl.NsMnt)
	if !ok || target != "mnt:[4026532010]" {
		t.Fatalf("mnt target %q ok=%v", target, ok)
	}
}

func TestCaptureRejectsIncompleteSnapshot(t *testing.T) {
	links := baseLinks("mnt:[4026532010]")
	trimmed := make([]impl.NsLink, 0, len(links))
	for _, l := range links {
		if l.Kind != impl.NsPid {
			trimmed = append(trimmed, l)
		}
	}
	g := newFixedGuard(nsRoot(t, "c1", trimmed), 4)
	if _, err := g.Capture("c1"); !errors.Is(err, impl.ErrSnapshotIncomplete) {
		t.Fatalf("want ErrSnapshotIncomplete, got %v", err)
	}
}

func TestCaptureAssignsIncreasingSequence(t *testing.T) {
	g := newFixedGuard(nsRoot(t, "c1", baseLinks("mnt:[1]")), 4)
	first, err := g.Capture("c1")
	if err != nil {
		t.Fatalf("first capture: %v", err)
	}
	second, err := g.Capture("c1")
	if err != nil {
		t.Fatalf("second capture: %v", err)
	}
	if first.Seq != 1 || second.Seq != 2 {
		t.Fatalf("want seq 1,2 got %d,%d", first.Seq, second.Seq)
	}
	latest, ok := g.Latest("c1")
	if !ok || latest.Seq != 2 {
		t.Fatalf("latest want seq 2 ok=true, got %d ok=%v", latest.Seq, ok)
	}
}

func TestHistoryReturnsNewestTail(t *testing.T) {
	g := newFixedGuard(nsRoot(t, "c1", baseLinks("mnt:[1]")), 8)
	for i := 0; i < 3; i++ {
		if _, err := g.Capture("c1"); err != nil {
			t.Fatalf("capture %d: %v", i, err)
		}
	}
	hist := g.History("c1", 2)
	if len(hist) != 2 {
		t.Fatalf("want 2 snapshots, got %d", len(hist))
	}
	if hist[0].Seq != 2 || hist[1].Seq != 3 {
		t.Fatalf("want seq 2,3 got %d,%d", hist[0].Seq, hist[1].Seq)
	}
}

func TestHistoryHonorsRetentionLimit(t *testing.T) {
	g := newFixedGuard(nsRoot(t, "c1", baseLinks("mnt:[1]")), 2)
	for i := 0; i < 3; i++ {
		if _, err := g.Capture("c1"); err != nil {
			t.Fatalf("capture %d: %v", i, err)
		}
	}
	hist := g.History("c1", 10)
	if len(hist) != 2 {
		t.Fatalf("want retained 2 snapshots, got %d", len(hist))
	}
	if hist[0].Seq != 2 || hist[1].Seq != 3 {
		t.Fatalf("want oldest evicted, got seq %d,%d", hist[0].Seq, hist[1].Seq)
	}
}

func TestProfileRejectsEmptyCombo(t *testing.T) {
	g := newFixedGuard(nsRoot(t, "c1", baseLinks("mnt:[1]")), 4)
	err := g.Profile("c1", impl.NsCombo{Container: "c1"})
	if !errors.Is(err, impl.ErrProfileEmpty) {
		t.Fatalf("want ErrProfileEmpty, got %v", err)
	}
}

func TestDiffReportsChangedTarget(t *testing.T) {
	g := newFixedGuard("", 4)
	prev := impl.NsSnapshot{Container: "c1", Seq: 1, Links: baseLinks("mnt:[10]")}
	cur := impl.NsSnapshot{Container: "c1", Seq: 2, Links: baseLinks("mnt:[11]")}
	escapes := g.Diff(prev, cur)
	if len(escapes) != 1 {
		t.Fatalf("want 1 escape, got %d", len(escapes))
	}
	esc := escapes[0]
	if esc.Kind != impl.NsMnt || esc.Prev != "mnt:[10]" || esc.Cur != "mnt:[11]" {
		t.Fatalf("unexpected escape %+v", esc)
	}
	if esc.Signature != "c1/mnt/mnt:[11]" {
		t.Fatalf("want signature c1/mnt/mnt:[11], got %q", esc.Signature)
	}
}

func TestDiffReportsFixedOrder(t *testing.T) {
	g := newFixedGuard("", 4)
	prev := impl.NsSnapshot{Container: "c7", Seq: 1, Links: baseLinks("mnt:[10]")}
	curLinks := []impl.NsLink{
		{Kind: impl.NsInit, Target: "ns:[55]"},
		{Kind: impl.NsMnt, Target: "mnt:[10]"},
		{Kind: impl.NsPid, Target: "ns:[77]"},
		{Kind: impl.NsUser, Target: "ns:[4026532002]"},
	}
	cur := impl.NsSnapshot{Container: "c7", Seq: 2, Links: curLinks}
	escapes := g.Diff(prev, cur)
	if len(escapes) != 2 {
		t.Fatalf("want 2 escapes, got %d", len(escapes))
	}
	if escapes[0].Kind != impl.NsInit || escapes[1].Kind != impl.NsPid {
		t.Fatalf("want init before pid, got %s,%s", escapes[0].Kind, escapes[1].Kind)
	}
}

func TestDecideRequiresProfile(t *testing.T) {
	g := newFixedGuard("", 4)
	esc := impl.Escape{Container: "c1", Kind: impl.NsMnt, Cur: "mnt:[9]", Signature: "c1/mnt/mnt:[9]"}
	if _, err := g.Decide(esc); !errors.Is(err, impl.ErrProfileMissing) {
		t.Fatalf("want ErrProfileMissing, got %v", err)
	}
}

func TestDecideAlertsOutsideProfile(t *testing.T) {
	g := newFixedGuard("", 4)
	if err := g.Profile("c1", impl.NsCombo{Container: "c1", Allowed: baseLinks("mnt:[10]")}); err != nil {
		t.Fatalf("profile: %v", err)
	}
	esc := impl.Escape{Container: "c1", Kind: impl.NsMnt, Prev: "mnt:[10]", Cur: "mnt:[99]", Signature: "c1/mnt/mnt:[99]"}
	verdict, err := g.Decide(esc)
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if verdict != impl.VerdictAlert {
		t.Fatalf("want %s, got %s", impl.VerdictAlert, verdict)
	}
}

func TestDecideAllowsInsideProfile(t *testing.T) {
	g := newFixedGuard("", 4)
	if err := g.Profile("c1", impl.NsCombo{Container: "c1", Allowed: baseLinks("mnt:[10]")}); err != nil {
		t.Fatalf("profile: %v", err)
	}
	esc := impl.Escape{Container: "c1", Kind: impl.NsMnt, Prev: "mnt:[9]", Cur: "mnt:[10]", Signature: "c1/mnt/mnt:[10]"}
	verdict, err := g.Decide(esc)
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if verdict != impl.VerdictAllow {
		t.Fatalf("want %s, got %s", impl.VerdictAllow, verdict)
	}
}

func TestSuppressRejectsPastDeadline(t *testing.T) {
	g := newFixedGuard("", 4)
	err := g.Suppress("c1", "c1/mnt/mnt:[99]", testBase().Add(-time.Second))
	if !errors.Is(err, impl.ErrSuppressExpired) {
		t.Fatalf("want ErrSuppressExpired, got %v", err)
	}
}

func TestSuppressSilencesDecide(t *testing.T) {
	g := newFixedGuard("", 4)
	if err := g.Profile("c1", impl.NsCombo{Container: "c1", Allowed: baseLinks("mnt:[10]")}); err != nil {
		t.Fatalf("profile: %v", err)
	}
	sig := "c1/mnt/mnt:[99]"
	if err := g.Suppress("c1", sig, testBase().Add(time.Minute)); err != nil {
		t.Fatalf("suppress: %v", err)
	}
	esc := impl.Escape{Container: "c1", Kind: impl.NsMnt, Cur: "mnt:[99]", Signature: sig}
	verdict, err := g.Decide(esc)
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if verdict != impl.VerdictSuppressed {
		t.Fatalf("want %s, got %s", impl.VerdictSuppressed, verdict)
	}
}

func TestConcurrentCaptureKeepsSequenceUnique(t *testing.T) {
	g := newFixedGuard(nsRoot(t, "c1", baseLinks("mnt:[1]")), 16)
	type result struct {
		seq int64
		err error
	}
	const workers = 8
	results := make(chan result, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			snap, err := g.Capture("c1")
			results <- result{seq: snap.Seq, err: err}
		}()
	}
	wg.Wait()
	close(results)
	seen := make(map[int64]bool, workers)
	for r := range results {
		if r.err != nil {
			t.Fatalf("concurrent capture: %v", r.err)
		}
		seen[r.seq] = true
	}
	if len(seen) != workers {
		t.Fatalf("want %d distinct sequences, got %d", workers, len(seen))
	}
	for seq := int64(1); seq <= workers; seq++ {
		if !seen[seq] {
			t.Fatalf("sequence %d missing from %v", seq, seen)
		}
	}
}

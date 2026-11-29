package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-02"
)

func TestDecodeSingleRoundPercent(t *testing.T) {
	got, err := impl.Decode("docs%2Fa.txt", 3)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Decoded != "docs/a.txt" {
		t.Fatalf("decoded = %q, want docs/a.txt", got.Decoded)
	}
	if got.Rounds != 1 {
		t.Fatalf("rounds = %d, want 1", got.Rounds)
	}
	if !got.Converged {
		t.Fatalf("converged must be true once the text stops changing")
	}
	if got.Incomplete || got.Truncated {
		t.Fatalf("small target must not be marked incomplete")
	}
}

func TestDecodeStopsWhenConverged(t *testing.T) {
	got, err := impl.Decode("%252e%252e/x", 3)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Decoded != "../x" {
		t.Fatalf("decoded = %q, want ../x", got.Decoded)
	}
	if got.Rounds != 2 {
		t.Fatalf("rounds = %d, want 2 changed passes", got.Rounds)
	}
	if !got.Converged {
		t.Fatalf("converged must be true after the text stops changing")
	}
}

func TestDecodeRejectsBadEscape(t *testing.T) {
	if _, err := impl.Decode("a%zz", 2); !errors.Is(err, impl.ErrBadEscape) {
		t.Fatalf("want ErrBadEscape for %%zz, got %v", err)
	}
	if _, err := impl.Decode("tail%2", 2); !errors.Is(err, impl.ErrBadEscape) {
		t.Fatalf("want ErrBadEscape for truncated escape, got %v", err)
	}
}

func TestDecodeTruncatesOverByteLimit(t *testing.T) {
	raw := strings.Repeat("a", impl.MaxTargetBytes+64)
	got, err := impl.Decode(raw, 2)
	if !errors.Is(err, impl.ErrTooLong) {
		t.Fatalf("want ErrTooLong, got %v", err)
	}
	if !got.Incomplete {
		t.Fatalf("incomplete flag must be set")
	}
	if got.Decoded != raw[:impl.MaxTargetBytes] {
		t.Fatalf("decoded must be the source prefix of %d bytes, got %d", impl.MaxTargetBytes, len(got.Decoded))
	}
}

func TestNormalizeCollapsesSeparators(t *testing.T) {
	got, err := impl.Normalize(impl.RawTarget{Raw: "a\\b//c"})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	want := []string{"a", "b", "c"}
	if len(got.Segments) != len(want) {
		t.Fatalf("segments = %v, want %v", got.Segments, want)
	}
	for i := range want {
		if got.Segments[i] != want[i] {
			t.Fatalf("segments = %v, want %v", got.Segments, want)
		}
	}
	if got.Decoded != "a/b/c" {
		t.Fatalf("normalised text = %q, want a/b/c", got.Decoded)
	}
}

func TestNormalizeDropsDotSegments(t *testing.T) {
	got, err := impl.Normalize(impl.RawTarget{Raw: "a/./b/../c"})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	want := []string{"a", "c"}
	if len(got.Segments) != len(want) {
		t.Fatalf("segments = %v, want %v", got.Segments, want)
	}
	for i := range want {
		if got.Segments[i] != want[i] {
			t.Fatalf("segments = %v, want %v", got.Segments, want)
		}
	}
	if got.Decoded != "a/c" {
		t.Fatalf("normalised text = %q, want a/c", got.Decoded)
	}
}

func TestNormalizeRejectsEmptyTarget(t *testing.T) {
	if _, err := impl.Normalize(impl.RawTarget{}); !errors.Is(err, impl.ErrEmptyTarget) {
		t.Fatalf("want ErrEmptyTarget, got %v", err)
	}
	if _, err := impl.Normalize(impl.RawTarget{Raw: "   "}); !errors.Is(err, impl.ErrEmptyTarget) {
		t.Fatalf("want ErrEmptyTarget for blank target, got %v", err)
	}
}

func TestCheckLevelRawTarget(t *testing.T) {
	a := impl.NewTraversalAuditor(impl.WithDecodeRounds(3))
	v, err := a.Check(impl.RawTarget{Raw: "docs/a.txt", Decoded: "docs/a.txt", Converged: true}, "/srv/www")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if v.Worst != impl.LevelRaw {
		t.Fatalf("worst = %v, want raw", v.Worst)
	}
	if v.Rejected {
		t.Fatalf("verbatim target must not be rejected")
	}
	if v.TargetKey != "docs/a.txt" {
		t.Fatalf("target key = %q, want docs/a.txt", v.TargetKey)
	}
}

func TestCheckLevelConvergedAfterDecode(t *testing.T) {
	a := impl.NewTraversalAuditor(impl.WithDecodeRounds(3))
	tgt, err := impl.Decode("%61bc", 3)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	v, err := a.Check(tgt, "/srv/www")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if v.Worst != impl.LevelConverged {
		t.Fatalf("worst = %v, want converged", v.Worst)
	}
	if v.Rejected {
		t.Fatalf("converged target must not be rejected")
	}
}

func TestCheckUnstableDecodeRejected(t *testing.T) {
	a := impl.NewTraversalAuditor(impl.WithDecodeRounds(2))
	tgt, err := impl.Decode("%25252561", 2)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if tgt.Converged {
		t.Fatalf("target must still be changing at the round ceiling")
	}
	v, err := a.Check(tgt, "/srv/www")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if v.Worst != impl.LevelChanging {
		t.Fatalf("worst = %v, want changing", v.Worst)
	}
	if !v.Rejected {
		t.Fatalf("changing target must be rejected")
	}
}

func TestCheckEscapedAboveRoot(t *testing.T) {
	a := impl.NewTraversalAuditor(impl.WithDecodeRounds(3))
	v, err := a.Check(impl.RawTarget{
		Raw:       "../../etc/passwd",
		Decoded:   "../../etc/passwd",
		Converged: true,
	}, "/srv/www")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if v.Worst != impl.LevelEscaped {
		t.Fatalf("worst = %v, want escaped", v.Worst)
	}
	if !v.Rejected {
		t.Fatalf("escaped target must be rejected")
	}
}

func TestResolveJoinsUnderRoot(t *testing.T) {
	a := impl.NewTraversalAuditor(impl.WithDecodeRounds(3))
	got, err := a.Resolve(impl.RawTarget{Raw: "img/logo.png", Decoded: "img/logo.png"}, "/srv/www")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got != "/srv/www/img/logo.png" {
		t.Fatalf("resolved = %q, want /srv/www/img/logo.png", got)
	}
}

func TestResolveRejectsEscape(t *testing.T) {
	a := impl.NewTraversalAuditor(impl.WithDecodeRounds(3))
	got, err := a.Resolve(impl.RawTarget{Raw: "../secret", Decoded: "../secret"}, "/srv/www")
	if !errors.Is(err, impl.ErrEscaped) {
		t.Fatalf("want ErrEscaped, got %v", err)
	}
	if got != "" {
		t.Fatalf("path = %q, want empty on escape", got)
	}
}

func TestExplainReportsDotdotReason(t *testing.T) {
	reasons, err := impl.Explain(impl.RawTarget{Raw: "a/../../b", Decoded: "a/../../b"})
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	found := false
	for _, r := range reasons {
		if r.Code == "dotdot" {
			found = true
		}
	}
	if !found {
		t.Fatalf("reasons = %v, want a dotdot reason", reasons)
	}
}

func TestConcurrentCheckKeepsWorstAndSnapshotRestores(t *testing.T) {
	a := impl.NewTraversalAuditor(impl.WithDecodeRounds(3))
	clean := impl.RawTarget{Raw: "docs/a", Decoded: "docs/a", Converged: true}
	unstable := impl.RawTarget{Raw: "docs/a", Decoded: "docs/a", Rounds: 2, Converged: false}
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tgt := clean
			if i%2 == 1 {
				tgt = unstable
			}
			if _, err := a.Check(tgt, "/srv/www"); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent check: %v", err)
	}
	v, err := a.Check(clean, "/srv/www")
	if err != nil {
		t.Fatalf("check after concurrency: %v", err)
	}
	if v.Worst != impl.LevelChanging {
		t.Fatalf("worst = %v, want the retained changing conclusion", v.Worst)
	}
	if !v.Rejected {
		t.Fatalf("retained worst conclusion must reject")
	}
	snap, err := a.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if snap.Keys != 1 {
		t.Fatalf("keys = %d, want 1", snap.Keys)
	}
	if snap.Rejected != 1 || snap.Escaped != 0 {
		t.Fatalf("rejected = %d escaped = %d, want 1/0", snap.Rejected, snap.Escaped)
	}
	b := impl.NewTraversalAuditor(impl.WithDecodeRounds(1))
	if err := b.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	restored, err := b.Check(clean, "/srv/www")
	if err != nil {
		t.Fatalf("check after restore: %v", err)
	}
	if restored.Worst != impl.LevelChanging || !restored.Rejected {
		t.Fatalf("restored conclusion = %v rejected=%v, want changing", restored.Worst, restored.Rejected)
	}
	got, err := b.Snapshot()
	if err != nil {
		t.Fatalf("snapshot after restore: %v", err)
	}
	if got.Keys != 1 || got.MaxRounds != 3 {
		t.Fatalf("restored state = %+v, want keys 1 maxRounds 3", got)
	}
}

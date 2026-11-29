package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-05"
)

func testAnchor() impl.TrustAnchor {
	return impl.TrustAnchor{
		Zone:      "test",
		KeyTag:    100,
		Algorithm: 13,
		Digest:    "digest",
		NotAfter:  time.Now().Add(24 * time.Hour),
	}
}

func testWalkerLimits() impl.WalkerLimits {
	return impl.WalkerLimits{MaxDepth: 5, MaxIterations: 5, MaxSigsPerRRSet: 2, Overlap: time.Minute}
}

func newWalker(limits impl.WalkerLimits) *impl.Walker {
	return impl.NewWalker(testAnchor(), limits)
}

func goodSigs(now time.Time) []impl.RRSIG {
	return []impl.RRSIG{{
		Name:        "www.example.com.",
		TypeCovered: 1,
		Algorithm:   13,
		KeyTag:      7,
		Inception:   now.Add(-time.Hour),
		Expiration:  now.Add(time.Hour),
		SignerName:  "example.com.",
		Signature:   "sig",
	}}
}

func goodKeys() []impl.DNSKEY {
	return []impl.DNSKEY{{Zone: "example.com.", KeyTag: 7, Algorithm: 13, PublicKey: "pub"}}
}

func goodRRs() []impl.RR {
	return []impl.RR{{Name: "www.example.com.", Type: 1, Data: "192.0.2.1"}}
}

func TestWalkRejectsExpiredAnchor(t *testing.T) {
	anchor := testAnchor()
	anchor.NotAfter = time.Now().Add(-time.Hour)
	w := impl.NewWalker(anchor, testWalkerLimits())
	if _, err := w.Walk("a.test", time.Now()); !errors.Is(err, impl.ErrBadAnchor) {
		t.Fatalf("want ErrBadAnchor, got %v", err)
	}
}

func TestWalkRejectsForeignZone(t *testing.T) {
	anchor := testAnchor()
	anchor.Zone = "example.com"
	w := impl.NewWalker(anchor, testWalkerLimits())
	if _, err := w.Walk("evil.test", time.Now()); !errors.Is(err, impl.ErrBadZone) {
		t.Fatalf("want ErrBadZone, got %v", err)
	}
}

func TestWalkEnforcesDepthLimit(t *testing.T) {
	limits := testWalkerLimits()
	limits.MaxDepth = 2
	w := newWalker(limits)
	if _, err := w.Walk("a.b.c.test", time.Now()); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("want ErrDepthExceeded, got %v", err)
	}
}

func TestWalkMarksZoneSecure(t *testing.T) {
	w := newWalker(testWalkerLimits())
	state, err := w.Walk("a.b.test", time.Now())
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if len(state.Zones) != 1 {
		t.Fatalf("want one cached zone, got %+v", state.Zones)
	}
	got := state.Zones[0]
	if got.Zone != "a.b.test" || !got.Secure || got.Depth != 2 || got.Iterations != 2 {
		t.Fatalf("unexpected zone state %+v", got)
	}
	if !w.Secure("a.b.test") {
		t.Fatal("walked zone must be reported secure")
	}
	if w.Depth("a.b.test") != 2 {
		t.Fatalf("want depth 2, got %d", w.Depth("a.b.test"))
	}
}

func TestWalkEnforcesIterationBudget(t *testing.T) {
	limits := testWalkerLimits()
	limits.MaxIterations = 1
	w := newWalker(limits)
	if _, err := w.Walk("a.b.test", time.Now()); !errors.Is(err, impl.ErrIterationsExceeded) {
		t.Fatalf("want ErrIterationsExceeded, got %v", err)
	}
}

func TestVerifyRRSetAcceptsMatchingKey(t *testing.T) {
	w := newWalker(testWalkerLimits())
	now := time.Now()
	if err := w.VerifyRRSet(goodRRs(), goodSigs(now), goodKeys()); err != nil {
		t.Fatalf("want valid rrset, got %v", err)
	}
}

func TestVerifyRRSetRejectsKeyTagMismatch(t *testing.T) {
	w := newWalker(testWalkerLimits())
	keys := []impl.DNSKEY{{Zone: "example.com.", KeyTag: 8, Algorithm: 13, PublicKey: "pub"}}
	if err := w.VerifyRRSet(goodRRs(), goodSigs(time.Now()), keys); !errors.Is(err, impl.ErrSignatureInvalid) {
		t.Fatalf("want ErrSignatureInvalid, got %v", err)
	}
}

func TestVerifyRRSetRejectsTooManySignatures(t *testing.T) {
	limits := testWalkerLimits()
	limits.MaxSigsPerRRSet = 1
	w := newWalker(limits)
	now := time.Now()
	sigs := append(goodSigs(now), goodSigs(now)...)
	if err := w.VerifyRRSet(goodRRs(), sigs, goodKeys()); !errors.Is(err, impl.ErrSignatureInvalid) {
		t.Fatalf("want ErrSignatureInvalid, got %v", err)
	}
}

func TestVerifyRRSetRejectsEmptySet(t *testing.T) {
	w := newWalker(testWalkerLimits())
	if err := w.VerifyRRSet(nil, goodSigs(time.Now()), goodKeys()); !errors.Is(err, impl.ErrSignatureInvalid) {
		t.Fatalf("want ErrSignatureInvalid, got %v", err)
	}
}

func TestVerifyDenialAcceptsCoveringNSEC(t *testing.T) {
	w := newWalker(testWalkerLimits())
	q := impl.Question{Name: "b.test.", Type: 1}
	nsec := []impl.RR{{Name: "a.test.", Type: 47, Data: "c.test."}}
	if err := w.VerifyDenial(q, nsec); err != nil {
		t.Fatalf("want valid denial proof, got %v", err)
	}
}

func TestVerifyDenialRejectsMissingCover(t *testing.T) {
	w := newWalker(testWalkerLimits())
	q := impl.Question{Name: "m.test.", Type: 1}
	nsec := []impl.RR{{Name: "a.test.", Type: 47, Data: "c.test."}}
	if err := w.VerifyDenial(q, nsec); !errors.Is(err, impl.ErrDenialInvalid) {
		t.Fatalf("want ErrDenialInvalid, got %v", err)
	}
}

func TestRotateAnchorKeepsOverlap(t *testing.T) {
	w := newWalker(testWalkerLimits())
	next := testAnchor()
	next.KeyTag = 200
	if err := w.RotateAnchor(next); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if w.Anchor().KeyTag != 100 {
		t.Fatalf("old anchor must stay effective during overlap, got %d", w.Anchor().KeyTag)
	}
	third := testAnchor()
	third.KeyTag = 300
	if err := w.RotateAnchor(third); !errors.Is(err, impl.ErrOverlapActive) {
		t.Fatalf("want ErrOverlapActive, got %v", err)
	}
}

func TestRotateAnchorRejectsBadCandidate(t *testing.T) {
	w := newWalker(testWalkerLimits())
	bad := testAnchor()
	bad.KeyTag = 0
	if err := w.RotateAnchor(bad); !errors.Is(err, impl.ErrBadAnchor) {
		t.Fatalf("want ErrBadAnchor, got %v", err)
	}
	if w.Anchor().KeyTag != 100 {
		t.Fatalf("anchor must not change, got %d", w.Anchor().KeyTag)
	}
}

func TestSnapshotAndRestoreChainState(t *testing.T) {
	w := newWalker(testWalkerLimits())
	if _, err := w.Walk("a.test", time.Now()); err != nil {
		t.Fatalf("walk: %v", err)
	}
	snap, err := w.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snap.Zones) != 1 || snap.Zones[0].Zone != "a.test" {
		t.Fatalf("unexpected snapshot %+v", snap)
	}
	w2 := newWalker(testWalkerLimits())
	if err := w2.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if !w2.Secure("a.test") {
		t.Fatal("restored zone must be secure")
	}
	dup := impl.ChainState{Zones: []impl.ZoneState{
		{Zone: "a.test", Secure: true, Depth: 1},
		{Zone: "a.test", Secure: true, Depth: 1},
	}}
	if err := w2.Restore(dup); !errors.Is(err, impl.ErrBadChainState) {
		t.Fatalf("want ErrBadChainState, got %v", err)
	}
	if !w2.Secure("a.test") {
		t.Fatal("failed restore must keep previous chain state")
	}
}

func TestResetDropsCachedZone(t *testing.T) {
	w := newWalker(testWalkerLimits())
	if _, err := w.Walk("a.test", time.Now()); err != nil {
		t.Fatalf("walk: %v", err)
	}
	if !w.Reset("a.test") {
		t.Fatal("reset must report true for a cached zone")
	}
	if w.Secure("a.test") {
		t.Fatal("reset zone must not stay secure")
	}
	if w.Reset("a.test") {
		t.Fatal("second reset must report false")
	}
}

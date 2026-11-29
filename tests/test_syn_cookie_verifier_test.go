package task

import (
	"errors"
	"net/netip"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-12"
)

func testVerifier() *impl.Verifier {
	return impl.NewVerifier(impl.CookieConfig{
		Secret:      "edge-secret-material",
		SlotWidth:   time.Second,
		MaxSlots:    4,
		MaxHalfOpen: 8,
		HalfOpenTTL: time.Minute,
	})
}

func srcAddr(s string) netip.AddrPort {
	return netip.MustParseAddrPort(s)
}

func TestIssueProducesNonZeroCookie(t *testing.T) {
	v := testVerifier()
	now := time.Unix(1700000000, 0)
	cookie := v.Issue(srcAddr("10.1.0.5:40000"), srcAddr("10.2.0.9:443"), 1001, now)
	if cookie == 0 {
		t.Fatalf("cookie = 0, want non-zero")
	}
}

func TestIssueIsStableWithinSlot(t *testing.T) {
	v := testVerifier()
	now := time.Unix(1700000000, 0)
	first := v.Issue(srcAddr("10.1.0.5:40000"), srcAddr("10.2.0.9:443"), 1001, now)
	if first == 0 {
		t.Fatalf("cookie = 0, want non-zero")
	}
	second := v.Issue(srcAddr("10.1.0.5:40000"), srcAddr("10.2.0.9:443"), 1001, now.Add(400*time.Millisecond))
	if second != first {
		t.Fatalf("cookie changed within slot: %d then %d", first, second)
	}
}

func TestIssueVariesBySource(t *testing.T) {
	v := testVerifier()
	now := time.Unix(1700000000, 0)
	a := v.Issue(srcAddr("10.1.0.5:40000"), srcAddr("10.2.0.9:443"), 1001, now)
	b := v.Issue(srcAddr("10.1.0.6:40000"), srcAddr("10.2.0.9:443"), 1001, now)
	if a == 0 || b == 0 {
		t.Fatalf("cookie is zero: %d %d", a, b)
	}
	if a == b {
		t.Fatalf("different sources share cookie %d", a)
	}
}

func TestVerifyAcceptsIssuedCookie(t *testing.T) {
	v := testVerifier()
	now := time.Unix(1700000000, 0)
	src := srcAddr("10.1.0.5:40000")
	dst := srcAddr("10.2.0.9:443")
	ack := v.Issue(src, dst, 1001, now)
	ok, err := v.Verify(src, dst, 1001, ack, now)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !ok {
		t.Fatalf("verify = false, want true")
	}
}

func TestVerifyRejectsWrongSequence(t *testing.T) {
	v := testVerifier()
	now := time.Unix(1700000000, 0)
	src := srcAddr("10.1.0.5:40000")
	dst := srcAddr("10.2.0.9:443")
	ack := v.Issue(src, dst, 1001, now)
	ok, err := v.Verify(src, dst, 1002, ack, now)
	if ok {
		t.Fatalf("verify = true, want false")
	}
	if !errors.Is(err, impl.ErrCookieMismatch) {
		t.Fatalf("want ErrCookieMismatch, got %v", err)
	}
}

func TestVerifyRejectsWrongSource(t *testing.T) {
	v := testVerifier()
	now := time.Unix(1700000000, 0)
	src := srcAddr("10.1.0.5:40000")
	dst := srcAddr("10.2.0.9:443")
	ack := v.Issue(src, dst, 1001, now)
	ok, err := v.Verify(srcAddr("10.1.0.5:40001"), dst, 1001, ack, now)
	if ok {
		t.Fatalf("verify = true, want false")
	}
	if !errors.Is(err, impl.ErrCookieMismatch) {
		t.Fatalf("want ErrCookieMismatch, got %v", err)
	}
}

func TestVerifyRejectsStaleSlot(t *testing.T) {
	v := testVerifier()
	now := time.Unix(1700000000, 0)
	src := srcAddr("10.1.0.5:40000")
	dst := srcAddr("10.2.0.9:443")
	ack := v.Issue(src, dst, 1001, now)
	ok, err := v.Verify(src, dst, 1001, ack, now.Add(5*time.Second))
	if ok {
		t.Fatalf("verify = true, want false")
	}
	if !errors.Is(err, impl.ErrSlotExpired) {
		t.Fatalf("want ErrSlotExpired, got %v", err)
	}
}

func TestRotateAdvancesSlots(t *testing.T) {
	v := testVerifier()
	now := time.Unix(1700000000, 0)
	if err := v.Rotate(now); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	snap, err := v.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if snap.Rotations != 0 {
		t.Fatalf("rotations = %d, want 0", snap.Rotations)
	}
	if err := v.Rotate(now.Add(2 * time.Second)); err != nil {
		t.Fatalf("rotate forward: %v", err)
	}
	snap, err = v.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if snap.Rotations != 2 {
		t.Fatalf("rotations = %d, want 2", snap.Rotations)
	}
}

func TestRotateIsNoopWithinSlot(t *testing.T) {
	v := testVerifier()
	now := time.Unix(1700000000, 0)
	if err := v.Rotate(now); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if err := v.Rotate(now.Add(300 * time.Millisecond)); err != nil {
		t.Fatalf("rotate again: %v", err)
	}
	snap, err := v.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if snap.Rotations != 0 {
		t.Fatalf("rotations = %d, want 0", snap.Rotations)
	}
}

func TestTrackAddsHalfOpenEntry(t *testing.T) {
	v := testVerifier()
	now := time.Unix(1700000000, 0)
	src := srcAddr("10.1.0.5:40000")
	if err := v.Track(src, now); err != nil {
		t.Fatalf("track: %v", err)
	}
	if v.Pending() != 1 {
		t.Fatalf("pending = %d, want 1", v.Pending())
	}
	if !v.HalfOpen(src) {
		t.Fatalf("half open = false, want true")
	}
}

func TestVerifyRejectsForeignDestination(t *testing.T) {
	v := testVerifier()
	now := time.Unix(1700000000, 0)
	src := srcAddr("10.1.0.5:40000")
	dst := srcAddr("10.2.0.9:443")
	ack := v.Issue(src, dst, 1001, now)
	ok, err := v.Verify(src, srcAddr("10.2.0.10:443"), 1001, ack, now)
	if ok {
		t.Fatalf("verify = true, want false")
	}
	if !errors.Is(err, impl.ErrCookieMismatch) {
		t.Fatalf("want ErrCookieMismatch, got %v", err)
	}
}

func TestReapDropsExpiredHalfOpen(t *testing.T) {
	v := testVerifier()
	now := time.Unix(1700000000, 0)
	if err := v.Track(srcAddr("10.1.0.5:40000"), now); err != nil {
		t.Fatalf("track: %v", err)
	}
	if n := v.Reap(now.Add(2 * time.Minute)); n != 1 {
		t.Fatalf("reaped = %d, want 1", n)
	}
	if v.Pending() != 0 {
		t.Fatalf("pending = %d, want 0", v.Pending())
	}
}

func TestReapKeepsFreshHalfOpen(t *testing.T) {
	v := testVerifier()
	now := time.Unix(1700000000, 0)
	if err := v.Track(srcAddr("10.1.0.5:40000"), now); err != nil {
		t.Fatalf("track: %v", err)
	}
	if n := v.Reap(now.Add(time.Second)); n != 0 {
		t.Fatalf("reaped = %d, want 0", n)
	}
	if v.Pending() != 1 {
		t.Fatalf("pending = %d, want 1", v.Pending())
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	v := testVerifier()
	now := time.Unix(1700000000, 0)
	if err := v.Track(srcAddr("10.1.0.5:40000"), now); err != nil {
		t.Fatalf("track first: %v", err)
	}
	if err := v.Track(srcAddr("10.1.0.6:40001"), now); err != nil {
		t.Fatalf("track second: %v", err)
	}
	if err := v.Rotate(now.Add(time.Second)); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	snap, err := v.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if snap.Rotations != 1 {
		t.Fatalf("rotations = %d, want 1", snap.Rotations)
	}
	if len(snap.HalfOpen) != 2 {
		t.Fatalf("half open = %d, want 2", len(snap.HalfOpen))
	}
	other := testVerifier()
	if err := other.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if other.Pending() != 2 {
		t.Fatalf("pending after restore = %d, want 2", other.Pending())
	}
	restored, err := other.Snapshot()
	if err != nil {
		t.Fatalf("snapshot after restore: %v", err)
	}
	if restored.Rotations != 1 {
		t.Fatalf("restored rotations = %d, want 1", restored.Rotations)
	}
}

func TestVerifyDoesNotTrackConnection(t *testing.T) {
	v := testVerifier()
	now := time.Unix(1700000000, 0)
	src := srcAddr("10.1.0.5:40000")
	dst := srcAddr("10.2.0.9:443")
	ack := v.Issue(src, dst, 1001, now)
	ok, err := v.Verify(src, dst, 1001, ack, now)
	if err != nil || !ok {
		t.Fatalf("verify = %v/%v, want true/nil", ok, err)
	}
	if v.Pending() != 0 {
		t.Fatalf("pending = %d, want 0", v.Pending())
	}
	if v.HalfOpen(src) {
		t.Fatalf("half open = true, want false")
	}
}

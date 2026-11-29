package task

import (
	"errors"
	"reflect"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-a-11"
)

func newVerifier() *impl.DeviceTrustChainVerifier {
	return impl.NewDeviceTrustChainVerifier(impl.VerifierConfig{MaxDepth: 2, MaxChildrenPerDevice: 4})
}

func mustRoot(t *testing.T, v *impl.DeviceTrustChainVerifier, id impl.DeviceID, caps []impl.Capability, ttl time.Duration) impl.TrustLink {
	t.Helper()
	link, err := v.RegisterRoot(id, caps, ttl)
	if err != nil {
		t.Fatalf("register root %q: %v", id, err)
	}
	if link.ID == "" {
		t.Fatalf("register root %q returned an empty link id", id)
	}
	return link
}

func mustIssue(t *testing.T, v *impl.DeviceTrustChainVerifier, parent impl.TrustLink, child impl.DeviceID, caps []impl.Capability, ttl time.Duration) impl.TrustLink {
	t.Helper()
	link, err := v.Issue(parent, child, caps, ttl)
	if err != nil {
		t.Fatalf("issue link for %q: %v", child, err)
	}
	if link.ID == "" {
		t.Fatalf("issue link for %q returned an empty link id", child)
	}
	return link
}

func TestIssueWithoutTrustedRootRejected(t *testing.T) {
	v := newVerifier()
	if _, err := v.Issue(impl.TrustLink{}, "dev-x", []impl.Capability{impl.CapSign}, time.Hour); !errors.Is(err, impl.ErrNotRoot) {
		t.Fatalf("want ErrNotRoot, got %v", err)
	}
}

func TestRegisterRootIssuesFirstHop(t *testing.T) {
	v := newVerifier()
	root := mustRoot(t, v, "dev-root", []impl.Capability{impl.CapSign, impl.CapEnroll}, time.Hour)
	if root.Depth != 0 || root.Subject != "dev-root" || root.ParentID != "" {
		t.Fatalf("unexpected root link %+v", root)
	}
	if got := root.ExpiresAt.Sub(root.IssuedAt); got != time.Hour {
		t.Fatalf("root lifetime: want 1h, got %v", got)
	}
	child := mustIssue(t, v, root, "dev-a", []impl.Capability{impl.CapSign}, 30*time.Minute)
	if child.Depth != 1 || child.Issuer != "dev-root" || child.Subject != "dev-a" || child.ParentID != root.ID {
		t.Fatalf("unexpected first hop %+v", child)
	}
	if got := child.ExpiresAt.Sub(child.IssuedAt); got != 30*time.Minute {
		t.Fatalf("child lifetime: want 30m, got %v", got)
	}
}

func TestIssueRejectsDepthBeyondLimit(t *testing.T) {
	v := newVerifier()
	root := mustRoot(t, v, "dev-root", []impl.Capability{impl.CapSign, impl.CapEnroll}, time.Hour)
	first := mustIssue(t, v, root, "dev-a", []impl.Capability{impl.CapSign}, time.Hour)
	second := mustIssue(t, v, first, "dev-b", []impl.Capability{impl.CapSign}, time.Hour)
	if _, err := v.Issue(second, "dev-c", []impl.Capability{impl.CapSign}, time.Hour); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("want ErrDepthExceeded, got %v", err)
	}
}

func TestIssueRejectsCapabilityWidening(t *testing.T) {
	v := newVerifier()
	root := mustRoot(t, v, "dev-root", []impl.Capability{impl.CapSign}, time.Hour)
	_, err := v.Issue(root, "dev-a", []impl.Capability{impl.CapSign, impl.CapRevoke}, time.Hour)
	if !errors.Is(err, impl.ErrCapWidening) {
		t.Fatalf("want ErrCapWidening, got %v", err)
	}
}

func TestIssueRejectsChildLimit(t *testing.T) {
	v := impl.NewDeviceTrustChainVerifier(impl.VerifierConfig{MaxDepth: 2, MaxChildrenPerDevice: 1})
	root := mustRoot(t, v, "dev-root", []impl.Capability{impl.CapSign, impl.CapEnroll}, time.Hour)
	mustIssue(t, v, root, "dev-a", []impl.Capability{impl.CapSign}, time.Hour)
	if _, err := v.Issue(root, "dev-b", []impl.Capability{impl.CapSign}, time.Hour); !errors.Is(err, impl.ErrChildLimit) {
		t.Fatalf("want ErrChildLimit, got %v", err)
	}
}

func TestIssueRejectsBadRequest(t *testing.T) {
	v := newVerifier()
	root := mustRoot(t, v, "dev-root", []impl.Capability{impl.CapSign, impl.CapEnroll}, time.Hour)
	cases := []struct {
		name  string
		child impl.DeviceID
		caps  []impl.Capability
		ttl   time.Duration
	}{
		{name: "empty child", child: "", caps: []impl.Capability{impl.CapSign}, ttl: time.Hour},
		{name: "empty caps", child: "dev-a", caps: nil, ttl: time.Hour},
		{name: "zero ttl", child: "dev-a", caps: []impl.Capability{impl.CapSign}, ttl: 0},
	}
	for _, tc := range cases {
		if _, err := v.Issue(root, tc.child, tc.caps, tc.ttl); !errors.Is(err, impl.ErrBadLink) {
			t.Fatalf("%s: want ErrBadLink, got %v", tc.name, err)
		}
	}
}

func TestIssueSortsAndDedupesCaps(t *testing.T) {
	v := newVerifier()
	root := mustRoot(t, v, "dev-root", []impl.Capability{impl.CapAudit, impl.CapSign}, 2*time.Hour)
	child := mustIssue(t, v, root, "dev-a", []impl.Capability{impl.CapSign, impl.CapAudit, impl.CapSign}, time.Hour)
	want := []impl.Capability{impl.CapAudit, impl.CapSign}
	if !reflect.DeepEqual(child.Caps, want) {
		t.Fatalf("want caps %v, got %v", want, child.Caps)
	}
}

func TestVerifyReturnsChainAndCaps(t *testing.T) {
	v := newVerifier()
	root := mustRoot(t, v, "dev-root", []impl.Capability{impl.CapSign, impl.CapEnroll}, time.Hour)
	first := mustIssue(t, v, root, "dev-a", []impl.Capability{impl.CapSign}, time.Hour)
	second := mustIssue(t, v, first, "dev-b", []impl.Capability{impl.CapSign}, time.Hour)
	decision, err := v.Verify(second, second.IssuedAt.Add(time.Minute))
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if decision.Subject != "dev-b" || decision.Depth != 2 {
		t.Fatalf("unexpected decision %+v", decision)
	}
	wantChain := []string{root.ID, first.ID, second.ID}
	if !reflect.DeepEqual(decision.Chain, wantChain) {
		t.Fatalf("want chain %v, got %v", wantChain, decision.Chain)
	}
	wantCaps := []impl.Capability{impl.CapSign}
	if !reflect.DeepEqual(decision.Caps, wantCaps) {
		t.Fatalf("want caps %v, got %v", wantCaps, decision.Caps)
	}
}

func TestVerifyRejectsExpiredLink(t *testing.T) {
	v := newVerifier()
	root := mustRoot(t, v, "dev-root", []impl.Capability{impl.CapSign}, time.Hour)
	first := mustIssue(t, v, root, "dev-a", []impl.Capability{impl.CapSign}, time.Hour)
	if _, err := v.Verify(first, first.ExpiresAt.Add(time.Second)); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("want ErrExpired, got %v", err)
	}
}

func TestVerifyRejectsRevokedLink(t *testing.T) {
	v := newVerifier()
	root := mustRoot(t, v, "dev-root", []impl.Capability{impl.CapSign}, time.Hour)
	first := mustIssue(t, v, root, "dev-a", []impl.Capability{impl.CapSign}, time.Hour)
	if err := v.Revoke(first.ID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := v.Verify(first, first.IssuedAt.Add(time.Minute)); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("want ErrRevoked, got %v", err)
	}
}

func TestVerifyRejectsUnknownLink(t *testing.T) {
	v := newVerifier()
	_, err := v.Verify(impl.TrustLink{ID: "link-missing"}, time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC))
	if !errors.Is(err, impl.ErrUnknownLink) {
		t.Fatalf("want ErrUnknownLink, got %v", err)
	}
}

func TestRevokeCascadesToDescendants(t *testing.T) {
	v := newVerifier()
	root := mustRoot(t, v, "dev-root", []impl.Capability{impl.CapSign, impl.CapEnroll}, time.Hour)
	first := mustIssue(t, v, root, "gw-1", []impl.Capability{impl.CapSign}, time.Hour)
	left := mustIssue(t, v, first, "dev-a", []impl.Capability{impl.CapSign}, time.Hour)
	right := mustIssue(t, v, first, "dev-b", []impl.Capability{impl.CapSign}, time.Hour)
	if got := len(v.Descendants(first.ID)); got != 2 {
		t.Fatalf("want 2 descendants before revoke, got %d", got)
	}
	if err := v.Revoke(first.ID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if got := len(v.Descendants(first.ID)); got != 0 {
		t.Fatalf("want 0 descendants after revoke, got %d", got)
	}
	for _, link := range []impl.TrustLink{first, left, right} {
		if _, err := v.Verify(link, link.IssuedAt.Add(time.Minute)); !errors.Is(err, impl.ErrRevoked) {
			t.Fatalf("link %q: want ErrRevoked, got %v", link.ID, err)
		}
	}
}

func TestRebindReplacesPreviousLink(t *testing.T) {
	v := newVerifier()
	leftRoot := mustRoot(t, v, "root-left", []impl.Capability{impl.CapSign, impl.CapEnroll, impl.CapAudit}, time.Hour)
	rightRoot := mustRoot(t, v, "root-right", []impl.Capability{impl.CapSign, impl.CapEnroll, impl.CapRevoke}, 2*time.Hour)
	old := mustIssue(t, v, leftRoot, "dev-a", []impl.Capability{impl.CapSign, impl.CapEnroll}, time.Hour)
	next, err := v.Rebind("dev-a", rightRoot)
	if err != nil {
		t.Fatalf("rebind: %v", err)
	}
	if next.ID == old.ID || next.Subject != "dev-a" || next.ParentID != rightRoot.ID {
		t.Fatalf("unexpected rebound link %+v", next)
	}
	if _, err := v.Verify(old, old.IssuedAt.Add(time.Minute)); !errors.Is(err, impl.ErrSuperseded) {
		t.Fatalf("old link: want ErrSuperseded, got %v", err)
	}
	if _, err := v.Verify(next, next.IssuedAt.Add(time.Minute)); err != nil {
		t.Fatalf("new link: %v", err)
	}
	if _, err := v.Rebind("dev-unknown", rightRoot); !errors.Is(err, impl.ErrUnknownDevice) {
		t.Fatalf("unknown device: want ErrUnknownDevice, got %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	v := newVerifier()
	root := mustRoot(t, v, "dev-root", []impl.Capability{impl.CapSign, impl.CapEnroll}, time.Hour)
	first := mustIssue(t, v, root, "dev-a", []impl.Capability{impl.CapSign}, time.Hour)
	second := mustIssue(t, v, first, "dev-b", []impl.Capability{impl.CapSign}, time.Hour)
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newVerifier()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	decision, err := restored.Verify(second, second.IssuedAt.Add(time.Minute))
	if err != nil {
		t.Fatalf("verify after restore: %v", err)
	}
	wantChain := []string{root.ID, first.ID, second.ID}
	if !reflect.DeepEqual(decision.Chain, wantChain) {
		t.Fatalf("want chain %v, got %v", wantChain, decision.Chain)
	}
	depth, err := restored.Depth(second.ID)
	if err != nil || depth != 2 {
		t.Fatalf("depth after restore: got %d err %v", depth, err)
	}
}

func TestRestoreRejectsCorruptPayload(t *testing.T) {
	v := newVerifier()
	root := mustRoot(t, v, "dev-root", []impl.Capability{impl.CapSign}, time.Hour)
	if err := v.Restore([]byte("{ not a snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("want ErrBadSnapshot, got %v", err)
	}
	if _, ok := v.Link(root.ID); !ok {
		t.Fatalf("root link %q disappeared after a rejected restore", root.ID)
	}
}

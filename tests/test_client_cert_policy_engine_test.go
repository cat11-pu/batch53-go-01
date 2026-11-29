package task

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-01"
)

func testCert(serial int64, dns []string, notAfter time.Time) *x509.Certificate {
	return &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		DNSNames:     dns,
		NotAfter:     notAfter,
		Raw:          []byte(fmt.Sprintf("cert-%d", serial)),
	}
}

func fixedClock(at time.Time) impl.Option {
	return impl.WithClock(func() time.Time { return at })
}

func TestBindTenantStoresAnchors(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e := impl.NewEngine(impl.PolicyConfig{}, fixedClock(now))
	refs := []impl.CertRef{
		{Subject: "ca-one", Fingerprint: "aa11"},
		{Subject: "ca-two", Fingerprint: "bb22"},
	}
	if err := e.BindTenant("t1", refs); err != nil {
		t.Fatalf("BindTenant: %v", err)
	}
	if got := e.AnchorCount("t1"); got != 2 {
		t.Fatalf("anchor count: want 2, got %d", got)
	}
	if got := e.Anchors("t1"); len(got) != 2 {
		t.Fatalf("anchors: want 2, got %d", len(got))
	}
}

func TestBindTenantRejectsEmptyAnchors(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e := impl.NewEngine(impl.PolicyConfig{}, fixedClock(now))
	if err := e.BindTenant("t1", nil); !errors.Is(err, impl.ErrEmptyAnchors) {
		t.Fatalf("want ErrEmptyAnchors, got %v", err)
	}
}

func TestBindTenantRejectsOverLimit(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e := impl.NewEngine(impl.PolicyConfig{MaxAnchorsPerTenant: 2}, fixedClock(now))
	refs := []impl.CertRef{
		{Subject: "a", Fingerprint: "aa"},
		{Subject: "b", Fingerprint: "bb"},
		{Subject: "c", Fingerprint: "cc"},
	}
	if err := e.BindTenant("t1", refs); !errors.Is(err, impl.ErrAnchorLimit) {
		t.Fatalf("want ErrAnchorLimit, got %v", err)
	}
}

func TestFingerprintIsSHA256Hex(t *testing.T) {
	c := &x509.Certificate{Raw: []byte{1, 2, 3}}
	sum := sha256.Sum256([]byte{1, 2, 3})
	want := hex.EncodeToString(sum[:])
	if got := impl.Fingerprint(c); got != want {
		t.Fatalf("fingerprint: want %q, got %q", want, got)
	}
}

func TestRevokeMarksSerial(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e := impl.NewEngine(impl.PolicyConfig{}, fixedClock(now))
	if !e.Revoke("42", now) {
		t.Fatalf("first revocation must report true")
	}
	if e.Revoke("42", now.Add(time.Minute)) {
		t.Fatalf("second revocation must report false")
	}
	if !e.IsRevoked("42", now.Add(time.Minute)) {
		t.Fatalf("serial 42 must stay revoked")
	}
	if e.Stats().Revocations != 1 {
		t.Fatalf("revocations: want 1, got %d", e.Stats().Revocations)
	}
}

func TestRevokeIgnoresEmptySerial(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e := impl.NewEngine(impl.PolicyConfig{}, fixedClock(now))
	if e.Revoke("", now) {
		t.Fatalf("empty serial must not be revoked")
	}
	if e.IsRevoked("", now) {
		t.Fatalf("empty serial must not report revoked")
	}
	if !e.Revoke("88", now) {
		t.Fatalf("real serial must still be revocable")
	}
	if got := e.Stats().Revocations; got != 1 {
		t.Fatalf("revocations: want 1, got %d", got)
	}
}

func TestEvaluateAcceptsTrustedLeaf(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	leaf := testCert(7, []string{"svc.example"}, now.Add(time.Hour))
	fp := impl.Fingerprint(leaf)
	e := impl.NewEngine(impl.PolicyConfig{}, fixedClock(now))
	if err := e.BindTenant("t1", []impl.CertRef{{Subject: "leaf", Fingerprint: fp}}); err != nil {
		t.Fatalf("BindTenant: %v", err)
	}
	v, err := e.Evaluate(&impl.ClientHello{Tenant: "t1", ServerName: "svc.example", PeerFingerprint: fp}, []*x509.Certificate{leaf})
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if !v.Allowed {
		t.Fatalf("want allowed, grade=%v reason=%q", v.Grade, v.Reason)
	}
	if v.Grade != impl.GradeOK {
		t.Fatalf("grade: want %v, got %v", impl.GradeOK, v.Grade)
	}
	if v.Cached {
		t.Fatalf("first handshake must not be cached")
	}
}

func TestEvaluateRejectsExpiredLeaf(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	leaf := testCert(8, []string{"svc.example"}, now.Add(-time.Minute))
	fp := impl.Fingerprint(leaf)
	e := impl.NewEngine(impl.PolicyConfig{}, fixedClock(now))
	if err := e.BindTenant("t1", []impl.CertRef{{Subject: "leaf", Fingerprint: fp}}); err != nil {
		t.Fatalf("BindTenant: %v", err)
	}
	v, err := e.Evaluate(&impl.ClientHello{Tenant: "t1", ServerName: "svc.example", PeerFingerprint: fp}, []*x509.Certificate{leaf})
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if v.Allowed {
		t.Fatalf("expired leaf must be rejected")
	}
	if v.Grade != impl.GradeExpired {
		t.Fatalf("grade: want %v, got %v", impl.GradeExpired, v.Grade)
	}
}

func TestEvaluateRejectsRevokedLeaf(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	leaf := testCert(9, []string{"svc.example"}, now.Add(time.Hour))
	fp := impl.Fingerprint(leaf)
	e := impl.NewEngine(impl.PolicyConfig{}, fixedClock(now))
	if err := e.BindTenant("t1", []impl.CertRef{{Subject: "leaf", Fingerprint: fp}}); err != nil {
		t.Fatalf("BindTenant: %v", err)
	}
	if !e.Revoke("9", now) {
		t.Fatalf("Revoke: want true")
	}
	v, err := e.Evaluate(&impl.ClientHello{Tenant: "t1", ServerName: "svc.example", PeerFingerprint: fp}, []*x509.Certificate{leaf})
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if v.Allowed {
		t.Fatalf("revoked leaf must be rejected")
	}
	if v.Grade != impl.GradeRevoked {
		t.Fatalf("grade: want %v, got %v", impl.GradeRevoked, v.Grade)
	}
}

func TestEvaluateRejectsUnknownAnchor(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	leaf := testCert(10, []string{"svc.example"}, now.Add(time.Hour))
	other := testCert(11, []string{"svc.example"}, now.Add(time.Hour))
	e := impl.NewEngine(impl.PolicyConfig{}, fixedClock(now))
	if err := e.BindTenant("t1", []impl.CertRef{{Subject: "other", Fingerprint: impl.Fingerprint(other)}}); err != nil {
		t.Fatalf("BindTenant: %v", err)
	}
	v, err := e.Evaluate(&impl.ClientHello{Tenant: "t1", ServerName: "svc.example", PeerFingerprint: impl.Fingerprint(leaf)}, []*x509.Certificate{leaf})
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if v.Allowed {
		t.Fatalf("untrusted leaf must be rejected")
	}
	if v.Grade != impl.GradeUnknownCA {
		t.Fatalf("grade: want %v, got %v", impl.GradeUnknownCA, v.Grade)
	}
}

func TestEvaluateRejectsNameMismatch(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	leaf := testCert(12, []string{"other.example"}, now.Add(time.Hour))
	fp := impl.Fingerprint(leaf)
	e := impl.NewEngine(impl.PolicyConfig{}, fixedClock(now))
	if err := e.BindTenant("t1", []impl.CertRef{{Subject: "leaf", Fingerprint: fp}}); err != nil {
		t.Fatalf("BindTenant: %v", err)
	}
	v, err := e.Evaluate(&impl.ClientHello{Tenant: "t1", ServerName: "svc.example", PeerFingerprint: fp}, []*x509.Certificate{leaf})
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if v.Allowed {
		t.Fatalf("name mismatch must be rejected")
	}
	if v.Grade != impl.GradeNameMismatch {
		t.Fatalf("grade: want %v, got %v", impl.GradeNameMismatch, v.Grade)
	}
}

func TestEvaluateRejectsEmptyChain(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e := impl.NewEngine(impl.PolicyConfig{}, fixedClock(now))
	_, err := e.Evaluate(&impl.ClientHello{Tenant: "t1", ServerName: "svc.example"}, nil)
	if !errors.Is(err, impl.ErrEmptyChain) {
		t.Fatalf("want ErrEmptyChain, got %v", err)
	}
}

func TestEvaluateDedupesConcurrentHandshakes(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	leaf := testCert(13, []string{"svc.example"}, now.Add(time.Hour))
	fp := impl.Fingerprint(leaf)
	e := impl.NewEngine(impl.PolicyConfig{}, fixedClock(now))
	if err := e.BindTenant("t1", []impl.CertRef{{Subject: "leaf", Fingerprint: fp}}); err != nil {
		t.Fatalf("BindTenant: %v", err)
	}
	hello := &impl.ClientHello{Tenant: "t1", ServerName: "svc.example", PeerFingerprint: fp}
	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	verdicts := make([]impl.Verdict, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			verdicts[i], errs[i] = e.Evaluate(hello, []*x509.Certificate{leaf})
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: %v", i, err)
		}
		if !verdicts[i].Allowed {
			t.Fatalf("goroutine %d: handshake rejected", i)
		}
	}
	stats := e.Stats()
	if stats.Handshakes != n {
		t.Fatalf("handshakes: want %d, got %d", n, stats.Handshakes)
	}
	if stats.CacheHits+stats.Deduped != n-1 {
		t.Fatalf("want %d shared evaluations, got hits=%d deduped=%d", n-1, stats.CacheHits, stats.Deduped)
	}
}

func TestEvaluateCountsCacheHit(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	leaf := testCert(14, []string{"svc.example"}, now.Add(time.Hour))
	fp := impl.Fingerprint(leaf)
	e := impl.NewEngine(impl.PolicyConfig{}, fixedClock(now))
	if err := e.BindTenant("t1", []impl.CertRef{{Subject: "leaf", Fingerprint: fp}}); err != nil {
		t.Fatalf("BindTenant: %v", err)
	}
	hello := &impl.ClientHello{Tenant: "t1", ServerName: "svc.example", PeerFingerprint: fp}
	if _, err := e.Evaluate(hello, []*x509.Certificate{leaf}); err != nil {
		t.Fatalf("first evaluate: %v", err)
	}
	v, err := e.Evaluate(hello, []*x509.Certificate{leaf})
	if err != nil {
		t.Fatalf("second evaluate: %v", err)
	}
	if !v.Cached {
		t.Fatalf("second handshake must be served from cache")
	}
	if got := e.Stats().CacheHits; got != 1 {
		t.Fatalf("cache hits: want 1, got %d", got)
	}
	if got := e.Stats().Handshakes; got != 2 {
		t.Fatalf("handshakes: want 2, got %d", got)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	leaf := testCert(15, []string{"svc.example"}, now.Add(time.Hour))
	fp := impl.Fingerprint(leaf)
	e := impl.NewEngine(impl.PolicyConfig{}, fixedClock(now))
	if err := e.BindTenant("t1", []impl.CertRef{{Subject: "leaf", Fingerprint: fp}}); err != nil {
		t.Fatalf("BindTenant: %v", err)
	}
	if !e.Revoke("99", now) {
		t.Fatalf("Revoke: want true")
	}
	hello := &impl.ClientHello{Tenant: "t1", ServerName: "svc.example", PeerFingerprint: fp}
	if _, err := e.Evaluate(hello, []*x509.Certificate{leaf}); err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	st, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(st.Tenants) != 1 || len(st.Revoked) != 1 || st.Stats.Handshakes != 1 {
		t.Fatalf("unexpected state: %+v", st)
	}
	e2 := impl.NewEngine(impl.PolicyConfig{}, fixedClock(now))
	if err := e2.Restore(st); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := e2.Stats().Handshakes; got != 1 {
		t.Fatalf("handshakes after restore: want 1, got %d", got)
	}
	if !e2.IsRevoked("99", now) {
		t.Fatalf("revocation lost after restore")
	}
	if got := e2.AnchorCount("t1"); got != 1 {
		t.Fatalf("anchors after restore: want 1, got %d", got)
	}
	v, err := e2.Evaluate(hello, []*x509.Certificate{leaf})
	if err != nil {
		t.Fatalf("Evaluate after restore: %v", err)
	}
	if !v.Cached {
		t.Fatalf("restored cache must serve the handshake")
	}
}

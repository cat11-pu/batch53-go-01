package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-10"
)

func encodeSegment(t *testing.T, v map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal segment: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func signToken(t *testing.T, header, payload map[string]any, secret string) string {
	t.Helper()
	h := encodeSegment(t, header)
	p := encodeSegment(t, payload)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(h + "." + p))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return h + "." + p + "." + sig
}

func plainHeader() map[string]any {
	return map[string]any{"alg": "HS256", "kid": "k1", "typ": "JWT"}
}

func plainPayload() map[string]any {
	return map[string]any{"sub": "u1", "iss": "idp-a", "aud": "api"}
}

func plainKeys() impl.KeySource {
	return impl.KeySource{Keys: []impl.Key{{Kid: "k1", Alg: "HS256", Secret: "s1", Version: 1}}}
}

func TestParseReadsAlgAndKid(t *testing.T) {
	v := impl.NewVerifier(impl.Policy{})
	token := signToken(t, plainHeader(), plainPayload(), "s1")
	h, err := v.Parse(token)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if h.Alg != "HS256" || h.Kid != "k1" || h.Typ != "JWT" {
		t.Fatalf("want alg HS256 kid k1 typ JWT, got %+v", h)
	}
}

func TestParseRejectsMalformed(t *testing.T) {
	v := impl.NewVerifier(impl.Policy{})
	if _, err := v.Parse("abc"); !errors.Is(err, impl.ErrMalformedToken) {
		t.Fatalf("one segment want ErrMalformedToken, got %v", err)
	}
	if _, err := v.Parse(""); !errors.Is(err, impl.ErrMalformedToken) {
		t.Fatalf("empty token want ErrMalformedToken, got %v", err)
	}
}

func TestPinAllowsWhitelistedAlg(t *testing.T) {
	v := impl.NewVerifier(impl.Policy{})
	pol := impl.Policy{AllowedAlgs: []string{"HS256"}}
	h, err := v.Pin(impl.TokenHeader{Alg: "HS256", Kid: "k1"}, pol)
	if err != nil {
		t.Fatalf("Pin: %v", err)
	}
	if h.Alg != "HS256" {
		t.Fatalf("pinned header alg want HS256, got %q", h.Alg)
	}
}

func TestPinRejectsNoneAlg(t *testing.T) {
	v := impl.NewVerifier(impl.Policy{})
	pol := impl.Policy{AllowedAlgs: []string{"HS256", "RS256"}}
	if _, err := v.Pin(impl.TokenHeader{Alg: "none", Kid: "k1"}, pol); !errors.Is(err, impl.ErrAlgNotAllowed) {
		t.Fatalf("want ErrAlgNotAllowed, got %v", err)
	}
}

func TestPinRejectsAlgOutsidePolicy(t *testing.T) {
	v := impl.NewVerifier(impl.Policy{})
	pol := impl.Policy{AllowedAlgs: []string{"HS256"}}
	if _, err := v.Pin(impl.TokenHeader{Alg: "HS512", Kid: "k1"}, pol); !errors.Is(err, impl.ErrAlgNotAllowed) {
		t.Fatalf("want ErrAlgNotAllowed, got %v", err)
	}
}

func TestPinUsesOptionAllowedAlgs(t *testing.T) {
	v := impl.NewVerifier(impl.Policy{}, impl.WithAllowedAlgs([]string{"HS256"}))
	if _, err := v.Pin(impl.TokenHeader{Alg: "HS512", Kid: "k1"}, impl.Policy{}); !errors.Is(err, impl.ErrAlgNotAllowed) {
		t.Fatalf("option algorithm set must reject HS512, got %v", err)
	}
	if _, err := v.Pin(impl.TokenHeader{Alg: "HS256", Kid: "k1"}, impl.Policy{}); err != nil {
		t.Fatalf("option algorithm set must allow HS256, got %v", err)
	}
}

func TestResolveKeyFindsKid(t *testing.T) {
	v := impl.NewVerifier(impl.Policy{})
	k, err := v.ResolveKey(impl.TokenHeader{Alg: "HS256", Kid: "k1"}, plainKeys())
	if err != nil {
		t.Fatalf("ResolveKey: %v", err)
	}
	if k.Kid != "k1" || k.Secret != "s1" || k.Version != 1 {
		t.Fatalf("want kid k1 secret s1 version 1, got %+v", k)
	}
}

func TestResolveKeyRejectsAlgMismatch(t *testing.T) {
	v := impl.NewVerifier(impl.Policy{})
	ks := impl.KeySource{Keys: []impl.Key{{Kid: "k1", Alg: "RS256", Secret: "pub", Version: 1}}}
	if _, err := v.ResolveKey(impl.TokenHeader{Alg: "HS256", Kid: "k1"}, ks); !errors.Is(err, impl.ErrKeyAlgMismatch) {
		t.Fatalf("want ErrKeyAlgMismatch, got %v", err)
	}
}

func TestResolveKeyRejectsUnknownKid(t *testing.T) {
	v := impl.NewVerifier(impl.Policy{})
	if _, err := v.ResolveKey(impl.TokenHeader{Alg: "HS256", Kid: "nope"}, plainKeys()); !errors.Is(err, impl.ErrUnknownKid) {
		t.Fatalf("want ErrUnknownKid, got %v", err)
	}
}

func TestVerifyAcceptsMatchingSignature(t *testing.T) {
	v := impl.NewVerifier(impl.Policy{AllowedAlgs: []string{"HS256"}})
	token := signToken(t, plainHeader(), plainPayload(), "s1")
	claims, err := v.Verify(token, plainKeys())
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if claims.Subject != "u1" || claims.Issuer != "idp-a" || claims.Audience != "api" || claims.Kid != "k1" {
		t.Fatalf("claims mismatch: %+v", claims)
	}
}

func TestVerifyRejectsWrongSignature(t *testing.T) {
	v := impl.NewVerifier(impl.Policy{AllowedAlgs: []string{"HS256"}})
	token := signToken(t, plainHeader(), plainPayload(), "wrong-secret")
	if _, err := v.Verify(token, plainKeys()); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("want ErrBadSignature, got %v", err)
	}
	if got := v.Failures(); got != 1 {
		t.Fatalf("failure counter want 1, got %d", got)
	}
}

func TestVerifyRejectsNoneAlg(t *testing.T) {
	v := impl.NewVerifier(impl.Policy{AllowedAlgs: []string{"HS256"}})
	h := encodeSegment(t, map[string]any{"alg": "none", "kid": "k1"})
	p := encodeSegment(t, plainPayload())
	if _, err := v.Verify(h+"."+p+".", plainKeys()); !errors.Is(err, impl.ErrAlgNotAllowed) {
		t.Fatalf("want ErrAlgNotAllowed, got %v", err)
	}
	if got := v.Failures(); got != 1 {
		t.Fatalf("failure counter want 1, got %d", got)
	}
}

func TestAuditReportsVerdict(t *testing.T) {
	v := impl.NewVerifier(impl.Policy{AllowedAlgs: []string{"HS256"}})
	bad := encodeSegment(t, map[string]any{"alg": "none", "kid": "k1"}) + "." + encodeSegment(t, plainPayload()) + "."
	verdict, err := v.Audit(bad)
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	if verdict.OK || verdict.Code != "alg-not-allowed" {
		t.Fatalf("want ok=false code=alg-not-allowed, got %+v", verdict)
	}
	good := signToken(t, plainHeader(), plainPayload(), "s1")
	verdict, err = v.Audit(good)
	if err != nil {
		t.Fatalf("Audit good: %v", err)
	}
	if !verdict.OK {
		t.Fatalf("good token want ok, got %+v", verdict)
	}
}

func TestSnapshotRestoreKeepsFailureCount(t *testing.T) {
	v := impl.NewVerifier(impl.Policy{AllowedAlgs: []string{"HS256"}})
	token := signToken(t, plainHeader(), plainPayload(), "wrong-secret")
	for i := 0; i < 2; i++ {
		if _, err := v.Verify(token, plainKeys()); !errors.Is(err, impl.ErrBadSignature) {
			t.Fatalf("attempt %d want ErrBadSignature, got %v", i, err)
		}
	}
	st, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if st.Failures != 2 {
		t.Fatalf("snapshot failures want 2, got %+v", st)
	}
	v2 := impl.NewVerifier(impl.Policy{AllowedAlgs: []string{"HS256"}})
	if err := v2.Restore(st); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := v2.Failures(); got != 2 {
		t.Fatalf("restored failures want 2, got %d", got)
	}
}

func TestConcurrentResolveKeySingleFlight(t *testing.T) {
	v := impl.NewVerifier(impl.Policy{})
	const n = 16
	errs := make([]error, n)
	versions := make([]int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			k, err := v.ResolveKey(impl.TokenHeader{Alg: "HS256", Kid: "k1"}, plainKeys())
			errs[i] = err
			versions[i] = k.Version
		}(i)
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("resolve %d: %v", i, errs[i])
		}
		if versions[i] != 1 {
			t.Fatalf("resolve %d want version 1, got %d", i, versions[i])
		}
	}
	st, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if st.Kids != 1 {
		t.Fatalf("kid cache want 1 entry, got %d", st.Kids)
	}
}

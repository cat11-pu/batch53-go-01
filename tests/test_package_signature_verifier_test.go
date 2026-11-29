package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-23"
)

func verifierConfig() impl.Config {
	return impl.Config{Threshold: 2, MinSignatures: 1, MaxKeys: 8}
}

func fullKey(fpr string) impl.TrustedKey {
	return impl.TrustedKey{Fpr: fpr, Level: impl.TrustFull, Since: time.Unix(1600000000, 0)}
}

func marginalKey(fpr string) impl.TrustedKey {
	return impl.TrustedKey{Fpr: fpr, Level: impl.TrustMarginal, Since: time.Unix(1600000000, 0)}
}

func archiveOf(digest string) impl.SignedArchive {
	return impl.SignedArchive{
		Path:    "pkg/app_1.2.3.tar.zst",
		Digest:  digest,
		Members: []string{"bin/app", "share/app.conf"},
		Sigs:    []impl.Signature{{Fpr: "A", Digest: digest}},
		Payload: []byte("archive-payload"),
	}
}

func TestKeyringBumpsEpochAndRejectsDuplicates(t *testing.T) {
	v := impl.NewVerifier(verifierConfig())
	epoch, err := v.Keyring([]impl.TrustedKey{fullKey("A")})
	if err != nil || epoch != 1 {
		t.Fatalf("first keyring = %d err=%v, want epoch 1", epoch, err)
	}
	epoch, err = v.Keyring([]impl.TrustedKey{fullKey("A")})
	if err != nil || epoch != 2 {
		t.Fatalf("second keyring = %d err=%v, want epoch 2", epoch, err)
	}
	if _, err := v.Keyring([]impl.TrustedKey{fullKey("A"), fullKey("A")}); !errors.Is(err, impl.ErrDuplicateKey) {
		t.Fatalf("keyring with a repeated fingerprint = %v, want ErrDuplicateKey", err)
	}
	if _, err := v.Keyring([]impl.TrustedKey{{Fpr: "", Level: impl.TrustFull}}); !errors.Is(err, impl.ErrBadKey) {
		t.Fatalf("keyring with an empty fingerprint = %v, want ErrBadKey", err)
	}
	if _, err := v.Keyring([]impl.TrustedKey{{Fpr: "B", Level: "weak"}}); !errors.Is(err, impl.ErrBadKey) {
		t.Fatalf("keyring with an unknown level = %v, want ErrBadKey", err)
	}
	if got := v.Epoch(); got != 2 {
		t.Fatalf("epoch after rejected keyrings = %d, want 2", got)
	}
	small := verifierConfig()
	small.MaxKeys = 1
	narrow := impl.NewVerifier(small)
	if _, err := narrow.Keyring([]impl.TrustedKey{fullKey("A"), fullKey("B")}); !errors.Is(err, impl.ErrKeyringFull) {
		t.Fatalf("keyring above the size cap = %v, want ErrKeyringFull", err)
	}
	if got := narrow.Epoch(); got != 0 {
		t.Fatalf("epoch after an oversized keyring = %d, want 0", got)
	}
}

func TestLoadParsesMetaAndRejectsBrokenArchive(t *testing.T) {
	v := impl.NewVerifier(verifierConfig())
	a := archiveOf("sha256:11aa")
	meta, err := v.Load(a)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if meta.Name != a.Path || meta.Digest != a.Digest || meta.Size != int64(len(a.Payload)) || len(meta.Members) != 2 {
		t.Fatalf("meta = %+v, want path, digest, size and two members", meta)
	}
	bad := a
	bad.Digest = ""
	if _, err := v.Load(bad); !errors.Is(err, impl.ErrBadArchive) {
		t.Fatalf("load without a digest = %v, want ErrBadArchive", err)
	}
	bad = a
	bad.Members = nil
	if _, err := v.Load(bad); !errors.Is(err, impl.ErrBadArchive) {
		t.Fatalf("load without members = %v, want ErrBadArchive", err)
	}
	bad = a
	bad.Payload = nil
	if _, err := v.Load(bad); !errors.Is(err, impl.ErrBadArchive) {
		t.Fatalf("load without a payload = %v, want ErrBadArchive", err)
	}
}

func TestVerifyAcceptsFullyTrustedSignature(t *testing.T) {
	v := impl.NewVerifier(verifierConfig())
	if _, err := v.Keyring([]impl.TrustedKey{fullKey("A")}); err != nil {
		t.Fatalf("keyring: %v", err)
	}
	verdict, err := v.Verify(archiveOf("sha256:11aa"))
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !verdict.OK || verdict.Epoch != 1 {
		t.Fatalf("verdict = %+v, want OK at epoch 1", verdict)
	}
	if len(verdict.Signers) != 1 || verdict.Signers[0] != "A" {
		t.Fatalf("signers = %v, want [A]", verdict.Signers)
	}
	if got := v.Stats().Verified; got != 1 {
		t.Fatalf("verified counter = %d, want 1", got)
	}
}

func TestVerifyRejectsUnsignedArchive(t *testing.T) {
	v := impl.NewVerifier(verifierConfig())
	if _, err := v.Keyring([]impl.TrustedKey{fullKey("A")}); err != nil {
		t.Fatalf("keyring: %v", err)
	}
	a := archiveOf("sha256:11aa")
	a.Sigs = nil
	if _, err := v.Verify(a); !errors.Is(err, impl.ErrUnsigned) {
		t.Fatalf("verify without signatures = %v, want ErrUnsigned", err)
	}
	if got := v.Stats().Rejected; got != 1 {
		t.Fatalf("rejected counter = %d, want 1", got)
	}
}

func TestVerifyRejectsUnknownSigner(t *testing.T) {
	v := impl.NewVerifier(verifierConfig())
	if _, err := v.Keyring([]impl.TrustedKey{fullKey("A")}); err != nil {
		t.Fatalf("keyring: %v", err)
	}
	a := archiveOf("sha256:11aa")
	a.Sigs = []impl.Signature{{Fpr: "B", Digest: a.Digest}}
	if _, err := v.Verify(a); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("verify with an unknown signer = %v, want ErrUnknownKey", err)
	}
}

func TestVerifyRejectsRevokedSigner(t *testing.T) {
	v := impl.NewVerifier(verifierConfig())
	if _, err := v.Keyring([]impl.TrustedKey{fullKey("A"), fullKey("B")}); err != nil {
		t.Fatalf("keyring: %v", err)
	}
	if err := v.Revoke("ZZ", time.Unix(1700000000, 0)); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("revoking a key outside the keyring = %v, want ErrUnknownKey", err)
	}
	if err := v.Revoke("A", time.Unix(1700000000, 0)); err != nil {
		t.Fatalf("revoking A: %v", err)
	}
	if err := v.Revoke("A", time.Unix(1700000100, 0)); err != nil {
		t.Fatalf("revoking A twice: %v", err)
	}
	if _, err := v.Verify(archiveOf("sha256:11aa")); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("verify with a revoked signer = %v, want ErrRevoked", err)
	}
}

func TestVerifyRejectsDigestMismatch(t *testing.T) {
	v := impl.NewVerifier(verifierConfig())
	if _, err := v.Keyring([]impl.TrustedKey{fullKey("A")}); err != nil {
		t.Fatalf("keyring: %v", err)
	}
	a := archiveOf("sha256:11aa")
	a.Sigs = []impl.Signature{{Fpr: "A", Digest: "sha256:22bb"}}
	if _, err := v.Verify(a); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("verify with a stale signature digest = %v, want ErrDigestMismatch", err)
	}
}

func TestVerifyRequiresFullyTrustedSigner(t *testing.T) {
	cfg := verifierConfig()
	cfg.Threshold = 2
	cfg.MinSignatures = 1
	v := impl.NewVerifier(cfg)
	if _, err := v.Keyring([]impl.TrustedKey{marginalKey("A"), marginalKey("B")}); err != nil {
		t.Fatalf("keyring: %v", err)
	}
	a := archiveOf("sha256:11aa")
	a.Sigs = []impl.Signature{{Fpr: "A", Digest: a.Digest}, {Fpr: "B", Digest: a.Digest}}
	if _, err := v.Verify(a); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("verify without any fully trusted signer = %v, want ErrUntrusted", err)
	}
}

func TestVerifyRejectsMarginalsBelowThreshold(t *testing.T) {
	cfg := verifierConfig()
	cfg.Threshold = 2
	cfg.MinSignatures = 1
	v := impl.NewVerifier(cfg)
	if _, err := v.Keyring([]impl.TrustedKey{fullKey("A"), marginalKey("B")}); err != nil {
		t.Fatalf("keyring: %v", err)
	}
	a := archiveOf("sha256:11aa")
	a.Sigs = []impl.Signature{{Fpr: "A", Digest: a.Digest}, {Fpr: "B", Digest: a.Digest}}
	if _, err := v.Verify(a); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("verify with one marginal below the threshold = %v, want ErrUntrusted", err)
	}
}

func TestVerifyCountsMarginalsWhenThresholdMet(t *testing.T) {
	cfg := verifierConfig()
	cfg.Threshold = 2
	cfg.MinSignatures = 3
	v := impl.NewVerifier(cfg)
	if _, err := v.Keyring([]impl.TrustedKey{fullKey("A"), marginalKey("B"), marginalKey("C")}); err != nil {
		t.Fatalf("keyring: %v", err)
	}
	a := archiveOf("sha256:11aa")
	a.Sigs = []impl.Signature{
		{Fpr: "C", Digest: a.Digest},
		{Fpr: "A", Digest: a.Digest},
		{Fpr: "B", Digest: a.Digest},
	}
	verdict, err := v.Verify(a)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !verdict.OK {
		t.Fatalf("verdict = %+v, want OK once the marginal threshold is met", verdict)
	}
	want := []string{"A", "B", "C"}
	if len(verdict.Signers) != len(want) {
		t.Fatalf("signers = %v, want %v", verdict.Signers, want)
	}
	for i := range want {
		if verdict.Signers[i] != want[i] {
			t.Fatalf("signers = %v, want ascending %v", verdict.Signers, want)
		}
	}
}

func TestVerifyRequiresMinimumSignatures(t *testing.T) {
	cfg := verifierConfig()
	cfg.Threshold = 0
	cfg.MinSignatures = 3
	v := impl.NewVerifier(cfg)
	if _, err := v.Keyring([]impl.TrustedKey{fullKey("A"), fullKey("B")}); err != nil {
		t.Fatalf("keyring: %v", err)
	}
	a := archiveOf("sha256:11aa")
	a.Sigs = []impl.Signature{{Fpr: "A", Digest: a.Digest}, {Fpr: "B", Digest: a.Digest}}
	if _, err := v.Verify(a); !errors.Is(err, impl.ErrTooFewSignatures) {
		t.Fatalf("verify with two of three required signatures = %v, want ErrTooFewSignatures", err)
	}
}

func TestCachedReturnsVerdictAfterVerify(t *testing.T) {
	v := impl.NewVerifier(verifierConfig())
	if _, err := v.Keyring([]impl.TrustedKey{fullKey("A")}); err != nil {
		t.Fatalf("keyring: %v", err)
	}
	a := archiveOf("sha256:11aa")
	if _, err := v.Verify(a); err != nil {
		t.Fatalf("verify: %v", err)
	}
	verdict, ok := v.Cached(a.Digest)
	if !ok || !verdict.OK {
		t.Fatalf("cached verdict = %+v ok=%v, want the successful one", verdict, ok)
	}
	if _, err := v.Verify(a); err != nil {
		t.Fatalf("second verify: %v", err)
	}
	st := v.Stats()
	if st.Verified != 1 || st.Cached != 1 {
		t.Fatalf("stats = %+v, want one run and one cache hit", st)
	}
	if _, ok := v.Cached("sha256:other"); ok {
		t.Fatalf("cached reports a verdict for an archive that was never verified")
	}
}

func TestKeyringEpochChangeInvalidatesCache(t *testing.T) {
	v := impl.NewVerifier(verifierConfig())
	if _, err := v.Keyring([]impl.TrustedKey{fullKey("A")}); err != nil {
		t.Fatalf("keyring: %v", err)
	}
	a := archiveOf("sha256:11aa")
	if _, err := v.Verify(a); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if _, ok := v.Cached(a.Digest); !ok {
		t.Fatalf("verdict was not cached in the first epoch")
	}
	epoch, err := v.Keyring([]impl.TrustedKey{fullKey("A")})
	if err != nil || epoch != 2 {
		t.Fatalf("reload keyring = %d err=%v, want epoch 2", epoch, err)
	}
	if _, ok := v.Cached(a.Digest); ok {
		t.Fatalf("cached verdict survived the epoch change")
	}
	if got := v.Explain(a.Digest); got != nil {
		t.Fatalf("explanation survived the epoch change: %+v", got)
	}
	verdict, err := v.Verify(a)
	if err != nil {
		t.Fatalf("verify in the new epoch: %v", err)
	}
	if !verdict.OK || verdict.Epoch != 2 {
		t.Fatalf("verdict = %+v, want OK at epoch 2", verdict)
	}
	if got := v.Stats().Verified; got != 2 {
		t.Fatalf("verified counter = %d, want 2 runs", got)
	}
}

func TestExplainReportsChecksAndRejections(t *testing.T) {
	v := impl.NewVerifier(verifierConfig())
	if _, err := v.Keyring([]impl.TrustedKey{fullKey("A")}); err != nil {
		t.Fatalf("keyring: %v", err)
	}
	unknown := archiveOf("sha256:33cc")
	unknown.Sigs = []impl.Signature{{Fpr: "B", Digest: unknown.Digest}}
	if _, err := v.Verify(unknown); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("verify with an unknown signer = %v, want ErrUnknownKey", err)
	}
	a := archiveOf("sha256:11aa")
	if _, err := v.Verify(a); err != nil {
		t.Fatalf("verify: %v", err)
	}
	checks := v.Explain(a.Digest)
	if len(checks) == 0 {
		t.Fatalf("explanation is empty for a verified archive")
	}
	for _, c := range checks {
		if !c.OK {
			t.Fatalf("check %+v failed for an accepted archive", c)
		}
	}
	st := v.Stats()
	if st.Verified != 1 || st.Rejected != 1 {
		t.Fatalf("stats = %+v, want one run and one rejection", st)
	}
}

func TestConcurrentVerifyMergesSingleRun(t *testing.T) {
	v := impl.NewVerifier(verifierConfig())
	if _, err := v.Keyring([]impl.TrustedKey{fullKey("A")}); err != nil {
		t.Fatalf("keyring: %v", err)
	}
	a := archiveOf("sha256:11aa")
	const workers = 8
	verdicts := make([]impl.Verdict, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			verdicts[slot], errs[slot] = v.Verify(a)
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d: %v", i, errs[i])
		}
		if !verdicts[i].OK {
			t.Fatalf("worker %d verdict = %+v, want OK", i, verdicts[i])
		}
	}
	st := v.Stats()
	if st.Verified != 1 {
		t.Fatalf("verified counter = %d, want the concurrent checks merged into one run", st.Verified)
	}
	if st.Cached != workers-1 {
		t.Fatalf("cache hits = %d, want %d", st.Cached, workers-1)
	}
	if _, ok := v.Cached(a.Digest); !ok {
		t.Fatalf("verdict was not cached after the concurrent run")
	}
}

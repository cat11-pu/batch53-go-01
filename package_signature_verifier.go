// Package task verifies detached signatures of package archives against a
// trusted keyring, counts marginal signers towards a policy threshold, and
// caches verdicts per keyring epoch.
package task

import (
	"errors"
	"sort"
	"sync"
	"time"
)

// Errors reported by the verifier.
var (
	ErrBadKey             = errors.New("trusted key is not usable")
	ErrDuplicateKey       = errors.New("trusted key is listed twice")
	ErrKeyringFull        = errors.New("keyring is full")
	ErrUnknownKey         = errors.New("signer is not in the keyring")
	ErrRevoked            = errors.New("signer key is revoked")
	ErrBadArchive         = errors.New("archive is not usable")
	ErrUnsigned           = errors.New("archive has no signature")
	ErrDigestMismatch     = errors.New("signature does not match the archive digest")
	ErrUntrusted          = errors.New("signer set does not reach the trust level")
	ErrTooFewSignatures   = errors.New("not enough signatures")
	ErrManifestIncomplete = errors.New("member manifest does not match the archive")
	ErrClosed             = errors.New("verifier is closed")
)

// TrustLevel is how much the operator believes in one key.
type TrustLevel string

// Trust levels a keyring entry can carry.
const (
	TrustFull     TrustLevel = "full"
	TrustMarginal TrustLevel = "marginal"
)

// Config bounds the trust policy and the keyring size.
type Config struct {
	Threshold     int
	MinSignatures int
	MaxKeys       int
}

// TrustedKey is one keyring entry.
type TrustedKey struct {
	Fpr   string
	Level TrustLevel
	Since time.Time
}

// Signature is one detached signature of an archive.
type Signature struct {
	Fpr    string
	Digest string
}

// SignedArchive is one uploaded archive with its signatures.
type SignedArchive struct {
	Path     string
	Digest   string
	Members  []string
	Manifest []string
	Sigs     []Signature
	Payload  []byte
}

// Verdict is the outcome of one verification.
type Verdict struct {
	OK      bool
	Reason  string
	Signers []string
	Epoch   uint64
}

// Meta is the metadata read out of an archive.
type Meta struct {
	Name    string
	Digest  string
	Members []string
	Size    int64
}

// Check is one explained verification step.
type Check struct {
	Name   string
	OK     bool
	Detail string
}

// Stats reports the verifier counters.
type Stats struct {
	Verified int
	Rejected int
	Cached   int
}

// Verifier owns the keyring, the revocation list and the verdict cache.
type Verifier struct {
	mu      sync.Mutex
	cfg     Config
	keys    map[string]TrustedKey
	revoked map[string]time.Time
	cache   map[string]cacheEntry
	stats   Stats
	epoch   uint64
	closed  bool
}

type cacheEntry struct {
	verdict Verdict
	err     error
	checks  []Check
}

// NewVerifier builds a verifier with the given policy.
func NewVerifier(cfg Config) *Verifier {
	if cfg.Threshold < 0 {
		cfg.Threshold = 0
	}
	if cfg.MinSignatures < 0 {
		cfg.MinSignatures = 0
	}
	if cfg.MaxKeys < 0 {
		cfg.MaxKeys = 0
	}
	return &Verifier{
		cfg:     cfg,
		keys:    make(map[string]TrustedKey),
		revoked: make(map[string]time.Time),
		cache:   make(map[string]cacheEntry),
	}
}

// Keyring replaces the trusted keys and advances the epoch.
func (v *Verifier) Keyring(keys []TrustedKey) (uint64, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.closed {
		return 0, ErrClosed
	}
	if len(keys) > v.cfg.MaxKeys {
		return 0, ErrKeyringFull
	}

	next := make(map[string]TrustedKey, len(keys))
	for _, key := range keys {
		if key.Fpr == "" || (key.Level != TrustFull && key.Level != TrustMarginal) {
			return 0, ErrBadKey
		}
		if _, exists := next[key.Fpr]; exists {
			return 0, ErrDuplicateKey
		}
		next[key.Fpr] = key
	}

	v.keys = next
	v.epoch++
	v.cache = make(map[string]cacheEntry)
	return v.epoch, nil
}

// Load reads the metadata of one archive.
func (v *Verifier) Load(a SignedArchive) (Meta, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.closed {
		return Meta{}, ErrClosed
	}
	if err := validateArchive(a); err != nil {
		return Meta{}, err
	}
	return Meta{
		Name:    a.Path,
		Digest:  a.Digest,
		Members: append([]string(nil), a.Members...),
		Size:    int64(len(a.Payload)),
	}, nil
}

// Verify checks signatures, trust and revocation for one archive.
func (v *Verifier) Verify(a SignedArchive) (Verdict, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.closed {
		return Verdict{}, ErrClosed
	}
	if a.Digest == "" {
		v.stats.Rejected++
		return Verdict{Epoch: v.epoch, Reason: ErrBadArchive.Error()}, ErrBadArchive
	}
	if entry, exists := v.cache[a.Digest]; exists {
		v.stats.Cached++
		return copyVerdict(entry.verdict), entry.err
	}

	verdict := Verdict{Epoch: v.epoch}
	checks := make([]Check, 0, 9)
	err := v.evaluateLocked(a, &verdict, &checks)
	if err != nil {
		v.stats.Rejected++
		verdict.OK = false
		verdict.Reason = err.Error()
	} else {
		v.stats.Verified++
		verdict.OK = true
		verdict.Reason = "trusted"
	}

	v.cache[a.Digest] = cacheEntry{
		verdict: copyVerdict(verdict),
		err:     err,
		checks:  copyChecks(checks),
	}
	return copyVerdict(verdict), err
}

// Revoke marks one keyring entry as revoked and advances the epoch.
func (v *Verifier) Revoke(fpr string, at time.Time) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.closed {
		return ErrClosed
	}
	if _, exists := v.keys[fpr]; !exists {
		return ErrUnknownKey
	}
	if _, exists := v.revoked[fpr]; exists {
		return nil
	}

	v.revoked[fpr] = at
	v.epoch++
	v.cache = make(map[string]cacheEntry)
	return nil
}

// Cached returns the verdict stored for one archive digest in the current epoch.
func (v *Verifier) Cached(digest string) (Verdict, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.closed {
		return Verdict{}, false
	}
	entry, exists := v.cache[digest]
	if !exists {
		return Verdict{}, false
	}
	return copyVerdict(entry.verdict), true
}

// Explain returns the recorded checks of one cached verdict.
func (v *Verifier) Explain(digest string) []Check {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.closed {
		return nil
	}
	entry, exists := v.cache[digest]
	if !exists {
		return nil
	}
	return copyChecks(entry.checks)
}

// Stats reports the counters.
func (v *Verifier) Stats() Stats {
	v.mu.Lock()
	defer v.mu.Unlock()

	return v.stats
}

// Epoch reports the current keyring epoch.
func (v *Verifier) Epoch() uint64 {
	v.mu.Lock()
	defer v.mu.Unlock()

	return v.epoch
}

// Reset clears the keyring, revocations, cache and counters.
func (v *Verifier) Reset() error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.closed {
		return ErrClosed
	}
	v.keys = make(map[string]TrustedKey)
	v.revoked = make(map[string]time.Time)
	v.cache = make(map[string]cacheEntry)
	v.stats = Stats{}
	v.epoch = 0
	return nil
}

// Close seals the verifier against further work.
func (v *Verifier) Close() error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.closed {
		return nil
	}
	v.closed = true
	return nil
}

func (v *Verifier) evaluateLocked(a SignedArchive, verdict *Verdict, checks *[]Check) error {
	if err := validateArchive(a); err != nil {
		*checks = append(*checks, Check{Name: "archive", OK: false, Detail: err.Error()})
		return err
	}
	*checks = append(*checks, Check{Name: "archive", OK: true, Detail: "metadata is complete"})

	if a.Manifest != nil {
		if len(a.Manifest) != len(a.Members) {
			*checks = append(*checks, Check{
				Name:   "manifest",
				OK:     false,
				Detail: "manifest and archive member counts differ",
			})
			return ErrManifestIncomplete
		}
		for i := range a.Members {
			if a.Manifest[i] != a.Members[i] {
				*checks = append(*checks, Check{
					Name:   "manifest",
					OK:     false,
					Detail: "manifest does not match archive members",
				})
				return ErrManifestIncomplete
			}
		}
		*checks = append(*checks, Check{Name: "manifest", OK: true, Detail: "manifest matches archive members"})
	} else {
		*checks = append(*checks, Check{Name: "manifest", OK: true, Detail: "manifest not supplied"})
	}

	if len(a.Sigs) == 0 {
		*checks = append(*checks, Check{Name: "signatures", OK: false, Detail: ErrUnsigned.Error()})
		return ErrUnsigned
	}
	*checks = append(*checks, Check{Name: "signatures", OK: true, Detail: "archive has signatures"})

	signers := make(map[string]struct{}, len(a.Sigs))
	for _, sig := range a.Sigs {
		if _, exists := v.keys[sig.Fpr]; !exists {
			*checks = append(*checks, Check{Name: "keyring", OK: false, Detail: ErrUnknownKey.Error()})
			return ErrUnknownKey
		}
		signers[sig.Fpr] = struct{}{}
	}
	*checks = append(*checks, Check{Name: "keyring", OK: true, Detail: "all signers are trusted keys"})

	unique := make([]string, 0, len(signers))
	for fpr := range signers {
		unique = append(unique, fpr)
	}
	sort.Strings(unique)
	verdict.Signers = append([]string(nil), unique...)

	for _, sig := range a.Sigs {
		if sig.Digest != a.Digest {
			*checks = append(*checks, Check{Name: "digest", OK: false, Detail: ErrDigestMismatch.Error()})
			return ErrDigestMismatch
		}
	}
	*checks = append(*checks, Check{Name: "digest", OK: true, Detail: "signature digests match the archive"})

	for _, fpr := range unique {
		if _, revoked := v.revoked[fpr]; revoked {
			*checks = append(*checks, Check{Name: "revocation", OK: false, Detail: ErrRevoked.Error()})
			return ErrRevoked
		}
	}
	*checks = append(*checks, Check{Name: "revocation", OK: true, Detail: "no signer is revoked"})

	full, marginal := 0, 0
	for _, fpr := range unique {
		switch v.keys[fpr].Level {
		case TrustFull:
			full++
		case TrustMarginal:
			marginal++
		}
	}

	if full == 0 {
		*checks = append(*checks, Check{Name: "full-trust", OK: false, Detail: ErrUntrusted.Error()})
		return ErrUntrusted
	}
	*checks = append(*checks, Check{Name: "full-trust", OK: true, Detail: "at least one signer is fully trusted"})

	if marginal > 0 && marginal < v.cfg.Threshold {
		*checks = append(*checks, Check{
			Name:   "marginal-threshold",
			OK:     false,
			Detail: ErrUntrusted.Error(),
		})
		return ErrUntrusted
	}
	*checks = append(*checks, Check{
		Name:   "marginal-threshold",
		OK:     true,
		Detail: "marginal signatures meet the threshold when present",
	})

	total := full
	if marginal >= v.cfg.Threshold {
		total += marginal
	}
	if total < v.cfg.MinSignatures {
		*checks = append(*checks, Check{Name: "minimum-signatures", OK: false, Detail: ErrTooFewSignatures.Error()})
		return ErrTooFewSignatures
	}
	*checks = append(*checks, Check{Name: "minimum-signatures", OK: true, Detail: "signature count meets the policy"})

	return nil
}

func validateArchive(a SignedArchive) error {
	if a.Digest == "" || len(a.Members) == 0 || len(a.Payload) == 0 {
		return ErrBadArchive
	}
	return nil
}

func copyVerdict(verdict Verdict) Verdict {
	verdict.Signers = append([]string(nil), verdict.Signers...)
	return verdict
}

func copyChecks(checks []Check) []Check {
	return append([]Check(nil), checks...)
}

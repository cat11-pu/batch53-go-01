// Package task verifies detached signatures of package archives against a
// trusted keyring, counts marginal signers towards a policy threshold, and
// caches verdicts per keyring epoch.
package task

import (
	"errors"
	"time"
)

// errNotImplemented marks behaviour that still needs to be written.
var errNotImplemented = errors.New("not implemented")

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
	cfg Config
}

// NewVerifier builds a verifier with the given policy.
func NewVerifier(cfg Config) *Verifier { return &Verifier{cfg: cfg} }

// Keyring replaces the trusted keys and advances the epoch.
func (v *Verifier) Keyring(keys []TrustedKey) (uint64, error) { return 0, errNotImplemented }

// Load reads the metadata of one archive.
func (v *Verifier) Load(a SignedArchive) (Meta, error) { return Meta{}, errNotImplemented }

// Verify checks signatures, trust and revocation for one archive.
func (v *Verifier) Verify(a SignedArchive) (Verdict, error) { return Verdict{}, errNotImplemented }

// Revoke marks one keyring entry as revoked and advances the epoch.
func (v *Verifier) Revoke(fpr string, at time.Time) error { return errNotImplemented }

// Cached returns the verdict stored for one archive digest in the current epoch.
func (v *Verifier) Cached(digest string) (Verdict, bool) { return Verdict{}, false }

// Explain returns the recorded checks of one cached verdict.
func (v *Verifier) Explain(digest string) []Check { return nil }

// Stats reports the counters.
func (v *Verifier) Stats() Stats { return Stats{} }

// Epoch reports the current keyring epoch.
func (v *Verifier) Epoch() uint64 { return 0 }

// Reset clears the keyring, revocations, cache and counters.
func (v *Verifier) Reset() error { return errNotImplemented }

// Close seals the verifier against further work.
func (v *Verifier) Close() error { return errNotImplemented }

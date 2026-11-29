package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrMalformedToken = errors.New("malformed token")
	ErrAlgNotAllowed  = errors.New("algorithm not allowed")
	ErrKeyAlgMismatch = errors.New("key algorithm mismatch")
	ErrUnknownKid     = errors.New("unknown key id")
	ErrBadSignature   = errors.New("bad signature")
	ErrStateCorrupt   = errors.New("verify state corrupt")
)

const defaultMaxKidCache = 8

type TokenHeader struct {
	Alg  string
	Kid  string
	Typ  string
	Crit []string
}

type Policy struct {
	AllowedAlgs []string
	MaxKidCache int
}

type Key struct {
	Kid     string
	Alg     string
	Secret  string
	Version int
}

type KeySource struct {
	Keys []Key
}

type Claims struct {
	Subject  string
	Issuer   string
	Audience string
	Kid      string
}

type Verdict struct {
	OK   bool
	Code string
}

type VerifyState struct {
	Failures int
	Kids     int
	Version  int
}

type Option func(*Verifier)

type Verifier struct {
	pol  Policy
	mu   sync.Mutex
	st   VerifyState
	kids map[string]Key
}

func NewVerifier(pol Policy, opts ...Option) *Verifier {
	v := &Verifier{pol: pol, kids: make(map[string]Key)}
	for _, opt := range opts {
		if opt != nil {
			opt(v)
		}
	}
	return v
}

func WithAllowedAlgs(algs []string) Option {
	return func(v *Verifier) {
		v.pol.AllowedAlgs = algs
	}
}

func WithMaxKidCache(n int) Option {
	return func(v *Verifier) {
		v.pol.MaxKidCache = n
	}
}

func (v *Verifier) Parse(token string) (TokenHeader, error) {
	return TokenHeader{}, errNotImplemented
}

func (v *Verifier) Pin(h TokenHeader, pol Policy) (TokenHeader, error) {
	return TokenHeader{}, errNotImplemented
}

func (v *Verifier) ResolveKey(h TokenHeader, ks KeySource) (Key, error) {
	return Key{}, errNotImplemented
}

func (v *Verifier) Verify(token string, ks KeySource) (Claims, error) {
	return Claims{}, errNotImplemented
}

func (v *Verifier) Audit(token string) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

func (v *Verifier) Snapshot() (VerifyState, error) {
	return VerifyState{}, errNotImplemented
}

func (v *Verifier) Restore(s VerifyState) error {
	return errNotImplemented
}

func (v *Verifier) Failures() int {
	return 0
}

package task

import (
	"bytes"
	"crypto"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"hash"
	"strings"
	"sync"
)

var (
	ErrMalformedToken = errors.New("malformed token")
	ErrAlgNotAllowed  = errors.New("algorithm not allowed")
	ErrKeyAlgMismatch = errors.New("key algorithm mismatch")
	ErrUnknownKid     = errors.New("unknown key id")
	ErrBadSignature   = errors.New("bad signature")
	ErrStateCorrupt   = errors.New("verify state corrupt")
)

const (
	defaultMaxKidCache = 8
	verifyStateVersion = 1
)

var defaultAllowedAlgs = []string{"HS256", "RS256"}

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

type kidCacheEntry struct {
	key      Key
	lastUsed uint64
}

type Verifier struct {
	pol Policy

	mu           sync.Mutex
	st           VerifyState
	kids         map[string]*kidCacheEntry
	restoredKids int
	useClock     uint64
}

func NewVerifier(pol Policy, opts ...Option) *Verifier {
	pol.AllowedAlgs = cloneStrings(pol.AllowedAlgs)
	if pol.MaxKidCache <= 0 {
		pol.MaxKidCache = defaultMaxKidCache
	}
	v := &Verifier{
		pol:  pol,
		kids: make(map[string]*kidCacheEntry),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(v)
		}
	}
	v.pol.AllowedAlgs = cloneStrings(v.pol.AllowedAlgs)
	if v.pol.MaxKidCache <= 0 {
		v.pol.MaxKidCache = defaultMaxKidCache
	}
	return v
}

func WithAllowedAlgs(algs []string) Option {
	return func(v *Verifier) {
		v.pol.AllowedAlgs = cloneStrings(algs)
	}
}

func WithMaxKidCache(n int) Option {
	return func(v *Verifier) {
		v.pol.MaxKidCache = n
	}
}

func (v *Verifier) Parse(token string) (TokenHeader, error) {
	h, _, err := v.parse(token)
	return h, err
}

func (v *Verifier) Pin(h TokenHeader, pol Policy) (TokenHeader, error) {
	if h.Alg == "" || strings.EqualFold(h.Alg, "none") {
		return h, ErrAlgNotAllowed
	}
	for _, alg := range v.allowedAlgs(pol) {
		if h.Alg == alg {
			return h, nil
		}
	}
	return h, ErrAlgNotAllowed
}

func (v *Verifier) ResolveKey(h TokenHeader, ks KeySource) (Key, error) {
	if err := checkCritical(h); err != nil {
		return Key{}, err
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if k, ok := findCurrentKey(ks, h.Kid); ok {
		if k.Alg != h.Alg {
			delete(v.kids, h.Kid)
			return Key{}, ErrKeyAlgMismatch
		}
		if !hmacSecretIsSymmetric(h.Alg, k.Secret) {
			delete(v.kids, h.Kid)
			return Key{}, ErrKeyAlgMismatch
		}
		v.storeLocked(k)
		return k, nil
	}

	if entry, ok := v.kids[h.Kid]; ok {
		if entry.key.Alg != h.Alg {
			return Key{}, ErrKeyAlgMismatch
		}
		if !hmacSecretIsSymmetric(h.Alg, entry.key.Secret) {
			return Key{}, ErrKeyAlgMismatch
		}
		v.touchLocked(h.Kid, entry)
		return entry.key, nil
	}

	return Key{}, ErrUnknownKid
}

func (v *Verifier) Verify(token string, ks KeySource) (claims Claims, err error) {
	h, parts, err := v.parse(token)
	if err != nil {
		v.recordFailure()
		return Claims{}, err
	}
	if _, err = v.Pin(h, v.pol); err != nil {
		v.recordFailure()
		return Claims{}, err
	}
	if err = checkCritical(h); err != nil {
		v.recordFailure()
		return Claims{}, err
	}
	key, err := v.ResolveKey(h, ks)
	if err != nil {
		v.recordFailure()
		return Claims{}, err
	}
	if err = verifySignature(h.Alg, key, parts[0]+"."+parts[1], parts[2]); err != nil {
		v.recordFailure()
		return Claims{}, err
	}

	claims, err = decodeClaims(parts[1], h.Kid)
	if err != nil {
		v.recordFailure()
		return Claims{}, err
	}
	return claims, nil
}

func (v *Verifier) Audit(token string) (Verdict, error) {
	h, err := v.Parse(token)
	if err != nil {
		return Verdict{Code: "malformed-token"}, nil
	}
	if _, err := v.Pin(h, v.pol); err != nil {
		return Verdict{Code: "alg-not-allowed"}, nil
	}
	if err := checkCritical(h); err != nil {
		return Verdict{Code: "crit-not-allowed"}, nil
	}
	return Verdict{OK: true}, nil
}

func (v *Verifier) Snapshot() (VerifyState, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	st := v.st
	st.Kids = len(v.kids) + v.restoredKids
	st.Version = verifyStateVersion
	return st, nil
}

func (v *Verifier) Restore(s VerifyState) error {
	if s.Failures < 0 || s.Kids < 0 || s.Version < 0 || s.Version > verifyStateVersion {
		return ErrStateCorrupt
	}
	if s.Kids > v.maxKidCache() {
		return ErrStateCorrupt
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	v.st = VerifyState{
		Failures: s.Failures,
		Kids:     s.Kids,
		Version:  verifyStateVersion,
	}
	v.kids = make(map[string]*kidCacheEntry)
	v.restoredKids = s.Kids
	v.useClock = 0
	return nil
}

func (v *Verifier) Failures() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.st.Failures
}

func (v *Verifier) parse(token string) (TokenHeader, [3]string, error) {
	var parts [3]string
	segments := strings.Split(token, ".")
	if len(segments) != 3 {
		return TokenHeader{}, parts, ErrMalformedToken
	}
	copy(parts[:], segments)
	if parts[0] == "" || parts[1] == "" {
		return TokenHeader{}, parts, ErrMalformedToken
	}

	headerJSON, err := decodeSegment(parts[0])
	if err != nil {
		return TokenHeader{}, parts, ErrMalformedToken
	}
	h, err := decodeHeader(headerJSON)
	if err != nil {
		return TokenHeader{}, parts, ErrMalformedToken
	}
	if _, err := decodeSegment(parts[1]); err != nil {
		return TokenHeader{}, parts, ErrMalformedToken
	}
	if parts[2] != "" {
		if _, err := decodeSegment(parts[2]); err != nil {
			return TokenHeader{}, parts, ErrMalformedToken
		}
	}
	return h, parts, nil
}

func decodeHeader(data []byte) (TokenHeader, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return TokenHeader{}, ErrMalformedToken
	}
	var h TokenHeader
	if err := json.Unmarshal(trimmed, &h); err != nil {
		return TokenHeader{}, ErrMalformedToken
	}
	return h, nil
}

func decodeClaims(payload string, kid string) (Claims, error) {
	raw, err := decodeSegment(payload)
	if err != nil {
		return Claims{}, ErrMalformedToken
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return Claims{}, ErrMalformedToken
	}
	var body struct {
		Subject  string `json:"sub"`
		Issuer   string `json:"iss"`
		Audience string `json:"aud"`
	}
	if err := json.Unmarshal(trimmed, &body); err != nil {
		return Claims{}, ErrMalformedToken
	}
	return Claims{
		Subject:  body.Subject,
		Issuer:   body.Issuer,
		Audience: body.Audience,
		Kid:      kid,
	}, nil
}

func decodeSegment(segment string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(segment)
}

func hmacSecretIsSymmetric(alg string, secret string) bool {
	if _, ok := hmacHashFunc(alg); !ok {
		return true
	}
	_, err := parseRSAPublicKey(secret)
	return err != nil
}

func checkCritical(h TokenHeader) error {
	if len(h.Crit) != 0 {
		return ErrAlgNotAllowed
	}
	return nil
}

func (v *Verifier) allowedAlgs(pol Policy) []string {
	if len(pol.AllowedAlgs) != 0 {
		return pol.AllowedAlgs
	}
	if len(v.pol.AllowedAlgs) != 0 {
		return v.pol.AllowedAlgs
	}
	return defaultAllowedAlgs
}

func (v *Verifier) maxKidCache() int {
	if v.pol.MaxKidCache > 0 {
		return v.pol.MaxKidCache
	}
	return defaultMaxKidCache
}

func findCurrentKey(ks KeySource, kid string) (Key, bool) {
	var current Key
	found := false
	for _, k := range ks.Keys {
		if k.Kid != kid {
			continue
		}
		if !found || k.Version > current.Version {
			current = k
			found = true
		}
	}
	return current, found
}

func (v *Verifier) storeLocked(k Key) {
	if entry, ok := v.kids[k.Kid]; ok {
		entry.key = k
		v.touchLocked(k.Kid, entry)
		return
	}
	if v.restoredKids > 0 {
		v.restoredKids--
	} else if len(v.kids) >= v.maxKidCache() {
		if !v.evictLocked("", k) {
			return
		}
	}
	v.useClock++
	v.kids[k.Kid] = &kidCacheEntry{key: k, lastUsed: v.useClock}
}

func (v *Verifier) touchLocked(kid string, entry *kidCacheEntry) {
	v.useClock++
	entry.lastUsed = v.useClock
	v.kids[kid] = entry
}

func (v *Verifier) evictLocked(excludeKid string, incoming Key) bool {
	if v.restoredKids > 0 {
		v.restoredKids--
		return true
	}

	maxVersion := incoming.Version
	for _, entry := range v.kids {
		if entry.key.Version > maxVersion {
			maxVersion = entry.key.Version
		}
	}

	victim := ""
	var victimUsed uint64
	for kid, entry := range v.kids {
		if kid == excludeKid || entry.key.Version >= maxVersion {
			continue
		}
		if victim == "" || entry.lastUsed < victimUsed || (entry.lastUsed == victimUsed && kid < victim) {
			victim = kid
			victimUsed = entry.lastUsed
		}
	}
	if victim == "" {
		if incoming.Version < maxVersion {
			return false
		}
		for kid, entry := range v.kids {
			if kid == excludeKid {
				continue
			}
			if victim == "" || entry.lastUsed < victimUsed || (entry.lastUsed == victimUsed && kid < victim) {
				victim = kid
				victimUsed = entry.lastUsed
			}
		}
	}
	if victim != "" {
		delete(v.kids, victim)
		return true
	}
	return false
}

func (v *Verifier) recordFailure() {
	v.mu.Lock()
	v.st.Failures++
	v.mu.Unlock()
}

func verifySignature(alg string, key Key, signingInput string, encodedSignature string) error {
	signature, err := decodeSegment(encodedSignature)
	if err != nil {
		return ErrBadSignature
	}

	switch alg {
	case "HS256", "HS384", "HS512":
		hashFunc, ok := hmacHashFunc(alg)
		if !ok {
			return ErrAlgNotAllowed
		}
		mac := hmac.New(hashFunc, []byte(key.Secret))
		_, _ = mac.Write([]byte(signingInput))
		if !hmac.Equal(mac.Sum(nil), signature) {
			return ErrBadSignature
		}
		return nil
	case "RS256", "RS384", "RS512":
		pub, err := parseRSAPublicKey(key.Secret)
		if err != nil {
			return ErrBadSignature
		}
		hashFunc, cryptoHash, ok := rsaHashFunc(alg)
		if !ok {
			return ErrAlgNotAllowed
		}
		digest := hashFunc()
		_, _ = digest.Write([]byte(signingInput))
		if err := rsa.VerifyPKCS1v15(pub, cryptoHash, digest.Sum(nil), signature); err != nil {
			return ErrBadSignature
		}
		return nil
	default:
		return ErrAlgNotAllowed
	}
}

func hmacHashFunc(alg string) (func() hash.Hash, bool) {
	switch alg {
	case "HS256":
		return sha256.New, true
	case "HS384":
		return sha512.New384, true
	case "HS512":
		return sha512.New, true
	default:
		return nil, false
	}
}

func rsaHashFunc(alg string) (func() hash.Hash, crypto.Hash, bool) {
	switch alg {
	case "RS256":
		return sha256.New, crypto.SHA256, true
	case "RS384":
		return sha512.New384, crypto.SHA384, true
	case "RS512":
		return sha512.New, crypto.SHA512, true
	default:
		return nil, 0, false
	}
}

func parseRSAPublicKey(secret string) (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(secret))
	if block == nil {
		return nil, ErrKeyAlgMismatch
	}

	if cert, err := x509.ParseCertificate(block.Bytes); err == nil {
		if pub, ok := cert.PublicKey.(*rsa.PublicKey); ok {
			return pub, nil
		}
	}
	if parsed, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
		if pub, ok := parsed.(*rsa.PublicKey); ok {
			return pub, nil
		}
	}
	if pub, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
		return pub, nil
	}
	return nil, ErrKeyAlgMismatch
}

func cloneStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, len(values))
	copy(out, values)
	return out
}

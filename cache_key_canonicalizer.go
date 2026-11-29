// Package task derives poison resistant cache keys from request dimensions
// and keeps a first-writer-wins response table per tenant.
package task

import "errors"

// errNotImplemented marks behaviour that still has to be written.
var errNotImplemented = errors.New("not implemented")

// Errors returned by the cache key module.
var (
	ErrNoTenant           = errors.New("tenant is empty")
	ErrMethodNotCacheable = errors.New("method is not cacheable")
	ErrBadPath            = errors.New("path is invalid")
	ErrBadQuery           = errors.New("query string is invalid")
	ErrZeroKey            = errors.New("cache key is empty")
	ErrVaryNotAllowed     = errors.New("vary header is not allowed")
	ErrKeyTooLong         = errors.New("cache key exceeds byte limit")
	ErrResponseTooLarge   = errors.New("response exceeds byte limit")
	ErrBadState           = errors.New("key table state is invalid")
)

// Defaults and caps used by the cache key module.
const (
	// DefaultMaxKeyBytes caps one canonical cache key.
	DefaultMaxKeyBytes = 1024
	// DefaultMaxEntries caps how many keys the table holds.
	DefaultMaxEntries = 64
	// DefaultMaxBodyBytes caps one cached response body.
	DefaultMaxBodyBytes = 65536
)

// Request is one inbound request slice used to derive a cache key.
type Request struct {
	Tenant  string
	Method  string
	Host    string
	Path    string
	Query   string
	Headers map[string][]string
}

// CacheKey is the derived key of one request.
type CacheKey struct {
	Tenant    string
	Method    string
	Host      string
	Path      string
	Query     string
	Headers   map[string][]string
	VaryNames []string
}

// Response is one cacheable response.
type Response struct {
	Status int
	Body   []byte
}

// Verdict is the outcome of one store attempt.
type Verdict struct {
	Stored  bool
	Evicted []string
	Reason  string
}

// KeyEntry is one cached response with its use clock.
type KeyEntry struct {
	Key  string
	Resp Response
	Used int64
}

// KeyTableState is the full replaceable state of the key table.
type KeyTableState struct {
	Entries      []KeyEntry
	Clock        int64
	MaxKeyBytes  int
	MaxEntries   int
	MaxBodyBytes int
}

// Option configures process-wide defaults.
type Option func(*options)

// options carries the process-wide defaults.
type options struct {
	maxKeyBytes  int
	maxEntries   int
	maxBodyBytes int
}

// Derive validates one request and derives its cache key.
func Derive(req Request) (CacheKey, error) { return CacheKey{}, errNotImplemented }

// Canonical renders a cache key as the canonical string.
func Canonical(k CacheKey) (string, error) { return "", errNotImplemented }

// Vary replaces the keyed header names of one cache key.
func Vary(k CacheKey, names []string) (CacheKey, error) { return CacheKey{}, errNotImplemented }

// VaryList parses a comma separated Vary header into keyed header names.
func VaryList(header string) ([]string, error) { return nil, errNotImplemented }

// Store writes one response under its key, first writer wins.
func Store(k CacheKey, resp Response) (Verdict, error) { return Verdict{}, errNotImplemented }

// Lookup reads one cached response and refreshes its use clock.
func Lookup(k CacheKey) (Response, bool) { return Response{}, false }

// Snapshot serialises the key table and the three limits.
func Snapshot() (KeyTableState, error) { return KeyTableState{}, errNotImplemented }

// Restore replaces the key table and limits, all or nothing.
func Restore(st KeyTableState) error { return errNotImplemented }

// WithMaxKeyBytes sets the canonical key length limit.
func WithMaxKeyBytes(n int) Option { return func(o *options) {} }

// WithMaxEntries sets the key table capacity.
func WithMaxEntries(n int) Option { return func(o *options) {} }

// WithMaxBodyBytes sets the response body limit.
func WithMaxBodyBytes(n int) Option { return func(o *options) {} }

// Configure applies defaults and clears the key table.
func Configure(opts ...Option) error { return errNotImplemented }

// Reset clears the key table and restores the default limits.
func Reset() {}

// Len reports how many keys the table holds.
func Len() int { return 0 }

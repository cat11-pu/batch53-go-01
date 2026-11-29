// Package task derives poison resistant cache keys from request dimensions
// and keeps a first-writer-wins response table per tenant.
package task

import (
	"errors"
	"net/url"
	"sort"
	"strings"
	"sync"
)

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

// allowedVaryNames is the closed set of headers that may key the cache.
var allowedVaryNames = map[string]bool{
	"accept":          true,
	"accept-encoding": true,
	"accept-language": true,
	"cookie":          true,
}

// table is the process-wide first-writer-wins response store.
type table struct {
	mu           sync.Mutex
	entries      map[string]KeyEntry
	clock        int64
	maxKeyBytes  int
	maxEntries   int
	maxBodyBytes int
}

var store = table{
	entries:      map[string]KeyEntry{},
	maxKeyBytes:  DefaultMaxKeyBytes,
	maxEntries:   DefaultMaxEntries,
	maxBodyBytes: DefaultMaxBodyBytes,
}

// normalizeQuery sorts parameters by name and value and re-encodes them.
func normalizeQuery(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	vals, err := url.ParseQuery(raw)
	if err != nil {
		return "", ErrBadQuery
	}
	names := make([]string, 0, len(vals))
	for name := range vals {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, name := range names {
		vs := append([]string(nil), vals[name]...)
		sort.Strings(vs)
		for _, v := range vs {
			if b.Len() > 0 {
				b.WriteByte('&')
			}
			b.WriteString(url.QueryEscape(name))
			b.WriteByte('=')
			b.WriteString(url.QueryEscape(v))
		}
	}
	return b.String(), nil
}

// normalizeVaryNames lowercases, trims, dedupes and sorts vary names.
func normalizeVaryNames(names []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(names))
	for _, n := range names {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" {
			continue
		}
		if !allowedVaryNames[n] {
			return nil, ErrVaryNotAllowed
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out, nil
}

// headerValues finds header values case-insensitively.
func headerValues(headers map[string][]string, name string) []string {
	for k, vs := range headers {
		if strings.EqualFold(k, name) {
			return vs
		}
	}
	return nil
}

// render builds the canonical string without any length check.
func render(k CacheKey) (string, error) {
	tenant := strings.TrimSpace(k.Tenant)
	if tenant == "" {
		return "", ErrZeroKey
	}
	method := strings.ToUpper(strings.TrimSpace(k.Method))
	host := strings.ToLower(strings.TrimSpace(k.Host))
	query, err := normalizeQuery(k.Query)
	if err != nil {
		return "", err
	}
	names := make([]string, 0, len(k.VaryNames))
	seen := map[string]bool{}
	for _, n := range k.VaryNames {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		names = append(names, n)
	}
	sort.Strings(names)
	dims := make([]string, 0, len(names))
	for _, n := range names {
		vs := headerValues(k.Headers, n)
		if len(vs) == 0 {
			continue
		}
		dims = append(dims, n+"="+strings.Join(vs, ","))
	}
	dim := "-"
	if len(dims) > 0 {
		dim = strings.Join(dims, "&")
	}
	parts := []string{tenant, method, host, k.Path, query, dim}
	return strings.Join(parts, "|"), nil
}

// Derive validates one request and derives its cache key.
func Derive(req Request) (CacheKey, error) {
	tenant := strings.TrimSpace(req.Tenant)
	if tenant == "" {
		return CacheKey{}, ErrNoTenant
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method != "GET" && method != "HEAD" {
		return CacheKey{}, ErrMethodNotCacheable
	}
	if !strings.HasPrefix(req.Path, "/") {
		return CacheKey{}, ErrBadPath
	}
	query, err := normalizeQuery(req.Query)
	if err != nil {
		return CacheKey{}, err
	}
	headers := make(map[string][]string, len(req.Headers))
	for name, vs := range req.Headers {
		lower := strings.ToLower(strings.TrimSpace(name))
		if lower == "" {
			continue
		}
		headers[lower] = append(headers[lower], vs...)
	}
	vary, err := normalizeVaryNames([]string{"accept", "accept-encoding", "accept-language", "cookie"})
	if err != nil {
		return CacheKey{}, err
	}
	return CacheKey{
		Tenant:    tenant,
		Method:    method,
		Host:      strings.ToLower(strings.TrimSpace(req.Host)),
		Path:      req.Path,
		Query:     query,
		Headers:   headers,
		VaryNames: vary,
	}, nil
}

// Canonical renders a cache key as the canonical string.
func Canonical(k CacheKey) (string, error) {
	s, err := render(k)
	if err != nil {
		return "", err
	}
	store.mu.Lock()
	limit := store.maxKeyBytes
	store.mu.Unlock()
	if len(s) > limit {
		return "", ErrKeyTooLong
	}
	return s, nil
}

// Vary replaces the keyed header names of one cache key.
func Vary(k CacheKey, names []string) (CacheKey, error) {
	vary, err := normalizeVaryNames(names)
	if err != nil {
		return CacheKey{}, err
	}
	k.VaryNames = vary
	return k, nil
}

// VaryList parses a comma separated Vary header into keyed header names.
func VaryList(header string) ([]string, error) {
	if strings.TrimSpace(header) == "" {
		return nil, nil
	}
	return normalizeVaryNames(strings.Split(header, ","))
}

// Store writes one response under its key, first writer wins.
func Store(k CacheKey, resp Response) (Verdict, error) {
	key, err := Canonical(k)
	if err != nil {
		return Verdict{}, err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(resp.Body) > store.maxBodyBytes {
		return Verdict{}, ErrResponseTooLarge
	}
	if _, ok := store.entries[key]; ok {
		return Verdict{Stored: false, Reason: "exists"}, nil
	}
	var evicted []string
	for len(store.entries) >= store.maxEntries && len(store.entries) > 0 {
		var oldest string
		var oldestUsed int64
		first := true
		for ekey, e := range store.entries {
			if first || e.Used < oldestUsed {
				oldest, oldestUsed, first = ekey, e.Used, false
			}
		}
		delete(store.entries, oldest)
		evicted = append(evicted, oldest)
	}
	store.clock++
	store.entries[key] = KeyEntry{Key: key, Resp: resp, Used: store.clock}
	return Verdict{Stored: true, Evicted: evicted}, nil
}

// Lookup reads one cached response and refreshes its use clock.
func Lookup(k CacheKey) (Response, bool) {
	key, err := Canonical(k)
	if err != nil {
		return Response{}, false
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	e, ok := store.entries[key]
	if !ok {
		return Response{}, false
	}
	store.clock++
	e.Used = store.clock
	store.entries[key] = e
	body := append([]byte(nil), e.Resp.Body...)
	return Response{Status: e.Resp.Status, Body: body}, true
}

// Snapshot serialises the key table and the three limits.
func Snapshot() (KeyTableState, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	st := KeyTableState{
		Entries:      make([]KeyEntry, 0, len(store.entries)),
		Clock:        store.clock,
		MaxKeyBytes:  store.maxKeyBytes,
		MaxEntries:   store.maxEntries,
		MaxBodyBytes: store.maxBodyBytes,
	}
	for _, e := range store.entries {
		body := append([]byte(nil), e.Resp.Body...)
		st.Entries = append(st.Entries, KeyEntry{
			Key:  e.Key,
			Resp: Response{Status: e.Resp.Status, Body: body},
			Used: e.Used,
		})
	}
	sort.Slice(st.Entries, func(i, j int) bool { return st.Entries[i].Key < st.Entries[j].Key })
	return st, nil
}

// Restore replaces the key table and limits, all or nothing.
func Restore(st KeyTableState) error {
	if st.MaxKeyBytes < 0 || st.MaxEntries < 0 || st.MaxBodyBytes < 0 {
		return ErrBadState
	}
	entries := make(map[string]KeyEntry, len(st.Entries))
	var maxUsed int64
	for _, e := range st.Entries {
		if e.Key == "" {
			return ErrBadState
		}
		if _, dup := entries[e.Key]; dup {
			return ErrBadState
		}
		body := append([]byte(nil), e.Resp.Body...)
		entries[e.Key] = KeyEntry{
			Key:  e.Key,
			Resp: Response{Status: e.Resp.Status, Body: body},
			Used: e.Used,
		}
		if e.Used > maxUsed {
			maxUsed = e.Used
		}
	}
	clock := st.Clock
	if maxUsed > clock {
		clock = maxUsed
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	store.entries = entries
	store.clock = clock
	store.maxKeyBytes = st.MaxKeyBytes
	store.maxEntries = st.MaxEntries
	store.maxBodyBytes = st.MaxBodyBytes
	return nil
}

// WithMaxKeyBytes sets the canonical key length limit.
func WithMaxKeyBytes(n int) Option { return func(o *options) { o.maxKeyBytes = n } }

// WithMaxEntries sets the key table capacity.
func WithMaxEntries(n int) Option { return func(o *options) { o.maxEntries = n } }

// WithMaxBodyBytes sets the response body limit.
func WithMaxBodyBytes(n int) Option { return func(o *options) { o.maxBodyBytes = n } }

// Configure applies defaults and clears the key table.
func Configure(opts ...Option) error {
	o := options{
		maxKeyBytes:  DefaultMaxKeyBytes,
		maxEntries:   DefaultMaxEntries,
		maxBodyBytes: DefaultMaxBodyBytes,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	if o.maxKeyBytes < 0 || o.maxEntries < 0 || o.maxBodyBytes < 0 {
		return ErrBadState
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	store.entries = map[string]KeyEntry{}
	store.clock = 0
	store.maxKeyBytes = o.maxKeyBytes
	store.maxEntries = o.maxEntries
	store.maxBodyBytes = o.maxBodyBytes
	return nil
}

// Reset clears the key table and restores the default limits.
func Reset() {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.entries = map[string]KeyEntry{}
	store.clock = 0
	store.maxKeyBytes = DefaultMaxKeyBytes
	store.maxEntries = DefaultMaxEntries
	store.maxBodyBytes = DefaultMaxBodyBytes
}

// Len reports how many keys the table holds.
func Len() int {
	store.mu.Lock()
	defer store.mu.Unlock()
	return len(store.entries)
}

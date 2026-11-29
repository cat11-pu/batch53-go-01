package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-20"
)

func baseRequest() impl.Request {
	return impl.Request{
		Tenant: "t1",
		Method: "GET",
		Host:   "API.Example.com",
		Path:   "/v1/items",
		Query:  "b=2&a=1",
		Headers: map[string][]string{
			"Accept": {"application/json"},
		},
	}
}

func TestDeriveRejectsEmptyTenant(t *testing.T) {
	impl.Reset()
	req := baseRequest()
	req.Tenant = ""
	if _, err := impl.Derive(req); !errors.Is(err, impl.ErrNoTenant) {
		t.Fatalf("want ErrNoTenant, got %v", err)
	}
	req.Tenant = "   "
	if _, err := impl.Derive(req); !errors.Is(err, impl.ErrNoTenant) {
		t.Fatalf("want ErrNoTenant for blank tenant, got %v", err)
	}
}

func TestDeriveRejectsPostMethod(t *testing.T) {
	impl.Reset()
	req := baseRequest()
	req.Method = "POST"
	if _, err := impl.Derive(req); !errors.Is(err, impl.ErrMethodNotCacheable) {
		t.Fatalf("want ErrMethodNotCacheable, got %v", err)
	}
	req.Method = "HEAD"
	k, err := impl.Derive(req)
	if err != nil {
		t.Fatalf("HEAD must be cacheable: %v", err)
	}
	got, err := impl.Canonical(k)
	if err != nil {
		t.Fatalf("canonical: %v", err)
	}
	want := "t1|HEAD|api.example.com|/v1/items|a=1&b=2|accept=application/json"
	if got != want {
		t.Fatalf("want %q, got %q", want, got)
	}
}

func TestDeriveRejectsBadPath(t *testing.T) {
	impl.Reset()
	req := baseRequest()
	req.Path = "v1/items"
	if _, err := impl.Derive(req); !errors.Is(err, impl.ErrBadPath) {
		t.Fatalf("want ErrBadPath, got %v", err)
	}
}

func TestDeriveRejectsBadQuery(t *testing.T) {
	impl.Reset()
	req := baseRequest()
	req.Query = "a=%zz"
	if _, err := impl.Derive(req); !errors.Is(err, impl.ErrBadQuery) {
		t.Fatalf("want ErrBadQuery, got %v", err)
	}
}

func TestCanonicalFormat(t *testing.T) {
	impl.Reset()
	k, err := impl.Derive(baseRequest())
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	got, err := impl.Canonical(k)
	if err != nil {
		t.Fatalf("canonical: %v", err)
	}
	want := "t1|GET|api.example.com|/v1/items|a=1&b=2|accept=application/json"
	if got != want {
		t.Fatalf("want %q, got %q", want, got)
	}
}

func TestCanonicalSortsQuery(t *testing.T) {
	impl.Reset()
	first := baseRequest()
	second := baseRequest()
	second.Query = "a=1&b=2"
	c1, err := impl.Derive(first)
	if err != nil {
		t.Fatalf("derive first: %v", err)
	}
	c2, err := impl.Derive(second)
	if err != nil {
		t.Fatalf("derive second: %v", err)
	}
	s1, err := impl.Canonical(c1)
	if err != nil {
		t.Fatalf("canonical first: %v", err)
	}
	s2, err := impl.Canonical(c2)
	if err != nil {
		t.Fatalf("canonical second: %v", err)
	}
	if s1 != s2 {
		t.Fatalf("query order must not change the key: %q vs %q", s1, s2)
	}
	third := baseRequest()
	third.Query = "a=1&b=3"
	c3, err := impl.Derive(third)
	if err != nil {
		t.Fatalf("derive third: %v", err)
	}
	s3, err := impl.Canonical(c3)
	if err != nil {
		t.Fatalf("canonical third: %v", err)
	}
	if s1 == s3 {
		t.Fatalf("different query values must change the key")
	}
}

func TestCanonicalStripsUnkeyedHeaders(t *testing.T) {
	impl.Reset()
	first := baseRequest()
	first.Headers["X-Trace-Id"] = []string{"trace-a"}
	second := baseRequest()
	second.Headers["X-Trace-Id"] = []string{"trace-b"}
	k1, err := impl.Derive(first)
	if err != nil {
		t.Fatalf("derive first: %v", err)
	}
	k2, err := impl.Derive(second)
	if err != nil {
		t.Fatalf("derive second: %v", err)
	}
	s1, err := impl.Canonical(k1)
	if err != nil {
		t.Fatalf("canonical first: %v", err)
	}
	s2, err := impl.Canonical(k2)
	if err != nil {
		t.Fatalf("canonical second: %v", err)
	}
	if s1 != s2 {
		t.Fatalf("unkeyed header must be stripped: %q vs %q", s1, s2)
	}
}

func TestCanonicalHostLowercased(t *testing.T) {
	impl.Reset()
	lower := baseRequest()
	lower.Host = "api.example.com"
	k1, err := impl.Derive(baseRequest())
	if err != nil {
		t.Fatalf("derive upper: %v", err)
	}
	k2, err := impl.Derive(lower)
	if err != nil {
		t.Fatalf("derive lower: %v", err)
	}
	s1, err := impl.Canonical(k1)
	if err != nil {
		t.Fatalf("canonical upper: %v", err)
	}
	s2, err := impl.Canonical(k2)
	if err != nil {
		t.Fatalf("canonical lower: %v", err)
	}
	if s1 != s2 {
		t.Fatalf("host case must not change the key: %q vs %q", s1, s2)
	}
}

func TestVaryRejectsUnlistedHeader(t *testing.T) {
	impl.Reset()
	k, err := impl.Derive(baseRequest())
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	if _, err := impl.Vary(k, []string{"x-trace-id"}); !errors.Is(err, impl.ErrVaryNotAllowed) {
		t.Fatalf("want ErrVaryNotAllowed, got %v", err)
	}
}

func TestVarySortsAndDeduplicates(t *testing.T) {
	impl.Reset()
	req := baseRequest()
	req.Headers["Accept-Encoding"] = []string{"gzip"}
	k, err := impl.Derive(req)
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	k1, err := impl.Vary(k, []string{"accept-encoding", "accept"})
	if err != nil {
		t.Fatalf("vary first: %v", err)
	}
	k2, err := impl.Vary(k, []string{"accept", "accept-encoding", "accept"})
	if err != nil {
		t.Fatalf("vary second: %v", err)
	}
	s1, err := impl.Canonical(k1)
	if err != nil {
		t.Fatalf("canonical first: %v", err)
	}
	s2, err := impl.Canonical(k2)
	if err != nil {
		t.Fatalf("canonical second: %v", err)
	}
	want := "t1|GET|api.example.com|/v1/items|a=1&b=2|accept=application/json&accept-encoding=gzip"
	if s1 != want {
		t.Fatalf("want %q, got %q", want, s1)
	}
	if s2 != want {
		t.Fatalf("want %q, got %q", want, s2)
	}
}

func TestStoreFirstWriterWins(t *testing.T) {
	impl.Reset()
	k, err := impl.Derive(baseRequest())
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	first, err := impl.Store(k, impl.Response{Status: 200, Body: []byte("first")})
	if err != nil {
		t.Fatalf("first store: %v", err)
	}
	if !first.Stored {
		t.Fatalf("first writer must win: %+v", first)
	}
	second, err := impl.Store(k, impl.Response{Status: 200, Body: []byte("second")})
	if err != nil {
		t.Fatalf("second store: %v", err)
	}
	if second.Stored || second.Reason != "exists" {
		t.Fatalf("want stored=false reason=exists, got %+v", second)
	}
	got, ok := impl.Lookup(k)
	if !ok || string(got.Body) != "first" {
		t.Fatalf("want first body, got %q ok=%v", got.Body, ok)
	}
	if impl.Len() != 1 {
		t.Fatalf("want one entry, got %d", impl.Len())
	}
}

func TestStoreRejectsOversizedResponse(t *testing.T) {
	impl.Reset()
	if err := impl.Configure(impl.WithMaxBodyBytes(4)); err != nil {
		t.Fatalf("configure: %v", err)
	}
	k, err := impl.Derive(baseRequest())
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	if _, err := impl.Store(k, impl.Response{Status: 200, Body: []byte("12345")}); !errors.Is(err, impl.ErrResponseTooLarge) {
		t.Fatalf("want ErrResponseTooLarge, got %v", err)
	}
}

func TestStoreEvictsLeastRecentlyUsed(t *testing.T) {
	impl.Reset()
	if err := impl.Configure(impl.WithMaxEntries(2)); err != nil {
		t.Fatalf("configure: %v", err)
	}
	derivePath := func(path string) impl.CacheKey {
		req := baseRequest()
		req.Path = path
		req.Query = ""
		k, err := impl.Derive(req)
		if err != nil {
			t.Fatalf("derive %s: %v", path, err)
		}
		return k
	}
	kA := derivePath("/a")
	kB := derivePath("/b")
	kC := derivePath("/c")
	if _, err := impl.Store(kA, impl.Response{Status: 200, Body: []byte("a")}); err != nil {
		t.Fatalf("store a: %v", err)
	}
	if _, err := impl.Store(kB, impl.Response{Status: 200, Body: []byte("b")}); err != nil {
		t.Fatalf("store b: %v", err)
	}
	if _, ok := impl.Lookup(kA); !ok {
		t.Fatalf("a must be present before eviction")
	}
	bCanon, err := impl.Canonical(kB)
	if err != nil {
		t.Fatalf("canonical b: %v", err)
	}
	v, err := impl.Store(kC, impl.Response{Status: 200, Body: []byte("c")})
	if err != nil {
		t.Fatalf("store c: %v", err)
	}
	if !v.Stored || len(v.Evicted) != 1 || v.Evicted[0] != bCanon {
		t.Fatalf("want b evicted, got %+v", v)
	}
	if impl.Len() != 2 {
		t.Fatalf("want two entries, got %d", impl.Len())
	}
	if _, ok := impl.Lookup(kB); ok {
		t.Fatalf("b must be evicted")
	}
	if _, ok := impl.Lookup(kA); !ok {
		t.Fatalf("a must stay cached")
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	impl.Reset()
	k, err := impl.Derive(baseRequest())
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	if _, err := impl.Store(k, impl.Response{Status: 200, Body: []byte("keep")}); err != nil {
		t.Fatalf("store: %v", err)
	}
	state, err := impl.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(state.Entries) != 1 {
		t.Fatalf("want one entry, got %d", len(state.Entries))
	}
	impl.Reset()
	if impl.Len() != 0 {
		t.Fatalf("reset must clear the table, got %d", impl.Len())
	}
	if err := impl.Restore(state); err != nil {
		t.Fatalf("restore: %v", err)
	}
	got, ok := impl.Lookup(k)
	if !ok || string(got.Body) != "keep" {
		t.Fatalf("want restored body keep, got %q ok=%v", got.Body, ok)
	}
	dup := impl.KeyTableState{
		Entries: []impl.KeyEntry{
			{Key: "x", Used: 1},
			{Key: "x", Used: 2},
		},
		Clock:        2,
		MaxKeyBytes:  impl.DefaultMaxKeyBytes,
		MaxEntries:   impl.DefaultMaxEntries,
		MaxBodyBytes: impl.DefaultMaxBodyBytes,
	}
	if err := impl.Restore(dup); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("want ErrBadState for duplicate keys, got %v", err)
	}
}

func TestConcurrentStoreSingleWinner(t *testing.T) {
	impl.Reset()
	k, err := impl.Derive(baseRequest())
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	const n = 16
	verdicts := make([]impl.Verdict, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			body := []byte{'b', byte('0' + i/10), byte('0' + i%10)}
			verdicts[i], errs[i] = impl.Store(k, impl.Response{Status: 200, Body: body})
		}(i)
	}
	wg.Wait()
	winners := 0
	winner := ""
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("goroutine %d store: %v", i, errs[i])
		}
		if verdicts[i].Stored {
			winners++
			winner = string([]byte{'b', byte('0' + i/10), byte('0' + i%10)})
		}
	}
	if winners != 1 {
		t.Fatalf("want exactly one winner, got %d", winners)
	}
	got, ok := impl.Lookup(k)
	if !ok || string(got.Body) != winner {
		t.Fatalf("want winner body %q, got %q ok=%v", winner, got.Body, ok)
	}
	if impl.Len() != 1 {
		t.Fatalf("want one entry, got %d", impl.Len())
	}
}

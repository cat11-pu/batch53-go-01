package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-13"
)

func TestParseOriginFormTarget(t *testing.T) {
	b := impl.NewBinder()
	a, err := b.Parse("GET /v1/x?y=1 HTTP/1.1")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if a.Path != "/v1/x?y=1" {
		t.Fatalf("want path /v1/x?y=1, got %q", a.Path)
	}
	if a.Absolute {
		t.Fatalf("origin form must not be absolute")
	}
	if a.Host != "" {
		t.Fatalf("want empty host, got %q", a.Host)
	}
}

func TestParseAbsoluteFormTarget(t *testing.T) {
	b := impl.NewBinder()
	a, err := b.Parse("GET http://origin.example.com:8080/v1/x HTTP/1.1")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !a.Absolute {
		t.Fatalf("want absolute form")
	}
	if a.Scheme != "http" {
		t.Fatalf("want scheme http, got %q", a.Scheme)
	}
	if a.Host != "origin.example.com" {
		t.Fatalf("want host origin.example.com, got %q", a.Host)
	}
	if a.Port != 8080 {
		t.Fatalf("want port 8080, got %d", a.Port)
	}
	if a.Path != "/v1/x" {
		t.Fatalf("want path /v1/x, got %q", a.Path)
	}
}

func TestParseRejectsBadRequestLine(t *testing.T) {
	b := impl.NewBinder()
	if _, err := b.Parse("GET / HTTP/9"); !errors.Is(err, impl.ErrBadRequestLine) {
		t.Fatalf("want ErrBadRequestLine, got %v", err)
	}
}

func TestWithHostAttachesPort(t *testing.T) {
	b := impl.NewBinder()
	a, err := b.WithHost(impl.Authority{Scheme: "https", Path: "/"}, "api.example.com:8443")
	if err != nil {
		t.Fatalf("with host: %v", err)
	}
	if a.Host != "api.example.com" {
		t.Fatalf("want host api.example.com, got %q", a.Host)
	}
	if a.Port != 8443 {
		t.Fatalf("want port 8443, got %d", a.Port)
	}
}

func TestWithHostRejectsDuplicateHeader(t *testing.T) {
	b := impl.NewBinder()
	if _, err := b.WithHost(impl.Authority{Scheme: "https"}, "a.example.com, b.example.com"); !errors.Is(err, impl.ErrDuplicateHost) {
		t.Fatalf("want ErrDuplicateHost, got %v", err)
	}
}

func TestNormalizeLowercasesAndDefaults(t *testing.T) {
	b := impl.NewBinder()
	a, err := b.Normalize(impl.Authority{Host: "API.Example.COM.", Scheme: "https"})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if a.Host != "api.example.com" {
		t.Fatalf("want api.example.com, got %q", a.Host)
	}
	if a.Port != 443 {
		t.Fatalf("want default port 443, got %d", a.Port)
	}
}

func TestNormalizeRejectsBadPort(t *testing.T) {
	b := impl.NewBinder()
	if _, err := b.Normalize(impl.Authority{Host: "api.example.com", Scheme: "https", Port: 70000}); !errors.Is(err, impl.ErrInvalidAuthority) {
		t.Fatalf("want ErrInvalidAuthority, got %v", err)
	}
}

func TestCanonicalOmitsDefaultPort(t *testing.T) {
	b := impl.NewBinder()
	got, err := b.Canonical(impl.Authority{Host: "api.example.com", Scheme: "https", Port: 443})
	if err != nil {
		t.Fatalf("canonical: %v", err)
	}
	if got != "api.example.com" {
		t.Fatalf("want api.example.com, got %q", got)
	}
	got, err = b.Canonical(impl.Authority{Host: "api.example.com", Scheme: "https", Port: 8443})
	if err != nil {
		t.Fatalf("canonical: %v", err)
	}
	if got != "api.example.com:8443" {
		t.Fatalf("want api.example.com:8443, got %q", got)
	}
}

func TestCheckExactMatch(t *testing.T) {
	b := impl.NewBinder()
	set := impl.Set{Version: 1, Entries: []impl.SetEntry{{Host: "api.example.com", Prefix: "/v1"}}}
	if err := b.Load(set); err != nil {
		t.Fatalf("load: %v", err)
	}
	v, err := b.Check(impl.Authority{Scheme: "https", Host: "api.example.com", Path: "/v1/items"}, set)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if !v.Allowed {
		t.Fatalf("want allowed, got %+v", v)
	}
	if v.Version != 1 {
		t.Fatalf("want version 1, got %d", v.Version)
	}
}

func TestCheckWildcardMatch(t *testing.T) {
	b := impl.NewBinder()
	set := impl.Set{Version: 1, Entries: []impl.SetEntry{{Host: "*.example.com"}}}
	if err := b.Load(set); err != nil {
		t.Fatalf("load: %v", err)
	}
	v, err := b.Check(impl.Authority{Scheme: "https", Host: "a.example.com", Path: "/"}, set)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if !v.Allowed {
		t.Fatalf("want wildcard match allowed, got %+v", v)
	}
}

func TestCheckRejectsUnlistedHost(t *testing.T) {
	b := impl.NewBinder()
	set := impl.Set{Version: 1, Entries: []impl.SetEntry{{Host: "api.example.com"}}}
	if err := b.Load(set); err != nil {
		t.Fatalf("load: %v", err)
	}
	v, err := b.Check(impl.Authority{Scheme: "https", Host: "evil.example.net", Path: "/"}, set)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if v.Allowed {
		t.Fatalf("want rejected, got %+v", v)
	}
	if v.Version != 1 {
		t.Fatalf("want version 1, got %d", v.Version)
	}
}

func TestBindRequiresMatchingDomain(t *testing.T) {
	b := impl.NewBinder()
	bound, err := b.Bind(impl.Authority{Scheme: "https", Host: "api.example.com"}, impl.Tenant{ID: "t-1", Domain: "example.com"})
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	if bound.Tenant != "t-1" {
		t.Fatalf("want tenant t-1, got %q", bound.Tenant)
	}
	if _, err := b.Bind(impl.Authority{Scheme: "https", Host: "api.example.com"}, impl.Tenant{ID: "t-2", Domain: "other.com"}); !errors.Is(err, impl.ErrTenantMismatch) {
		t.Fatalf("want ErrTenantMismatch, got %v", err)
	}
}

func TestLoadRejectsOverfullSet(t *testing.T) {
	b := impl.NewBinder(impl.WithMaxEntries(8))
	set1 := impl.Set{Version: 1, Entries: []impl.SetEntry{{Host: "api.example.com"}}}
	if err := b.Load(set1); err != nil {
		t.Fatalf("load set1: %v", err)
	}
	entries := make([]impl.SetEntry, 0, 9)
	for i := 0; i < 9; i++ {
		entries = append(entries, impl.SetEntry{Host: fmt.Sprintf("h%d.example.com", i)})
	}
	if err := b.Load(impl.Set{Version: 2, Entries: entries}); !errors.Is(err, impl.ErrSetFull) {
		t.Fatalf("want ErrSetFull, got %v", err)
	}
	if v, err := b.Check(impl.Authority{Scheme: "https", Host: "api.example.com", Path: "/"}, set1); err != nil || !v.Allowed {
		t.Fatalf("previous set must stay active, got %+v err=%v", v, err)
	}
}

func TestCheckUnderHotUpdateIsConsistent(t *testing.T) {
	b := impl.NewBinder()
	set1 := impl.Set{Version: 1, Entries: []impl.SetEntry{{Host: "api.example.com"}}}
	if err := b.Load(set1); err != nil {
		t.Fatalf("load set1: %v", err)
	}
	set2 := impl.Set{Version: 2, Entries: []impl.SetEntry{{Host: "www.example.com"}}}
	a := impl.Authority{Scheme: "https", Host: "api.example.com", Path: "/"}

	const readers = 8
	errs := make(chan error, readers)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 40; j++ {
				v, err := b.Check(a, set1)
				if err != nil {
					if errors.Is(err, impl.ErrStaleSet) {
						continue
					}
					errs <- fmt.Errorf("unexpected check error: %w", err)
					return
				}
				if !v.Allowed || v.Version != 1 {
					errs <- fmt.Errorf("torn verdict: %+v", v)
					return
				}
			}
		}()
	}
	if err := b.Load(set2); err != nil {
		t.Fatalf("load set2: %v", err)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if _, err := b.Check(a, set1); !errors.Is(err, impl.ErrStaleSet) {
		t.Fatalf("want ErrStaleSet after swap, got %v", err)
	}
	v, err := b.Check(a, set2)
	if err != nil {
		t.Fatalf("check set2: %v", err)
	}
	if v.Allowed {
		t.Fatalf("api host must not match www set, got %+v", v)
	}
}

func TestSnapshotRestoreSet(t *testing.T) {
	b := impl.NewBinder()
	set1 := impl.Set{Version: 1, Entries: []impl.SetEntry{{Host: "api.example.com"}}}
	if err := b.Load(set1); err != nil {
		t.Fatalf("load set1: %v", err)
	}
	st, err := b.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	set2 := impl.Set{Version: 2, Entries: []impl.SetEntry{{Host: "www.example.com"}}}
	if err := b.Load(set2); err != nil {
		t.Fatalf("load set2: %v", err)
	}
	if err := b.Restore(st); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := b.Version(); got != 1 {
		t.Fatalf("want version 1 after restore, got %d", got)
	}
	if v, err := b.Check(impl.Authority{Scheme: "https", Host: "api.example.com", Path: "/"}, set1); err != nil || !v.Allowed {
		t.Fatalf("restored set must allow api host, got %+v err=%v", v, err)
	}
	if _, err := b.Check(impl.Authority{Scheme: "https", Host: "api.example.com", Path: "/"}, set2); !errors.Is(err, impl.ErrStaleSet) {
		t.Fatalf("want ErrStaleSet for set2, got %v", err)
	}
}

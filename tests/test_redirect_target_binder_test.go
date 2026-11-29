package task

import (
	"errors"
	"fmt"
	"testing"

	impl "gsb/batch53-go-safety-b-14"
)

func TestParseAbsoluteTarget(t *testing.T) {
	b := impl.NewBinder()
	const raw = "https://cdn.example.com/a/b?x=1"
	h, err := b.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if h.Scheme != "https" {
		t.Fatalf("want scheme https, got %q", h.Scheme)
	}
	if h.Host != "cdn.example.com" {
		t.Fatalf("want host cdn.example.com, got %q", h.Host)
	}
	if h.Path != "/a/b" {
		t.Fatalf("want path /a/b, got %q", h.Path)
	}
	if h.Query != "x=1" {
		t.Fatalf("want query x=1, got %q", h.Query)
	}
	if h.Raw != raw {
		t.Fatalf("want raw %q, got %q", raw, h.Raw)
	}
}

func TestParseRejectsEmptyTarget(t *testing.T) {
	b := impl.NewBinder()
	if _, err := b.Parse(""); !errors.Is(err, impl.ErrEmptyTarget) {
		t.Fatalf("want ErrEmptyTarget, got %v", err)
	}
}

func TestParseRejectsOverlongTarget(t *testing.T) {
	b := impl.NewBinder(impl.WithMaxTargetBytes(16))
	if _, err := b.Parse("https://example.com/aaaa"); !errors.Is(err, impl.ErrTargetTooLong) {
		t.Fatalf("want ErrTargetTooLong, got %v", err)
	}
}

func TestResolveRelativePath(t *testing.T) {
	b := impl.NewBinder()
	h, err := b.Resolve("https://app.example.com/x/y", "z")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if h.Path != "/x/z" {
		t.Fatalf("want path /x/z, got %q", h.Path)
	}
	if h.Host != "app.example.com" {
		t.Fatalf("want host app.example.com, got %q", h.Host)
	}
}

func TestResolveKeepsOrigin(t *testing.T) {
	b := impl.NewBinder()
	h, err := b.Resolve("https://app.example.com/x/y", "/q?x=1")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if h.Scheme != "https" {
		t.Fatalf("want scheme https, got %q", h.Scheme)
	}
	if h.Path != "/q" {
		t.Fatalf("want path /q, got %q", h.Path)
	}
	if h.Query != "x=1" {
		t.Fatalf("want query x=1, got %q", h.Query)
	}
}

func TestCheckSameSiteAllowed(t *testing.T) {
	b := impl.NewBinder()
	set := impl.Set{Version: 1, Entries: []impl.AllowEntry{{Host: "app.example.com", Prefix: "/app"}}}
	if err := b.Load(set); err != nil {
		t.Fatalf("load: %v", err)
	}
	v, err := b.Check(impl.Hop{Scheme: "https", Host: "app.example.com", Path: "/app/x"}, set)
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

func TestCheckRejectsForeignHost(t *testing.T) {
	b := impl.NewBinder()
	set := impl.Set{Version: 1, Entries: []impl.AllowEntry{{Host: "app.example.com", Prefix: "/app"}}}
	if err := b.Load(set); err != nil {
		t.Fatalf("load: %v", err)
	}
	v, err := b.Check(impl.Hop{Scheme: "https", Host: "evil.example.net", Path: "/app/x"}, set)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if v.Allowed {
		t.Fatalf("want rejected, got %+v", v)
	}
}

func TestCheckRejectsPathOutsidePrefix(t *testing.T) {
	b := impl.NewBinder()
	set := impl.Set{Version: 1, Entries: []impl.AllowEntry{{Host: "app.example.com", Prefix: "/app"}}}
	if err := b.Load(set); err != nil {
		t.Fatalf("load: %v", err)
	}
	v, err := b.Check(impl.Hop{Scheme: "https", Host: "app.example.com", Path: "/other"}, set)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if v.Allowed {
		t.Fatalf("want rejected for path, got %+v", v)
	}
}

func TestCheckRejectsUnsafeScheme(t *testing.T) {
	b := impl.NewBinder()
	set := impl.Set{Version: 1, Entries: []impl.AllowEntry{{Host: "app.example.com", Prefix: "/app"}}}
	if err := b.Load(set); err != nil {
		t.Fatalf("load: %v", err)
	}
	v, err := b.Check(impl.Hop{Scheme: "javascript", Host: "app.example.com", Path: "/app"}, set)
	if !errors.Is(err, impl.ErrUnsafeScheme) {
		t.Fatalf("want ErrUnsafeScheme, got %v", err)
	}
	if v.Allowed {
		t.Fatalf("want rejected, got %+v", v)
	}
}

func TestLocationOmitsDefaultPort(t *testing.T) {
	b := impl.NewBinder()
	got, err := b.Location(impl.Hop{Scheme: "https", Host: "app.example.com", Port: 443, Path: "/x"})
	if err != nil {
		t.Fatalf("location: %v", err)
	}
	if got != "https://app.example.com/x" {
		t.Fatalf("want https://app.example.com/x, got %q", got)
	}
}

func TestLocationIncludesNonDefaultPort(t *testing.T) {
	b := impl.NewBinder()
	got, err := b.Location(impl.Hop{Scheme: "https", Host: "app.example.com", Port: 8443, Path: "/x"})
	if err != nil {
		t.Fatalf("location: %v", err)
	}
	if got != "https://app.example.com:8443/x" {
		t.Fatalf("want https://app.example.com:8443/x, got %q", got)
	}
}

func TestFollowAdvancesChain(t *testing.T) {
	b := impl.NewBinder()
	out, err := b.Follow(impl.Hop{Host: "app.example.com", Depth: 0}, 1)
	if err != nil {
		t.Fatalf("follow: %v", err)
	}
	if out.Depth != 1 {
		t.Fatalf("want depth 1, got %d", out.Depth)
	}
}

func TestFollowStopsAtMaxHops(t *testing.T) {
	b := impl.NewBinder(impl.WithMaxHops(3))
	out, err := b.Follow(impl.Hop{Host: "app.example.com", Depth: 2}, 2)
	if !errors.Is(err, impl.ErrTooManyHops) {
		t.Fatalf("want ErrTooManyHops, got %v", err)
	}
	if out.Depth != 3 {
		t.Fatalf("want depth pinned at 3, got %d", out.Depth)
	}
}

func TestLoadRejectsOverfullSet(t *testing.T) {
	b := impl.NewBinder(impl.WithMaxEntries(8))
	set1 := impl.Set{Version: 1, Entries: []impl.AllowEntry{{Host: "app.example.com", Prefix: "/app"}}}
	if err := b.Load(set1); err != nil {
		t.Fatalf("load set1: %v", err)
	}
	entries := make([]impl.AllowEntry, 0, 9)
	for i := 0; i < 9; i++ {
		entries = append(entries, impl.AllowEntry{Host: fmt.Sprintf("h%d.example.com", i)})
	}
	if err := b.Load(impl.Set{Version: 2, Entries: entries}); !errors.Is(err, impl.ErrSetFull) {
		t.Fatalf("want ErrSetFull, got %v", err)
	}
	if v, err := b.Check(impl.Hop{Scheme: "https", Host: "app.example.com", Path: "/app/x"}, set1); err != nil || !v.Allowed {
		t.Fatalf("previous set must stay active, got %+v err=%v", v, err)
	}
}

func TestSnapshotRestoreChain(t *testing.T) {
	b := impl.NewBinder()
	set1 := impl.Set{Version: 1, Entries: []impl.AllowEntry{{Host: "app.example.com", Prefix: "/app"}}}
	if err := b.Load(set1); err != nil {
		t.Fatalf("load set1: %v", err)
	}
	st, err := b.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if _, err := b.Follow(impl.Hop{Host: "app.example.com"}, 2); err != nil {
		t.Fatalf("follow: %v", err)
	}
	set2 := impl.Set{Version: 2, Entries: []impl.AllowEntry{{Host: "other.example.com"}}}
	if err := b.Load(set2); err != nil {
		t.Fatalf("load set2: %v", err)
	}
	if err := b.Restore(st); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := b.Version(); got != 1 {
		t.Fatalf("want version 1 after restore, got %d", got)
	}
	if v, err := b.Check(impl.Hop{Scheme: "https", Host: "app.example.com", Path: "/app/x"}, set1); err != nil || !v.Allowed {
		t.Fatalf("restored set must allow app host, got %+v err=%v", v, err)
	}
	if _, err := b.Check(impl.Hop{Scheme: "https", Host: "app.example.com", Path: "/app/x"}, set2); !errors.Is(err, impl.ErrStaleSet) {
		t.Fatalf("want ErrStaleSet for set2, got %v", err)
	}
}

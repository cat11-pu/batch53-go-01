package task

import (
	"errors"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch53-go-safety-b-03"
)

type countingResolver struct {
	calls atomic.Int32
	addrs []netip.Addr
}

func (r *countingResolver) Lookup(host string) ([]netip.Addr, error) {
	r.calls.Add(1)
	return r.addrs, nil
}

func TestParseSplitsSchemeHostPortPath(t *testing.T) {
	ep, err := impl.Parse("https://api.example.com:8443/v1/items")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if ep.Scheme != "https" || ep.Host != "api.example.com" || ep.Port != 8443 || ep.Path != "/v1/items" {
		t.Fatalf("endpoint = %+v, want https api.example.com:8443 /v1/items", ep)
	}
	if ep.Pinned || ep.Hops != 0 {
		t.Fatalf("fresh endpoint must be unpinned with zero hops")
	}
	mixed, err := impl.Parse("https://Api.Example.COM:8443/x")
	if err != nil {
		t.Fatalf("parse mixed case: %v", err)
	}
	if mixed.Host != "api.example.com" {
		t.Fatalf("host = %q, want folded lower case", mixed.Host)
	}
}

func TestParseRejectsBadScheme(t *testing.T) {
	if _, err := impl.Parse("ftp://example.com:21/x"); !errors.Is(err, impl.ErrBadScheme) {
		t.Fatalf("want ErrBadScheme, got %v", err)
	}
}

func TestParseRejectsMissingHost(t *testing.T) {
	if _, err := impl.Parse("http://:8080/x"); !errors.Is(err, impl.ErrNoHost) {
		t.Fatalf("want ErrNoHost, got %v", err)
	}
}

func TestClassifyLoopbackAndPrivate(t *testing.T) {
	cases := []struct {
		addr string
		want impl.Class
	}{
		{"127.0.0.1", impl.ClassLoopback},
		{"10.1.2.3", impl.ClassPrivate},
		{"172.16.0.9", impl.ClassPrivate},
		{"192.168.7.7", impl.ClassPrivate},
	}
	for _, c := range cases {
		got, err := impl.Classify(netip.MustParseAddr(c.addr))
		if err != nil {
			t.Fatalf("classify %s: %v", c.addr, err)
		}
		if got != c.want {
			t.Fatalf("classify %s = %v, want %v", c.addr, got, c.want)
		}
	}
}

func TestClassifyPublic(t *testing.T) {
	for _, raw := range []string{"93.184.216.34", "2606:2800:220:1::1"} {
		got, err := impl.Classify(netip.MustParseAddr(raw))
		if err != nil {
			t.Fatalf("classify %s: %v", raw, err)
		}
		if got != impl.ClassPublic {
			t.Fatalf("classify %s = %v, want public", raw, got)
		}
	}
}

func TestClassifyLinkLocalReservedAndMulticast(t *testing.T) {
	cases := []struct {
		addr string
		want impl.Class
	}{
		{"169.254.169.254", impl.ClassLinkLocal},
		{"0.0.0.0", impl.ClassReserved},
		{"224.0.0.1", impl.ClassMulticast},
	}
	for _, c := range cases {
		got, err := impl.Classify(netip.MustParseAddr(c.addr))
		if err != nil {
			t.Fatalf("classify %s: %v", c.addr, err)
		}
		if got != c.want {
			t.Fatalf("classify %s = %v, want %v", c.addr, got, c.want)
		}
	}
}

func TestClassifyRejectsInvalidAddr(t *testing.T) {
	if _, err := impl.Classify(netip.Addr{}); !errors.Is(err, impl.ErrBadAddr) {
		t.Fatalf("want ErrBadAddr, got %v", err)
	}
}

func TestResolveBlocksPrivateAddress(t *testing.T) {
	g := impl.NewEgressGuard()
	ep, err := impl.Parse("http://internal.example.com:8080/x")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	r := &countingResolver{addrs: []netip.Addr{netip.MustParseAddr("10.0.0.5")}}
	if _, err := g.Resolve(ep, r); !errors.Is(err, impl.ErrEgressBlocked) {
		t.Fatalf("want ErrEgressBlocked, got %v", err)
	}
}

func TestResolveFiltersByFamilyMask(t *testing.T) {
	ep, err := impl.Parse("https://api.example.com:8443/v1")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	v4only := impl.NewEgressGuard(impl.WithFamilyMask(impl.FamilyIPv4))
	mixed := &countingResolver{addrs: []netip.Addr{
		netip.MustParseAddr("2606:2800:220:1::1"),
		netip.MustParseAddr("93.184.216.34"),
	}}
	addrs, err := v4only.Resolve(ep, mixed)
	if err != nil {
		t.Fatalf("resolve v4: %v", err)
	}
	if len(addrs) != 1 || !addrs[0].Is4() || addrs[0].String() != "93.184.216.34" {
		t.Fatalf("addrs = %v, want only the IPv4 address", addrs)
	}
	v6only := impl.NewEgressGuard(impl.WithFamilyMask(impl.FamilyIPv6))
	only4 := &countingResolver{addrs: []netip.Addr{netip.MustParseAddr("93.184.216.34")}}
	if _, err := v6only.Resolve(ep, only4); !errors.Is(err, impl.ErrFamilyBlocked) {
		t.Fatalf("want ErrFamilyBlocked, got %v", err)
	}
}

func TestResolvePinsHostOnceUnderConcurrency(t *testing.T) {
	g := impl.NewEgressGuard()
	ep, err := impl.Parse("https://api.example.com:8443/v1")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	r := &countingResolver{addrs: []netip.Addr{netip.MustParseAddr("93.184.216.34")}}
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := g.Resolve(ep, r); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent resolve: %v", err)
	}
	if got := r.calls.Load(); got != 1 {
		t.Fatalf("resolver calls = %d, want exactly 1 for one host", got)
	}
	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if snap.Pinned != 1 {
		t.Fatalf("pinned = %d, want 1", snap.Pinned)
	}
}

func TestPinRequiresAddress(t *testing.T) {
	g := impl.NewEgressGuard()
	ep, err := impl.Parse("https://api.example.com:8443/v1")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, err := g.Pin(ep, nil); !errors.Is(err, impl.ErrNoAddr) {
		t.Fatalf("want ErrNoAddr, got %v", err)
	}
}

func TestPinMarksEndpointPinned(t *testing.T) {
	g := impl.NewEgressGuard()
	ep, err := impl.Parse("https://api.example.com:8443/v1")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ep.Hops = 2
	ep.Bytes = 512
	pinned, err := g.Pin(ep, []netip.Addr{netip.MustParseAddr("93.184.216.34")})
	if err != nil {
		t.Fatalf("pin: %v", err)
	}
	if !pinned.Pinned {
		t.Fatalf("pinned flag must be set")
	}
	if len(pinned.Addrs) != 1 || pinned.Addrs[0].String() != "93.184.216.34" {
		t.Fatalf("addrs = %v, want the supplied address", pinned.Addrs)
	}
	if pinned.Hops != 2 || pinned.Bytes != 512 {
		t.Fatalf("hops/bytes = %d/%d, want 2/512", pinned.Hops, pinned.Bytes)
	}
}

func TestVerifyRejectsUnpinned(t *testing.T) {
	g := impl.NewEgressGuard()
	ep, err := impl.Parse("https://api.example.com:8443/v1")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, err := g.Verify(ep); !errors.Is(err, impl.ErrNotPinned) {
		t.Fatalf("want ErrNotPinned, got %v", err)
	}
}

func TestVerifyBlocksPinnedPrivate(t *testing.T) {
	g := impl.NewEgressGuard()
	ep, err := impl.Parse("https://api.example.com:8443/v1")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	blocked, err := g.Pin(ep, []netip.Addr{netip.MustParseAddr("10.0.0.5")})
	if err != nil {
		t.Fatalf("pin private: %v", err)
	}
	v, err := g.Verify(blocked)
	if !errors.Is(err, impl.ErrEgressBlocked) {
		t.Fatalf("want ErrEgressBlocked, got %v", err)
	}
	if v.Allowed {
		t.Fatalf("private target must not be allowed")
	}
	if len(v.Reasons) == 0 {
		t.Fatalf("denial must carry at least one reason")
	}
	ok, err := g.Pin(ep, []netip.Addr{netip.MustParseAddr("93.184.216.34")})
	if err != nil {
		t.Fatalf("pin public: %v", err)
	}
	good, err := g.Verify(ok)
	if err != nil {
		t.Fatalf("verify public: %v", err)
	}
	if !good.Allowed {
		t.Fatalf("public target must be allowed")
	}
}

func TestRedirectCountsHopsAndRejectsOverLimit(t *testing.T) {
	g := impl.NewEgressGuard()
	ep, err := impl.Parse("https://api.example.com:8443/start")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	for i := 0; i < impl.MaxRedirects; i++ {
		ep, err = g.Redirect(ep, "/step")
		if err != nil {
			t.Fatalf("redirect %d: %v", i, err)
		}
	}
	if ep.Hops != impl.MaxRedirects {
		t.Fatalf("hops = %d, want %d", ep.Hops, impl.MaxRedirects)
	}
	if ep.Path != "/step" {
		t.Fatalf("path = %q, want /step", ep.Path)
	}
	if _, err := g.Redirect(ep, "/step"); !errors.Is(err, impl.ErrTooManyHops) {
		t.Fatalf("want ErrTooManyHops, got %v", err)
	}
}

package task

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Address family bits accepted by WithFamilyMask.
const (
	// FamilyIPv4 allows IPv4 addresses.
	FamilyIPv4 uint8 = 1 << 0
	// FamilyIPv6 allows IPv6 addresses.
	FamilyIPv6 uint8 = 1 << 1
)

// MaxPins is the hard ceiling for pinned endpoints.
const MaxPins = 32

// MaxRedirects is the hop ceiling for one egress chain.
const MaxRedirects = 5

// ByteBudget is the read budget for one egress chain.
const ByteBudget = 1 << 20

const (
	defaultHTTPPort  uint16 = 80
	defaultHTTPSPort uint16 = 443
)

// pinTTL bounds how long a resolution result remains fixed.
var pinTTL = 5 * time.Minute

var (
	// ErrBadScheme is returned for a scheme other than http or https.
	ErrBadScheme = errors.New("unsupported scheme")
	// ErrNoHost is returned when the authority carries no host.
	ErrNoHost = errors.New("missing host")
	// ErrBadPort is returned for a port outside the valid range.
	ErrBadPort = errors.New("invalid port")
	// ErrBadAddr is returned when an address is not usable.
	ErrBadAddr = errors.New("bad address")
	// ErrNoAddr is returned when no address is supplied.
	ErrNoAddr = errors.New("no address supplied")
	// ErrFamilyBlocked is returned when the family mask filters every address.
	ErrFamilyBlocked = errors.New("address family blocked")
	// ErrEgressBlocked is returned when the target must not leave the network.
	ErrEgressBlocked = errors.New("egress target blocked")
	// ErrNotPinned is returned when verification runs before pinning.
	ErrNotPinned = errors.New("endpoint not pinned")
	// ErrTooManyHops is returned when the redirect chain is too long.
	ErrTooManyHops = errors.New("redirect hop limit exceeded")
	// ErrByteBudget is returned when the redirect chain reads too much.
	ErrByteBudget = errors.New("redirect byte budget exceeded")
	// ErrBadState is returned when a snapshot cannot be restored.
	ErrBadState = errors.New("bad guard state")
	// ErrNoResolver is returned when a host name needs resolution without one.
	ErrNoResolver = errors.New("no resolver supplied")
)

// Class is the network reachability class of one address.
type Class int

const (
	// ClassPublic is a globally routable address.
	ClassPublic Class = iota + 1
	// ClassPrivate is a private-use address.
	ClassPrivate
	// ClassLoopback is a loopback address.
	ClassLoopback
	// ClassLinkLocal is a link-local address.
	ClassLinkLocal
	// ClassReserved is a reserved or unspecified address.
	ClassReserved
	// ClassMulticast is a multicast address.
	ClassMulticast
)

// String returns the textual name of the class.
func (c Class) String() string {
	switch c {
	case ClassPublic:
		return "public"
	case ClassPrivate:
		return "private"
	case ClassLoopback:
		return "loopback"
	case ClassLinkLocal:
		return "link-local"
	case ClassReserved:
		return "reserved"
	case ClassMulticast:
		return "multicast"
	default:
		return fmt.Sprintf("Class(%d)", c)
	}
}

// EgressEndpoint is one outbound target and its pinned addresses.
type EgressEndpoint struct {
	Scheme string
	Host   string
	Port   uint16
	Path   string
	User   string
	Addrs  []netip.Addr
	Pinned bool
	Hops   int
	Bytes  int
}

// Resolver turns a host name into addresses.
type Resolver interface {
	Lookup(host string) ([]netip.Addr, error)
}

// Verdict is the allow or deny decision for one endpoint.
type Verdict struct {
	Allowed bool
	Class   Class
	Reasons []string
}

// AuditState is the restorable snapshot of an EgressGuard.
type AuditState struct {
	FamilyMask uint8
	Pinned     int
	Rejected   int
	Hops       int
	Keys       []string
}

// Option configures an EgressGuard.
type Option func(*guardOptions)

type guardOptions struct {
	familyMask uint8
}

// WithFamilyMask restricts the accepted address families.
func WithFamilyMask(mask uint8) Option {
	return func(o *guardOptions) {
		o.familyMask = mask & (FamilyIPv4 | FamilyIPv6)
	}
}

type pinRecord struct {
	addrs    []netip.Addr
	inserted uint64
	used     uint64
	expires  time.Time
}

type resolveCall struct {
	done  chan struct{}
	addrs []netip.Addr
	err   error
	epoch uint64
}

// EgressGuard keeps the pinned endpoint table and its counters.
type EgressGuard struct {
	mu         sync.Mutex
	cfg        guardOptions
	pins       map[string]*pinRecord
	inflight   map[string]*resolveCall
	nextInsert uint64
	nextUse    uint64
	epoch      uint64
	rejected   int
	hops       int
}

// NewEgressGuard builds an EgressGuard with the supplied options.
func NewEgressGuard(opts ...Option) *EgressGuard {
	g := &EgressGuard{
		cfg:      guardOptions{familyMask: FamilyIPv4 | FamilyIPv6},
		pins:     make(map[string]*pinRecord),
		inflight: make(map[string]*resolveCall),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&g.cfg)
		}
	}
	g.cfg.familyMask &= FamilyIPv4 | FamilyIPv6
	return g
}

// Parse turns a raw URL into an endpoint.
func Parse(raw string) (EgressEndpoint, error) {
	u, err := url.Parse(raw)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "invalid port") {
			return EgressEndpoint{}, fmt.Errorf("%w: %v", ErrBadPort, err)
		}
		return EgressEndpoint{}, err
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return EgressEndpoint{}, ErrBadScheme
	}
	if u.Host == "" {
		return EgressEndpoint{}, ErrNoHost
	}

	host := u.Hostname()
	if host == "" {
		return EgressEndpoint{}, ErrNoHost
	}

	// An authority ending in a colon names an empty port. It is not the same
	// as an omitted port and must not silently receive the default.
	if strings.HasSuffix(u.Host, ":") {
		return EgressEndpoint{}, ErrBadPort
	}

	port := defaultHTTPPort
	if scheme == "https" {
		port = defaultHTTPSPort
	}
	if rawPort := u.Port(); rawPort != "" {
		n, err := strconv.Atoi(rawPort)
		if err != nil || n < 1 || n > 65535 {
			return EgressEndpoint{}, ErrBadPort
		}
		port = uint16(n)
	}

	user := ""
	if u.User != nil {
		user = u.User.Username()
	}

	return EgressEndpoint{
		Scheme: scheme,
		Host:   strings.ToLower(host),
		Port:   port,
		Path:   u.Path,
		User:   user,
	}, nil
}

var (
	privateIPv4 = []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
	}
	reservedIPv4 = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.88.99.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
	}
	reservedIPv6 = []netip.Prefix{
		netip.MustParsePrefix("100::/64"),
		netip.MustParsePrefix("2001::/23"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("3fff::/20"),
		netip.MustParsePrefix("fec0::/10"),
	}
	globalIPv6 = netip.MustParsePrefix("2000::/3")

	nat64WellKnown = netip.MustParsePrefix("64:ff9b::/96")
	nat64LocalUse  = netip.MustParsePrefix("64:ff9b:1::/48")
)

// Classify returns the reachability class of an address.
func Classify(addr netip.Addr) (Class, error) {
	if !addr.IsValid() {
		return 0, ErrBadAddr
	}

	addr, isIPv4 := canonicalIPv4(addr)
	if isIPv4 {
		return classifyIPv4(addr), nil
	}
	return classifyIPv6(addr), nil
}

func classifyIPv4(addr netip.Addr) Class {
	switch {
	case addr.IsLoopback():
		return ClassLoopback
	case addr.IsLinkLocalUnicast():
		return ClassLinkLocal
	case addr.IsPrivate():
		return ClassPrivate
	case addr.IsMulticast():
		return ClassMulticast
	case inAnyPrefix(addr, privateIPv4):
		return ClassPrivate
	case inAnyPrefix(addr, reservedIPv4):
		return ClassReserved
	case !addr.IsGlobalUnicast():
		return ClassReserved
	default:
		return ClassPublic
	}
}

func classifyIPv6(addr netip.Addr) Class {
	switch {
	case addr.IsUnspecified():
		return ClassReserved
	case addr.IsLoopback():
		return ClassLoopback
	case addr.IsLinkLocalUnicast():
		return ClassLinkLocal
	case addr.IsMulticast():
		return ClassMulticast
	case addr.IsPrivate():
		return ClassPrivate
	case inAnyPrefix(addr, reservedIPv6):
		return ClassReserved
	case globalIPv6.Contains(addr) && addr.IsGlobalUnicast():
		return ClassPublic
	default:
		return ClassReserved
	}
}

func inAnyPrefix(addr netip.Addr, prefixes []netip.Prefix) bool {
	for _, prefix := range prefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// canonicalIPv4 collapses IPv4-mapped and NAT64 addresses to the IPv4 address
// they represent. The bool reports whether the returned address is IPv4.
func canonicalIPv4(addr netip.Addr) (netip.Addr, bool) {
	if !addr.IsValid() {
		return netip.Addr{}, false
	}
	if addr.Is4() {
		return addr, true
	}
	if addr.Is4In6() {
		return addr.Unmap(), true
	}

	if addr.Is6() {
		bytes := addr.As16()
		if nat64WellKnown.Contains(addr) {
			return netip.AddrFrom4([4]byte{bytes[12], bytes[13], bytes[14], bytes[15]}), true
		}
		if nat64LocalUse.Contains(addr) {
			// RFC 6052's /48 layout puts the first two IPv4 octets in
			// bytes 6-7 and the final two in bytes 9-10. Byte 8 is the
			// reserved "u" octet.
			return netip.AddrFrom4([4]byte{bytes[6], bytes[7], bytes[9], bytes[10]}), true
		}
	}

	return addr, false
}

// Resolve looks up and pins the addresses of an endpoint.
func (g *EgressGuard) Resolve(ep EgressEndpoint, r Resolver) ([]netip.Addr, error) {
	key, err := hostKey(ep.Host)
	if err != nil {
		return nil, err
	}

	if literal, ok := parseIPLiteral(ep.Host); ok {
		return g.resolveLiteral(key, literal)
	}

	g.mu.Lock()
	g.ensureMapsLocked()
	if rec := g.liveRecordLocked(key, time.Now()); rec != nil && len(rec.addrs) != 0 {
		addrs, err := g.useRecordLocked(rec)
		g.mu.Unlock()
		return addrs, err
	}
	if call := g.inflight[key]; call != nil {
		g.mu.Unlock()
		<-call.done
		if isRejectedError(call.err) {
			g.mu.Lock()
			if g.epoch == call.epoch {
				g.rejected++
			}
			g.mu.Unlock()
		}
		return cloneAddrs(call.addrs), call.err
	}
	mask := g.familyMask()
	call := &resolveCall{
		done:  make(chan struct{}),
		epoch: g.epoch,
	}
	g.inflight[key] = call
	g.mu.Unlock()

	var resolved []netip.Addr
	if r == nil {
		err = ErrNoResolver
	} else {
		resolved, err = r.Lookup(ep.Host)
	}

	var filtered []netip.Addr
	if err == nil {
		filtered, _, err = filterAndClassify(resolved, mask)
	}

	g.mu.Lock()
	if g.epoch == call.epoch {
		if err == nil || (errors.Is(err, ErrEgressBlocked) && len(filtered) != 0) {
			g.storePinLocked(key, filtered, time.Now())
		}
		if isRejectedError(err) {
			g.rejected++
		}
	}

	if err == nil {
		call.addrs = cloneAddrs(filtered)
	}
	call.err = err
	if g.inflight[key] == call {
		delete(g.inflight, key)
	}
	close(call.done)
	g.mu.Unlock()

	return cloneAddrs(call.addrs), call.err
}

func (g *EgressGuard) resolveLiteral(key string, literal netip.Addr) ([]netip.Addr, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	if rec := g.liveRecordLocked(key, time.Now()); rec != nil && len(rec.addrs) != 0 {
		return g.useRecordLocked(rec)
	}

	filtered, _, err := filterAndClassify([]netip.Addr{literal}, g.familyMask())
	if err == nil || (errors.Is(err, ErrEgressBlocked) && len(filtered) != 0) {
		g.storePinLocked(key, filtered, time.Now())
	}
	if isRejectedError(err) {
		g.rejected++
	}
	if err != nil {
		return nil, err
	}
	return cloneAddrs(filtered), nil
}

func filterAndClassify(addrs []netip.Addr, mask uint8) ([]netip.Addr, Class, error) {
	mask = effectiveFamilyMask(mask)
	filtered := make([]netip.Addr, 0, len(addrs))
	for _, addr := range addrs {
		if !addr.IsValid() {
			return nil, 0, ErrBadAddr
		}
		if familyAllowed(addr, mask) {
			filtered = append(filtered, addr)
		}
	}
	if len(filtered) == 0 {
		return nil, 0, ErrFamilyBlocked
	}

	for _, addr := range filtered {
		class, err := Classify(addr)
		if err != nil {
			return nil, 0, err
		}
		if class != ClassPublic {
			return filtered, class, ErrEgressBlocked
		}
	}
	return filtered, ClassPublic, nil
}

func familyAllowed(addr netip.Addr, mask uint8) bool {
	if _, isIPv4 := canonicalIPv4(addr); isIPv4 {
		return mask&FamilyIPv4 != 0
	}
	return mask&FamilyIPv6 != 0
}

func effectiveFamilyMask(mask uint8) uint8 {
	mask &= FamilyIPv4 | FamilyIPv6
	if mask == 0 {
		return FamilyIPv4 | FamilyIPv6
	}
	return mask
}

func (g *EgressGuard) familyMask() uint8 {
	// The guard lock must be held by callers that are mutating state. The
	// configuration itself is immutable between Restore calls, and Restore
	// takes the same lock before changing it.
	return effectiveFamilyMask(g.cfg.familyMask)
}

// Pin stores the address set of an endpoint.
func (g *EgressGuard) Pin(ep EgressEndpoint, addrs []netip.Addr) (EgressEndpoint, error) {
	if len(addrs) == 0 {
		return EgressEndpoint{}, ErrNoAddr
	}
	key, err := hostKey(ep.Host)
	if err != nil {
		return EgressEndpoint{}, err
	}
	for _, addr := range addrs {
		if !addr.IsValid() {
			return EgressEndpoint{}, ErrBadAddr
		}
	}

	stored := cloneAddrs(addrs)
	g.mu.Lock()
	g.storePinLocked(key, stored, time.Now())
	g.mu.Unlock()

	ep.Addrs = cloneAddrs(stored)
	ep.Pinned = true
	return ep, nil
}

// Verify decides whether a pinned endpoint may leave the network.
func (g *EgressGuard) Verify(ep EgressEndpoint) (Verdict, error) {
	key, err := hostKey(ep.Host)
	if err != nil {
		return Verdict{}, ErrNotPinned
	}

	var addrs []netip.Addr
	g.mu.Lock()
	if rec := g.liveRecordLocked(key, time.Now()); rec != nil {
		switch {
		case len(rec.addrs) != 0:
			g.touchLocked(rec)
			addrs = cloneAddrs(rec.addrs)
		case ep.Pinned && len(ep.Addrs) != 0:
			// Restore only carries keys, so a restored record has no
			// addresses of its own. The endpoint may supply them for a
			// verification immediately after restoration.
			g.touchLocked(rec)
			addrs = cloneAddrs(ep.Addrs)
		}
	}
	g.mu.Unlock()

	if len(addrs) == 0 {
		return Verdict{}, ErrNotPinned
	}

	verdict := Verdict{Allowed: true, Class: ClassPublic}
	for _, addr := range addrs {
		class, err := Classify(addr)
		if err != nil {
			g.mu.Lock()
			g.rejected++
			g.mu.Unlock()
			verdict.Allowed = false
			verdict.Reasons = append(verdict.Reasons, err.Error())
			return verdict, err
		}
		if class == ClassPublic {
			continue
		}

		verdict.Allowed = false
		if verdict.Class == ClassPublic {
			verdict.Class = class
		}
		verdict.Reasons = append(verdict.Reasons,
			fmt.Sprintf("%s classified as %s", addr, class))
	}

	if !verdict.Allowed {
		g.mu.Lock()
		g.rejected++
		g.mu.Unlock()
		return verdict, ErrEgressBlocked
	}
	return verdict, nil
}

// Redirect follows one redirect hop from the current endpoint.
func (g *EgressGuard) Redirect(ep EgressEndpoint, location string) (EgressEndpoint, error) {
	if ep.Hops < 0 {
		return EgressEndpoint{}, ErrBadState
	}
	if ep.Hops >= MaxRedirects {
		return EgressEndpoint{}, ErrTooManyHops
	}

	read := len(location)
	if ep.Bytes < 0 || ep.Bytes > ByteBudget || read > ByteBudget-ep.Bytes {
		return EgressEndpoint{}, ErrByteBudget
	}

	scheme := strings.ToLower(ep.Scheme)
	if scheme != "http" && scheme != "https" {
		return EgressEndpoint{}, ErrBadScheme
	}
	if ep.Host == "" {
		return EgressEndpoint{}, ErrNoHost
	}
	port := ep.Port
	if port == 0 {
		if scheme == "https" {
			port = defaultHTTPSPort
		} else {
			port = defaultHTTPPort
		}
	}

	host := strings.TrimPrefix(strings.TrimSuffix(ep.Host, "]"), "[")
	base := &url.URL{
		Scheme: scheme,
		Host:   net.JoinHostPort(host, strconv.Itoa(int(port))),
		Path:   ep.Path,
	}
	if ep.User != "" {
		base.User = url.User(ep.User)
	}

	ref, err := url.Parse(location)
	if err != nil {
		return EgressEndpoint{}, err
	}
	next, err := Parse(base.ResolveReference(ref).String())
	if err != nil {
		return EgressEndpoint{}, err
	}
	next.Hops = ep.Hops + 1
	next.Bytes = ep.Bytes + read

	g.mu.Lock()
	if g.hops < int(^uint(0)>>1) {
		g.hops++
	}
	g.mu.Unlock()
	return next, nil
}

// Snapshot copies the guard state for later restoration.
func (g *EgressGuard) Snapshot() (AuditState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.purgeExpiredLocked(time.Now())
	var keys []string
	if len(g.pins) != 0 {
		keys = make([]string, 0, len(g.pins))
	}
	for key := range g.pins {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return AuditState{
		FamilyMask: g.cfg.familyMask,
		Pinned:     len(g.pins),
		Rejected:   g.rejected,
		Hops:       g.hops,
		Keys:       keys,
	}, nil
}

// Restore replaces the guard state with a snapshot.
func (g *EgressGuard) Restore(s AuditState) error {
	if s.FamilyMask > (FamilyIPv4|FamilyIPv6) ||
		s.Pinned < 0 || s.Pinned != len(s.Keys) ||
		s.Rejected < 0 || s.Hops < 0 ||
		len(s.Keys) > MaxPins {
		return ErrBadState
	}

	var keys []string
	if len(s.Keys) != 0 {
		keys = make([]string, 0, len(s.Keys))
	}
	seen := make(map[string]struct{}, len(s.Keys))
	for _, raw := range s.Keys {
		key, err := hostKey(raw)
		if err != nil {
			return ErrBadState
		}
		if _, ok := seen[key]; ok {
			return ErrBadState
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	sort.Strings(keys)

	now := time.Now()
	pins := make(map[string]*pinRecord, len(keys))
	var insertSeq, useSeq uint64
	for _, key := range keys {
		insertSeq++
		useSeq++
		pins[key] = &pinRecord{
			inserted: insertSeq,
			used:     useSeq,
			expires:  now.Add(pinTTL),
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg.familyMask = s.FamilyMask
	g.pins = pins
	g.inflight = make(map[string]*resolveCall)
	g.nextInsert = insertSeq
	g.nextUse = useSeq
	g.rejected = s.Rejected
	g.hops = s.Hops
	g.epoch++
	return nil
}

func (g *EgressGuard) liveRecordLocked(key string, now time.Time) *pinRecord {
	rec := g.pins[key]
	if rec == nil {
		return nil
	}
	if !rec.expires.After(now) {
		delete(g.pins, key)
		return nil
	}
	return rec
}

func (g *EgressGuard) ensureMapsLocked() {
	if g.pins == nil {
		g.pins = make(map[string]*pinRecord)
	}
	if g.inflight == nil {
		g.inflight = make(map[string]*resolveCall)
	}
}

func (g *EgressGuard) useRecordLocked(rec *pinRecord) ([]netip.Addr, error) {
	g.touchLocked(rec)
	addrs := cloneAddrs(rec.addrs)
	_, _, err := filterAndClassify(addrs, g.cfg.familyMask)
	if isRejectedError(err) {
		g.rejected++
	}
	if err != nil {
		return nil, err
	}
	return addrs, nil
}

func (g *EgressGuard) touchLocked(rec *pinRecord) {
	g.nextUse++
	rec.used = g.nextUse
}

func (g *EgressGuard) storePinLocked(key string, addrs []netip.Addr, now time.Time) {
	if len(addrs) == 0 {
		return
	}
	g.ensureMapsLocked()

	g.purgeExpiredLocked(now)
	if rec := g.pins[key]; rec != nil {
		g.nextInsert++
		g.nextUse++
		rec.addrs = cloneAddrs(addrs)
		rec.inserted = g.nextInsert
		rec.used = g.nextUse
		rec.expires = now.Add(pinTTL)
		return
	}

	if len(g.pins) >= MaxPins {
		g.evictOneLocked()
	}

	g.nextInsert++
	g.nextUse++
	g.pins[key] = &pinRecord{
		addrs:    cloneAddrs(addrs),
		inserted: g.nextInsert,
		used:     g.nextUse,
		expires:  now.Add(pinTTL),
	}
}

func (g *EgressGuard) purgeExpiredLocked(now time.Time) {
	for key, rec := range g.pins {
		if !rec.expires.After(now) {
			delete(g.pins, key)
		}
	}
}

func (g *EgressGuard) evictOneLocked() {
	var (
		oldestKey string
		oldest    *pinRecord
	)
	for key, rec := range g.pins {
		if oldest == nil ||
			rec.used < oldest.used ||
			(rec.used == oldest.used && rec.inserted < oldest.inserted) ||
			(rec.used == oldest.used && rec.inserted == oldest.inserted && key < oldestKey) {
			oldestKey = key
			oldest = rec
		}
	}
	if oldest != nil {
		delete(g.pins, oldestKey)
	}
}

func isRejectedError(err error) bool {
	return errors.Is(err, ErrEgressBlocked) ||
		errors.Is(err, ErrFamilyBlocked) ||
		errors.Is(err, ErrBadAddr)
}

func cloneAddrs(addrs []netip.Addr) []netip.Addr {
	if len(addrs) == 0 {
		return nil
	}
	out := make([]netip.Addr, len(addrs))
	copy(out, addrs)
	return out
}

func hostKey(host string) (string, error) {
	h := strings.TrimSpace(host)
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	h = strings.ToLower(h)
	if h == "" {
		return "", ErrNoHost
	}

	if addr, ok := parseIPLiteral(h); ok {
		return addr.String(), nil
	}

	h = strings.TrimRight(h, ".")
	if h == "" {
		return "", ErrNoHost
	}
	return h, nil
}

// parseIPLiteral accepts all of the IPv4 spellings traditionally accepted by
// inet_aton (one to four decimal/hex components) as well as IPv6 literals.
// A trailing dot is stripped first so "127.0.0.1." cannot be treated as a DNS
// name that bypasses address classification.
func parseIPLiteral(raw string) (netip.Addr, bool) {
	host := strings.TrimSpace(raw)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if host == "" {
		return netip.Addr{}, false
	}

	if strings.Contains(host, ":") {
		addr, err := netip.ParseAddr(host)
		if err != nil {
			return netip.Addr{}, false
		}
		return addr, true
	}

	host = strings.TrimRight(host, ".")
	if host == "" {
		return netip.Addr{}, false
	}
	parts := strings.Split(host, ".")
	if len(parts) == 0 || len(parts) > 4 {
		return netip.Addr{}, false
	}

	values := make([]uint32, len(parts))
	for i, part := range parts {
		value, ok := parseIPv4Component(part)
		if !ok {
			return netip.Addr{}, false
		}
		values[i] = value
	}

	var value uint64
	switch len(values) {
	case 1:
		value = uint64(values[0])
	case 2:
		if values[0] > 0xff || values[1] > 0xffffff {
			return netip.Addr{}, false
		}
		value = uint64(values[0])<<24 | uint64(values[1])
	case 3:
		if values[0] > 0xff || values[1] > 0xff || values[2] > 0xffff {
			return netip.Addr{}, false
		}
		value = uint64(values[0])<<24 | uint64(values[1])<<16 | uint64(values[2])
	case 4:
		for _, part := range values {
			if part > 0xff {
				return netip.Addr{}, false
			}
		}
		value = uint64(values[0])<<24 | uint64(values[1])<<16 |
			uint64(values[2])<<8 | uint64(values[3])
	}
	if value > 0xffffffff {
		return netip.Addr{}, false
	}

	return netip.AddrFrom4([4]byte{
		byte(value >> 24),
		byte(value >> 16),
		byte(value >> 8),
		byte(value),
	}), true
}

func parseIPv4Component(part string) (uint32, bool) {
	if part == "" {
		return 0, false
	}
	base := 10
	if strings.HasPrefix(part, "0x") || strings.HasPrefix(part, "0X") {
		base = 16
		part = part[2:]
		if part == "" {
			return 0, false
		}
	} else if len(part) > 1 && part[0] == '0' {
		base = 8
	}
	value, err := strconv.ParseUint(part, base, 32)
	if err != nil {
		return 0, false
	}
	return uint32(value), true
}

package task

import (
	"errors"
	"net/netip"
	"sync"
)

// errNotImplemented marks every entry point that still lacks behaviour.
var errNotImplemented = errors.New("not implemented")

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

var (
	// ErrBadScheme is returned for a scheme other than http or https.
	ErrBadScheme = errors.New("unsupported scheme")
	// ErrNoHost is returned when the authority carries no host.
	ErrNoHost = errors.New("missing host")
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
func (c Class) String() string { return "" }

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
func WithFamilyMask(mask uint8) Option { return func(o *guardOptions) {} }

// EgressGuard keeps the pinned endpoint table and its counters.
type EgressGuard struct {
	mu  sync.Mutex
	cfg guardOptions
}

// NewEgressGuard builds an EgressGuard with the supplied options.
func NewEgressGuard(opts ...Option) *EgressGuard { return &EgressGuard{} }

// Parse turns a raw URL into an endpoint.
func Parse(raw string) (EgressEndpoint, error) { return EgressEndpoint{}, errNotImplemented }

// Classify returns the reachability class of an address.
func Classify(addr netip.Addr) (Class, error) { return 0, errNotImplemented }

// Resolve looks up and pins the addresses of an endpoint.
func (g *EgressGuard) Resolve(ep EgressEndpoint, r Resolver) ([]netip.Addr, error) {
	return nil, errNotImplemented
}

// Pin stores the address set of an endpoint.
func (g *EgressGuard) Pin(ep EgressEndpoint, addrs []netip.Addr) (EgressEndpoint, error) {
	return EgressEndpoint{}, errNotImplemented
}

// Verify decides whether a pinned endpoint may leave the network.
func (g *EgressGuard) Verify(ep EgressEndpoint) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// Redirect follows one redirect hop from the current endpoint.
func (g *EgressGuard) Redirect(ep EgressEndpoint, location string) (EgressEndpoint, error) {
	return EgressEndpoint{}, errNotImplemented
}

// Snapshot copies the guard state for later restoration.
func (g *EgressGuard) Snapshot() (AuditState, error) { return AuditState{}, errNotImplemented }

// Restore replaces the guard state with a snapshot.
func (g *EgressGuard) Restore(s AuditState) error { return errNotImplemented }

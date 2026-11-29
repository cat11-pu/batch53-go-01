package task

import (
	"errors"
	"net/netip"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidGroup   = errors.New("not a multicast group")
	ErrInvalidHost    = errors.New("invalid host identity")
	ErrInvalidPort    = errors.New("invalid port identity")
	ErrInvalidVersion = errors.New("unsupported igmp version")
	ErrGroupLimit     = errors.New("group limit reached")
	ErrHostLimit      = errors.New("member limit reached")
	ErrPortUnknown    = errors.New("port not tracked")
	ErrStateInvalid   = errors.New("state invalid")
)

// PortID identifies a router port facing one segment.
type PortID uint32

// HostID identifies a member host.
type HostID string

// GroupLimits bounds membership bookkeeping.
type GroupLimits struct {
	MaxGroupsPerPort  int
	MaxHostsPerGroup  int
	MembershipTimeout time.Duration
	SuppressWindow    time.Duration
	Robustness        int
}

// GroupMember is one host membership record.
type GroupMember struct {
	Group    netip.Addr
	Host     HostID
	JoinedAt time.Time
	LastSeen time.Time
}

// GroupInfo is the tracked state of one group on one port.
type GroupInfo struct {
	Group          netip.Addr
	Version        int
	Members        []GroupMember
	Forwarding     bool
	SuppressedTill time.Time
}

// GroupState is the portable form of one port.
type GroupState struct {
	Port    PortID
	Version int
	Groups  []GroupInfo
}

// Registry tracks multicast group membership per port.
type Registry struct {
	cfg GroupLimits
}

// NewRegistry creates an empty membership registry.
func NewRegistry(cfg GroupLimits) *Registry {
	return &Registry{cfg: cfg}
}

// Join adds a host to a group on a port.
func (r *Registry) Join(port PortID, group netip.Addr, host HostID, now time.Time) error {
	return errNotImplemented
}

// Leave removes a host from a group on a port.
func (r *Registry) Leave(port PortID, group netip.Addr, host HostID) bool { return false }

// Query produces the group list answered for a query on a port.
func (r *Registry) Query(port PortID, group netip.Addr, now time.Time) []netip.Addr {
	return nil
}

// Expire sweeps stale members and reports how many were dropped.
func (r *Registry) Expire(now time.Time) int { return 0 }

// SetVersion records the igmp version negotiated on a port.
func (r *Registry) SetVersion(port PortID, v int) error { return errNotImplemented }

// Snapshot copies all ports, ordered by port and group address.
func (r *Registry) Snapshot() ([]GroupState, error) { return nil, errNotImplemented }

// Restore replaces the registry contents with a snapshot.
func (r *Registry) Restore(states []GroupState) error { return errNotImplemented }

// Members lists the members of one group, ordered by host.
func (r *Registry) Members(port PortID, group netip.Addr) []GroupMember { return nil }

// GroupCount reports how many active groups a port has.
func (r *Registry) GroupCount(port PortID) int { return 0 }

// Forwarding reports whether traffic for the group is being forwarded.
func (r *Registry) Forwarding(port PortID, group netip.Addr) bool { return false }

// Version reports the igmp version recorded for a port.
func (r *Registry) Version(port PortID) (int, error) { return 0, errNotImplemented }

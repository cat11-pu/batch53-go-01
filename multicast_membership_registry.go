package task

import (
	"errors"
	"net/netip"
	"sort"
	"sync"
	"time"
)

var (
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
	mu    sync.RWMutex
	cfg   GroupLimits
	ports map[PortID]*portRecord
}

type portRecord struct {
	version int
	groups  map[netip.Addr]*groupRecord
}

type groupRecord struct {
	version        int
	members        map[HostID]GroupMember
	suppressedTill time.Time
}

// NewRegistry creates an empty membership registry.
func NewRegistry(cfg GroupLimits) *Registry {
	return &Registry{
		cfg:   cfg,
		ports: make(map[PortID]*portRecord),
	}
}

// Join adds a host to a group on a port.
func (r *Registry) Join(port PortID, group netip.Addr, host HostID, now time.Time) error {
	if !group.IsValid() || !group.IsMulticast() {
		return ErrInvalidGroup
	}
	if host == "" {
		return ErrInvalidHost
	}
	if port == 0 {
		return ErrInvalidPort
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	portState, portExists := r.ports[port]
	if portExists {
		if groupState, groupExists := portState.groups[group]; groupExists {
			if member, memberExists := groupState.members[host]; memberExists {
				member.LastSeen = now
				groupState.members[host] = member
				groupState.suppressedTill = time.Time{}
				return nil
			}
			if r.hostLimitReached(len(groupState.members)) {
				return ErrHostLimit
			}
			groupState.members[host] = GroupMember{
				Group:    group,
				Host:     host,
				JoinedAt: now,
				LastSeen: now,
			}
			groupState.suppressedTill = time.Time{}
			return nil
		}
		if r.groupLimitReached(len(portState.groups)) {
			return ErrGroupLimit
		}
	} else {
		portState = &portRecord{
			groups: make(map[netip.Addr]*groupRecord),
		}
	}

	groupState := &groupRecord{
		version: portState.version,
		members: make(map[HostID]GroupMember),
	}
	groupState.members[host] = GroupMember{
		Group:    group,
		Host:     host,
		JoinedAt: now,
		LastSeen: now,
	}
	portState.groups[group] = groupState
	r.ports[port] = portState
	return nil
}

// Leave removes a host from a group on a port.
func (r *Registry) Leave(port PortID, group netip.Addr, host HostID) bool {
	if port == 0 || host == "" || !group.IsValid() || !group.IsMulticast() {
		return false
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	portState, ok := r.ports[port]
	if !ok {
		return false
	}
	groupState, ok := portState.groups[group]
	if !ok {
		return false
	}
	if _, ok := groupState.members[host]; !ok {
		return false
	}

	delete(groupState.members, host)
	if len(groupState.members) == 0 && r.cfg.SuppressWindow > 0 {
		groupState.extendSuppression(time.Now().Add(r.cfg.SuppressWindow))
	}
	return true
}

// Query produces the group list answered for a query on a port.
func (r *Registry) Query(port PortID, group netip.Addr, now time.Time) []netip.Addr {
	r.mu.RLock()
	defer r.mu.RUnlock()

	portState, ok := r.ports[port]
	if !ok {
		return nil
	}

	if group.IsValid() {
		if !group.IsMulticast() {
			return nil
		}
		groupState, ok := portState.groups[group]
		if !ok || !r.groupHasLiveMember(groupState, now) {
			return nil
		}
		return []netip.Addr{group}
	}

	result := make([]netip.Addr, 0, len(portState.groups))
	for groupAddr, groupState := range portState.groups {
		if r.groupHasLiveMember(groupState, now) {
			result = append(result, groupAddr)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Compare(result[j]) < 0
	})
	return result
}

// Expire sweeps stale members and reports how many were dropped.
func (r *Registry) Expire(now time.Time) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	removed := 0
	for _, portState := range r.ports {
		for groupAddr, groupState := range portState.groups {
			removedHere := 0
			for host, member := range groupState.members {
				if r.memberExpired(member, now) {
					delete(groupState.members, host)
					removedHere++
				}
			}
			removed += removedHere

			if len(groupState.members) == 0 {
				if removedHere > 0 && r.cfg.SuppressWindow > 0 {
					groupState.extendSuppression(now.Add(r.cfg.SuppressWindow))
				}
				if groupState.suppressedTill.IsZero() || !now.Before(groupState.suppressedTill) {
					delete(portState.groups, groupAddr)
				}
				continue
			}
			if !groupState.suppressedTill.IsZero() && !now.Before(groupState.suppressedTill) {
				groupState.suppressedTill = time.Time{}
			}
		}
	}
	return removed
}

// SetVersion records the igmp version negotiated on a port.
func (r *Registry) SetVersion(port PortID, v int) error {
	if port == 0 {
		return ErrInvalidPort
	}
	if !validVersion(v) {
		return ErrInvalidVersion
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	portState, ok := r.ports[port]
	if !ok {
		portState = &portRecord{
			groups: make(map[netip.Addr]*groupRecord),
		}
		r.ports[port] = portState
	}
	portState.version = v
	for _, groupState := range portState.groups {
		groupState.version = v
	}
	return nil
}

// Snapshot copies all ports, ordered by port and group address.
func (r *Registry) Snapshot() ([]GroupState, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	now := time.Now()
	states := make([]GroupState, 0, len(r.ports))
	for port, portState := range r.ports {
		groups := make([]GroupInfo, 0, len(portState.groups))
		for groupAddr, groupState := range portState.groups {
			members := make([]GroupMember, 0, len(groupState.members))
			for _, member := range groupState.members {
				member.Group = groupAddr
				members = append(members, member)
			}
			sort.Slice(members, func(i, j int) bool {
				return members[i].Host < members[j].Host
			})
			groups = append(groups, GroupInfo{
				Group:          groupAddr,
				Version:        groupState.version,
				Members:        members,
				Forwarding:     groupState.forwardingAt(now),
				SuppressedTill: groupState.suppressedTill,
			})
		}
		sort.Slice(groups, func(i, j int) bool {
			return groups[i].Group.Compare(groups[j].Group) < 0
		})
		states = append(states, GroupState{
			Port:    port,
			Version: portState.version,
			Groups:  groups,
		})
	}
	sort.Slice(states, func(i, j int) bool {
		return states[i].Port < states[j].Port
	})
	return states, nil
}

// Restore replaces the registry contents with a snapshot.
func (r *Registry) Restore(states []GroupState) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	restored := make(map[PortID]*portRecord, len(states))
	for _, state := range states {
		if state.Port == 0 {
			return ErrStateInvalid
		}
		if state.Version != 0 && !validVersion(state.Version) {
			return ErrStateInvalid
		}
		if _, exists := restored[state.Port]; exists {
			return ErrStateInvalid
		}
		if r.cfg.MaxGroupsPerPort > 0 && len(state.Groups) > r.cfg.MaxGroupsPerPort {
			return ErrStateInvalid
		}

		portState := &portRecord{
			version: state.Version,
			groups:  make(map[netip.Addr]*groupRecord, len(state.Groups)),
		}
		for _, groupInfo := range state.Groups {
			if !groupInfo.Group.IsValid() || !groupInfo.Group.IsMulticast() {
				return ErrStateInvalid
			}
			if _, exists := portState.groups[groupInfo.Group]; exists {
				return ErrStateInvalid
			}

			groupVersion := groupInfo.Version
			if groupVersion == 0 {
				groupVersion = state.Version
			}
			if groupVersion != 0 && !validVersion(groupVersion) {
				return ErrStateInvalid
			}
			if r.cfg.MaxHostsPerGroup > 0 && len(groupInfo.Members) > r.cfg.MaxHostsPerGroup {
				return ErrStateInvalid
			}

			groupState := &groupRecord{
				version:        groupVersion,
				members:        make(map[HostID]GroupMember, len(groupInfo.Members)),
				suppressedTill: groupInfo.SuppressedTill,
			}
			for _, member := range groupInfo.Members {
				if member.Host == "" {
					return ErrStateInvalid
				}
				if _, exists := groupState.members[member.Host]; exists {
					return ErrStateInvalid
				}
				if member.Group.IsValid() && member.Group != groupInfo.Group {
					return ErrStateInvalid
				}
				member.Group = groupInfo.Group
				groupState.members[member.Host] = member
			}
			portState.groups[groupInfo.Group] = groupState
		}
		restored[state.Port] = portState
	}

	r.ports = restored
	return nil
}

// Members lists the members of one group, ordered by host.
func (r *Registry) Members(port PortID, group netip.Addr) []GroupMember {
	r.mu.RLock()
	defer r.mu.RUnlock()

	portState, ok := r.ports[port]
	if !ok {
		return nil
	}
	groupState, ok := portState.groups[group]
	if !ok {
		return nil
	}

	members := make([]GroupMember, 0, len(groupState.members))
	for _, member := range groupState.members {
		member.Group = group
		members = append(members, member)
	}
	sort.Slice(members, func(i, j int) bool {
		return members[i].Host < members[j].Host
	})
	return members
}

// GroupCount reports how many active groups a port has.
func (r *Registry) GroupCount(port PortID) int {
	r.mu.RLock()
	defer r.mu.RUnlock()

	portState, ok := r.ports[port]
	if !ok {
		return 0
	}
	count := 0
	for _, groupState := range portState.groups {
		if len(groupState.members) > 0 {
			count++
		}
	}
	return count
}

// Forwarding reports whether traffic for the group is being forwarded.
func (r *Registry) Forwarding(port PortID, group netip.Addr) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()

	portState, ok := r.ports[port]
	if !ok {
		return false
	}
	groupState, ok := portState.groups[group]
	if !ok {
		return false
	}
	return groupState.forwardingAt(time.Now())
}

// Version reports the igmp version recorded for a port.
func (r *Registry) Version(port PortID) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	portState, ok := r.ports[port]
	if !ok {
		return 0, ErrPortUnknown
	}
	return portState.version, nil
}

func validVersion(v int) bool {
	return v >= 1 && v <= 3
}

func (r *Registry) groupLimitReached(count int) bool {
	return r.cfg.MaxGroupsPerPort > 0 && count >= r.cfg.MaxGroupsPerPort
}

func (r *Registry) hostLimitReached(count int) bool {
	return r.cfg.MaxHostsPerGroup > 0 && count >= r.cfg.MaxHostsPerGroup
}

func (r *Registry) memberExpired(member GroupMember, now time.Time) bool {
	if r.cfg.MembershipTimeout <= 0 {
		return false
	}
	return !now.Before(member.LastSeen.Add(r.cfg.MembershipTimeout))
}

func (r *Registry) groupHasLiveMember(groupState *groupRecord, now time.Time) bool {
	for _, member := range groupState.members {
		if !r.memberExpired(member, now) {
			return true
		}
	}
	return false
}

func (g *groupRecord) forwardingAt(now time.Time) bool {
	if len(g.members) == 0 {
		return false
	}
	return g.suppressedTill.IsZero() || !now.Before(g.suppressedTill)
}

func (g *groupRecord) extendSuppression(until time.Time) {
	if g.suppressedTill.IsZero() || until.After(g.suppressedTill) {
		g.suppressedTill = until
	}
}

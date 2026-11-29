package task

import (
	"errors"
	"net/netip"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-17"
)

func groupLimits() impl.GroupLimits {
	return impl.GroupLimits{
		MaxGroupsPerPort:  4,
		MaxHostsPerGroup:  4,
		MembershipTimeout: 2 * time.Minute,
		SuppressWindow:    5 * time.Second,
		Robustness:        2,
	}
}

func mbase() time.Time {
	return time.Date(2026, 6, 4, 7, 15, 0, 0, time.UTC)
}

func mgroup(last byte) netip.Addr {
	return netip.AddrFrom4([4]byte{239, 1, 1, last})
}

func TestJoinCreatesGroupAndForwards(t *testing.T) {
	reg := impl.NewRegistry(groupLimits())
	base := mbase()
	group := mgroup(1)
	if err := reg.Join(1, group, "host-a", base); err != nil {
		t.Fatalf("join: %v", err)
	}
	if !reg.Forwarding(1, group) {
		t.Fatal("group not forwarding after join")
	}
	if reg.GroupCount(1) != 1 {
		t.Fatalf("group count = %d, want 1", reg.GroupCount(1))
	}
	members := reg.Members(1, group)
	if len(members) != 1 {
		t.Fatalf("members = %d, want 1", len(members))
	}
	if members[0].Host != "host-a" {
		t.Fatalf("member host = %q", members[0].Host)
	}
	if !members[0].JoinedAt.Equal(base) || !members[0].LastSeen.Equal(base) {
		t.Fatalf("member timestamps joined=%v last=%v", members[0].JoinedAt, members[0].LastSeen)
	}
}

func TestJoinIdempotentSameHost(t *testing.T) {
	reg := impl.NewRegistry(groupLimits())
	base := mbase()
	group := mgroup(2)
	if err := reg.Join(1, group, "host-a", base); err != nil {
		t.Fatalf("first join: %v", err)
	}
	if err := reg.Join(1, group, "host-a", base.Add(30*time.Second)); err != nil {
		t.Fatalf("second join: %v", err)
	}
	members := reg.Members(1, group)
	if len(members) != 1 {
		t.Fatalf("duplicate join produced %d members", len(members))
	}
	if !members[0].JoinedAt.Equal(base) {
		t.Fatalf("joined at moved to %v", members[0].JoinedAt)
	}
	if !members[0].LastSeen.Equal(base.Add(30 * time.Second)) {
		t.Fatalf("last seen = %v, want refresh", members[0].LastSeen)
	}
	if reg.GroupCount(1) != 1 {
		t.Fatalf("group count = %d, want 1", reg.GroupCount(1))
	}
}

func TestJoinRejectsGroupLimit(t *testing.T) {
	cfg := groupLimits()
	cfg.MaxGroupsPerPort = 2
	reg := impl.NewRegistry(cfg)
	base := mbase()
	if err := reg.Join(1, mgroup(1), "host-a", base); err != nil {
		t.Fatalf("join g1: %v", err)
	}
	if err := reg.Join(1, mgroup(2), "host-a", base); err != nil {
		t.Fatalf("join g2: %v", err)
	}
	if err := reg.Join(1, mgroup(3), "host-a", base); !errors.Is(err, impl.ErrGroupLimit) {
		t.Fatalf("want ErrGroupLimit, got %v", err)
	}
	if reg.GroupCount(1) != 2 {
		t.Fatalf("group count = %d, want 2", reg.GroupCount(1))
	}
}

func TestJoinRejectsHostLimit(t *testing.T) {
	cfg := groupLimits()
	cfg.MaxHostsPerGroup = 2
	reg := impl.NewRegistry(cfg)
	base := mbase()
	group := mgroup(4)
	if err := reg.Join(1, group, "host-b", base); err != nil {
		t.Fatalf("join b: %v", err)
	}
	if err := reg.Join(1, group, "host-a", base); err != nil {
		t.Fatalf("join a: %v", err)
	}
	if err := reg.Join(1, group, "host-c", base); !errors.Is(err, impl.ErrHostLimit) {
		t.Fatalf("want ErrHostLimit, got %v", err)
	}
	members := reg.Members(1, group)
	if len(members) != 2 {
		t.Fatalf("members = %d, want 2", len(members))
	}
	if members[0].Host != "host-a" || members[1].Host != "host-b" {
		t.Fatalf("members not sorted by host: %q, %q", members[0].Host, members[1].Host)
	}
}

func TestJoinRejectsNonMulticastGroup(t *testing.T) {
	reg := impl.NewRegistry(groupLimits())
	if err := reg.Join(1, netip.MustParseAddr("10.0.0.1"), "host-a", mbase()); !errors.Is(err, impl.ErrInvalidGroup) {
		t.Fatalf("want ErrInvalidGroup, got %v", err)
	}
}

func TestJoinRejectsEmptyHost(t *testing.T) {
	reg := impl.NewRegistry(groupLimits())
	base := mbase()
	if err := reg.Join(1, mgroup(5), "", base); !errors.Is(err, impl.ErrInvalidHost) {
		t.Fatalf("want ErrInvalidHost, got %v", err)
	}
	if err := reg.Join(0, mgroup(5), "host-a", base); !errors.Is(err, impl.ErrInvalidPort) {
		t.Fatalf("want ErrInvalidPort, got %v", err)
	}
}

func TestLeaveLastMemberStopsForwarding(t *testing.T) {
	reg := impl.NewRegistry(groupLimits())
	base := mbase()
	group := mgroup(6)
	if err := reg.Join(1, group, "host-a", base); err != nil {
		t.Fatalf("join: %v", err)
	}
	if !reg.Leave(1, group, "host-a") {
		t.Fatal("leave reported not found")
	}
	if reg.Forwarding(1, group) {
		t.Fatal("group still forwarding after last member left")
	}
	if reg.GroupCount(1) != 0 {
		t.Fatalf("group count = %d, want 0", reg.GroupCount(1))
	}
	if reg.Leave(1, group, "host-a") {
		t.Fatal("second leave reported success")
	}
	if got := reg.Members(1, group); len(got) != 0 {
		t.Fatalf("members after leave = %d", len(got))
	}
}

func TestLeaveUnknownMemberReturnsFalse(t *testing.T) {
	reg := impl.NewRegistry(groupLimits())
	base := mbase()
	group := mgroup(7)
	if err := reg.Join(1, group, "host-a", base); err != nil {
		t.Fatalf("join: %v", err)
	}
	if reg.Leave(1, group, "host-b") {
		t.Fatal("leave of unknown host reported success")
	}
	if reg.Leave(1, mgroup(8), "host-a") {
		t.Fatal("leave on unknown group reported success")
	}
	if got := reg.Members(1, group); len(got) != 1 || got[0].Host != "host-a" {
		t.Fatalf("member bookkeeping disturbed: %+v", got)
	}
}

func TestQueryGroupSpecificReturnsGroup(t *testing.T) {
	reg := impl.NewRegistry(groupLimits())
	base := mbase()
	group := mgroup(9)
	if err := reg.Join(1, group, "host-a", base); err != nil {
		t.Fatalf("join: %v", err)
	}
	got := reg.Query(1, group, base)
	if len(got) != 1 {
		t.Fatalf("query returned %d groups, want 1", len(got))
	}
	if got[0] != group {
		t.Fatalf("query returned %s, want %s", got[0], group)
	}
}

func TestQueryGeneralReturnsActiveGroupsSorted(t *testing.T) {
	reg := impl.NewRegistry(groupLimits())
	base := mbase()
	if err := reg.Join(1, mgroup(12), "host-a", base); err != nil {
		t.Fatalf("join g12: %v", err)
	}
	if err := reg.Join(1, mgroup(11), "host-b", base); err != nil {
		t.Fatalf("join g11: %v", err)
	}
	got := reg.Query(1, netip.Addr{}, base)
	if len(got) != 2 {
		t.Fatalf("general query returned %d groups, want 2", len(got))
	}
	if got[0] != mgroup(11) || got[1] != mgroup(12) {
		t.Fatalf("general query order: %s, %s", got[0], got[1])
	}
}

func TestQueryEmptyGroupReturnsEmpty(t *testing.T) {
	reg := impl.NewRegistry(groupLimits())
	base := mbase()
	active := mgroup(13)
	if err := reg.Join(1, active, "host-a", base); err != nil {
		t.Fatalf("join: %v", err)
	}
	if got := reg.Query(1, mgroup(14), base); len(got) != 0 {
		t.Fatalf("query for empty group returned %d entries", len(got))
	}
	if got := reg.Query(1, active, base); len(got) != 1 {
		t.Fatalf("active group query returned %d entries", len(got))
	}
}

func TestExpireRemovesStaleMembers(t *testing.T) {
	reg := impl.NewRegistry(groupLimits())
	base := mbase()
	group := mgroup(15)
	if err := reg.Join(1, group, "host-a", base); err != nil {
		t.Fatalf("join a: %v", err)
	}
	if err := reg.Join(1, group, "host-b", base); err != nil {
		t.Fatalf("join b: %v", err)
	}
	removed := reg.Expire(base.Add(2*time.Minute + time.Second))
	if removed != 2 {
		t.Fatalf("expire removed %d, want 2", removed)
	}
	if got := reg.Query(1, group, base); len(got) != 0 {
		t.Fatalf("expired group still answered with %d entries", len(got))
	}
	if reg.Forwarding(1, group) {
		t.Fatal("expired group still forwarding")
	}
}

func TestExpireKeepsRefreshedMember(t *testing.T) {
	reg := impl.NewRegistry(groupLimits())
	base := mbase()
	group := mgroup(16)
	if err := reg.Join(1, group, "host-a", base); err != nil {
		t.Fatalf("join: %v", err)
	}
	if err := reg.Join(1, group, "host-a", base.Add(2*time.Minute-time.Second)); err != nil {
		t.Fatalf("refresh join: %v", err)
	}
	if removed := reg.Expire(base.Add(2*time.Minute + time.Second)); removed != 0 {
		t.Fatalf("expire removed %d refreshed members", removed)
	}
	if got := reg.Members(1, group); len(got) != 1 {
		t.Fatalf("refreshed member lost: %d", len(got))
	}
	if !reg.Forwarding(1, group) {
		t.Fatal("refreshed group stopped forwarding")
	}
}

func TestSetVersionValidates(t *testing.T) {
	reg := impl.NewRegistry(groupLimits())
	if err := reg.SetVersion(1, 3); err != nil {
		t.Fatalf("set v3: %v", err)
	}
	v, err := reg.Version(1)
	if err != nil || v != 3 {
		t.Fatalf("version = %d err=%v, want 3", v, err)
	}
	if err := reg.SetVersion(1, 2); err != nil {
		t.Fatalf("set v2: %v", err)
	}
	if v, _ := reg.Version(1); v != 2 {
		t.Fatalf("version = %d after downgrade, want 2", v)
	}
	if err := reg.SetVersion(1, 4); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("want ErrInvalidVersion, got %v", err)
	}
	if v, _ := reg.Version(1); v != 2 {
		t.Fatalf("invalid version changed stored value to %d", v)
	}
}

func TestSnapshotRestoreRoundTripSorted(t *testing.T) {
	reg := impl.NewRegistry(groupLimits())
	base := mbase()
	if err := reg.SetVersion(1, 3); err != nil {
		t.Fatalf("set version: %v", err)
	}
	if err := reg.Join(3, mgroup(20), "host-a", base); err != nil {
		t.Fatalf("join port3: %v", err)
	}
	if err := reg.Join(1, mgroup(22), "host-b", base); err != nil {
		t.Fatalf("join g22: %v", err)
	}
	if err := reg.Join(1, mgroup(21), "host-b", base); err != nil {
		t.Fatalf("join g21: %v", err)
	}
	if err := reg.Join(1, mgroup(21), "host-a", base); err != nil {
		t.Fatalf("join g21 host-a: %v", err)
	}
	snap, err := reg.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snap) != 2 {
		t.Fatalf("snapshot has %d ports, want 2", len(snap))
	}
	if snap[0].Port != 1 || snap[1].Port != 3 {
		t.Fatalf("ports not sorted: %d, %d", snap[0].Port, snap[1].Port)
	}
	groups := snap[0].Groups
	if len(groups) != 2 {
		t.Fatalf("port 1 has %d groups, want 2", len(groups))
	}
	if groups[0].Group != mgroup(21) || groups[1].Group != mgroup(22) {
		t.Fatalf("groups not sorted: %s, %s", groups[0].Group, groups[1].Group)
	}
	if len(groups[0].Members) != 2 {
		t.Fatalf("group 21 members = %d, want 2", len(groups[0].Members))
	}
	if groups[0].Members[0].Host != "host-a" || groups[0].Members[1].Host != "host-b" {
		t.Fatalf("members not sorted: %q, %q", groups[0].Members[0].Host, groups[0].Members[1].Host)
	}
	restored := impl.NewRegistry(groupLimits())
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if !restored.Forwarding(1, mgroup(21)) {
		t.Fatal("restored group not forwarding")
	}
	if restored.GroupCount(1) != 2 {
		t.Fatalf("restored group count = %d, want 2", restored.GroupCount(1))
	}
	if got := restored.Members(1, mgroup(21)); len(got) != 2 {
		t.Fatalf("restored members = %d, want 2", len(got))
	}
	if v, err := restored.Version(1); err != nil || v != 3 {
		t.Fatalf("restored version = %d err=%v, want 3", v, err)
	}
}

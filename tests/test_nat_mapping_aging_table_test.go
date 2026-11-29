package task

import (
	"errors"
	"net/netip"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-16"
)

func agingBase() time.Time {
	return time.Date(2026, 5, 3, 8, 0, 0, 0, time.UTC)
}

func agingCfg() impl.AgingConfig {
	return impl.AgingConfig{
		PublicIP:           netip.MustParseAddr("203.0.113.1"),
		TCPEstablishedIdle: 10 * time.Minute,
		TCPHalfOpenIdle:    30 * time.Second,
		UDPIdle:            time.Minute,
		Quarantine:         30 * time.Second,
		MaxEntries:         8,
		PublicPortMin:      40000,
		PublicPortMax:      40010,
	}
}

func tcpFlow(srcPort uint16) impl.FlowKey {
	return impl.FlowKey{
		Proto:   impl.ProtoTCP,
		SrcIP:   netip.MustParseAddr("192.168.1.10"),
		SrcPort: srcPort,
		DstIP:   netip.MustParseAddr("198.51.100.20"),
		DstPort: 443,
	}
}

func udpFlow(srcPort uint16) impl.FlowKey {
	return impl.FlowKey{
		Proto:   impl.ProtoUDP,
		SrcIP:   netip.MustParseAddr("192.168.1.11"),
		SrcPort: srcPort,
		DstIP:   netip.MustParseAddr("198.51.100.53"),
		DstPort: 53,
	}
}

func mustCreate(t *testing.T, tbl *impl.Table, key impl.FlowKey, now time.Time) impl.MappingEntry {
	t.Helper()
	e, err := tbl.Create(key, now)
	if err != nil {
		t.Fatalf("create %v: %v", key.SrcPort, err)
	}
	return e
}

func TestCreateAssignsMapping(t *testing.T) {
	tbl := impl.NewTable(agingCfg())
	base := agingBase()
	key := tcpFlow(50000)
	e := mustCreate(t, tbl, key, base)
	if e.PublicPort < 40000 || e.PublicPort > 40010 {
		t.Fatalf("public port %d outside pool", e.PublicPort)
	}
	if e.PublicIP != netip.MustParseAddr("203.0.113.1") {
		t.Fatalf("public ip = %s", e.PublicIP)
	}
	if e.State != impl.StateNew {
		t.Fatalf("state = %d, want new", e.State)
	}
	if !e.CreatedAt.Equal(base) || !e.LastSeen.Equal(base) {
		t.Fatalf("timestamps created=%v last=%v", e.CreatedAt, e.LastSeen)
	}
	if e.Key != key {
		t.Fatalf("key mismatch: %+v", e.Key)
	}
	if tbl.Len() != 1 {
		t.Fatalf("len = %d, want 1", tbl.Len())
	}
	got, ok := tbl.Lookup(key)
	if !ok {
		t.Fatal("created mapping not found")
	}
	if got.PublicPort != e.PublicPort {
		t.Fatalf("lookup port %d, want %d", got.PublicPort, e.PublicPort)
	}
	p, err := tbl.PublicPort(key)
	if err != nil || p != e.PublicPort {
		t.Fatalf("public port api: %d err=%v", p, err)
	}
}

func TestCreateRejectsDuplicateFlow(t *testing.T) {
	tbl := impl.NewTable(agingCfg())
	base := agingBase()
	key := tcpFlow(50001)
	mustCreate(t, tbl, key, base)
	if _, err := tbl.Create(key, base.Add(time.Second)); !errors.Is(err, impl.ErrDuplicateFlow) {
		t.Fatalf("want ErrDuplicateFlow, got %v", err)
	}
}

func TestCreateRejectsInvalidFlow(t *testing.T) {
	tbl := impl.NewTable(agingCfg())
	base := agingBase()
	bad := impl.FlowKey{Proto: impl.Protocol(99), SrcIP: netip.MustParseAddr("192.168.1.10"), SrcPort: 50002, DstIP: netip.MustParseAddr("198.51.100.20"), DstPort: 443}
	if _, err := tbl.Create(bad, base); !errors.Is(err, impl.ErrInvalidFlow) {
		t.Fatalf("want ErrInvalidFlow for unknown protocol, got %v", err)
	}
	zeroPort := tcpFlow(0)
	if _, err := tbl.Create(zeroPort, base); !errors.Is(err, impl.ErrInvalidFlow) {
		t.Fatalf("want ErrInvalidFlow for zero port, got %v", err)
	}
	if tbl.Len() != 0 {
		t.Fatalf("invalid keys created %d entries", tbl.Len())
	}
}

func TestLookupUnknownFlow(t *testing.T) {
	tbl := impl.NewTable(agingCfg())
	base := agingBase()
	known := tcpFlow(50003)
	mustCreate(t, tbl, known, base)
	if _, ok := tbl.Lookup(known); !ok {
		t.Fatal("known flow missing")
	}
	if _, ok := tbl.Lookup(tcpFlow(50004)); ok {
		t.Fatal("unknown flow reported present")
	}
}

func TestTouchUpdatesLastSeen(t *testing.T) {
	tbl := impl.NewTable(agingCfg())
	base := agingBase()
	key := tcpFlow(50005)
	mustCreate(t, tbl, key, base)
	later := base.Add(5 * time.Minute)
	if err := tbl.Touch(key, later); err != nil {
		t.Fatalf("touch: %v", err)
	}
	got, ok := tbl.Lookup(key)
	if !ok {
		t.Fatal("mapping lost after touch")
	}
	if !got.LastSeen.Equal(later) {
		t.Fatalf("last seen %v, want %v", got.LastSeen, later)
	}
	if !got.CreatedAt.Equal(base) {
		t.Fatalf("created at moved to %v", got.CreatedAt)
	}
}

func TestTouchUnknownReturnsErr(t *testing.T) {
	tbl := impl.NewTable(agingCfg())
	if err := tbl.Touch(tcpFlow(50006), agingBase()); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("want ErrKeyNotFound, got %v", err)
	}
}

func TestCloseRemovesFromActiveLookup(t *testing.T) {
	tbl := impl.NewTable(agingCfg())
	base := agingBase()
	key := tcpFlow(50007)
	mustCreate(t, tbl, key, base)
	if n := tbl.Close(key, base.Add(10*time.Second)); n != 1 {
		t.Fatalf("close returned %d, want 1", n)
	}
	if _, ok := tbl.Lookup(key); ok {
		t.Fatal("closed mapping still looked up as active")
	}
	if tbl.Len() != 0 {
		t.Fatalf("len = %d after close, want 0", tbl.Len())
	}
}

func TestAgeExpiresEstablished(t *testing.T) {
	tbl := impl.NewTable(agingCfg())
	base := agingBase()
	key := tcpFlow(50008)
	mustCreate(t, tbl, key, base)
	if err := tbl.MarkEstablished(key, base); err != nil {
		t.Fatalf("mark established: %v", err)
	}
	removed := tbl.Age(base.Add(10*time.Minute + time.Second))
	if removed != 1 {
		t.Fatalf("age removed %d, want 1", removed)
	}
	if _, ok := tbl.Lookup(key); ok {
		t.Fatal("expired established mapping still present")
	}
}

func TestAgeHalfOpenExpiresEarlier(t *testing.T) {
	tbl := impl.NewTable(agingCfg())
	base := agingBase()
	established := tcpFlow(50009)
	halfOpen := tcpFlow(50010)
	mustCreate(t, tbl, established, base)
	mustCreate(t, tbl, halfOpen, base)
	if err := tbl.MarkEstablished(established, base); err != nil {
		t.Fatalf("mark established: %v", err)
	}
	removed := tbl.Age(base.Add(31 * time.Second))
	if removed != 1 {
		t.Fatalf("age removed %d, want 1", removed)
	}
	if _, ok := tbl.Lookup(established); !ok {
		t.Fatal("established mapping expired too early")
	}
	if _, ok := tbl.Lookup(halfOpen); ok {
		t.Fatal("half-open mapping survived its idle budget")
	}
}

func TestAgeKeepsRefreshedEstablished(t *testing.T) {
	tbl := impl.NewTable(agingCfg())
	base := agingBase()
	key := tcpFlow(50011)
	mustCreate(t, tbl, key, base)
	if err := tbl.MarkEstablished(key, base); err != nil {
		t.Fatalf("mark established: %v", err)
	}
	if err := tbl.Touch(key, base.Add(5*time.Minute)); err != nil {
		t.Fatalf("touch: %v", err)
	}
	if removed := tbl.Age(base.Add(10*time.Minute + time.Second)); removed != 0 {
		t.Fatalf("age removed %d refreshed mappings", removed)
	}
	if _, ok := tbl.Lookup(key); !ok {
		t.Fatal("refreshed mapping expired")
	}
}

func TestAgeExpiresUDPByIdle(t *testing.T) {
	tbl := impl.NewTable(agingCfg())
	base := agingBase()
	key := udpFlow(50012)
	mustCreate(t, tbl, key, base)
	if removed := tbl.Age(base.Add(61 * time.Second)); removed != 1 {
		t.Fatalf("age removed %d, want 1", removed)
	}
	if _, ok := tbl.Lookup(key); ok {
		t.Fatal("idle udp mapping survived")
	}
}

func TestQuarantineBlocksPortAllocation(t *testing.T) {
	cfg := agingCfg()
	cfg.PublicPortMin = 40000
	cfg.PublicPortMax = 40000
	tbl := impl.NewTable(cfg)
	base := agingBase()
	first := tcpFlow(50013)
	e := mustCreate(t, tbl, first, base)
	if e.PublicPort != 40000 {
		t.Fatalf("public port %d, want 40000", e.PublicPort)
	}
	if n := tbl.Close(first, base.Add(time.Second)); n != 1 {
		t.Fatalf("close returned %d", n)
	}
	rem := tbl.QuarantineRemaining(40000, base.Add(2*time.Second))
	if rem != 29*time.Second {
		t.Fatalf("quarantine remaining = %v, want 29s", rem)
	}
	second := tcpFlow(50014)
	if _, err := tbl.Create(second, base.Add(2*time.Second)); !errors.Is(err, impl.ErrPortExhausted) {
		t.Fatalf("want ErrPortExhausted during quarantine, got %v", err)
	}
	tbl.Age(base.Add(time.Second + 30*time.Second + time.Second))
	e2, err := tbl.Create(second, base.Add(33*time.Second))
	if err != nil {
		t.Fatalf("create after quarantine: %v", err)
	}
	if e2.PublicPort != 40000 {
		t.Fatalf("reused port %d, want 40000", e2.PublicPort)
	}
}

func TestTableEvictsOldestWhenFull(t *testing.T) {
	cfg := agingCfg()
	cfg.MaxEntries = 2
	tbl := impl.NewTable(cfg)
	base := agingBase()
	oldest := tcpFlow(50015)
	newer := tcpFlow(50016)
	fresh := tcpFlow(50017)
	mustCreate(t, tbl, oldest, base)
	mustCreate(t, tbl, newer, base.Add(time.Second))
	if _, err := tbl.Create(fresh, base.Add(2*time.Second)); err != nil {
		t.Fatalf("create on full table: %v", err)
	}
	if _, ok := tbl.Lookup(oldest); ok {
		t.Fatal("oldest mapping survived eviction")
	}
	if _, ok := tbl.Lookup(newer); !ok {
		t.Fatal("newer mapping was evicted instead of the oldest")
	}
	if _, ok := tbl.Lookup(fresh); !ok {
		t.Fatal("fresh mapping missing")
	}
	if tbl.Len() != 2 {
		t.Fatalf("len = %d, want 2", tbl.Len())
	}
}

func TestTableReclaimsClosedEntryFirst(t *testing.T) {
	cfg := agingCfg()
	cfg.MaxEntries = 2
	tbl := impl.NewTable(cfg)
	base := agingBase()
	closedFlow := tcpFlow(50018)
	liveFlow := tcpFlow(50019)
	fresh := tcpFlow(50020)
	mustCreate(t, tbl, closedFlow, base)
	mustCreate(t, tbl, liveFlow, base.Add(time.Second))
	if n := tbl.Close(closedFlow, base.Add(2*time.Second)); n != 1 {
		t.Fatalf("close returned %d", n)
	}
	if _, err := tbl.Create(fresh, base.Add(3*time.Second)); err != nil {
		t.Fatalf("create after close: %v", err)
	}
	if _, ok := tbl.Lookup(liveFlow); !ok {
		t.Fatal("live mapping reclaimed before the closed one")
	}
	if _, ok := tbl.Lookup(fresh); !ok {
		t.Fatal("fresh mapping missing")
	}
}

func TestSnapshotRestoreRoundTripSorted(t *testing.T) {
	tbl := impl.NewTable(agingCfg())
	base := agingBase()
	first := tcpFlow(50021)
	second := tcpFlow(50022)
	e1 := mustCreate(t, tbl, first, base)
	e2 := mustCreate(t, tbl, second, base.Add(time.Second))
	snap, err := tbl.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snap) != 2 {
		t.Fatalf("snapshot has %d entries, want 2", len(snap))
	}
	if snap[0].PublicPort > snap[1].PublicPort {
		t.Fatalf("snapshot not sorted by public port: %d then %d", snap[0].PublicPort, snap[1].PublicPort)
	}
	restored := impl.NewTable(agingCfg())
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	got, ok := restored.Lookup(first)
	if !ok || got.PublicPort != e1.PublicPort {
		t.Fatalf("first mapping lost: %+v ok=%v", got, ok)
	}
	got2, ok := restored.Lookup(second)
	if !ok || got2.PublicPort != e2.PublicPort {
		t.Fatalf("second mapping lost: %+v ok=%v", got2, ok)
	}
	if restored.Len() != 2 {
		t.Fatalf("restored len = %d, want 2", restored.Len())
	}
}

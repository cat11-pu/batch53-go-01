package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-04"
)

var admitTime = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

func testLimits() impl.BailiwickLimits {
	return impl.BailiwickLimits{MaxPerZone: 4, MaxTTL: 3600, MinTTL: 30, CaseEcho: true}
}

func testQuestion() impl.Question {
	return impl.Question{Name: "www.example.com", Type: 1}
}

func testResponse(answer []impl.RR, authority []impl.RR) *impl.Msg {
	return &impl.Msg{
		Question:  testQuestion(),
		Answer:    answer,
		Authority: authority,
		CaseEcho:  "www.example.com",
	}
}

func oneAnswer(name string, ttl uint32) []impl.RR {
	return []impl.RR{{Name: name, Type: 1, TTL: ttl, Data: "192.0.2.1"}}
}

func admissionOf(name, zone string, protected bool) impl.CacheAdmission {
	return impl.CacheAdmission{
		Name:      name,
		Type:      1,
		Zone:      zone,
		TTL:       300,
		Records:   []impl.RR{{Name: name, Type: 1, TTL: 300, Data: "192.0.2.1"}},
		Protected: protected,
	}
}

func TestCheckRejectsMismatchedQuestion(t *testing.T) {
	g := impl.NewGuard(testLimits())
	resp := testResponse(oneAnswer("www.example.com.", 300), nil)
	resp.Question = impl.Question{Name: "other.example.com", Type: 1}
	if _, err := g.Check(testQuestion(), resp); !errors.Is(err, impl.ErrBadMsg) {
		t.Fatalf("want ErrBadMsg, got %v", err)
	}
}

func TestCheckRejectsOutOfBailiwickAnswer(t *testing.T) {
	g := impl.NewGuard(testLimits())
	resp := testResponse(oneAnswer("www.example.com.evil.test.", 300), nil)
	if _, err := g.Check(testQuestion(), resp); !errors.Is(err, impl.ErrBailiwick) {
		t.Fatalf("want ErrBailiwick, got %v", err)
	}
}

func TestCheckAcceptsOwnedAnswer(t *testing.T) {
	g := impl.NewGuard(testLimits())
	resp := testResponse(oneAnswer("www.example.com.", 300), []impl.RR{{Name: "example.com.", Type: 2, TTL: 300, Data: "ns1.example.com."}})
	adm, err := g.Check(testQuestion(), resp)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if adm.Name != "www.example.com" || adm.Zone != "www.example.com" || adm.TTL != 300 {
		t.Fatalf("unexpected admission %+v", adm)
	}
	if len(adm.Records) != 1 || adm.Records[0].Data != "192.0.2.1" {
		t.Fatalf("unexpected records %+v", adm.Records)
	}
}

func TestCheckRejectsAuthorityOutsideBailiwick(t *testing.T) {
	g := impl.NewGuard(testLimits())
	resp := testResponse(oneAnswer("www.example.com.", 300), []impl.RR{{Name: "test.", Type: 2, TTL: 300, Data: "ns1.test."}})
	if _, err := g.Check(testQuestion(), resp); !errors.Is(err, impl.ErrBailiwick) {
		t.Fatalf("want ErrBailiwick, got %v", err)
	}
}

func TestCheckLiftsTTLToMinimum(t *testing.T) {
	g := impl.NewGuard(testLimits())
	adm, err := g.Check(testQuestion(), testResponse(oneAnswer("www.example.com.", 5), nil))
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if adm.TTL != 30 {
		t.Fatalf("want ttl lifted to 30, got %d", adm.TTL)
	}
}

func TestCheckRejectsTTLAboveMaximum(t *testing.T) {
	g := impl.NewGuard(testLimits())
	_, err := g.Check(testQuestion(), testResponse(oneAnswer("www.example.com.", 7200), nil))
	if !errors.Is(err, impl.ErrTTLExceeded) {
		t.Fatalf("want ErrTTLExceeded, got %v", err)
	}
}

func TestAdmitAndLookup(t *testing.T) {
	g := impl.NewGuard(testLimits())
	adm, err := g.Check(testQuestion(), testResponse(oneAnswer("www.example.com.", 300), nil))
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if err := g.Admit(adm, admitTime); err != nil {
		t.Fatalf("admit: %v", err)
	}
	got, ok := g.Lookup("www.example.com", 1)
	if !ok {
		t.Fatal("admitted answer must be readable")
	}
	if len(got.Records) != 1 || got.Records[0].Data != "192.0.2.1" {
		t.Fatalf("unexpected cached records %+v", got.Records)
	}
	if g.Size() != 1 {
		t.Fatalf("want size 1, got %d", g.Size())
	}
}

func TestAdmitRejectsStaleGeneration(t *testing.T) {
	g := impl.NewGuard(testLimits())
	adm, err := g.Check(testQuestion(), testResponse(oneAnswer("www.example.com.", 300), nil))
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	g.Purge("example.com")
	if err := g.Admit(adm, admitTime); !errors.Is(err, impl.ErrStaleAdmission) {
		t.Fatalf("want ErrStaleAdmission, got %v", err)
	}
}

func TestAdmitEvictsOldestInZone(t *testing.T) {
	limits := testLimits()
	limits.MaxPerZone = 2
	g := impl.NewGuard(limits)
	for _, name := range []string{"a.example.com", "b.example.com"} {
		if err := g.Admit(admissionOf(name, "example.com", false), admitTime); err != nil {
			t.Fatalf("admit %s: %v", name, err)
		}
	}
	if err := g.Admit(admissionOf("c.example.com", "example.com", false), admitTime); err != nil {
		t.Fatalf("admit c: %v", err)
	}
	if _, ok := g.Lookup("a.example.com", 1); ok {
		t.Fatal("oldest entry must be evicted")
	}
	if _, ok := g.Lookup("c.example.com", 1); !ok {
		t.Fatal("newest entry must be cached")
	}
	if g.Size() != 2 {
		t.Fatalf("want size 2, got %d", g.Size())
	}
}

func TestAdmitKeepsProtectedEntries(t *testing.T) {
	limits := testLimits()
	limits.MaxPerZone = 1
	g := impl.NewGuard(limits)
	if err := g.Admit(admissionOf("a.example.com", "example.com", true), admitTime); err != nil {
		t.Fatalf("admit protected: %v", err)
	}
	if err := g.Admit(admissionOf("b.example.com", "example.com", false), admitTime); !errors.Is(err, impl.ErrZoneLimit) {
		t.Fatalf("want ErrZoneLimit, got %v", err)
	}
	if _, ok := g.Lookup("a.example.com", 1); !ok {
		t.Fatal("protected entry must stay")
	}
	if g.Size() != 1 {
		t.Fatalf("want size 1, got %d", g.Size())
	}
}

func TestRejectCountsReasons(t *testing.T) {
	g := impl.NewGuard(testLimits())
	if got := g.Reject(impl.RejectBailiwick); got != 1 {
		t.Fatalf("want 1, got %d", got)
	}
	if got := g.Reject(impl.RejectBailiwick); got != 2 {
		t.Fatalf("want 2, got %d", got)
	}
	if got := g.Reject(impl.RejectCaseEcho); got != 1 {
		t.Fatalf("want separate counter 1, got %d", got)
	}
}

func TestPurgeDropsZone(t *testing.T) {
	g := impl.NewGuard(testLimits())
	if err := g.Admit(admissionOf("a.example.com", "example.com", false), admitTime); err != nil {
		t.Fatalf("admit a: %v", err)
	}
	if err := g.Admit(admissionOf("b.example.com", "example.com", false), admitTime); err != nil {
		t.Fatalf("admit b: %v", err)
	}
	if err := g.Admit(admissionOf("c.example.org", "example.org", false), admitTime); err != nil {
		t.Fatalf("admit c: %v", err)
	}
	if got := g.Purge("example.com"); got != 2 {
		t.Fatalf("want 2 removed, got %d", got)
	}
	if _, ok := g.Lookup("a.example.com", 1); ok {
		t.Fatal("purged entry still readable")
	}
	if _, ok := g.Lookup("c.example.org", 1); !ok {
		t.Fatal("other zone must survive")
	}
}

func TestPurgeBumpsGeneration(t *testing.T) {
	g := impl.NewGuard(testLimits())
	if g.Generation() != 0 {
		t.Fatalf("want initial generation 0, got %d", g.Generation())
	}
	g.Purge("example.com")
	g.Purge("example.net")
	if g.Generation() != 2 {
		t.Fatalf("want generation 2, got %d", g.Generation())
	}
}

func TestSnapshotAndRestore(t *testing.T) {
	g := impl.NewGuard(testLimits())
	if err := g.Admit(admissionOf("b.example.com", "example.com", false), admitTime); err != nil {
		t.Fatalf("admit b: %v", err)
	}
	if err := g.Admit(admissionOf("a.example.com", "example.com", false), admitTime); err != nil {
		t.Fatalf("admit a: %v", err)
	}
	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snap.Entries) != 2 || snap.Entries[0].Name != "a.example.com" || snap.Entries[1].Name != "b.example.com" {
		t.Fatalf("snapshot must be sorted, got %+v", snap.Entries)
	}
	g2 := impl.NewGuard(testLimits())
	if err := g2.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, ok := g2.Lookup("a.example.com", 1); !ok {
		t.Fatal("restored entry missing")
	}
	if g2.Size() != 2 {
		t.Fatalf("want size 2, got %d", g2.Size())
	}
	dup := impl.GuardStats{Entries: []impl.CacheAdmission{
		admissionOf("x.example.com", "example.com", false),
		admissionOf("x.example.com", "example.com", false),
	}}
	if err := g2.Restore(dup); !errors.Is(err, impl.ErrBadStats) {
		t.Fatalf("want ErrBadStats, got %v", err)
	}
	if g2.Size() != 2 {
		t.Fatalf("failed restore must keep old cache, size=%d", g2.Size())
	}
}

func TestZonesSorted(t *testing.T) {
	g := impl.NewGuard(testLimits())
	if err := g.Admit(admissionOf("a.example.org", "example.org", false), admitTime); err != nil {
		t.Fatalf("admit org: %v", err)
	}
	if err := g.Admit(admissionOf("b.example.com", "example.com", false), admitTime); err != nil {
		t.Fatalf("admit com: %v", err)
	}
	zones := g.Zones()
	if len(zones) != 2 || zones[0] != "example.com" || zones[1] != "example.org" {
		t.Fatalf("want sorted zones, got %+v", zones)
	}
}

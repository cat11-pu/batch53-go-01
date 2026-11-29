package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-04"
)

func d4Base() time.Time {
	return time.Date(2026, 8, 4, 7, 30, 0, 0, time.UTC)
}

func d4Config(max int) impl.Config {
	return impl.Config{MaxEntries: max}
}

func d4Entry(path string, dev, ino uint64, digest string) impl.SuidEntry {
	return impl.SuidEntry{
		Path:      path,
		Dev:       dev,
		Ino:       ino,
		Digest:    digest,
		Mode:      0o4755,
		GrantedAt: d4Base(),
		ExpiresAt: d4Base().Add(24 * time.Hour),
	}
}

func TestRegisterReturnsMonotonicVersion(t *testing.T) {
	r := impl.NewRegistry(d4Config(8))
	v1, err := r.Register(d4Entry("/srv/bin/a", 1, 2, "d1"))
	if err != nil {
		t.Fatalf("register a: %v", err)
	}
	v2, err := r.Register(d4Entry("/srv/bin/b", 1, 3, "d2"))
	if err != nil {
		t.Fatalf("register b: %v", err)
	}
	if v1 != 1 || v2 != 2 {
		t.Fatalf("want versions 1 and 2, got %d and %d", v1, v2)
	}
	if got := r.Version(); got != 2 {
		t.Fatalf("want version 2, got %d", got)
	}
}

func TestRegisterRejectsDuplicateAndBadPath(t *testing.T) {
	r := impl.NewRegistry(d4Config(8))
	if _, err := r.Register(d4Entry("/srv/bin/a", 1, 2, "d1")); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := r.Register(d4Entry("/srv/bin/a", 1, 9, "d9")); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("want ErrEntryExists, got %v", err)
	}
	if _, err := r.Register(d4Entry("srv/bin/c", 1, 3, "d3")); !errors.Is(err, impl.ErrBadPath) {
		t.Fatalf("want ErrBadPath, got %v", err)
	}
}

func TestRegisterRejectsBadIdentity(t *testing.T) {
	r := impl.NewRegistry(d4Config(8))
	if _, err := r.Register(d4Entry("/srv/bin/a", 0, 2, "d1")); !errors.Is(err, impl.ErrBadIdentity) {
		t.Fatalf("want ErrBadIdentity, got %v", err)
	}
	if _, err := r.Register(d4Entry("/srv/bin/a", 1, 0, "d1")); !errors.Is(err, impl.ErrBadIdentity) {
		t.Fatalf("want ErrBadIdentity for zero inode, got %v", err)
	}
}

func TestRegisterRejectsEmptyDigest(t *testing.T) {
	r := impl.NewRegistry(d4Config(8))
	if _, err := r.Register(d4Entry("/srv/bin/a", 1, 2, "")); !errors.Is(err, impl.ErrBadDigest) {
		t.Fatalf("want ErrBadDigest, got %v", err)
	}
}

func TestRegisterRejectsCapacity(t *testing.T) {
	r := impl.NewRegistry(d4Config(1))
	if _, err := r.Register(d4Entry("/srv/bin/a", 1, 2, "d1")); err != nil {
		t.Fatalf("register first: %v", err)
	}
	if _, err := r.Register(d4Entry("/srv/bin/b", 1, 3, "d2")); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("want ErrCapacity, got %v", err)
	}
}

func TestCheckAllowsRegisteredEntry(t *testing.T) {
	r := impl.NewRegistry(d4Config(8))
	if _, err := r.Register(d4Entry("/srv/bin/a", 1, 2, "d1")); err != nil {
		t.Fatalf("register: %v", err)
	}
	dec, err := r.Check("/srv/bin/a", 1, 2, "d1")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if !dec.Allowed || dec.Reason != impl.ReasonOK {
		t.Fatalf("want allowed, got %+v", dec)
	}
	if dec.Epoch != 1 || dec.Entry.Uses != 1 {
		t.Fatalf("want epoch 1 and one use, got %+v", dec)
	}
	entry, ok := r.Lookup("/srv/bin/a")
	if !ok || entry.Uses != 1 {
		t.Fatalf("usage not persisted: %+v ok=%v", entry, ok)
	}
}

func TestCheckRejectsUnknownPath(t *testing.T) {
	r := impl.NewRegistry(d4Config(8))
	dec, err := r.Check("/srv/bin/ghost", 1, 2, "d1")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if dec.Allowed || dec.Reason != impl.ReasonUnknown {
		t.Fatalf("want unknown path decision, got %+v", dec)
	}
}

func TestCheckRejectsIdentityMismatch(t *testing.T) {
	r := impl.NewRegistry(d4Config(8))
	if _, err := r.Register(d4Entry("/srv/bin/a", 1, 2, "d1")); err != nil {
		t.Fatalf("register: %v", err)
	}
	dec, err := r.Check("/srv/bin/a", 1, 99, "d1")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if dec.Allowed || dec.Reason != impl.ReasonIdentity {
		t.Fatalf("want identity mismatch, got %+v", dec)
	}
	dec, err = r.Check("/srv/bin/a", 2, 2, "d1")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if dec.Allowed || dec.Reason != impl.ReasonIdentity {
		t.Fatalf("want device mismatch, got %+v", dec)
	}
}

func TestRevokeMakesCheckDenyImmediately(t *testing.T) {
	r := impl.NewRegistry(d4Config(8))
	base := d4Base()
	if _, err := r.Register(d4Entry("/srv/bin/a", 1, 2, "d1")); err != nil {
		t.Fatalf("register: %v", err)
	}
	if dec, _ := r.Check("/srv/bin/a", 1, 2, "d1"); !dec.Allowed {
		t.Fatalf("entry should be allowed before revoke: %+v", dec)
	}
	if err := r.Revoke("/srv/bin/a", base.Add(time.Minute)); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	dec, err := r.Check("/srv/bin/a", 1, 2, "d1")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if dec.Allowed || dec.Reason != impl.ReasonRevoked {
		t.Fatalf("want revoked decision, got %+v", dec)
	}
	if err := r.Revoke("/srv/bin/a", base.Add(2*time.Minute)); !errors.Is(err, impl.ErrEntryRevoked) {
		t.Fatalf("want ErrEntryRevoked, got %v", err)
	}
	if err := r.Revoke("/srv/bin/ghost", base); !errors.Is(err, impl.ErrEntryUnknown) {
		t.Fatalf("want ErrEntryUnknown, got %v", err)
	}
}

func TestSetEpochInvalidatesEntries(t *testing.T) {
	r := impl.NewRegistry(d4Config(8))
	if _, err := r.Register(d4Entry("/srv/bin/a", 1, 2, "d1")); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := r.SetEpoch(2); err != nil {
		t.Fatalf("set epoch: %v", err)
	}
	version := r.Version()
	dec, err := r.Check("/srv/bin/a", 1, 2, "d1")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if dec.Allowed || dec.Reason != impl.ReasonEpoch {
		t.Fatalf("want epoch changed decision, got %+v", dec)
	}
	if err := r.SetEpoch(1); !errors.Is(err, impl.ErrEpochRegress) {
		t.Fatalf("want ErrEpochRegress, got %v", err)
	}
	if err := r.SetEpoch(2); err != nil {
		t.Fatalf("repeat epoch: %v", err)
	}
	if got := r.Version(); got != version {
		t.Fatalf("no-op epoch change bumped version: %d vs %d", got, version)
	}
}

func TestExpireMarksOnlyDueEntries(t *testing.T) {
	r := impl.NewRegistry(d4Config(8))
	base := d4Base()
	due := d4Entry("/srv/bin/a", 1, 2, "d1")
	due.ExpiresAt = base.Add(time.Hour)
	if _, err := r.Register(due); err != nil {
		t.Fatalf("register due: %v", err)
	}
	open := d4Entry("/srv/bin/b", 1, 3, "d2")
	open.ExpiresAt = time.Time{}
	if _, err := r.Register(open); err != nil {
		t.Fatalf("register open: %v", err)
	}
	if got := r.Expire(base.Add(30 * time.Minute)); len(got) != 0 {
		t.Fatalf("nothing is due yet: %+v", got)
	}
	expired := r.Expire(base.Add(2 * time.Hour))
	if len(expired) != 1 || expired[0].Path != "/srv/bin/a" {
		t.Fatalf("want /srv/bin/a expired, got %+v", expired)
	}
	dec, err := r.Check("/srv/bin/a", 1, 2, "d1")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if dec.Allowed || dec.Reason != impl.ReasonExpired {
		t.Fatalf("want expired decision, got %+v", dec)
	}
	if again := r.Expire(base.Add(3 * time.Hour)); len(again) != 0 {
		t.Fatalf("expired entry returned twice: %+v", again)
	}
}

func TestSingleUseEntryAllowsOnce(t *testing.T) {
	r := impl.NewRegistry(d4Config(8))
	entry := d4Entry("/srv/bin/a", 1, 2, "d1")
	entry.Once = true
	if _, err := r.Register(entry); err != nil {
		t.Fatalf("register: %v", err)
	}
	first, err := r.Check("/srv/bin/a", 1, 2, "d1")
	if err != nil {
		t.Fatalf("first check: %v", err)
	}
	if !first.Allowed {
		t.Fatalf("single use entry should be allowed once: %+v", first)
	}
	second, err := r.Check("/srv/bin/a", 1, 2, "d1")
	if err != nil {
		t.Fatalf("second check: %v", err)
	}
	if second.Allowed || second.Reason != impl.ReasonUsed {
		t.Fatalf("want single use spent, got %+v", second)
	}
}

func TestScanDeltaClassifiesFlips(t *testing.T) {
	r := impl.NewRegistry(d4Config(8))
	a := d4Entry("/srv/a", 1, 1, "d1")
	b := d4Entry("/srv/b", 1, 2, "d2")
	b.Mode = 0o2755
	c := d4Entry("/srv/c", 1, 3, "d3")
	for _, e := range []impl.SuidEntry{a, b, c} {
		if _, err := r.Register(e); err != nil {
			t.Fatalf("register %s: %v", e.Path, err)
		}
	}
	found := []impl.SuidEntry{
		a,
		{Path: "/srv/b", Dev: 1, Ino: 22, Digest: "d2", Mode: 0o2755},
		{Path: "/srv/d", Dev: 1, Ino: 4, Digest: "d4", Mode: 0o4755},
	}
	flips := r.ScanDelta(found)
	if len(flips) != 3 {
		t.Fatalf("want 3 flips, got %+v", flips)
	}
	if flips[0].Path != "/srv/b" || flips[0].Kind != impl.FlipIdentityChange {
		t.Fatalf("want b identity change, got %+v", flips[0])
	}
	if flips[1].Path != "/srv/c" || flips[1].Kind != impl.FlipVanished || flips[1].Prev != 0o4755 || flips[1].Cur != 0 {
		t.Fatalf("want c vanished, got %+v", flips[1])
	}
	if flips[2].Path != "/srv/d" || flips[2].Kind != impl.FlipAppeared || flips[2].Cur != 0o4755 {
		t.Fatalf("want d appeared, got %+v", flips[2])
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	r := impl.NewRegistry(d4Config(8))
	base := d4Base()
	if _, err := r.Register(d4Entry("/srv/bin/a", 1, 2, "d1")); err != nil {
		t.Fatalf("register a: %v", err)
	}
	if _, err := r.Register(d4Entry("/srv/bin/b", 1, 3, "d2")); err != nil {
		t.Fatalf("register b: %v", err)
	}
	if err := r.Revoke("/srv/bin/b", base.Add(time.Minute)); err != nil {
		t.Fatalf("revoke b: %v", err)
	}
	if err := r.SetEpoch(5); err != nil {
		t.Fatalf("set epoch: %v", err)
	}
	entries, epoch := r.Snapshot()
	if epoch != 5 {
		t.Fatalf("want epoch 5, got %d", epoch)
	}
	if len(entries) != 2 || entries[0].Path != "/srv/bin/a" || entries[1].Path != "/srv/bin/b" {
		t.Fatalf("want entries sorted by path, got %+v", entries)
	}
	if !entries[1].Revoked {
		t.Fatalf("revocation not captured in snapshot: %+v", entries[1])
	}
	fresh := impl.NewRegistry(d4Config(8))
	if err := fresh.Restore(entries, epoch); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if fresh.Epoch() != 5 {
		t.Fatalf("want restored epoch 5, got %d", fresh.Epoch())
	}
	if got := fresh.Entries(); len(got) != 2 {
		t.Fatalf("want two restored entries, got %+v", got)
	}
	if fresh.Version() < 1 {
		t.Fatalf("restore left version at zero")
	}
	if err := fresh.Restore(entries, 0); !errors.Is(err, impl.ErrStateInvalid) {
		t.Fatalf("want ErrStateInvalid for zero epoch, got %v", err)
	}
}

func TestConcurrentRevokeVisibleToCheck(t *testing.T) {
	r := impl.NewRegistry(d4Config(8))
	base := d4Base()
	if _, err := r.Register(d4Entry("/srv/bin/a", 1, 2, "d1")); err != nil {
		t.Fatalf("register: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := r.Revoke("/srv/bin/a", base.Add(time.Minute)); err != nil {
			t.Errorf("concurrent revoke: %v", err)
		}
	}()
	for i := 0; i < 50; i++ {
		if _, err := r.Check("/srv/bin/a", 1, 2, "d1"); err != nil {
			t.Fatalf("check %d: %v", i, err)
		}
	}
	wg.Wait()
	dec, err := r.Check("/srv/bin/a", 1, 2, "d1")
	if err != nil {
		t.Fatalf("check after revoke: %v", err)
	}
	if dec.Allowed || dec.Reason != impl.ReasonRevoked {
		t.Fatalf("revocation not visible after it returned: %+v", dec)
	}
}

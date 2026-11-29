package task

import (
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-14"
)

func pinLimits() impl.PinLimits {
	return impl.PinLimits{MaxPinsPerHost: 4, MaxHosts: 8, RotationGrace: time.Hour}
}

func pinBase() time.Time {
	return time.Date(2026, 4, 2, 9, 30, 0, 0, time.UTC)
}

func spki(seed string) []byte {
	return []byte("spki:" + seed)
}

func hashOf(seed string) [32]byte {
	return sha256.Sum256(spki(seed))
}

func certOf(seed string) *x509.Certificate {
	return &x509.Certificate{RawSubjectPublicKeyInfo: spki(seed)}
}

func mandatoryPin(seed string) impl.Pin {
	return impl.Pin{Hash: hashOf(seed), ExpiresAt: pinBase().Add(24 * time.Hour)}
}

func backupPin(seed string) impl.Pin {
	return impl.Pin{Hash: hashOf(seed), Backup: true, ExpiresAt: pinBase().Add(24 * time.Hour)}
}

func TestAddStoresMandatoryPin(t *testing.T) {
	r := impl.NewRegistry(pinLimits())
	pin := mandatoryPin("leaf-a")
	if err := r.Add("api.example.com", pin); err != nil {
		t.Fatalf("add: %v", err)
	}
	n, err := r.PinCount("api.example.com")
	if err != nil {
		t.Fatalf("pin count: %v", err)
	}
	if n != 1 {
		t.Fatalf("want 1 pin, got %d", n)
	}
	ok, err := r.HasPin("api.example.com", pin)
	if err != nil || !ok {
		t.Fatalf("has pin: ok=%v err=%v", ok, err)
	}
}

func TestAddRejectsDuplicatePin(t *testing.T) {
	r := impl.NewRegistry(pinLimits())
	pin := mandatoryPin("leaf-a")
	if err := r.Add("api.example.com", pin); err != nil {
		t.Fatalf("first add: %v", err)
	}
	if err := r.Add("api.example.com", pin); !errors.Is(err, impl.ErrPinDuplicate) {
		t.Fatalf("want ErrPinDuplicate, got %v", err)
	}
}

func TestAddRejectsPinLimit(t *testing.T) {
	limits := pinLimits()
	limits.MaxPinsPerHost = 2
	r := impl.NewRegistry(limits)
	if err := r.Add("api.example.com", mandatoryPin("one")); err != nil {
		t.Fatalf("add one: %v", err)
	}
	if err := r.Add("api.example.com", mandatoryPin("two")); err != nil {
		t.Fatalf("add two: %v", err)
	}
	if err := r.Add("api.example.com", mandatoryPin("three")); !errors.Is(err, impl.ErrPinLimit) {
		t.Fatalf("want ErrPinLimit, got %v", err)
	}
}

func TestAddRejectsHostLimit(t *testing.T) {
	limits := pinLimits()
	limits.MaxHosts = 2
	r := impl.NewRegistry(limits)
	if err := r.Add("one.example.com", mandatoryPin("one")); err != nil {
		t.Fatalf("add one: %v", err)
	}
	if err := r.Add("two.example.com", mandatoryPin("two")); err != nil {
		t.Fatalf("add two: %v", err)
	}
	if err := r.Add("three.example.com", mandatoryPin("three")); !errors.Is(err, impl.ErrHostLimit) {
		t.Fatalf("want ErrHostLimit, got %v", err)
	}
	if r.HostCount() != 2 {
		t.Fatalf("want 2 hosts, got %d", r.HostCount())
	}
}

func TestMatchMandatoryPinSucceeds(t *testing.T) {
	r := impl.NewRegistry(pinLimits())
	pin := mandatoryPin("leaf-a")
	if err := r.Add("api.example.com", pin); err != nil {
		t.Fatalf("add: %v", err)
	}
	res, err := r.Match("api.example.com", []*x509.Certificate{certOf("leaf-a")})
	if err != nil {
		t.Fatalf("match: %v", err)
	}
	if !res.Matched {
		t.Fatal("chain not matched")
	}
	if res.Pin.Hash != pin.Hash {
		t.Fatalf("matched pin %x, want %x", res.Pin.Hash, pin.Hash)
	}
	if res.BackupOnly {
		t.Fatal("mandatory match flagged as backup only")
	}
	if res.ChainDepth != 0 {
		t.Fatalf("want leaf depth 0, got %d", res.ChainDepth)
	}
}

func TestMatchRejectsBackupOnlyPin(t *testing.T) {
	r := impl.NewRegistry(pinLimits())
	if err := r.Add("api.example.com", mandatoryPin("leaf-main")); err != nil {
		t.Fatalf("add mandatory: %v", err)
	}
	if err := r.Add("api.example.com", backupPin("leaf-backup")); err != nil {
		t.Fatalf("add backup: %v", err)
	}
	res, err := r.Match("api.example.com", []*x509.Certificate{certOf("leaf-backup")})
	if !errors.Is(err, impl.ErrBackupOnly) {
		t.Fatalf("want ErrBackupOnly, got %v", err)
	}
	if res.Matched {
		t.Fatal("backup-only match reported as authorized")
	}
}

func TestMatchUnknownHost(t *testing.T) {
	r := impl.NewRegistry(pinLimits())
	if _, err := r.Match("unpinned.example.com", []*x509.Certificate{certOf("leaf-a")}); !errors.Is(err, impl.ErrHostUnknown) {
		t.Fatalf("want ErrHostUnknown, got %v", err)
	}
}

func TestMatchDisabledHostAfterExpire(t *testing.T) {
	r := impl.NewRegistry(pinLimits())
	pin := impl.Pin{Hash: hashOf("leaf-a"), ExpiresAt: pinBase()}
	if err := r.Add("api.example.com", pin); err != nil {
		t.Fatalf("add: %v", err)
	}
	removed := r.Expire(pinBase().Add(time.Minute))
	if removed != 1 {
		t.Fatalf("want 1 expired pin, got %d", removed)
	}
	if r.HostCount() != 1 {
		t.Fatalf("host entry dropped, count=%d", r.HostCount())
	}
	if _, err := r.Match("api.example.com", []*x509.Certificate{certOf("leaf-a")}); !errors.Is(err, impl.ErrHostDisabled) {
		t.Fatalf("want ErrHostDisabled, got %v", err)
	}
}

func TestMatchNoMatchingPin(t *testing.T) {
	r := impl.NewRegistry(pinLimits())
	if err := r.Add("api.example.com", mandatoryPin("leaf-a")); err != nil {
		t.Fatalf("add: %v", err)
	}
	if _, err := r.Match("api.example.com", []*x509.Certificate{certOf("leaf-rogue")}); !errors.Is(err, impl.ErrPinMismatch) {
		t.Fatalf("want ErrPinMismatch, got %v", err)
	}
}

func TestPromoteBackupPinAuthorizes(t *testing.T) {
	r := impl.NewRegistry(pinLimits())
	pin := backupPin("leaf-next")
	if err := r.Add("api.example.com", pin); err != nil {
		t.Fatalf("add backup: %v", err)
	}
	if _, err := r.Match("api.example.com", []*x509.Certificate{certOf("leaf-next")}); !errors.Is(err, impl.ErrBackupOnly) {
		t.Fatalf("want ErrBackupOnly before promote, got %v", err)
	}
	if err := r.Promote("api.example.com", pin); err != nil {
		t.Fatalf("promote: %v", err)
	}
	res, err := r.Match("api.example.com", []*x509.Certificate{certOf("leaf-next")})
	if err != nil {
		t.Fatalf("match after promote: %v", err)
	}
	if !res.Matched || res.BackupOnly {
		t.Fatalf("promoted pin did not authorize: %+v", res)
	}
}

func TestPromoteUnknownPinFails(t *testing.T) {
	r := impl.NewRegistry(pinLimits())
	if err := r.Add("api.example.com", mandatoryPin("leaf-a")); err != nil {
		t.Fatalf("add: %v", err)
	}
	if err := r.Promote("api.example.com", backupPin("leaf-ghost")); !errors.Is(err, impl.ErrPinUnknown) {
		t.Fatalf("want ErrPinUnknown, got %v", err)
	}
}

func TestRemovePinLastPinDisablesHost(t *testing.T) {
	r := impl.NewRegistry(pinLimits())
	pin := mandatoryPin("leaf-a")
	if err := r.Add("api.example.com", pin); err != nil {
		t.Fatalf("add: %v", err)
	}
	if err := r.Remove("api.example.com", pin); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := r.Match("api.example.com", []*x509.Certificate{certOf("leaf-a")}); !errors.Is(err, impl.ErrHostDisabled) {
		t.Fatalf("want ErrHostDisabled, got %v", err)
	}
	if err := r.Remove("api.example.com", pin); !errors.Is(err, impl.ErrPinUnknown) {
		t.Fatalf("want ErrPinUnknown on second remove, got %v", err)
	}
}

func TestExpireRemovesOnlyExpiredPins(t *testing.T) {
	r := impl.NewRegistry(pinLimits())
	old := impl.Pin{Hash: hashOf("leaf-old"), ExpiresAt: pinBase()}
	fresh := impl.Pin{Hash: hashOf("leaf-fresh"), ExpiresAt: pinBase().Add(time.Hour)}
	if err := r.Add("api.example.com", old); err != nil {
		t.Fatalf("add old: %v", err)
	}
	if err := r.Add("api.example.com", fresh); err != nil {
		t.Fatalf("add fresh: %v", err)
	}
	if removed := r.Expire(pinBase()); removed != 1 {
		t.Fatalf("want 1 removed, got %d", removed)
	}
	n, err := r.PinCount("api.example.com")
	if err != nil {
		t.Fatalf("pin count: %v", err)
	}
	if n != 1 {
		t.Fatalf("want 1 remaining pin, got %d", n)
	}
	if ok, _ := r.HasPin("api.example.com", old); ok {
		t.Fatal("expired pin still present")
	}
	if ok, _ := r.HasPin("api.example.com", fresh); !ok {
		t.Fatal("fresh pin was dropped")
	}
}

func TestSnapshotRestoreRoundTripAndSortedHosts(t *testing.T) {
	r := impl.NewRegistry(pinLimits())
	if err := r.Add("zeta.example.com", mandatoryPin("z")); err != nil {
		t.Fatalf("add zeta: %v", err)
	}
	pin := mandatoryPin("a")
	if err := r.Add("alpha.example.com", pin); err != nil {
		t.Fatalf("add alpha: %v", err)
	}
	sets, err := r.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(sets) != 2 {
		t.Fatalf("want 2 host sets, got %d", len(sets))
	}
	if sets[0].Host != "alpha.example.com" || sets[1].Host != "zeta.example.com" {
		t.Fatalf("snapshot not sorted by host: %q, %q", sets[0].Host, sets[1].Host)
	}
	restored := impl.NewRegistry(pinLimits())
	if err := restored.Restore(sets); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if restored.HostCount() != 2 {
		t.Fatalf("restored %d hosts, want 2", restored.HostCount())
	}
	res, err := restored.Match("alpha.example.com", []*x509.Certificate{certOf("a")})
	if err != nil {
		t.Fatalf("match on restored: %v", err)
	}
	if !res.Matched || res.Pin.Hash != pin.Hash {
		t.Fatalf("restored pin lost: %+v", res)
	}
}

func TestConcurrentAddAndMatch(t *testing.T) {
	r := impl.NewRegistry(impl.PinLimits{MaxPinsPerHost: 8, MaxHosts: 32, RotationGrace: time.Hour})
	host := "hot.example.com"
	mainPin := mandatoryPin("hot-leaf")
	if err := r.Add(host, mainPin); err != nil {
		t.Fatalf("seed add: %v", err)
	}
	errs := make(chan error, 16)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			seed := []string{"w1", "w2", "w3", "w4"}[i]
			if err := r.Add(host, backupPin(seed)); err != nil {
				errs <- err
			}
		}(i)
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := r.Match(host, []*x509.Certificate{certOf("hot-leaf")})
			if err != nil {
				errs <- err
				return
			}
			if !res.Matched || res.Pin.Hash != mainPin.Hash {
				errs <- errors.New("mandatory pin lost during concurrent adds")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent pass: %v", err)
	}
}

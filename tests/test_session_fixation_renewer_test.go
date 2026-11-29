package task

import (
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-a-02"
)

func newRegistry() *impl.SessionEpoch {
	return impl.NewSessionEpoch(impl.EpochConfig{
		IdleTimeout:           10 * time.Minute,
		AbsoluteTTL:           time.Hour,
		TombstoneTTL:          time.Minute,
		MaxSessionsPerSubject: 3,
		MaxTombstones:         8,
		AttributeAllowlist:    []string{"user-agent"},
	})
}

func TestCreateReturnsAnonSession(t *testing.T) {
	registry := newRegistry()
	base := time.Now()
	session, err := registry.Create(impl.AnonSession{Now: base})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if session.ID == "" {
		t.Fatal("empty session id")
	}
	if session.Phase != impl.PhaseAnon {
		t.Fatalf("phase want %q got %q", impl.PhaseAnon, session.Phase)
	}
	if session.Subject != "" {
		t.Fatalf("anonymous session must have empty subject, got %q", session.Subject)
	}
	if !session.CreatedAt.Equal(base) || !session.LastSeen.Equal(base) {
		t.Fatalf("timestamps want created=%v last=%v, got %v/%v", base, base, session.CreatedAt, session.LastSeen)
	}
	if !session.ExpiresAt.Equal(base.Add(time.Hour)) {
		t.Fatalf("expiry want %v got %v", base.Add(time.Hour), session.ExpiresAt)
	}
}

func TestPromoteEnforcesSubjectLimit(t *testing.T) {
	registry := impl.NewSessionEpoch(impl.EpochConfig{
		IdleTimeout:           10 * time.Minute,
		AbsoluteTTL:           time.Hour,
		TombstoneTTL:          time.Minute,
		MaxSessionsPerSubject: 1,
		MaxTombstones:         8,
	})
	base := time.Now()
	first, err := registry.Create(impl.AnonSession{Now: base})
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	second, err := registry.Create(impl.AnonSession{Now: base})
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	if _, err := registry.Promote(first.ID, "alice"); err != nil {
		t.Fatalf("promote first: %v", err)
	}
	if got := registry.ActiveCount("alice"); got != 1 {
		t.Fatalf("active want 1 got %d", got)
	}
	if _, err := registry.Promote(second.ID, "alice"); !errors.Is(err, impl.ErrSubjectLimit) {
		t.Fatalf("want ErrSubjectLimit, got %v", err)
	}
}

func TestTombstoneCapBounded(t *testing.T) {
	registry := impl.NewSessionEpoch(impl.EpochConfig{
		IdleTimeout:           10 * time.Minute,
		AbsoluteTTL:           time.Hour,
		TombstoneTTL:          time.Minute,
		MaxSessionsPerSubject: 3,
		MaxTombstones:         1,
	})
	base := time.Now()
	for i := 0; i < 3; i++ {
		session, err := registry.Create(impl.AnonSession{Now: base})
		if err != nil {
			t.Fatalf("create %d: %v", i, err)
		}
		if err := registry.Revoke(session.ID, "logout"); err != nil {
			t.Fatalf("revoke %d: %v", i, err)
		}
	}
	if got := registry.TombstoneCount(); got != 1 {
		t.Fatalf("tombstones want 1 got %d", got)
	}
}

func TestPromoteRotatesIDAndBuriesOld(t *testing.T) {
	registry := newRegistry()
	base := time.Now()
	anon, err := registry.Create(impl.AnonSession{Now: base, Attributes: map[string]string{"user-agent": "firefox"}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	authed, err := registry.Promote(anon.ID, "alice")
	if err != nil {
		t.Fatalf("promote: %v", err)
	}
	if authed.ID == anon.ID {
		t.Fatalf("session id not rotated: %q", authed.ID)
	}
	if authed.Phase != impl.PhaseAuthed || authed.Subject != "alice" {
		t.Fatalf("promoted session mismatch: %+v", authed)
	}
	if _, err := registry.Resolve(authed.ID); err != nil {
		t.Fatalf("resolve promoted: %v", err)
	}
	if _, err := registry.Resolve(anon.ID); !errors.Is(err, impl.ErrSessionRevoked) {
		t.Fatalf("old id want ErrSessionRevoked, got %v", err)
	}
}

func TestPromoteRejectsUnknownSession(t *testing.T) {
	registry := newRegistry()
	if _, err := registry.Promote("sess-missing", "alice"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("want ErrSessionUnknown, got %v", err)
	}
}

func TestPromoteRejectsEmptySubject(t *testing.T) {
	registry := newRegistry()
	anon, err := registry.Create(impl.AnonSession{Now: time.Now()})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := registry.Promote(anon.ID, ""); !errors.Is(err, impl.ErrInvalidSubject) {
		t.Fatalf("want ErrInvalidSubject, got %v", err)
	}
	if _, err := registry.Resolve(anon.ID); err != nil {
		t.Fatalf("anonymous session must survive rejected promote, got %v", err)
	}
}

func TestRenewUpdatesLastSeen(t *testing.T) {
	registry := newRegistry()
	base := time.Now()
	session, err := registry.Create(impl.AnonSession{Now: base})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	later := base.Add(time.Minute)
	renewed, err := registry.Renew(session.ID, later)
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	if renewed.ID != session.ID {
		t.Fatalf("id changed: %q -> %q", session.ID, renewed.ID)
	}
	if !renewed.LastSeen.Equal(later) {
		t.Fatalf("last seen want %v got %v", later, renewed.LastSeen)
	}
	if !renewed.CreatedAt.Equal(base) {
		t.Fatalf("created at want %v got %v", base, renewed.CreatedAt)
	}
}

func TestRenewRejectsIdleExpiredSession(t *testing.T) {
	registry := newRegistry()
	base := time.Now()
	session, err := registry.Create(impl.AnonSession{Now: base})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := registry.Renew(session.ID, base.Add(11*time.Minute)); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("want ErrSessionExpired, got %v", err)
	}
}

func TestRenewRejectsUnknownSession(t *testing.T) {
	registry := newRegistry()
	if _, err := registry.Renew("sess-missing", time.Now()); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("want ErrSessionUnknown, got %v", err)
	}
}

func TestRenewConcurrentConsistent(t *testing.T) {
	registry := newRegistry()
	base := time.Now()
	session, err := registry.Create(impl.AnonSession{Now: base})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	at := base.Add(2 * time.Minute)
	const workers = 8
	var wg sync.WaitGroup
	ids := make([]string, workers)
	seens := make([]time.Time, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			got, err := registry.Renew(session.ID, at)
			errs[i] = err
			ids[i] = got.ID
			seens[i] = got.LastSeen
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d renew: %v", i, errs[i])
		}
		if ids[i] != session.ID {
			t.Fatalf("worker %d id want %q got %q", i, session.ID, ids[i])
		}
		if !seens[i].Equal(at) {
			t.Fatalf("worker %d last seen want %v got %v", i, at, seens[i])
		}
	}
}

func TestResolveRejectsTombstonedSession(t *testing.T) {
	registry := newRegistry()
	session, err := registry.Create(impl.AnonSession{Now: time.Now()})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := registry.Revoke(session.ID, "logout"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := registry.Resolve(session.ID); !errors.Is(err, impl.ErrSessionRevoked) {
		t.Fatalf("want ErrSessionRevoked, got %v", err)
	}
	if err := registry.Revoke("sess-missing", "logout"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("want ErrSessionUnknown, got %v", err)
	}
	if got := registry.TombstoneCount(); got != 1 {
		t.Fatalf("tombstones want 1 got %d", got)
	}
}

func TestResolveRejectsExpiredSession(t *testing.T) {
	registry := impl.NewSessionEpoch(impl.EpochConfig{
		IdleTimeout:           10 * time.Minute,
		AbsoluteTTL:           30 * time.Minute,
		TombstoneTTL:          time.Minute,
		MaxSessionsPerSubject: 3,
		MaxTombstones:         8,
	})
	session, err := registry.Create(impl.AnonSession{Now: time.Now().Add(-2 * time.Hour)})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := registry.Resolve(session.ID); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("want ErrSessionExpired, got %v", err)
	}
}

func TestListBySubjectSorted(t *testing.T) {
	registry := newRegistry()
	base := time.Now()
	first, err := registry.Create(impl.AnonSession{Now: base})
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	second, err := registry.Create(impl.AnonSession{Now: base})
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	third, err := registry.Create(impl.AnonSession{Now: base})
	if err != nil {
		t.Fatalf("create third: %v", err)
	}
	promotedFirst, err := registry.Promote(first.ID, "alice")
	if err != nil {
		t.Fatalf("promote first: %v", err)
	}
	promotedSecond, err := registry.Promote(second.ID, "alice")
	if err != nil {
		t.Fatalf("promote second: %v", err)
	}
	if _, err := registry.Promote(third.ID, "bob"); err != nil {
		t.Fatalf("promote third: %v", err)
	}
	list := registry.ListBySubject("alice")
	if len(list) != 2 {
		t.Fatalf("want 2 sessions got %d", len(list))
	}
	want := []string{promotedFirst.ID, promotedSecond.ID}
	sort.Strings(want)
	if list[0].ID != want[0] || list[1].ID != want[1] {
		t.Fatalf("order want %v got [%q %q]", want, list[0].ID, list[1].ID)
	}
	for _, session := range list {
		if session.Subject != "alice" || session.Phase != impl.PhaseAuthed {
			t.Fatalf("bad list entry: %+v", session)
		}
	}
	if got := len(registry.ListBySubject("bob")); got != 1 {
		t.Fatalf("bob want 1 got %d", got)
	}
}

func TestSnapshotRestoreKeepsSessionsAndTombstones(t *testing.T) {
	registry := newRegistry()
	base := time.Now()
	keep, err := registry.Create(impl.AnonSession{Now: base})
	if err != nil {
		t.Fatalf("create keep: %v", err)
	}
	authed, err := registry.Promote(keep.ID, "alice")
	if err != nil {
		t.Fatalf("promote keep: %v", err)
	}
	dead, err := registry.Create(impl.AnonSession{Now: base})
	if err != nil {
		t.Fatalf("create dead: %v", err)
	}
	if err := registry.Revoke(dead.ID, "logout"); err != nil {
		t.Fatalf("revoke dead: %v", err)
	}
	blob, err := registry.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newRegistry()
	if err := restored.Restore(blob); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := restored.Resolve(authed.ID); err != nil {
		t.Fatalf("resolve after restore: %v", err)
	}
	if _, err := restored.Resolve(dead.ID); !errors.Is(err, impl.ErrSessionRevoked) {
		t.Fatalf("want ErrSessionRevoked after restore, got %v", err)
	}
	if got := restored.ActiveCount("alice"); got != 1 {
		t.Fatalf("active want 1 got %d", got)
	}
	if got := restored.TombstoneCount(); got != 1 {
		t.Fatalf("tombstones want 1 got %d", got)
	}
}

func TestRestoreRejectsInvalidPayload(t *testing.T) {
	registry := newRegistry()
	if err := registry.Restore([]byte("{")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("want ErrInvalidSnapshot, got %v", err)
	}
}

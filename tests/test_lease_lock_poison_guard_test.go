package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-r5"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newTestGuard(c *fakeClock, policy impl.LeasePolicy) *impl.LeaseLockGuard {
	policy.Now = c.Now
	return impl.NewLeaseLockGuard(policy)
}

func basePolicy() impl.LeasePolicy {
	return impl.LeasePolicy{DefaultTTL: 5 * time.Second, MaxRenewals: 3, MaxHold: 30 * time.Second, WriteWait: 2 * time.Second}
}

func newClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)}
}

func TestAcquireReadLease(t *testing.T) {
	c := newClock()
	g := newTestGuard(c, basePolicy())
	lease, err := g.Acquire("/index/data", "o1", impl.LockRead, 5*time.Second)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if lease.ID == "" || lease.Path != "/index/data" || lease.Owner != "o1" || lease.Mode != impl.LockRead {
		t.Fatalf("lease = %+v", lease)
	}
	if !lease.CreatedAt.Equal(c.Now()) {
		t.Fatalf("created at = %v, want %v", lease.CreatedAt, c.Now())
	}
	if !lease.ExpiresAt.Equal(c.Now().Add(5 * time.Second)) {
		t.Fatalf("expires at = %v", lease.ExpiresAt)
	}
	if lease.Renewals != 0 {
		t.Fatalf("renewals = %d, want 0", lease.Renewals)
	}
	if st := g.Stats(); st.Acquired != 1 {
		t.Fatalf("acquired = %d, want 1", st.Acquired)
	}
}

func TestAcquireRejectsEmptyIdentifiers(t *testing.T) {
	c := newClock()
	g := newTestGuard(c, basePolicy())
	if _, err := g.Acquire("", "o1", impl.LockRead, time.Second); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty path err = %v, want ErrInvalidInput", err)
	}
	if _, err := g.Acquire("/p", "", impl.LockRead, time.Second); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty owner err = %v, want ErrInvalidInput", err)
	}
}

func TestAcquireRejectsNonPositiveTTL(t *testing.T) {
	c := newClock()
	g := newTestGuard(c, basePolicy())
	if _, err := g.Acquire("/p", "o1", impl.LockRead, 0); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("zero ttl err = %v, want ErrInvalidTTL", err)
	}
	if _, err := g.Acquire("/p", "o1", impl.LockRead, -time.Second); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("negative ttl err = %v, want ErrInvalidTTL", err)
	}
}

func TestAcquireRejectsTTLAboveHoldLimit(t *testing.T) {
	c := newClock()
	policy := basePolicy()
	policy.MaxHold = 10 * time.Second
	g := newTestGuard(c, policy)
	if _, err := g.Acquire("/p", "o1", impl.LockWrite, 11*time.Second); !errors.Is(err, impl.ErrTTLTooLong) {
		t.Fatalf("err = %v, want ErrTTLTooLong", err)
	}
}

func TestReadLeasesSharePath(t *testing.T) {
	c := newClock()
	g := newTestGuard(c, basePolicy())
	if _, err := g.Acquire("/p", "o1", impl.LockRead, time.Second); err != nil {
		t.Fatalf("first read: %v", err)
	}
	if _, err := g.Acquire("/p", "o2", impl.LockRead, time.Second); err != nil {
		t.Fatalf("second read: %v", err)
	}
	if got := len(g.ActiveLeases("/p")); got != 2 {
		t.Fatalf("active leases = %d, want 2", got)
	}
}

func TestWriteLeaseExcludesOthers(t *testing.T) {
	c := newClock()
	g := newTestGuard(c, basePolicy())
	if _, err := g.Acquire("/p", "o1", impl.LockWrite, time.Second); err != nil {
		t.Fatalf("write acquire: %v", err)
	}
	if _, err := g.Acquire("/p", "o2", impl.LockRead, time.Second); !errors.Is(err, impl.ErrLockBusy) {
		t.Fatalf("read err = %v, want ErrLockBusy", err)
	}
	if _, err := g.Acquire("/p", "o3", impl.LockWrite, time.Second); !errors.Is(err, impl.ErrLockBusy) {
		t.Fatalf("write err = %v, want ErrLockBusy", err)
	}
}

func TestRenewExtendsExpiry(t *testing.T) {
	c := newClock()
	g := newTestGuard(c, basePolicy())
	lease, err := g.Acquire("/p", "o1", impl.LockRead, 5*time.Second)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	c.Advance(2 * time.Second)
	renewed, err := g.Renew(lease)
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	if renewed.Renewals != 1 {
		t.Fatalf("renewals = %d, want 1", renewed.Renewals)
	}
	if !renewed.ExpiresAt.Equal(c.Now().Add(5 * time.Second)) {
		t.Fatalf("expires at = %v, want %v", renewed.ExpiresAt, c.Now().Add(5*time.Second))
	}
	if st := g.Stats(); st.Renewed != 1 {
		t.Fatalf("renewed = %d, want 1", st.Renewed)
	}
}

func TestRenewRejectsAfterRenewalLimit(t *testing.T) {
	c := newClock()
	policy := basePolicy()
	policy.MaxRenewals = 1
	g := newTestGuard(c, policy)
	lease, err := g.Acquire("/p", "o1", impl.LockRead, 5*time.Second)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	c.Advance(time.Second)
	if _, err := g.Renew(lease); err != nil {
		t.Fatalf("first renew: %v", err)
	}
	c.Advance(time.Second)
	if _, err := g.Renew(lease); !errors.Is(err, impl.ErrRenewalLimit) {
		t.Fatalf("err = %v, want ErrRenewalLimit", err)
	}
}

func TestRenewRejectsBeyondHoldLimit(t *testing.T) {
	c := newClock()
	policy := basePolicy()
	policy.MaxHold = 10 * time.Second
	policy.MaxRenewals = 5
	g := newTestGuard(c, policy)
	lease, err := g.Acquire("/p", "o1", impl.LockRead, 5*time.Second)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	c.Advance(6 * time.Second)
	if _, err := g.Renew(lease); !errors.Is(err, impl.ErrHoldLimit) {
		t.Fatalf("err = %v, want ErrHoldLimit", err)
	}
}

func TestRevokeInvalidatesLease(t *testing.T) {
	c := newClock()
	g := newTestGuard(c, basePolicy())
	lease, err := g.Acquire("/p", "o1", impl.LockWrite, 5*time.Second)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := g.Revoke(lease.ID, "abuse"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := g.Renew(lease); !errors.Is(err, impl.ErrLeaseRevoked) {
		t.Fatalf("renew err = %v, want ErrLeaseRevoked", err)
	}
	if got := len(g.ActiveLeases("/p")); got != 0 {
		t.Fatalf("active leases = %d, want 0", got)
	}
	if st := g.Stats(); st.Revoked != 1 {
		t.Fatalf("revoked = %d, want 1", st.Revoked)
	}
}

func TestRevokeRejectsUnknownLease(t *testing.T) {
	c := newClock()
	g := newTestGuard(c, basePolicy())
	if err := g.Revoke("ghost", "abuse"); !errors.Is(err, impl.ErrUnknownLease) {
		t.Fatalf("err = %v, want ErrUnknownLease", err)
	}
}

func TestReleaseFreesPath(t *testing.T) {
	c := newClock()
	g := newTestGuard(c, basePolicy())
	lease, err := g.Acquire("/p", "o1", impl.LockRead, 5*time.Second)
	if err != nil {
		t.Fatalf("acquire read: %v", err)
	}
	if err := g.Release(lease); err != nil {
		t.Fatalf("release: %v", err)
	}
	if _, err := g.Acquire("/p", "o2", impl.LockWrite, 5*time.Second); err != nil {
		t.Fatalf("write after release: %v", err)
	}
	if st := g.Stats(); st.Released != 1 {
		t.Fatalf("released = %d, want 1", st.Released)
	}
}

func TestRequestWriteReclaimsStaleReads(t *testing.T) {
	c := newClock()
	g := newTestGuard(c, basePolicy())
	verdict, err := g.RequestWrite("/p", "writer")
	if err != nil || !verdict.Granted {
		t.Fatalf("free path verdict = %+v err = %v", verdict, err)
	}
	lease, err := g.Acquire("/p", "reader", impl.LockRead, 5*time.Second)
	if err != nil {
		t.Fatalf("acquire read: %v", err)
	}
	verdict, err = g.RequestWrite("/p", "writer")
	if !errors.Is(err, impl.ErrWriteTimeout) {
		t.Fatalf("err = %v, want ErrWriteTimeout", err)
	}
	if verdict.Granted {
		t.Fatalf("verdict = %+v, want not granted", verdict)
	}
	c.Advance(2 * time.Second)
	verdict, err = g.RequestWrite("/p", "writer")
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if !verdict.Granted {
		t.Fatalf("verdict = %+v, want granted", verdict)
	}
	if len(verdict.Reclaimed) != 1 || verdict.Reclaimed[0] != lease.ID {
		t.Fatalf("reclaimed = %v, want [%s]", verdict.Reclaimed, lease.ID)
	}
	if st := g.Stats(); st.Reclaimed != 1 {
		t.Fatalf("reclaimed = %d, want 1", st.Reclaimed)
	}
}

func TestExpireRemovesTimedOutLeases(t *testing.T) {
	c := newClock()
	g := newTestGuard(c, basePolicy())
	lease, err := g.Acquire("/p", "o1", impl.LockRead, 5*time.Second)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	c.Advance(6 * time.Second)
	expired := g.Expire(c.Now())
	if len(expired) != 1 || expired[0].ID != lease.ID {
		t.Fatalf("expired = %+v, want one lease", expired)
	}
	if got := len(g.ActiveLeases("/p")); got != 0 {
		t.Fatalf("active leases = %d, want 0", got)
	}
	if st := g.Stats(); st.Expired != 1 {
		t.Fatalf("expired count = %d, want 1", st.Expired)
	}
}

func TestSnapshotRestorePreservesLeases(t *testing.T) {
	c := newClock()
	policy := basePolicy()
	g := newTestGuard(c, policy)
	lease, err := g.Acquire("/p", "o1", impl.LockRead, 5*time.Second)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	c.Advance(time.Second)
	if _, err := g.Renew(lease); err != nil {
		t.Fatalf("renew: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("snapshot is empty")
	}
	st1 := g.Stats()
	g2 := impl.NewLeaseLockGuard(policy)
	if err := g2.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if st2 := g2.Stats(); st2 != st1 {
		t.Fatalf("stats = %+v, want %+v", st2, st1)
	}
	active := g2.ActiveLeases("/p")
	if len(active) != 1 || active[0].ID != lease.ID {
		t.Fatalf("restored leases = %+v", active)
	}
	renewed, err := g2.Renew(active[0])
	if err != nil {
		t.Fatalf("restored renew: %v", err)
	}
	if renewed.Renewals != 2 {
		t.Fatalf("renewals = %d, want 2", renewed.Renewals)
	}
}

package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-d-r1"
)

func TestReserveAccountsPendingQuota(t *testing.T) {
	w := impl.NewQuotaEscapeWatch(impl.QuotaPolicy{DefaultBytes: 4096, DefaultInodes: 4})
	res, err := w.Reserve("proj-a", "/data/chunk.bin", 1024, 2)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if res.ID == "" {
		t.Fatalf("reservation id is empty")
	}
	if res.State != impl.ReservationPending {
		t.Fatalf("state = %v, want pending", res.State)
	}
	u, err := w.Usage("proj-a")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if u.ReservedBytes != 1024 || u.ReservedInodes != 2 || u.Pending != 1 {
		t.Fatalf("usage = %+v, want reserved 1024/2 pending 1", u)
	}
	if st := w.Stats(); st.Reservations != 1 {
		t.Fatalf("reservations = %d, want 1", st.Reservations)
	}
}

func TestReserveRejectsByteOverflow(t *testing.T) {
	w := impl.NewQuotaEscapeWatch(impl.QuotaPolicy{DefaultBytes: 1000, DefaultInodes: 10})
	if _, err := w.Reserve("p", "/a", 1001, 1); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("err = %v, want ErrQuotaExceeded", err)
	}
	if st := w.Stats(); st.Rejects != 1 {
		t.Fatalf("rejects = %d, want 1", st.Rejects)
	}
	u, err := w.Usage("p")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if u.ReservedBytes != 0 || u.Pending != 0 {
		t.Fatalf("rejected reservation leaked: %+v", u)
	}
}

func TestReserveRejectsInodeExhaustion(t *testing.T) {
	w := impl.NewQuotaEscapeWatch(impl.QuotaPolicy{DefaultBytes: 1 << 20, DefaultInodes: 2})
	if _, err := w.Reserve("p", "/a", 10, 3); !errors.Is(err, impl.ErrInodeExhausted) {
		t.Fatalf("err = %v, want ErrInodeExhausted", err)
	}
	u, err := w.Usage("p")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if u.ReservedInodes != 0 || u.Pending != 0 {
		t.Fatalf("rejected reservation leaked: %+v", u)
	}
}

func TestReserveRejectsInvalidArguments(t *testing.T) {
	w := impl.NewQuotaEscapeWatch(impl.QuotaPolicy{DefaultBytes: 1 << 20, DefaultInodes: 10})
	cases := []struct {
		project string
		path    string
		bytes   int64
		inodes  int
	}{
		{"", "/a", 1, 1},
		{"p", "", 1, 1},
		{"p", "/a", -1, 1},
		{"p", "/a", 1, -1},
	}
	for i, tc := range cases {
		if _, err := w.Reserve(tc.project, tc.path, tc.bytes, tc.inodes); !errors.Is(err, impl.ErrInvalidInput) {
			t.Fatalf("case %d err = %v, want ErrInvalidInput", i, err)
		}
	}
	if st := w.Stats(); st.Reservations != 0 {
		t.Fatalf("reservations = %d, want 0", st.Reservations)
	}
}

func TestReserveRejectsTooManyPending(t *testing.T) {
	w := impl.NewQuotaEscapeWatch(impl.QuotaPolicy{DefaultBytes: 1 << 20, DefaultInodes: 100, MaxPending: 2})
	if _, err := w.Reserve("p", "/a", 1, 1); err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := w.Reserve("p", "/b", 1, 1); err != nil {
		t.Fatalf("second: %v", err)
	}
	if _, err := w.Reserve("p", "/c", 1, 1); !errors.Is(err, impl.ErrTooManyPending) {
		t.Fatalf("err = %v, want ErrTooManyPending", err)
	}
	if st := w.Stats(); st.Reservations != 2 || st.Rejects != 1 {
		t.Fatalf("stats = %+v, want reservations 2 rejects 1", st)
	}
}

func TestReserveIDsUnique(t *testing.T) {
	w := impl.NewQuotaEscapeWatch(impl.QuotaPolicy{DefaultBytes: 1 << 20, DefaultInodes: 100})
	r1, err := w.Reserve("p", "/a", 10, 1)
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	r2, err := w.Reserve("p", "/b", 10, 1)
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if r1.ID == r2.ID {
		t.Fatalf("ids collide: %q", r1.ID)
	}
}

func TestCommitAppliesActualUsage(t *testing.T) {
	w := impl.NewQuotaEscapeWatch(impl.QuotaPolicy{DefaultBytes: 4096, DefaultInodes: 4})
	res, err := w.Reserve("p", "/a", 1024, 2)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := w.Commit(res, 1024, 2); err != nil {
		t.Fatalf("commit: %v", err)
	}
	u, err := w.Usage("p")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if u.Bytes != 1024 || u.Inodes != 2 || u.ReservedBytes != 0 || u.Pending != 0 {
		t.Fatalf("usage = %+v", u)
	}
	if st := w.Stats(); st.Commits != 1 {
		t.Fatalf("commits = %d, want 1", st.Commits)
	}
}

func TestCommitRejectsForeignReservation(t *testing.T) {
	w := impl.NewQuotaEscapeWatch(impl.QuotaPolicy{DefaultBytes: 4096, DefaultInodes: 4})
	err := w.Commit(impl.Reservation{ID: "missing", Project: "p"}, 1, 1)
	if !errors.Is(err, impl.ErrUnknownReservation) {
		t.Fatalf("err = %v, want ErrUnknownReservation", err)
	}
}

func TestCommitOverrunRechecksQuota(t *testing.T) {
	w := impl.NewQuotaEscapeWatch(impl.QuotaPolicy{DefaultBytes: 1000, DefaultInodes: 10})
	r1, err := w.Reserve("p", "/a", 600, 1)
	if err != nil {
		t.Fatalf("first reserve: %v", err)
	}
	if _, err := w.Reserve("p", "/b", 300, 1); err != nil {
		t.Fatalf("second reserve: %v", err)
	}
	if err := w.Commit(r1, 800, 1); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("err = %v, want ErrQuotaExceeded", err)
	}
	u, err := w.Usage("p")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if u.Bytes != 0 || u.ReservedBytes != 900 || u.Pending != 2 {
		t.Fatalf("usage = %+v, want bytes 0 reserved 900 pending 2", u)
	}
	if st := w.Stats(); st.Commits != 0 {
		t.Fatalf("commits = %d, want 0", st.Commits)
	}
}

func TestReleaseFreesPendingReservation(t *testing.T) {
	w := impl.NewQuotaEscapeWatch(impl.QuotaPolicy{DefaultBytes: 1000, DefaultInodes: 10})
	res, err := w.Reserve("p", "/a", 800, 1)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := w.Release(res); err != nil {
		t.Fatalf("release: %v", err)
	}
	u, err := w.Usage("p")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if u.ReservedBytes != 0 || u.Pending != 0 {
		t.Fatalf("usage = %+v, want released hold", u)
	}
	if err := w.Release(res); err != nil {
		t.Fatalf("second release: %v", err)
	}
	if st := w.Stats(); st.Releases != 1 {
		t.Fatalf("releases = %d, want 1", st.Releases)
	}
	if _, err := w.Reserve("p", "/b", 800, 1); err != nil {
		t.Fatalf("freed quota not reusable: %v", err)
	}
}

func TestReleaseRejectsCommittedReservation(t *testing.T) {
	w := impl.NewQuotaEscapeWatch(impl.QuotaPolicy{DefaultBytes: 1000, DefaultInodes: 10})
	res, err := w.Reserve("p", "/a", 100, 1)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := w.Commit(res, 100, 1); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := w.Release(res); !errors.Is(err, impl.ErrReservationClosed) {
		t.Fatalf("err = %v, want ErrReservationClosed", err)
	}
}

func TestScanCountsSparseFileByBlocks(t *testing.T) {
	w := impl.NewQuotaEscapeWatch(impl.QuotaPolicy{DefaultBytes: 1 << 20, DefaultInodes: 10})
	u, err := w.Observe("p", impl.FileRef{Dev: 7, Ino: 99, Path: "/data/sparse.img", Size: 1 << 30, Blocks: 8, Links: 1})
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	if u.Bytes != 4096 || u.Inodes != 1 || u.Files != 1 {
		t.Fatalf("usage = %+v, want 4096 bytes 1 inode 1 file", u)
	}
	su, err := w.Scan("/data/sparse.img")
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if su.Bytes != 4096 || su.Inodes != 1 || su.Files != 1 {
		t.Fatalf("scan = %+v, want 4096 bytes 1 inode 1 file", su)
	}
}

func TestScanRejectsUnknownPath(t *testing.T) {
	w := impl.NewQuotaEscapeWatch(impl.QuotaPolicy{DefaultBytes: 1 << 20, DefaultInodes: 10})
	if _, err := w.Scan("/not/observed"); !errors.Is(err, impl.ErrUnknownPath) {
		t.Fatalf("err = %v, want ErrUnknownPath", err)
	}
}

func TestSnapshotRestorePreservesQuota(t *testing.T) {
	cfg := impl.QuotaPolicy{DefaultBytes: 1000, DefaultInodes: 10}
	w := impl.NewQuotaEscapeWatch(cfg)
	res, err := w.Reserve("p", "/a", 400, 2)
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := w.Commit(res, 400, 2); err != nil {
		t.Fatalf("commit: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("snapshot is empty")
	}
	w2 := impl.NewQuotaEscapeWatch(cfg)
	if err := w2.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	u1, err := w.Usage("p")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	u2, err := w2.Usage("p")
	if err != nil {
		t.Fatalf("restored usage: %v", err)
	}
	if u1 != u2 {
		t.Fatalf("usage mismatch: %+v vs %+v", u1, u2)
	}
	if w.Stats() != w2.Stats() {
		t.Fatalf("stats mismatch: %+v vs %+v", w.Stats(), w2.Stats())
	}
	if _, err := w2.Reserve("p", "/b", 601, 1); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("err = %v, want ErrQuotaExceeded", err)
	}
	if _, err := w2.Reserve("p", "/b", 600, 1); err != nil {
		t.Fatalf("remaining quota unusable: %v", err)
	}
}

func TestConcurrentReserveRespectsLimit(t *testing.T) {
	w := impl.NewQuotaEscapeWatch(impl.QuotaPolicy{DefaultBytes: 5, DefaultInodes: 100, MaxPending: 50})
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	var bad []error
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := w.Reserve("p", fmt.Sprintf("/file-%d", i), 1, 1)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
				return
			}
			if !errors.Is(err, impl.ErrQuotaExceeded) {
				bad = append(bad, err)
			}
		}(i)
	}
	wg.Wait()
	if len(bad) != 0 {
		t.Fatalf("unexpected errors: %v", bad)
	}
	if ok != 5 {
		t.Fatalf("successful reservations = %d, want 5", ok)
	}
	u, err := w.Usage("p")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if u.ReservedBytes != 5 {
		t.Fatalf("reserved = %d, want 5", u.ReservedBytes)
	}
}

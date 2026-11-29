package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-a-06"
)

func syncConfig() impl.CursorConfig {
	return impl.CursorConfig{MaxBatch: 4, MaxPending: 8}
}

func createChange(version int64, id string, attrs map[string]string) impl.Change {
	return impl.Change{Version: version, ID: id, Kind: impl.KindCreate, Attrs: attrs}
}

func updateChange(version int64, id string, attrs map[string]string) impl.Change {
	return impl.Change{Version: version, ID: id, Kind: impl.KindUpdate, Attrs: attrs}
}

func deleteChange(version int64, id string) impl.Change {
	return impl.Change{Version: version, ID: id, Kind: impl.KindDelete}
}

func mailOf(t *testing.T, c *impl.DeltaCursor, id string) string {
	t.Helper()
	r, ok := c.Resource(id)
	if !ok {
		t.Fatalf("resource %q not found", id)
	}
	return r.Attrs["mail"]
}

func TestNewCursorStartsEmptyAndClosesCleanly(t *testing.T) {
	c := impl.NewDeltaCursor(syncConfig())
	st := c.Status()
	if st.Watermark != 0 || st.Resources != 0 || st.Pending != 0 {
		t.Fatalf("fresh status = %+v, want watermark/resources/pending all zero", st)
	}
	if c.Watermark() != 0 || c.Pending() != 0 {
		t.Fatalf("fresh watermark=%d pending=%d, want 0 and 0", c.Watermark(), c.Pending())
	}
	if err := c.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if err := c.Stage([]impl.Change{createChange(1, "u1", nil)}); !errors.Is(err, impl.ErrClosed) {
		t.Fatalf("stage after close = %v, want ErrClosed", err)
	}
}

func TestStageRejectsOverCapacityAtomically(t *testing.T) {
	c := impl.NewDeltaCursor(impl.CursorConfig{MaxBatch: 4, MaxPending: 3})
	if err := c.Stage([]impl.Change{createChange(1, "a", nil), createChange(2, "b", nil)}); err != nil {
		t.Fatalf("stage two changes: %v", err)
	}
	err := c.Stage([]impl.Change{createChange(3, "c", nil), createChange(4, "d", nil)})
	if !errors.Is(err, impl.ErrCacheFull) {
		t.Fatalf("overflowing stage = %v, want ErrCacheFull", err)
	}
	if got := c.Pending(); got != 2 {
		t.Fatalf("pending after rejected stage = %d, want 2", got)
	}
	b, err := c.Pull(0, 4)
	if err != nil {
		t.Fatalf("pull after rejected stage: %v", err)
	}
	if len(b.Changes) != 2 || b.Changes[1].ID != "b" {
		t.Fatalf("staged batch = %+v, want the two accepted changes ending with b", b.Changes)
	}
}

func TestPullReturnsPendingInAscendingVersionOrder(t *testing.T) {
	c := impl.NewDeltaCursor(syncConfig())
	if err := c.Stage([]impl.Change{
		createChange(3, "c", nil),
		createChange(1, "a", nil),
		createChange(2, "b", nil),
	}); err != nil {
		t.Fatalf("stage: %v", err)
	}
	b, err := c.Pull(0, 4)
	if err != nil {
		t.Fatalf("pull: %v", err)
	}
	if len(b.Changes) != 3 {
		t.Fatalf("batch size = %d, want 3", len(b.Changes))
	}
	for i, want := range []int64{1, 2, 3} {
		if b.Changes[i].Version != want {
			t.Fatalf("change %d has version %d, want %d", i, b.Changes[i].Version, want)
		}
	}
	if b.After != 3 {
		t.Fatalf("batch after = %d, want 3", b.After)
	}
	if got := c.Pending(); got != 0 {
		t.Fatalf("pending after full pull = %d, want 0", got)
	}
}

func TestPullRejectsInvalidLimit(t *testing.T) {
	c := impl.NewDeltaCursor(impl.CursorConfig{MaxBatch: 5, MaxPending: 8})
	if _, err := c.Pull(0, 6); !errors.Is(err, impl.ErrBadLimit) {
		t.Fatalf("pull with limit above max batch = %v, want ErrBadLimit", err)
	}
	if _, err := c.Pull(0, 0); !errors.Is(err, impl.ErrBadLimit) {
		t.Fatalf("pull with zero limit = %v, want ErrBadLimit", err)
	}
	if err := c.Stage([]impl.Change{createChange(1, "a", nil)}); err != nil {
		t.Fatalf("stage: %v", err)
	}
	b, err := c.Pull(0, 5)
	if err != nil {
		t.Fatalf("pull at the max batch size: %v", err)
	}
	if len(b.Changes) != 1 {
		t.Fatalf("batch size = %d, want 1", len(b.Changes))
	}
}

func TestPullRespectsLimitAndLeavesRemainder(t *testing.T) {
	c := impl.NewDeltaCursor(syncConfig())
	if err := c.Stage([]impl.Change{
		createChange(1, "a", nil),
		createChange(2, "b", nil),
		createChange(3, "c", nil),
		createChange(4, "d", nil),
		createChange(5, "e", nil),
	}); err != nil {
		t.Fatalf("stage: %v", err)
	}
	first, err := c.Pull(0, 2)
	if err != nil {
		t.Fatalf("first pull: %v", err)
	}
	if len(first.Changes) != 2 || first.After != 2 {
		t.Fatalf("first batch size=%d after=%d, want 2 and 2", len(first.Changes), first.After)
	}
	if got := c.Pending(); got != 3 {
		t.Fatalf("pending after first pull = %d, want 3", got)
	}
	second, err := c.Pull(first.After, 2)
	if err != nil {
		t.Fatalf("second pull: %v", err)
	}
	if len(second.Changes) != 2 || second.Changes[0].Version != 3 || second.After != 4 {
		t.Fatalf("second batch = %+v, want versions 3 and 4 with after 4", second)
	}
	third, err := c.Pull(second.After, 2)
	if err != nil {
		t.Fatalf("third pull: %v", err)
	}
	if len(third.Changes) != 1 || third.Changes[0].ID != "e" || third.After != 5 {
		t.Fatalf("third batch = %+v, want only e with after 5", third)
	}
	if got := c.Pending(); got != 0 {
		t.Fatalf("pending after draining = %d, want 0", got)
	}
}

func TestApplyCreateThenRead(t *testing.T) {
	c := impl.NewDeltaCursor(syncConfig())
	res, err := c.Apply(impl.Batch{Changes: []impl.Change{
		createChange(1, "u1", map[string]string{"mail": "a@corp.example"}),
	}})
	if err != nil {
		t.Fatalf("apply create: %v", err)
	}
	if res.Applied != 1 || res.Stale != 0 || res.Watermark != 1 {
		t.Fatalf("apply result = %+v, want applied 1, stale 0, watermark 1", res)
	}
	r, ok := c.Resource("u1")
	if !ok {
		t.Fatalf("resource u1 missing after create")
	}
	if r.ID != "u1" || r.Version != 1 || r.Attrs["mail"] != "a@corp.example" {
		t.Fatalf("resource = %+v, want u1 at version 1 with the created mail", r)
	}
	if st := c.Status(); st.Resources != 1 || st.Watermark != 1 {
		t.Fatalf("status = %+v, want one resource at watermark 1", st)
	}
}

func TestApplyUpdateOverwritesAttrs(t *testing.T) {
	c := impl.NewDeltaCursor(syncConfig())
	if _, err := c.Apply(impl.Batch{Changes: []impl.Change{
		createChange(1, "u1", map[string]string{"mail": "a@corp.example", "dept": "hr"}),
	}}); err != nil {
		t.Fatalf("apply create: %v", err)
	}
	res, err := c.Apply(impl.Batch{Changes: []impl.Change{
		updateChange(2, "u1", map[string]string{"mail": "b@corp.example"}),
	}})
	if err != nil {
		t.Fatalf("apply update: %v", err)
	}
	if res.Applied != 1 || res.Watermark != 2 {
		t.Fatalf("apply result = %+v, want applied 1 and watermark 2", res)
	}
	if got := mailOf(t, c, "u1"); got != "b@corp.example" {
		t.Fatalf("mail after update = %q, want b@corp.example", got)
	}
	r, _ := c.Resource("u1")
	if _, kept := r.Attrs["dept"]; kept {
		t.Fatalf("update merged the old attributes, want a full overwrite: %v", r.Attrs)
	}
	if st := c.Status(); st.Resources != 1 {
		t.Fatalf("resources = %d, want 1", st.Resources)
	}
}

func TestApplyDeleteRemovesResource(t *testing.T) {
	c := impl.NewDeltaCursor(syncConfig())
	if _, err := c.Apply(impl.Batch{Changes: []impl.Change{
		createChange(1, "u1", map[string]string{"mail": "a@corp.example"}),
	}}); err != nil {
		t.Fatalf("apply create: %v", err)
	}
	res, err := c.Apply(impl.Batch{Changes: []impl.Change{deleteChange(2, "u1")}})
	if err != nil {
		t.Fatalf("apply delete: %v", err)
	}
	if res.Applied != 1 || res.Stale != 0 || res.Watermark != 2 {
		t.Fatalf("apply result = %+v, want applied 1, stale 0, watermark 2", res)
	}
	if _, ok := c.Resource("u1"); ok {
		t.Fatalf("resource u1 survived a delete")
	}
	if st := c.Status(); st.Resources != 0 || st.Watermark != 2 || st.Pending != 0 {
		t.Fatalf("status = %+v, want no resources at watermark 2", st)
	}
}

func TestConcurrentDuplicateApplyAppliesOnce(t *testing.T) {
	c := impl.NewDeltaCursor(syncConfig())
	batch := impl.Batch{Changes: []impl.Change{
		createChange(1, "u1", map[string]string{"mail": "a@corp.example"}),
		updateChange(2, "u1", map[string]string{"mail": "b@corp.example"}),
	}}
	const workers = 8
	applied := make([]int, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			res, err := c.Apply(batch)
			applied[slot] = res.Applied
			errs[slot] = err
		}(i)
	}
	wg.Wait()
	total := 0
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d: %v", i, errs[i])
		}
		if applied[i] != 0 && applied[i] != len(batch.Changes) {
			t.Fatalf("worker %d applied %d of %d changes, want a whole batch or nothing", i, applied[i], len(batch.Changes))
		}
		total += applied[i]
	}
	if total != len(batch.Changes) {
		t.Fatalf("total applied = %d, want %d", total, len(batch.Changes))
	}
	if got := mailOf(t, c, "u1"); got != "b@corp.example" {
		t.Fatalf("mail after concurrent apply = %q, want b@corp.example", got)
	}
	if st := c.Status(); st.Resources != 1 || st.Watermark != 2 {
		t.Fatalf("status = %+v, want one resource at watermark 2", st)
	}
	again, err := c.Apply(batch)
	if err != nil {
		t.Fatalf("sequential re-apply: %v", err)
	}
	if again.Applied != 0 || again.Stale != len(batch.Changes) {
		t.Fatalf("re-apply = %+v, want applied 0 and stale %d", again, len(batch.Changes))
	}
}

func TestApplyOlderVersionMarkedStale(t *testing.T) {
	c := impl.NewDeltaCursor(syncConfig())
	if _, err := c.Apply(impl.Batch{Changes: []impl.Change{
		createChange(5, "u1", map[string]string{"mail": "new@corp.example"}),
	}}); err != nil {
		t.Fatalf("apply create: %v", err)
	}
	res, err := c.Apply(impl.Batch{Changes: []impl.Change{
		updateChange(3, "u1", map[string]string{"mail": "old@corp.example"}),
	}})
	if err != nil {
		t.Fatalf("apply stale update: %v", err)
	}
	if res.Applied != 0 || res.Stale != 1 || res.Watermark != 5 {
		t.Fatalf("apply result = %+v, want applied 0, stale 1, watermark 5", res)
	}
	if got := mailOf(t, c, "u1"); got != "new@corp.example" {
		t.Fatalf("mail after stale update = %q, want new@corp.example", got)
	}
}

func TestAckAdvancesWatermarkMonotonically(t *testing.T) {
	c := impl.NewDeltaCursor(syncConfig())
	if err := c.Ack(5); err != nil {
		t.Fatalf("ack 5: %v", err)
	}
	if got := c.Watermark(); got != 5 {
		t.Fatalf("watermark after ack 5 = %d, want 5", got)
	}
	if err := c.Ack(5); err != nil {
		t.Fatalf("repeated ack 5: %v", err)
	}
	if err := c.Ack(4); !errors.Is(err, impl.ErrAckRegression) {
		t.Fatalf("ack 4 = %v, want ErrAckRegression", err)
	}
	if got := c.Watermark(); got != 5 {
		t.Fatalf("watermark after rejected ack = %d, want 5", got)
	}
	if err := c.Ack(7); err != nil {
		t.Fatalf("ack 7: %v", err)
	}
	if got := c.Watermark(); got != 7 {
		t.Fatalf("watermark after ack 7 = %d, want 7", got)
	}
}

func TestResetRebuildsSnapshotAndWatermark(t *testing.T) {
	c := impl.NewDeltaCursor(syncConfig())
	if _, err := c.Apply(impl.Batch{Changes: []impl.Change{
		createChange(2, "old", map[string]string{"mail": "old@corp.example"}),
	}}); err != nil {
		t.Fatalf("apply create: %v", err)
	}
	if err := c.Stage([]impl.Change{createChange(9, "staged", nil)}); err != nil {
		t.Fatalf("stage: %v", err)
	}
	err := c.Reset([]impl.Resource{
		{ID: "u1", Version: 7, Attrs: map[string]string{"mail": "a@corp.example"}},
		{ID: "u2", Version: 9, Attrs: map[string]string{"mail": "b@corp.example"}},
	})
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	st := c.Status()
	if st.Resources != 2 || st.Watermark != 9 || st.Pending != 0 {
		t.Fatalf("status after reset = %+v, want 2 resources, watermark 9, empty queue", st)
	}
	if _, ok := c.Resource("old"); ok {
		t.Fatalf("resource old survived the full rebuild")
	}
	if got := mailOf(t, c, "u2"); got != "b@corp.example" {
		t.Fatalf("mail of u2 = %q, want b@corp.example", got)
	}
}

func TestResetRejectsDuplicateResourceIDs(t *testing.T) {
	c := impl.NewDeltaCursor(syncConfig())
	err := c.Reset([]impl.Resource{
		{ID: "u1", Version: 1, Attrs: map[string]string{"mail": "a@corp.example"}},
		{ID: "u2", Version: 2},
	})
	if err != nil {
		t.Fatalf("first reset: %v", err)
	}
	err = c.Reset([]impl.Resource{
		{ID: "u3", Version: 5},
		{ID: "u3", Version: 6},
	})
	if !errors.Is(err, impl.ErrSnapshotDup) {
		t.Fatalf("reset with repeated id = %v, want ErrSnapshotDup", err)
	}
	st := c.Status()
	if st.Resources != 2 || st.Watermark != 2 {
		t.Fatalf("status after rejected reset = %+v, want the previous two resources at watermark 2", st)
	}
	if _, ok := c.Resource("u3"); ok {
		t.Fatalf("rejected reset leaked resource u3 into the directory")
	}
	if _, ok := c.Resource("u1"); !ok {
		t.Fatalf("rejected reset dropped the previous resource u1")
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	c := impl.NewDeltaCursor(syncConfig())
	if _, err := c.Apply(impl.Batch{Changes: []impl.Change{
		createChange(3, "u1", map[string]string{"mail": "a@corp.example"}),
	}}); err != nil {
		t.Fatalf("apply create: %v", err)
	}
	if err := c.Stage([]impl.Change{updateChange(4, "u1", map[string]string{"mail": "b@corp.example"})}); err != nil {
		t.Fatalf("stage: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("snapshot returned an empty payload")
	}
	fresh := impl.NewDeltaCursor(syncConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	st := fresh.Status()
	if st.Watermark != 3 || st.Resources != 1 || st.Pending != 1 {
		t.Fatalf("status after restore = %+v, want watermark 3, one resource, one staged change", st)
	}
	if got := mailOf(t, fresh, "u1"); got != "a@corp.example" {
		t.Fatalf("mail after restore = %q, want a@corp.example", got)
	}
	res, err := fresh.Apply(impl.Batch{Changes: []impl.Change{
		updateChange(2, "u1", map[string]string{"mail": "z@corp.example"}),
	}})
	if err != nil {
		t.Fatalf("apply after restore: %v", err)
	}
	if res.Stale != 1 || res.Applied != 0 {
		t.Fatalf("apply after restore = %+v, want the restored watermark to make version 2 stale", res)
	}
	if got := mailOf(t, fresh, "u1"); got != "a@corp.example" {
		t.Fatalf("mail after stale update = %q, want a@corp.example", got)
	}
	b, err := fresh.Pull(3, 4)
	if err != nil {
		t.Fatalf("pull restored queue: %v", err)
	}
	if len(b.Changes) != 1 || b.Changes[0].Version != 4 {
		t.Fatalf("restored queue = %+v, want the staged version 4 change", b.Changes)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	c := impl.NewDeltaCursor(syncConfig())
	if _, err := c.Apply(impl.Batch{Changes: []impl.Change{
		createChange(1, "u1", map[string]string{"mail": "a@corp.example"}),
	}}); err != nil {
		t.Fatalf("apply create: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	bad := append([]byte(nil), data...)
	bad[len(bad)/2] ^= 0xff
	fresh := impl.NewDeltaCursor(syncConfig())
	err = fresh.Restore(bad)
	if !errors.Is(err, impl.ErrSnapshotCorrupt) {
		t.Fatalf("restore of a tampered payload = %v, want ErrSnapshotCorrupt", err)
	}
	st := fresh.Status()
	if st.Resources != 0 || st.Watermark != 0 || st.Pending != 0 {
		t.Fatalf("status after rejected restore = %+v, want untouched state", st)
	}
}

package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-01"
)

func d1Config(maxGen int) impl.Config {
	now := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
	return impl.Config{
		MaxGenerations: maxGen,
		ShardLimit:     8,
		Now:            func() time.Time { return now },
	}
}

func d1SealOne(t *testing.T, l *impl.Ledger, gen uint64) {
	t.Helper()
	if err := l.BeginGeneration(gen, []impl.ShardSpec{{Name: "s", Prefix: "/s"}}); err != nil {
		t.Fatalf("begin generation %d: %v", gen, err)
	}
	if err := l.PutShardDigest(gen, "s", impl.Digest(fmt.Sprintf("dg-%d", gen))); err != nil {
		t.Fatalf("put digest %d: %v", gen, err)
	}
	if err := l.Watermark(gen, 1); err != nil {
		t.Fatalf("watermark %d: %v", gen, err)
	}
	if _, err := l.SealGeneration(gen); err != nil {
		t.Fatalf("seal generation %d: %v", gen, err)
	}
}

func TestBeginGenerationOrdersShards(t *testing.T) {
	l := impl.NewLedger(d1Config(3))
	err := l.BeginGeneration(1, []impl.ShardSpec{
		{Name: "boot", Prefix: "/boot"},
		{Name: "etc", Prefix: "/etc"},
	})
	if err != nil {
		t.Fatalf("begin generation: %v", err)
	}
	got := l.Shards(1)
	if len(got) != 2 || got[0] != "boot" || got[1] != "etc" {
		t.Fatalf("want [boot etc], got %v", got)
	}
	gens := l.Generations()
	if len(gens) != 1 || gens[0] != 1 {
		t.Fatalf("want generations [1], got %v", gens)
	}
}

func TestBeginGenerationRejectsDuplicateGeneration(t *testing.T) {
	l := impl.NewLedger(d1Config(3))
	specs := []impl.ShardSpec{{Name: "etc", Prefix: "/etc"}}
	if err := l.BeginGeneration(1, specs); err != nil {
		t.Fatalf("first begin: %v", err)
	}
	if err := l.BeginGeneration(1, specs); !errors.Is(err, impl.ErrGenerationExists) {
		t.Fatalf("want ErrGenerationExists, got %v", err)
	}
	if err := l.BeginGeneration(0, specs); !errors.Is(err, impl.ErrInvalidGeneration) {
		t.Fatalf("want ErrInvalidGeneration, got %v", err)
	}
}

func TestPutShardDigestRejectsUnknownShard(t *testing.T) {
	l := impl.NewLedger(d1Config(3))
	if err := l.BeginGeneration(2, []impl.ShardSpec{{Name: "etc", Prefix: "/etc"}}); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := l.PutShardDigest(2, "var", "abc"); !errors.Is(err, impl.ErrShardUnknown) {
		t.Fatalf("want ErrShardUnknown, got %v", err)
	}
	if err := l.PutShardDigest(9, "etc", "abc"); !errors.Is(err, impl.ErrGenerationUnknown) {
		t.Fatalf("want ErrGenerationUnknown, got %v", err)
	}
	if err := l.PutShardDigest(2, "etc", ""); !errors.Is(err, impl.ErrBadDigest) {
		t.Fatalf("want ErrBadDigest, got %v", err)
	}
}

func TestPutShardDigestConcurrentOverwrite(t *testing.T) {
	l := impl.NewLedger(d1Config(2))
	if err := l.BeginGeneration(1, []impl.ShardSpec{{Name: "etc", Prefix: "/etc"}}); err != nil {
		t.Fatalf("begin: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = l.PutShardDigest(1, "etc", impl.Digest(fmt.Sprintf("d%d", i)))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent write %d: %v", i, err)
		}
	}
	d, ok := l.ShardDigest(1, "etc")
	if !ok || d == "" {
		t.Fatalf("digest missing after concurrent writes: %q ok=%v", d, ok)
	}
}

func TestSealRequiresEveryShardDigest(t *testing.T) {
	l := impl.NewLedger(d1Config(3))
	if err := l.BeginGeneration(1, []impl.ShardSpec{
		{Name: "etc", Prefix: "/etc"},
		{Name: "var", Prefix: "/var"},
	}); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := l.PutShardDigest(1, "etc", "aaa"); err != nil {
		t.Fatalf("put digest: %v", err)
	}
	if err := l.Watermark(1, 2); err != nil {
		t.Fatalf("watermark: %v", err)
	}
	if _, err := l.SealGeneration(1); !errors.Is(err, impl.ErrShardsIncomplete) {
		t.Fatalf("want ErrShardsIncomplete, got %v", err)
	}
}

func TestSealRequiresWatermark(t *testing.T) {
	l := impl.NewLedger(d1Config(3))
	if err := l.BeginGeneration(1, []impl.ShardSpec{
		{Name: "etc", Prefix: "/etc"},
		{Name: "var", Prefix: "/var"},
	}); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := l.PutShardDigest(1, "etc", "aaa"); err != nil {
		t.Fatalf("put etc: %v", err)
	}
	if err := l.PutShardDigest(1, "var", "bbb"); err != nil {
		t.Fatalf("put var: %v", err)
	}
	if err := l.Watermark(1, 1); err != nil {
		t.Fatalf("watermark 1: %v", err)
	}
	if _, err := l.SealGeneration(1); !errors.Is(err, impl.ErrWatermarkShort) {
		t.Fatalf("want ErrWatermarkShort, got %v", err)
	}
	if err := l.Watermark(1, 0); !errors.Is(err, impl.ErrWatermarkRegress) {
		t.Fatalf("want ErrWatermarkRegress, got %v", err)
	}
	if err := l.Watermark(1, 2); err != nil {
		t.Fatalf("watermark 2: %v", err)
	}
	if _, err := l.SealGeneration(1); err != nil {
		t.Fatalf("seal after watermark: %v", err)
	}
}

func TestSealIsIdempotent(t *testing.T) {
	l := impl.NewLedger(d1Config(3))
	d1SealOne(t, l, 1)
	first, err := l.SealGeneration(1)
	if err != nil {
		t.Fatalf("second seal: %v", err)
	}
	if first.Gen != 1 || first.Shards != 1 {
		t.Fatalf("unexpected root %+v", first)
	}
	if len(first.Hex) != 16 {
		t.Fatalf("want 16 hex characters, got %q", first.Hex)
	}
	second, err := l.SealGeneration(1)
	if err != nil {
		t.Fatalf("third seal: %v", err)
	}
	if second != first {
		t.Fatalf("repeat seal changed root: %+v vs %+v", second, first)
	}
}

func TestRootIgnoresDigestArrivalOrder(t *testing.T) {
	specs := []impl.ShardSpec{
		{Name: "boot", Prefix: "/boot"},
		{Name: "etc", Prefix: "/etc"},
	}
	build := func(order []int) impl.Root {
		l := impl.NewLedger(d1Config(2))
		if err := l.BeginGeneration(1, specs); err != nil {
			t.Fatalf("begin: %v", err)
		}
		digests := []impl.Digest{"aa11", "bb22"}
		for _, i := range order {
			if err := l.PutShardDigest(1, specs[i].Name, digests[i]); err != nil {
				t.Fatalf("put digest: %v", err)
			}
		}
		if err := l.Watermark(1, len(specs)); err != nil {
			t.Fatalf("watermark: %v", err)
		}
		root, err := l.SealGeneration(1)
		if err != nil {
			t.Fatalf("seal: %v", err)
		}
		return root
	}
	forward := build([]int{0, 1})
	reverse := build([]int{1, 0})
	if forward.Hex != reverse.Hex {
		t.Fatalf("root depends on arrival order: %q vs %q", forward.Hex, reverse.Hex)
	}
	if forward.Shards != 2 {
		t.Fatalf("want 2 shards in root, got %d", forward.Shards)
	}
}

func TestPromoteRequiresSealedRoot(t *testing.T) {
	l := impl.NewLedger(d1Config(3))
	if err := l.BeginGeneration(1, []impl.ShardSpec{{Name: "etc", Prefix: "/etc"}}); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := l.PutShardDigest(1, "etc", "aaa"); err != nil {
		t.Fatalf("put digest: %v", err)
	}
	if err := l.Watermark(1, 1); err != nil {
		t.Fatalf("watermark: %v", err)
	}
	ticket := impl.ChangeTicket{ID: "cr-1", Gen: 1, Operator: "ops"}
	if err := l.Promote(1, ticket); !errors.Is(err, impl.ErrRootMissing) {
		t.Fatalf("want ErrRootMissing, got %v", err)
	}
}

func TestPromoteRejectsTicketMismatch(t *testing.T) {
	l := impl.NewLedger(d1Config(3))
	d1SealOne(t, l, 1)
	if err := l.Promote(1, impl.ChangeTicket{ID: "cr-1", Gen: 2}); !errors.Is(err, impl.ErrTicketMismatch) {
		t.Fatalf("want ErrTicketMismatch, got %v", err)
	}
	if err := l.Promote(1, impl.ChangeTicket{Gen: 1}); !errors.Is(err, impl.ErrTicketInvalid) {
		t.Fatalf("want ErrTicketInvalid, got %v", err)
	}
	if err := l.Promote(1, impl.ChangeTicket{ID: "cr-1", Gen: 1, Operator: "ops"}); err != nil {
		t.Fatalf("promote: %v", err)
	}
}

func TestPromoteMarksCurrentAndRejectsStale(t *testing.T) {
	l := impl.NewLedger(d1Config(3))
	d1SealOne(t, l, 1)
	if err := l.Promote(1, impl.ChangeTicket{ID: "cr-1", Gen: 1}); err != nil {
		t.Fatalf("promote: %v", err)
	}
	gen, ok := l.Current()
	if !ok || gen != 1 {
		t.Fatalf("want current 1, got %d ok=%v", gen, ok)
	}
	if err := l.Promote(1, impl.ChangeTicket{ID: "cr-2", Gen: 1}); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("want ErrGenerationStale, got %v", err)
	}
}

func TestDiffShardClassifiesDrift(t *testing.T) {
	l := impl.NewLedger(d1Config(3))
	if err := l.BeginGeneration(1, []impl.ShardSpec{{Name: "etc", Prefix: "/etc"}}); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := l.PutShardDigest(1, "etc", "root1"); err != nil {
		t.Fatalf("put digest: %v", err)
	}
	base := []impl.FileStamp{
		{Path: "/etc/a.conf", Size: 10, Digest: "aaa"},
		{Path: "/etc/b.conf", Size: 20, Digest: "bbb"},
		{Path: "/etc/c.conf", Size: 30, Digest: "ccc"},
	}
	if err := l.PutShardFiles(1, "etc", base); err != nil {
		t.Fatalf("put files: %v", err)
	}
	if err := l.Watermark(1, 1); err != nil {
		t.Fatalf("watermark: %v", err)
	}
	if _, err := l.SealGeneration(1); err != nil {
		t.Fatalf("seal: %v", err)
	}
	fresh := []impl.FileStamp{
		{Path: "/etc/a.conf", Size: 10, Digest: "zzz"},
		{Path: "/etc/b.conf", Size: 20, Digest: "bbb"},
		{Path: "/etc/d.conf", Size: 40, Digest: "ddd"},
	}
	got, err := l.DiffShard(1, "etc", fresh)
	if err != nil {
		t.Fatalf("diff: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("want 3 drifts, got %d: %+v", len(got), got)
	}
	if got[0].Path != "/etc/a.conf" || got[0].Kind != impl.DriftChanged {
		t.Fatalf("want changed a.conf first, got %+v", got[0])
	}
	if got[1].Path != "/etc/c.conf" || got[1].Kind != impl.DriftRemoved || got[1].Expected != "ccc" {
		t.Fatalf("want removed c.conf, got %+v", got[1])
	}
	if got[2].Path != "/etc/d.conf" || got[2].Kind != impl.DriftAdded || got[2].Observed != "ddd" {
		t.Fatalf("want added d.conf, got %+v", got[2])
	}
	again, err := l.DiffShard(1, "etc", fresh)
	if err != nil {
		t.Fatalf("second diff: %v", err)
	}
	if len(again) != 3 || again[0].ID != got[0].ID || again[2].ID != got[2].ID {
		t.Fatalf("drift ids are not stable: %+v vs %+v", again, got)
	}
}

func TestAcknowledgeSuppressesDriftUntilDeadline(t *testing.T) {
	now := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
	cfg := impl.Config{MaxGenerations: 3, ShardLimit: 4, Now: func() time.Time { return now }}
	l := impl.NewLedger(cfg)
	if err := l.BeginGeneration(1, []impl.ShardSpec{{Name: "etc", Prefix: "/etc"}}); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := l.PutShardDigest(1, "etc", "root1"); err != nil {
		t.Fatalf("put digest: %v", err)
	}
	if err := l.PutShardFiles(1, "etc", []impl.FileStamp{{Path: "/etc/a.conf", Size: 10, Digest: "aaa"}}); err != nil {
		t.Fatalf("put files: %v", err)
	}
	if err := l.Watermark(1, 1); err != nil {
		t.Fatalf("watermark: %v", err)
	}
	if _, err := l.SealGeneration(1); err != nil {
		t.Fatalf("seal: %v", err)
	}
	if _, err := l.DiffShard(1, "etc", nil); err != nil {
		t.Fatalf("diff: %v", err)
	}
	pending := l.PendingDrifts(1)
	if len(pending) != 1 || pending[0].Path != "/etc/a.conf" {
		t.Fatalf("want one pending drift, got %+v", pending)
	}
	if err := l.Acknowledge(pending[0].ID, now.Add(10*time.Minute)); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	if left := l.PendingDrifts(1); len(left) != 0 {
		t.Fatalf("want no pending drift inside the window, got %+v", left)
	}
	if err := l.Acknowledge(pending[0].ID, now.Add(-time.Minute)); !errors.Is(err, impl.ErrAckDeadline) {
		t.Fatalf("want ErrAckDeadline, got %v", err)
	}
	if err := l.Acknowledge("no-such-drift", now.Add(time.Minute)); !errors.Is(err, impl.ErrDriftUnknown) {
		t.Fatalf("want ErrDriftUnknown, got %v", err)
	}
	now = now.Add(11 * time.Minute)
	if left := l.PendingDrifts(1); len(left) != 1 {
		t.Fatalf("want the drift back after the deadline, got %+v", left)
	}
}

func TestRollbackRestoresEarlierGeneration(t *testing.T) {
	l := impl.NewLedger(d1Config(4))
	d1SealOne(t, l, 1)
	d1SealOne(t, l, 2)
	if err := l.Promote(1, impl.ChangeTicket{ID: "cr-1", Gen: 1}); err != nil {
		t.Fatalf("promote 1: %v", err)
	}
	if err := l.Promote(2, impl.ChangeTicket{ID: "cr-2", Gen: 2}); err != nil {
		t.Fatalf("promote 2: %v", err)
	}
	if err := l.RollbackTo(1); err != nil {
		t.Fatalf("rollback to 1: %v", err)
	}
	if gen, ok := l.Current(); !ok || gen != 1 {
		t.Fatalf("want current 1 after rollback, got %d ok=%v", gen, ok)
	}
	if err := l.RollbackTo(1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("want ErrGenerationStale, got %v", err)
	}
	if err := l.RollbackTo(7); !errors.Is(err, impl.ErrGenerationUnknown) {
		t.Fatalf("want ErrGenerationUnknown, got %v", err)
	}
}

func TestRetentionEvictsOldestGeneration(t *testing.T) {
	l := impl.NewLedger(d1Config(2))
	for gen := uint64(1); gen <= 3; gen++ {
		d1SealOne(t, l, gen)
		if err := l.Promote(gen, impl.ChangeTicket{ID: fmt.Sprintf("cr-%d", gen), Gen: gen}); err != nil {
			t.Fatalf("promote %d: %v", gen, err)
		}
	}
	if gen, ok := l.Current(); !ok || gen != 3 {
		t.Fatalf("want current 3, got %d ok=%v", gen, ok)
	}
	dropped := l.Dropped()
	if len(dropped) != 1 || dropped[0] != 1 {
		t.Fatalf("want dropped [1], got %v", dropped)
	}
	if err := l.RollbackTo(1); !errors.Is(err, impl.ErrGenerationEvicted) {
		t.Fatalf("want ErrGenerationEvicted, got %v", err)
	}
	if err := l.RollbackTo(2); err != nil {
		t.Fatalf("rollback to 2: %v", err)
	}
	if gen, ok := l.Current(); !ok || gen != 2 {
		t.Fatalf("want current 2, got %d ok=%v", gen, ok)
	}
}

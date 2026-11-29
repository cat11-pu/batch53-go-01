package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-03"
)

func d3Config() impl.Config {
	now := time.Date(2026, 7, 3, 8, 0, 0, 0, time.UTC)
	return impl.Config{
		MaxFindings: 100,
		MaxPrefixes: 10,
		Now:         func() time.Time { return now },
	}
}

func d3Now() time.Time {
	return time.Date(2026, 7, 3, 8, 0, 0, 0, time.UTC)
}

func d3Start(t *testing.T, a *impl.Auditor, scanID string, shards []string) {
	t.Helper()
	if err := a.Start(scanID, shards); err != nil {
		t.Fatalf("start scan %s: %v", scanID, err)
	}
}

func TestStartRejectsBadShardLists(t *testing.T) {
	a := impl.NewAuditor(d3Config())
	if err := a.Start("s1", nil); !errors.Is(err, impl.ErrNoShards) {
		t.Fatalf("want ErrNoShards, got %v", err)
	}
	if err := a.Start("s1", []string{"boot", "boot"}); !errors.Is(err, impl.ErrShardDuplicate) {
		t.Fatalf("want ErrShardDuplicate, got %v", err)
	}
	if err := a.Start("", []string{"boot"}); !errors.Is(err, impl.ErrScanIDEmpty) {
		t.Fatalf("want ErrScanIDEmpty, got %v", err)
	}
}

func TestStartRejectsSecondOpenScan(t *testing.T) {
	a := impl.NewAuditor(d3Config())
	d3Start(t, a, "s1", []string{"boot"})
	if err := a.Start("s2", []string{"data"}); !errors.Is(err, impl.ErrScanExists) {
		t.Fatalf("want ErrScanExists for a second session, got %v", err)
	}
	if err := a.Start("s1", []string{"boot"}); !errors.Is(err, impl.ErrScanExists) {
		t.Fatalf("want ErrScanExists for the same id, got %v", err)
	}
}

func TestScanRejectsPathOutsideRoot(t *testing.T) {
	a := impl.NewAuditor(d3Config())
	d3Start(t, a, "s1", []string{"boot"})
	_, err := a.Scan("/srv", []impl.Shard{{
		Name:    "boot",
		Records: []impl.ModeRecord{{Path: "/etc/passwd", Mode: 0o644, Dev: 1, Ino: 2}},
	}})
	if !errors.Is(err, impl.ErrPathOutsideRoot) {
		t.Fatalf("want ErrPathOutsideRoot, got %v", err)
	}
}

func TestScanRejectsZeroIdentityAndBadMode(t *testing.T) {
	a := impl.NewAuditor(d3Config())
	d3Start(t, a, "s1", []string{"boot"})
	_, err := a.Scan("/srv", []impl.Shard{{
		Name:    "boot",
		Records: []impl.ModeRecord{{Path: "/srv/a", Mode: 0o644, Ino: 3}},
	}})
	if !errors.Is(err, impl.ErrBadIdentity) {
		t.Fatalf("want ErrBadIdentity, got %v", err)
	}
	_, err = a.Scan("/srv", []impl.Shard{{
		Name:    "boot",
		Records: []impl.ModeRecord{{Path: "/srv/a", Mode: 0o10000, Dev: 1, Ino: 3}},
	}})
	if !errors.Is(err, impl.ErrBadMode) {
		t.Fatalf("want ErrBadMode, got %v", err)
	}
}

func TestScanDedupesByDeviceAndInode(t *testing.T) {
	a := impl.NewAuditor(d3Config())
	d3Start(t, a, "s1", []string{"boot", "data"})
	records, err := a.Scan("/", []impl.Shard{
		{Name: "boot", Records: []impl.ModeRecord{{Path: "/srv/app", Mode: 0o644, Dev: 7, Ino: 42}}},
		{Name: "data", Records: []impl.ModeRecord{{Path: "/srv/app-copy", Mode: 0o644, Dev: 7, Ino: 42}}},
	})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(records) != 1 || records[0].Path != "/srv/app" {
		t.Fatalf("want one record kept from the first shard, got %+v", records)
	}
}

func TestScanSortsRecordsByPath(t *testing.T) {
	a := impl.NewAuditor(d3Config())
	d3Start(t, a, "s1", []string{"boot", "data"})
	records, err := a.Scan("/srv", []impl.Shard{
		{Name: "data", Records: []impl.ModeRecord{{Path: "/srv/z.conf", Mode: 0o600, Dev: 1, Ino: 9}}},
		{Name: "boot", Records: []impl.ModeRecord{{Path: "/srv/a.conf", Mode: 0o600, Dev: 1, Ino: 8}}},
	})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(records) != 2 || records[0].Path != "/srv/a.conf" || records[1].Path != "/srv/z.conf" {
		t.Fatalf("want records sorted by path, got %+v", records)
	}
}

func TestClassifyWorldWritableFile(t *testing.T) {
	a := impl.NewAuditor(d3Config())
	findings, err := a.Classify(impl.ModeRecord{Path: "/srv/a.conf", Mode: 0o666, Dev: 1, Ino: 5})
	if err != nil {
		t.Fatalf("classify: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("want one finding, got %+v", findings)
	}
	if findings[0].Class != impl.ClassWorldWritableFile || findings[0].Severity != 3 {
		t.Fatalf("unexpected finding %+v", findings[0])
	}
}

func TestClassifyStickyDirVersusNonSticky(t *testing.T) {
	a := impl.NewAuditor(d3Config())
	sticky, err := a.Classify(impl.ModeRecord{Path: "/srv/tmp", Mode: 0o1777, Dev: 1, Ino: 6, IsDir: true})
	if err != nil {
		t.Fatalf("classify sticky: %v", err)
	}
	if len(sticky) != 0 {
		t.Fatalf("sticky world writable dir must not be a finding, got %+v", sticky)
	}
	open, err := a.Classify(impl.ModeRecord{Path: "/srv/shared", Mode: 0o777, Dev: 1, Ino: 7, IsDir: true})
	if err != nil {
		t.Fatalf("classify non sticky: %v", err)
	}
	if len(open) != 1 || open[0].Class != impl.ClassWorldWritableDir || open[0].Severity != 4 {
		t.Fatalf("want %s severity 4, got %+v", impl.ClassWorldWritableDir, open)
	}
}

func TestClassifySetuidAndSetgid(t *testing.T) {
	a := impl.NewAuditor(d3Config())
	file, err := a.Classify(impl.ModeRecord{Path: "/usr/bin/sudo", Mode: 0o6755, Dev: 1, Ino: 8})
	if err != nil {
		t.Fatalf("classify setuid file: %v", err)
	}
	if len(file) != 2 {
		t.Fatalf("want setuid and setgid findings, got %+v", file)
	}
	if file[0].Class != impl.ClassSetuidFile || file[0].Severity != 4 {
		t.Fatalf("want setuid first, got %+v", file[0])
	}
	if file[1].Class != impl.ClassSetgidFile || file[1].Severity != 2 {
		t.Fatalf("want setgid second, got %+v", file[1])
	}
	dir, err := a.Classify(impl.ModeRecord{Path: "/srv/project", Mode: 0o2775, Dev: 1, Ino: 9, IsDir: true})
	if err != nil {
		t.Fatalf("classify setgid dir: %v", err)
	}
	if len(dir) != 1 || dir[0].Class != impl.ClassSetgidDir || dir[0].Severity != 2 {
		t.Fatalf("want %s severity 2, got %+v", impl.ClassSetgidDir, dir)
	}
}

func TestExemptValidation(t *testing.T) {
	a := impl.NewAuditor(d3Config())
	now := d3Now()
	if err := a.Exempt("/srv/a.conf", now.Add(time.Hour), ""); !errors.Is(err, impl.ErrExemptInvalid) {
		t.Fatalf("want ErrExemptInvalid, got %v", err)
	}
	if err := a.Exempt("srv/a.conf", now.Add(time.Hour), "vendored"); !errors.Is(err, impl.ErrBadPath) {
		t.Fatalf("want ErrBadPath, got %v", err)
	}
	if err := a.Exempt("/srv/a.conf", now.Add(-time.Minute), "vendored"); !errors.Is(err, impl.ErrExemptExpired) {
		t.Fatalf("want ErrExemptExpired, got %v", err)
	}
	until := now.Add(time.Hour)
	if err := a.Exempt("/srv/a.conf", until, "vendored"); err != nil {
		t.Fatalf("exempt: %v", err)
	}
	got, ok := a.Exemption("/srv/a.conf")
	if !ok || !got.Equal(until) {
		t.Fatalf("want exemption until %v, got %v ok=%v", until, got, ok)
	}
}

func TestAggregateRespectsPathBoundary(t *testing.T) {
	a := impl.NewAuditor(d3Config())
	d3Start(t, a, "s1", []string{"boot"})
	_, err := a.Scan("/", []impl.Shard{{Name: "boot", Records: []impl.ModeRecord{
		{Path: "/etc/passwd", Mode: 0o644, Dev: 1, Ino: 1},
		{Path: "/etc/shadow", Mode: 0o640, Dev: 1, Ino: 2},
		{Path: "/etc/open.conf", Mode: 0o666, Dev: 1, Ino: 3},
		{Path: "/etc/sub", Mode: 0o755, Dev: 1, Ino: 4, IsDir: true},
		{Path: "/etcetera/x", Mode: 0o666, Dev: 1, Ino: 5},
	}}})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	stat := a.Aggregate("/etc")
	if stat.Prefix != "/etc" {
		t.Fatalf("want prefix /etc, got %q", stat.Prefix)
	}
	if stat.Files != 3 || stat.Dirs != 1 || stat.WorldWritable != 1 || stat.Findings != 1 {
		t.Fatalf("unexpected prefix stat %+v", stat)
	}
}

func TestFinalizeRequiresAllShards(t *testing.T) {
	a := impl.NewAuditor(d3Config())
	d3Start(t, a, "s1", []string{"boot", "data"})
	if _, err := a.Scan("/srv", []impl.Shard{{Name: "boot", Records: []impl.ModeRecord{
		{Path: "/srv/a.conf", Mode: 0o644, Dev: 1, Ino: 1},
	}}}); err != nil {
		t.Fatalf("partial scan: %v", err)
	}
	if _, err := a.Finalize("s1"); !errors.Is(err, impl.ErrScanIncomplete) {
		t.Fatalf("want ErrScanIncomplete, got %v", err)
	}
	if _, err := a.Finalize("nope"); !errors.Is(err, impl.ErrScanUnknown) {
		t.Fatalf("want ErrScanUnknown, got %v", err)
	}
}

func TestFinalizeIsIdempotentUnderConcurrency(t *testing.T) {
	a := impl.NewAuditor(d3Config())
	d3Start(t, a, "s1", []string{"boot", "data"})
	_, err := a.Scan("/srv", []impl.Shard{
		{Name: "boot", Records: []impl.ModeRecord{{Path: "/srv/a.conf", Mode: 0o666, Dev: 1, Ino: 1}}},
		{Name: "data", Records: []impl.ModeRecord{{Path: "/srv/b.conf", Mode: 0o644, Dev: 1, Ino: 2}}},
	})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	var wg sync.WaitGroup
	reports := make([]impl.Report, 8)
	errs := make([]error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			reports[i], errs[i] = a.Finalize("s1")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("finalize %d: %v", i, err)
		}
	}
	for i := 1; i < len(reports); i++ {
		if !reports[i].GeneratedAt.Equal(reports[0].GeneratedAt) || reports[i].Records != reports[0].Records {
			t.Fatalf("report %d differs: %+v vs %+v", i, reports[i], reports[0])
		}
	}
	if reports[0].Records != 2 || !reports[0].Complete {
		t.Fatalf("unexpected report %+v", reports[0])
	}
	stored, ok := a.Fetch("s1")
	if !ok || !stored.GeneratedAt.Equal(reports[0].GeneratedAt) {
		t.Fatalf("stored report differs: %+v ok=%v", stored, ok)
	}
}

func TestDriftClassifiesChanges(t *testing.T) {
	a := impl.NewAuditor(d3Config())
	prev := []impl.ModeRecord{
		{Path: "/srv/a", Mode: 0o644, Dev: 1, Ino: 1},
		{Path: "/srv/b", Mode: 0o644, Dev: 1, Ino: 2},
		{Path: "/srv/c", Mode: 0o644, Dev: 1, Ino: 3},
		{Path: "/srv/e", Mode: 0o4755, Dev: 1, Ino: 5},
	}
	cur := []impl.ModeRecord{
		{Path: "/srv/a", Mode: 0o644, Dev: 1, Ino: 1},
		{Path: "/srv/b", Mode: 0o600, Dev: 1, Ino: 2},
		{Path: "/srv/d", Mode: 0o644, Dev: 1, Ino: 4},
		{Path: "/srv/e", Mode: 0o4755, Dev: 1, Ino: 6},
	}
	changes := a.Drift(prev, cur)
	if len(changes) != 4 {
		t.Fatalf("want 4 changes, got %+v", changes)
	}
	if changes[0].Path != "/srv/b" || changes[0].Kind != impl.ChangeModeChanged || changes[0].Cur != 0o600 {
		t.Fatalf("want b mode_changed, got %+v", changes[0])
	}
	if changes[1].Path != "/srv/c" || changes[1].Kind != impl.ChangeRemoved || changes[1].Prev != 0o644 {
		t.Fatalf("want c removed, got %+v", changes[1])
	}
	if changes[2].Path != "/srv/d" || changes[2].Kind != impl.ChangeAdded {
		t.Fatalf("want d added, got %+v", changes[2])
	}
	if changes[3].Path != "/srv/e" || changes[3].Kind != impl.ChangeReplaced {
		t.Fatalf("want e replaced, got %+v", changes[3])
	}
}

func TestLoadBaselineRejectsUnfinalizedScan(t *testing.T) {
	a := impl.NewAuditor(d3Config())
	d3Start(t, a, "s1", []string{"boot"})
	if _, err := a.Scan("/srv", []impl.Shard{{Name: "boot", Records: []impl.ModeRecord{
		{Path: "/srv/a", Mode: 0o644, Dev: 1, Ino: 1},
	}}}); err != nil {
		t.Fatalf("scan: %v", err)
	}
	if err := a.LoadBaseline("s1"); !errors.Is(err, impl.ErrNotFinalized) {
		t.Fatalf("want ErrNotFinalized, got %v", err)
	}
	if err := a.LoadBaseline("nope"); !errors.Is(err, impl.ErrScanUnknown) {
		t.Fatalf("want ErrScanUnknown, got %v", err)
	}
	if _, err := a.Finalize("s1"); err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if err := a.LoadBaseline("s1"); err != nil {
		t.Fatalf("load baseline: %v", err)
	}
	base := a.Baseline()
	if len(base) != 1 || base[0].Path != "/srv/a" {
		t.Fatalf("unexpected baseline %+v", base)
	}
}

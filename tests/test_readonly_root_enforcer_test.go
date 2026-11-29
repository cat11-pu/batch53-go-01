package task

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-12"
)

func testBase() time.Time {
	return time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)
}

func mountsFile(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mounts")
	body := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write mounts: %v", err)
	}
	return path
}

func fixedEnforcer(path string) *impl.Enforcer {
	base := testBase()
	return impl.NewEnforcer(impl.Config{MountsPath: path, Now: func() time.Time { return base }})
}

func roMount(mp, fsType string) impl.MountState {
	return impl.MountState{Mountpoint: mp, Source: "/dev/root", FSType: fsType, Options: []string{"ro", "relatime"}}
}

func rwMount(mp, fsType string) impl.MountState {
	return impl.MountState{Mountpoint: mp, Source: "/dev/data", FSType: fsType, Options: []string{"rw"}}
}

func TestInspectRequiresMountsPath(t *testing.T) {
	e := impl.NewEnforcer(impl.Config{})
	if _, err := e.Inspect(); !errors.Is(err, impl.ErrConfigInvalid) {
		t.Fatalf("want ErrConfigInvalid, got %v", err)
	}
}

func TestInspectParsesMountTable(t *testing.T) {
	path := mountsFile(t,
		"/dev/sda1 / ext4 ro,relatime 0 0",
		"tmpfs /run tmpfs rw,nosuid,nodev 0 0",
		"/dev/sdb1 /data xfs rw 0 0",
	)
	e := fixedEnforcer(path)
	states, err := e.Inspect()
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if len(states) != 3 {
		t.Fatalf("want 3 mounts, got %d", len(states))
	}
	if states[0].Mountpoint != "/" || states[1].Mountpoint != "/data" || states[2].Mountpoint != "/run" {
		t.Fatalf("unexpected order: %q %q %q", states[0].Mountpoint, states[1].Mountpoint, states[2].Mountpoint)
	}
	if states[1].FSType != "xfs" {
		t.Fatalf("want fstype xfs, got %q", states[1].FSType)
	}
	if len(states[0].Options) != 2 || states[0].Options[0] != "ro" {
		t.Fatalf("want parsed options [ro relatime], got %v", states[0].Options)
	}
}

func TestBaselineRejectsEmptyEntries(t *testing.T) {
	e := fixedEnforcer("")
	if err := e.Baseline(nil); !errors.Is(err, impl.ErrBaselineInvalid) {
		t.Fatalf("want ErrBaselineInvalid, got %v", err)
	}
}

func TestBaselineRejectsWritableEntry(t *testing.T) {
	e := fixedEnforcer("")
	err := e.Baseline([]impl.MountState{rwMount("/", "ext4")})
	if !errors.Is(err, impl.ErrBaselineInvalid) {
		t.Fatalf("want ErrBaselineInvalid, got %v", err)
	}
}

func TestBaselineRecordsExpectedMounts(t *testing.T) {
	e := fixedEnforcer("")
	entries := []impl.MountState{roMount("/srv", "xfs"), roMount("/", "ext4")}
	if err := e.Baseline(entries); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	got := e.BaselineState()
	if len(got) != 2 {
		t.Fatalf("want 2 baseline entries, got %d", len(got))
	}
	if got[0].Mountpoint != "/" || got[1].Mountpoint != "/srv" {
		t.Fatalf("want sorted baseline, got %q %q", got[0].Mountpoint, got[1].Mountpoint)
	}
}

func TestEvaluateFlagsWritableMount(t *testing.T) {
	e := fixedEnforcer("")
	cur := []impl.MountState{roMount("/", "ext4"), rwMount("/data", "xfs")}
	violations := e.Evaluate(cur)
	if len(violations) != 1 {
		t.Fatalf("want 1 violation, got %d", len(violations))
	}
	if violations[0].Mountpoint != "/data" || violations[0].Reason != "writable-mount" {
		t.Fatalf("unexpected violation %+v", violations[0])
	}
}

func TestEvaluateSkipsAllowedMount(t *testing.T) {
	e := fixedEnforcer("")
	if err := e.Allow("/data", testBase().Add(time.Minute), "cache warmup"); err != nil {
		t.Fatalf("allow: %v", err)
	}
	cur := []impl.MountState{roMount("/", "ext4"), rwMount("/data", "xfs"), rwMount("/srv", "xfs")}
	violations := e.Evaluate(cur)
	if len(violations) != 1 {
		t.Fatalf("want 1 violation, got %d", len(violations))
	}
	if violations[0].Mountpoint != "/srv" {
		t.Fatalf("want /srv flagged, got %q", violations[0].Mountpoint)
	}
}

func TestAllowRejectsPastDeadline(t *testing.T) {
	e := fixedEnforcer("")
	err := e.Allow("/data", testBase().Add(-time.Minute), "cache warmup")
	if !errors.Is(err, impl.ErrAllowExpired) {
		t.Fatalf("want ErrAllowExpired, got %v", err)
	}
}

func TestAllowRejectsEmptyReason(t *testing.T) {
	e := fixedEnforcer("")
	err := e.Allow("/data", testBase().Add(time.Minute), "")
	if !errors.Is(err, impl.ErrAllowInvalid) {
		t.Fatalf("want ErrAllowInvalid, got %v", err)
	}
}

func TestAllowWindowExpires(t *testing.T) {
	now := testBase()
	e := impl.NewEnforcer(impl.Config{
		MountsPath: mountsFile(t, "/dev/sda1 / ext4 ro,relatime 0 0", "/dev/sdb1 /data xfs rw 0 0"),
		Now:        func() time.Time { return now },
	})
	if err := e.Allow("/data", now.Add(time.Minute), "cache warmup"); err != nil {
		t.Fatalf("allow: %v", err)
	}
	cur := []impl.MountState{roMount("/", "ext4"), rwMount("/data", "xfs"), rwMount("/srv", "xfs")}
	first := e.Evaluate(cur)
	if len(first) != 1 || first[0].Mountpoint != "/srv" {
		t.Fatalf("want only /srv before expiry, got %+v", first)
	}
	now = now.Add(2 * time.Minute)
	second := e.Evaluate(cur)
	if len(second) != 2 {
		t.Fatalf("want 2 violations after expiry, got %d", len(second))
	}
	if second[0].Mountpoint != "/data" || second[1].Mountpoint != "/srv" {
		t.Fatalf("want /data and /srv, got %q %q", second[0].Mountpoint, second[1].Mountpoint)
	}
}

func TestEnforceOnReadOnlyMountIsNoOp(t *testing.T) {
	path := mountsFile(t, "/dev/sda1 / ext4 ro,relatime 0 0")
	e := fixedEnforcer(path)
	states, err := e.Inspect()
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	e.Evaluate(states)
	if err := e.Enforce(impl.Violation{Mountpoint: "/"}); err != nil {
		t.Fatalf("enforce on read-only mount: %v", err)
	}
	if got := e.Remounts("/"); got != 0 {
		t.Fatalf("want 0 remounts, got %d", got)
	}
}

func TestEnforceRemountsWritableMount(t *testing.T) {
	path := mountsFile(t, "/dev/sda1 / ext4 ro,relatime 0 0", "/dev/sdb1 /data xfs rw 0 0")
	e := fixedEnforcer(path)
	states, err := e.Inspect()
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	violations := e.Evaluate(states)
	if len(violations) != 1 || violations[0].Mountpoint != "/data" {
		t.Fatalf("want /data violation, got %+v", violations)
	}
	if err := e.Enforce(violations[0]); err != nil {
		t.Fatalf("enforce: %v", err)
	}
	if got := e.Remounts("/data"); got != 1 {
		t.Fatalf("want 1 remount, got %d", got)
	}
	for _, d := range e.Drift() {
		if d.Mountpoint == "/data" {
			t.Fatalf("/data still drifting after enforce")
		}
	}
}

func TestFenceSkipsShakyMountpoint(t *testing.T) {
	path := mountsFile(t,
		"/dev/sda1 / ext4 ro,relatime 0 0",
		"/dev/sdb1 /data xfs rw 0 0",
		"proc /proc proc rw,nosuid 0 0",
	)
	e := fixedEnforcer(path)
	if err := e.Fence("/proc"); err != nil {
		t.Fatalf("fence: %v", err)
	}
	states, err := e.Inspect()
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if len(states) != 2 {
		t.Fatalf("want 2 sampled mounts, got %d", len(states))
	}
	for _, s := range states {
		if s.Mountpoint == "/proc" {
			t.Fatal("fenced mountpoint still sampled")
		}
	}
	if !e.Unfence("/proc") {
		t.Fatal("unfence reported not fenced")
	}
}

func TestFenceIsIdempotent(t *testing.T) {
	e := fixedEnforcer("")
	if err := e.Fence("/proc"); err != nil {
		t.Fatalf("first fence: %v", err)
	}
	if err := e.Fence("/proc"); err != nil {
		t.Fatalf("second fence: %v", err)
	}
	if !e.Unfence("/proc") {
		t.Fatal("want fenced before unfence")
	}
	if e.Unfence("/proc") {
		t.Fatal("second unfence reported fenced")
	}
}

func TestConcurrentEnforceSameMountIsSerialized(t *testing.T) {
	path := mountsFile(t, "/dev/sda1 / ext4 ro,relatime 0 0", "/dev/sdb1 /data xfs rw 0 0")
	e := fixedEnforcer(path)
	states, err := e.Inspect()
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	violations := e.Evaluate(states)
	if len(violations) != 1 {
		t.Fatalf("want 1 violation, got %d", len(violations))
	}
	v := violations[0]
	const workers = 8
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- e.Enforce(v)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent enforce: %v", err)
		}
	}
	if got := e.Remounts("/data"); got != 1 {
		t.Fatalf("want exactly 1 remount, got %d", got)
	}
}

package task

import (
	"context"
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-07"
)

func allowEcho() impl.Policy {
	return impl.Policy{AllowBins: []string{"echo"}, MaxArgs: 8, MaxArgBytes: 16, MaxRunning: 2}
}

func mustCompose(t *testing.T, c *impl.Composer, bin string, args []string) impl.Invocation {
	t.Helper()
	inv, err := c.Compose(bin, args)
	if err != nil {
		t.Fatalf("Compose(%q, %v): %v", bin, args, err)
	}
	return inv
}

func TestComposeBuildsInvocation(t *testing.T) {
	c := impl.NewComposer(allowEcho())
	inv := mustCompose(t, c, "date", []string{"+%Y"})
	if inv.Bin != "date" {
		t.Fatalf("want bin date, got %q", inv.Bin)
	}
	if len(inv.Args) != 1 || inv.Args[0] != "+%Y" {
		t.Fatalf("want args [+%%Y], got %v", inv.Args)
	}
	if inv.Key == "" {
		t.Fatalf("key must not be empty")
	}
	again := mustCompose(t, c, "date", []string{"+%Y"})
	if again.Key != inv.Key {
		t.Fatalf("same input must yield same key: %q vs %q", again.Key, inv.Key)
	}
	other := mustCompose(t, c, "date", []string{"+%m"})
	if other.Key == inv.Key {
		t.Fatalf("different args must yield different keys, both %q", inv.Key)
	}
}

func TestComposeRejectsEmptyBin(t *testing.T) {
	c := impl.NewComposer(allowEcho())
	if _, err := c.Compose("", nil); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty bin want ErrInvalidInput, got %v", err)
	}
	if _, err := c.Compose("   ", nil); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank bin want ErrInvalidInput, got %v", err)
	}
}

func TestComposeEnforcesArgCountLimit(t *testing.T) {
	c := impl.NewComposer(allowEcho(), impl.WithMaxArgs(2))
	if _, err := c.Compose("echo", []string{"a", "b", "c"}); !errors.Is(err, impl.ErrTooManyArgs) {
		t.Fatalf("want ErrTooManyArgs, got %v", err)
	}
	if _, err := c.Compose("echo", []string{"a", "b"}); err != nil {
		t.Fatalf("two args under limit must pass, got %v", err)
	}
}

func TestComposeRejectsOversizedArgument(t *testing.T) {
	pol := allowEcho()
	pol.MaxArgBytes = 4
	c := impl.NewComposer(pol)
	if _, err := c.Compose("echo", []string{"abcdefgh"}); !errors.Is(err, impl.ErrArgTooLong) {
		t.Fatalf("want ErrArgTooLong, got %v", err)
	}
	if _, err := c.Compose("echo", []string{"abc"}); err != nil {
		t.Fatalf("short arg must pass, got %v", err)
	}
}

func TestValidateAcceptsWhitelisted(t *testing.T) {
	pol := allowEcho()
	c := impl.NewComposer(pol)
	inv := mustCompose(t, c, "echo", []string{"hi"})
	v, err := c.Validate(inv, pol)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if !v.OK {
		t.Fatalf("whitelisted invocation want ok, got %+v", v)
	}
}

func TestValidateRejectsUnknownBin(t *testing.T) {
	pol := allowEcho()
	c := impl.NewComposer(pol)
	inv := mustCompose(t, c, "rm", []string{"-rf"})
	v, err := c.Validate(inv, pol)
	if !errors.Is(err, impl.ErrDenied) {
		t.Fatalf("want ErrDenied, got %v", err)
	}
	if v.OK || v.Code != "bin-not-allowed" {
		t.Fatalf("want ok=false code=bin-not-allowed, got %+v", v)
	}
}

func TestValidateRejectsArgumentOutsideAllowlist(t *testing.T) {
	pol := impl.Policy{
		AllowBins:   []string{"echo"},
		AllowArgs:   map[string][]string{"echo": {"hi"}},
		MaxArgs:     8,
		MaxArgBytes: 16,
		MaxRunning:  2,
	}
	c := impl.NewComposer(pol)
	inv := mustCompose(t, c, "echo", []string{"rm"})
	v, err := c.Validate(inv, pol)
	if !errors.Is(err, impl.ErrDenied) {
		t.Fatalf("want ErrDenied, got %v", err)
	}
	if v.OK || v.Code != "arg-not-allowed" {
		t.Fatalf("want ok=false code=arg-not-allowed, got %+v", v)
	}
}

func TestArgvPutsBinFirst(t *testing.T) {
	c := impl.NewComposer(allowEcho())
	inv := mustCompose(t, c, "echo", []string{"hi", "there"})
	argv, err := c.Argv(inv)
	if err != nil {
		t.Fatalf("Argv: %v", err)
	}
	want := []string{"echo", "hi", "there"}
	if len(argv) != len(want) {
		t.Fatalf("want %v, got %v", want, argv)
	}
	for i := range want {
		if argv[i] != want[i] {
			t.Fatalf("argv[%d] want %q, got %q", i, want[i], argv[i])
		}
	}
}

func TestArgvRejectsEmptyInvocation(t *testing.T) {
	c := impl.NewComposer(allowEcho())
	if _, err := c.Argv(impl.Invocation{}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("want ErrInvalidInput, got %v", err)
	}
}

func TestEnvKeepsAllowedOnly(t *testing.T) {
	c := impl.NewComposer(allowEcho())
	inv := impl.Invocation{Bin: "echo", Env: []string{"PATH=/bin", "SECRET=x"}, Key: "k"}
	env, err := c.Env(inv, []string{"PATH"})
	if err != nil {
		t.Fatalf("Env: %v", err)
	}
	if len(env) != 1 || env[0] != "PATH=/bin" {
		t.Fatalf("want [PATH=/bin], got %v", env)
	}
	bad := impl.Invocation{Bin: "echo", Env: []string{"NOEQUALS"}, Key: "k2"}
	if _, err := c.Env(bad, []string{"NOEQUALS"}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("plain entry want ErrInvalidInput, got %v", err)
	}
}

func TestRunDeniedForUnknownBin(t *testing.T) {
	pol := allowEcho()
	c := impl.NewComposer(pol)
	inv := mustCompose(t, c, "rm", nil)
	res, err := c.Run(context.Background(), inv)
	if !errors.Is(err, impl.ErrDenied) {
		t.Fatalf("want ErrDenied, got %v", err)
	}
	if res.Started {
		t.Fatalf("denied invocation must not start, got %+v", res)
	}
}

func TestRunDeniedDoesNotRecordLedger(t *testing.T) {
	pol := allowEcho()
	c := impl.NewComposer(pol)
	inv := mustCompose(t, c, "rm", nil)
	if _, err := c.Run(context.Background(), inv); !errors.Is(err, impl.ErrDenied) {
		t.Fatalf("want ErrDenied, got %v", err)
	}
	snap, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.Running != 0 {
		t.Fatalf("running want 0, got %d", snap.Running)
	}
	if snap.Denied != 1 {
		t.Fatalf("denied want 1, got %d", snap.Denied)
	}
	if _, ok := c.Ledger(inv.Key); ok {
		t.Fatalf("denied invocation must not land in ledger")
	}
}

func TestRestoreBringsBackLedger(t *testing.T) {
	c := impl.NewComposer(allowEcho())
	state := impl.RunState{
		Ready: 1,
		Done:  map[string]impl.Result{"k": {Key: "k", ExitCode: 0, Stdout: "ok", Started: true}},
	}
	if err := c.Restore(state); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	res, ok := c.Ledger("k")
	if !ok {
		t.Fatalf("ledger k missing after restore")
	}
	if res.ExitCode != 0 || res.Stdout != "ok" || !res.Started {
		t.Fatalf("restored result mismatch: %+v", res)
	}
	snap, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.Ready != 1 || len(snap.Done) != 1 {
		t.Fatalf("snapshot after restore want ready 1 done 1, got %+v", snap)
	}
}

func TestSnapshotFreshCounters(t *testing.T) {
	c := impl.NewComposer(allowEcho())
	snap, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.Ready != 1 || snap.Running != 0 || snap.Denied != 0 {
		t.Fatalf("fresh counters want ready 1 running 0 denied 0, got %+v", snap)
	}
	if len(snap.Done) != 0 {
		t.Fatalf("fresh ledger want empty, got %v", snap.Done)
	}
}

func TestConcurrentValidateCountsDenials(t *testing.T) {
	pol := allowEcho()
	c := impl.NewComposer(pol)
	inv := mustCompose(t, c, "rm", nil)
	const n = 16
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := c.Validate(inv, pol)
			errs[i] = err
		}(i)
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if !errors.Is(errs[i], impl.ErrDenied) {
			t.Fatalf("goroutine %d want ErrDenied, got %v", i, errs[i])
		}
	}
	snap, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.Denied != n {
		t.Fatalf("denied counter want %d, got %d", n, snap.Denied)
	}
}

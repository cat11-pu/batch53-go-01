package task

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-22"
)

func routerConfig() impl.Config {
	return impl.Config{
		DefaultPath:    "/var/crash",
		MaxPerProcess:  1000,
		MaxGlobal:      4000,
		ThrottleWindow: 2 * time.Second,
		DedupeWindow:   time.Minute,
		MaxCopies:      2,
	}
}

func plainRequest(pid uint32) impl.DumpRequest {
	return impl.DumpRequest{
		PID:       pid,
		UID:       1000,
		StartTime: 5000,
		Signal:    11,
		Exe:       "/usr/bin/app",
		Cgroup:    "svc.slice",
		Size:      128,
		At:        time.Unix(1700000000, 0),
	}
}

func fixedHeader(h impl.Header) []byte {
	buf := make([]byte, 20)
	binary.BigEndian.PutUint32(buf[0:4], h.PID)
	binary.BigEndian.PutUint32(buf[4:8], h.UID)
	binary.BigEndian.PutUint32(buf[8:12], uint32(h.Signal))
	binary.BigEndian.PutUint64(buf[12:20], uint64(h.At.UnixNano()))
	return buf
}

func TestPolicyRejectsUnknownKindAndKeepsOldRules(t *testing.T) {
	r := impl.NewRouter(routerConfig())
	if err := r.Policy([]impl.Rule{{UID: 1000, Kind: impl.RouteFile, Path: "/var/crash/app"}}); err != nil {
		t.Fatalf("policy: %v", err)
	}
	if err := r.Policy([]impl.Rule{{UID: 1000, Kind: "socket", Path: "/tmp/sock"}}); !errors.Is(err, impl.ErrBadRule) {
		t.Fatalf("policy with an unknown kind = %v, want ErrBadRule", err)
	}
	req := plainRequest(1)
	route, err := r.Decide(req)
	if err != nil {
		t.Fatalf("decide after rejected policy: %v", err)
	}
	if route.Kind != impl.RouteFile || route.Path != "/var/crash/app" || route.Reason != impl.ReasonUIDRule {
		t.Fatalf("route = %+v, want the previous uid rule to survive", route)
	}
	err = r.Policy([]impl.Rule{
		{UID: 2000, Kind: impl.RouteFile, Path: "/var/crash/a"},
		{UID: 2000, Kind: impl.RouteFile, Path: "/var/crash/b"},
	})
	if !errors.Is(err, impl.ErrDuplicateRule) {
		t.Fatalf("policy with two identical selectors = %v, want ErrDuplicateRule", err)
	}
	if again, err := r.Decide(req); err != nil || again.Path != "/var/crash/app" {
		t.Fatalf("decide after duplicate policy = %+v err=%v, want the old rule", again, err)
	}
}

func TestDecidePrivilegedProcessNeverDumps(t *testing.T) {
	r := impl.NewRouter(routerConfig())
	if err := r.Policy([]impl.Rule{{UID: 1000, Kind: impl.RouteFile, Path: "/var/crash/app"}}); err != nil {
		t.Fatalf("policy: %v", err)
	}
	req := plainRequest(4242)
	req.Privileged = true
	route, err := r.Decide(req)
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if route.Kind != impl.RouteNone || route.Path != "" || route.Reason != impl.ReasonPrivileged {
		t.Fatalf("route = %+v, want disabled with the privileged reason", route)
	}
	if got := r.Usage(req.PID); got != 0 {
		t.Fatalf("usage of a privileged process = %d, want 0", got)
	}
	if got := r.Stats().Requests; got != 0 {
		t.Fatalf("request counter = %d, want 0", got)
	}
}

func TestDecidePrefersUIDRuleOverCgroupRule(t *testing.T) {
	r := impl.NewRouter(routerConfig())
	err := r.Policy([]impl.Rule{
		{Cgroup: "svc.slice", Kind: impl.RouteFile, Path: "/var/crash/svc"},
		{UID: 1000, Kind: impl.RoutePipe, Path: "/run/dump-relay"},
	})
	if err != nil {
		t.Fatalf("policy: %v", err)
	}
	route, err := r.Decide(plainRequest(7))
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if route.Kind != impl.RoutePipe || route.Path != "/run/dump-relay" || route.Reason != impl.ReasonUIDRule {
		t.Fatalf("route = %+v, want the explicit uid rule", route)
	}
	req := plainRequest(8)
	req.UID = 4321
	route, err = r.Decide(req)
	if err != nil {
		t.Fatalf("decide for another uid: %v", err)
	}
	if route.Path != "/var/crash/svc" || route.Reason != impl.ReasonCgroupRule {
		t.Fatalf("route = %+v, want the cgroup rule", route)
	}
}

func TestDecideFallsBackToDefaultAndReportsMissingDefault(t *testing.T) {
	r := impl.NewRouter(routerConfig())
	route, err := r.Decide(plainRequest(9))
	if err != nil {
		t.Fatalf("decide without rules: %v", err)
	}
	if route.Kind != impl.RouteFile || route.Path != "/var/crash" || route.Reason != impl.ReasonDefault {
		t.Fatalf("route = %+v, want the default destination", route)
	}
	cfg := routerConfig()
	cfg.DefaultPath = ""
	bare := impl.NewRouter(cfg)
	if _, err := bare.Decide(plainRequest(9)); !errors.Is(err, impl.ErrNoRoute) {
		t.Fatalf("decide with no default path = %v, want ErrNoRoute", err)
	}
}

func TestThrottleRejectsSecondAttemptWithinWindow(t *testing.T) {
	r := impl.NewRouter(routerConfig())
	at := time.Unix(1700000000, 0)
	if err := r.Throttle(4242, at); err != nil {
		t.Fatalf("first attempt: %v", err)
	}
	if err := r.Throttle(4242, at.Add(500*time.Millisecond)); !errors.Is(err, impl.ErrThrottled) {
		t.Fatalf("second attempt inside the window = %v, want ErrThrottled", err)
	}
	if err := r.Throttle(4242, at.Add(2*time.Second)); err != nil {
		t.Fatalf("attempt at the window edge: %v", err)
	}
	if err := r.Throttle(0, at); !errors.Is(err, impl.ErrBadRequest) {
		t.Fatalf("attempt for pid 0 = %v, want ErrBadRequest", err)
	}
}

func TestRecordRejectsDuplicateProcessInstance(t *testing.T) {
	r := impl.NewRouter(routerConfig())
	req := plainRequest(77)
	req.StartTime = 900
	if err := r.Record(req, 10); err != nil {
		t.Fatalf("record: %v", err)
	}
	if err := r.Record(req, 10); !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("second record of the same instance = %v, want ErrDuplicateRequest", err)
	}
	if got := r.Stats().Requests; got != 1 {
		t.Fatalf("request counter = %d, want 1", got)
	}
	if got := r.Usage(77); got != 10 {
		t.Fatalf("usage = %d, want 10", got)
	}
}

func TestRecordEnforcesPerProcessQuota(t *testing.T) {
	cfg := routerConfig()
	cfg.MaxPerProcess = 100
	r := impl.NewRouter(cfg)
	first := plainRequest(10)
	first.StartTime = 1
	if err := r.Record(first, 60); err != nil {
		t.Fatalf("first record: %v", err)
	}
	second := plainRequest(10)
	second.StartTime = 2
	if err := r.Record(second, 50); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("record above the process quota = %v, want ErrQuotaExceeded", err)
	}
	if got := r.Usage(10); got != 60 {
		t.Fatalf("usage after rejected record = %d, want 60", got)
	}
	if got := r.Stats().Requests; got != 1 {
		t.Fatalf("request counter = %d, want 1", got)
	}
}

func TestRecordEnforcesGlobalQuotaWithoutPartialCharge(t *testing.T) {
	cfg := routerConfig()
	cfg.MaxGlobal = 100
	r := impl.NewRouter(cfg)
	first := plainRequest(11)
	first.StartTime = 1
	if err := r.Record(first, 60); err != nil {
		t.Fatalf("first record: %v", err)
	}
	second := plainRequest(12)
	second.StartTime = 1
	if err := r.Record(second, 50); !errors.Is(err, impl.ErrGlobalQuota) {
		t.Fatalf("record above the global quota = %v, want ErrGlobalQuota", err)
	}
	if got := r.Usage(12); got != 0 {
		t.Fatalf("usage of the rejected process = %d, want 0", got)
	}
	if got := r.Stats().Bytes; got != 60 {
		t.Fatalf("global bytes = %d, want 60", got)
	}
	if got := r.Stats().Requests; got != 1 {
		t.Fatalf("request counter = %d, want 1", got)
	}
}

func TestRecordRejectsBadSize(t *testing.T) {
	r := impl.NewRouter(routerConfig())
	req := plainRequest(13)
	if err := r.Record(req, 0); !errors.Is(err, impl.ErrBadSize) {
		t.Fatalf("record with size 0 = %v, want ErrBadSize", err)
	}
	if err := r.Record(req, -5); !errors.Is(err, impl.ErrBadSize) {
		t.Fatalf("record with a negative size = %v, want ErrBadSize", err)
	}
	req.PID = 0
	if err := r.Record(req, 10); !errors.Is(err, impl.ErrBadRequest) {
		t.Fatalf("record for pid 0 = %v, want ErrBadRequest", err)
	}
	if got := r.Stats().Requests; got != 0 {
		t.Fatalf("request counter = %d, want 0", got)
	}
}

func TestOpenWriterWritesFixedHeaderAndCloses(t *testing.T) {
	r := impl.NewRouter(routerConfig())
	w, err := r.OpenWriter(impl.Route{Kind: impl.RouteFile, Path: "/var/crash/app.core"})
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	if _, err := w.Write([]byte("early")); !errors.Is(err, impl.ErrHeaderMissing) {
		t.Fatalf("write before the header = %v, want ErrHeaderMissing", err)
	}
	h := impl.Header{PID: 4242, UID: 1000, Signal: 11, At: time.Unix(1700000000, 123)}
	if err := w.WriteHeader(h); err != nil {
		t.Fatalf("write header: %v", err)
	}
	n, err := w.Write([]byte("payload"))
	if err != nil || n != 7 {
		t.Fatalf("write payload = %d err=%v, want 7 and nil", n, err)
	}
	got := w.Bytes()
	want := fixedHeader(h)
	if len(got) != 20+7 {
		t.Fatalf("buffered length = %d, want %d", len(got), 20+7)
	}
	if !bytes.Equal(got[:20], want) {
		t.Fatalf("header bytes = % x, want % x", got[:20], want)
	}
	if string(got[20:]) != "payload" {
		t.Fatalf("payload bytes = %q, want payload", string(got[20:]))
	}
	if err := w.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := w.Abort(); !errors.Is(err, impl.ErrWriterClosed) {
		t.Fatalf("abort after commit = %v, want ErrWriterClosed", err)
	}
	if _, err := w.Write([]byte("late")); !errors.Is(err, impl.ErrWriterClosed) {
		t.Fatalf("write after commit = %v, want ErrWriterClosed", err)
	}
	if err := w.WriteHeader(h); !errors.Is(err, impl.ErrWriterClosed) {
		t.Fatalf("second header = %v, want ErrWriterClosed", err)
	}
}

func TestOpenWriterRejectsDisabledRoute(t *testing.T) {
	r := impl.NewRouter(routerConfig())
	if _, err := r.OpenWriter(impl.Route{Kind: impl.RouteNone}); !errors.Is(err, impl.ErrRouteDisabled) {
		t.Fatalf("open of a disabled route = %v, want ErrRouteDisabled", err)
	}
	if _, err := r.OpenWriter(impl.Route{Kind: "socket", Path: "/tmp/s"}); !errors.Is(err, impl.ErrBadRoute) {
		t.Fatalf("open of an unknown kind = %v, want ErrBadRoute", err)
	}
	if _, err := r.OpenWriter(impl.Route{Kind: impl.RouteFile}); !errors.Is(err, impl.ErrBadRoute) {
		t.Fatalf("open of a file route without a path = %v, want ErrBadRoute", err)
	}
}

func TestDedupeKeepsCopiesWithinWindow(t *testing.T) {
	r := impl.NewRouter(routerConfig())
	at := time.Unix(1700000000, 0)
	dup, err := r.Dedupe("sha256:aa", at)
	if err != nil || dup {
		t.Fatalf("first sighting = %v err=%v, want new", dup, err)
	}
	if dup, err := r.Dedupe("sha256:aa", at.Add(time.Second)); err != nil || dup {
		t.Fatalf("second copy inside the limit = %v err=%v, want kept", dup, err)
	}
	if dup, err := r.Dedupe("sha256:aa", at.Add(2*time.Second)); err != nil || !dup {
		t.Fatalf("copy above the limit = %v err=%v, want skipped", dup, err)
	}
	if dup, err := r.Dedupe("sha256:aa", at.Add(61*time.Second)); err != nil || dup {
		t.Fatalf("first copy after the window = %v err=%v, want new again", dup, err)
	}
	if _, err := r.Dedupe("", at); !errors.Is(err, impl.ErrBadDigest) {
		t.Fatalf("dedupe with an empty digest = %v, want ErrBadDigest", err)
	}
}

func TestExplainReportsRouteWithoutConsumingQuota(t *testing.T) {
	r := impl.NewRouter(routerConfig())
	req := plainRequest(31)
	priv := req
	priv.Privileged = true
	text := r.Explain(priv)
	if !strings.Contains(text, "privileged") {
		t.Fatalf("explain of a privileged process = %q, want it to mention privileged", text)
	}
	text = r.Explain(req)
	if !strings.Contains(text, "/var/crash") {
		t.Fatalf("explain of a plain request = %q, want it to mention the default destination", text)
	}
	if got := r.Stats().Requests; got != 0 {
		t.Fatalf("explain charged %d requests, want 0", got)
	}
	if got := r.Usage(req.PID); got != 0 {
		t.Fatalf("explain charged %d bytes, want 0", got)
	}
}

func TestConcurrentRecordKeepsQuotaAtomic(t *testing.T) {
	cfg := routerConfig()
	cfg.MaxGlobal = 100
	r := impl.NewRouter(cfg)
	const workers = 16
	const size = 10
	oks := make([]bool, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			req := plainRequest(uint32(100 + slot))
			req.StartTime = uint64(slot + 1)
			errs[slot] = r.Record(req, size)
			oks[slot] = errs[slot] == nil
		}(i)
	}
	wg.Wait()
	successes := 0
	for i, err := range errs {
		if err == nil {
			successes++
			continue
		}
		if !errors.Is(err, impl.ErrGlobalQuota) {
			t.Fatalf("worker %d: %v", i, err)
		}
	}
	if got := r.Stats().Bytes; got != int64(successes*size) {
		t.Fatalf("global bytes = %d, want %d", got, successes*size)
	}
	if got := r.Stats().Bytes; got > cfg.MaxGlobal {
		t.Fatalf("global bytes = %d, want at most %d", got, cfg.MaxGlobal)
	}
	if got := r.Stats().Requests; got != successes {
		t.Fatalf("request counter = %d, want %d", got, successes)
	}
	var sum int64
	for i := 0; i < workers; i++ {
		sum += r.Usage(uint32(100 + i))
	}
	if sum != r.Stats().Bytes {
		t.Fatalf("per process usage sums to %d, global counter says %d", sum, r.Stats().Bytes)
	}
}

func TestResetAndCloseLifecycle(t *testing.T) {
	r := impl.NewRouter(routerConfig())
	req := plainRequest(55)
	if err := r.Record(req, 25); err != nil {
		t.Fatalf("record: %v", err)
	}
	if err := r.Reset(); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if got := r.Stats(); got.Requests != 0 || got.Bytes != 0 {
		t.Fatalf("stats after reset = %+v, want zeroed counters", got)
	}
	if got := r.Usage(55); got != 0 {
		t.Fatalf("usage after reset = %d, want 0", got)
	}
	if err := r.Record(req, 25); err != nil {
		t.Fatalf("record after reset: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if err := r.Record(plainRequest(56), 1); !errors.Is(err, impl.ErrClosed) {
		t.Fatalf("record after close = %v, want ErrClosed", err)
	}
	if _, err := r.Decide(plainRequest(56)); !errors.Is(err, impl.ErrClosed) {
		t.Fatalf("decide after close = %v, want ErrClosed", err)
	}
}

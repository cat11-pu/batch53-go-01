package task

import (
	"encoding/base64"
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-c-r3"
)

const reflectionService = "grpc.reflection.v1.ServerReflection"

func newMetaGuard() *impl.MetadataInjectionGuard {
	return impl.NewMetadataInjectionGuard(impl.MetaConfig{
		MaxMetaBytes:      256,
		MaxBinHeaderBytes: 64,
		MaxHeaders:        4,
		ReflectionRoles:   []string{"admin"},
		ReflectionServices: []string{
			reflectionService,
		},
	})
}

func adminCaller() impl.Identity {
	return impl.Identity{Tenant: "corp", Subject: "svc-audit", Role: "admin"}
}

func TestInspectAcceptsValidMetadata(t *testing.T) {
	g := newMetaGuard()
	verdict, err := g.Inspect(map[string][]string{
		"authorization": {"Bearer abc"},
		"x-trace-id":    {"t-1"},
	}, "10.0.0.1")
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if !verdict.Allowed || verdict.Peer != "10.0.0.1" || verdict.Bytes != 13 {
		t.Fatalf("verdict = %+v", verdict)
	}
	stats := g.Stats()
	if stats.Calls != 1 || stats.Bytes != 13 || stats.Peers != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestInspectRejectsInvalidKey(t *testing.T) {
	g := newMetaGuard()
	verdict, err := g.Inspect(map[string][]string{"bad key": {"v"}}, "10.0.0.1")
	if !errors.Is(err, impl.ErrInvalidMetadata) {
		t.Fatalf("want ErrInvalidMetadata, got %v", err)
	}
	if verdict.Allowed || verdict.Reason != "invalid-key" {
		t.Fatalf("verdict = %+v", verdict)
	}
	if got := g.Stats().Calls; got != 0 {
		t.Fatalf("accepted calls = %d, want 0", got)
	}
}

func TestInspectRejectsCRLFInjection(t *testing.T) {
	g := newMetaGuard()
	verdict, err := g.Inspect(map[string][]string{
		"x-trace-id": {"ok\r\nx-injected: 1"},
	}, "10.0.0.1")
	if !errors.Is(err, impl.ErrInvalidMetadata) {
		t.Fatalf("want ErrInvalidMetadata, got %v", err)
	}
	if verdict.Allowed || verdict.Reason != "control-char" || verdict.Key != "x-trace-id" {
		t.Fatalf("verdict = %+v", verdict)
	}
}

func TestInspectAcceptsBinaryHeader(t *testing.T) {
	g := newMetaGuard()
	encoded := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	verdict, err := g.Inspect(map[string][]string{"x-payload-bin": {encoded}}, "10.0.0.1")
	if err != nil {
		t.Fatalf("binary header should be accepted: %v", err)
	}
	if !verdict.Allowed {
		t.Fatalf("verdict = %+v", verdict)
	}
}

func TestInspectRejectsCallByteBudget(t *testing.T) {
	g := newMetaGuard()
	value := ""
	for i := 0; i < 300; i++ {
		value += "a"
	}
	verdict, err := g.Inspect(map[string][]string{"x-big": {value}}, "10.0.0.1")
	if !errors.Is(err, impl.ErrInvalidMetadata) {
		t.Fatalf("want ErrInvalidMetadata, got %v", err)
	}
	if verdict.Reason != "call-budget" || verdict.Bytes != 300 {
		t.Fatalf("verdict = %+v", verdict)
	}
}

func TestInspectRejectsTooManyHeaders(t *testing.T) {
	g := newMetaGuard()
	md := map[string][]string{}
	for i := 0; i < 5; i++ {
		md[fmt.Sprintf("x-h-%d", i)] = []string{"v"}
	}
	verdict, err := g.Inspect(md, "10.0.0.1")
	if !errors.Is(err, impl.ErrInvalidMetadata) {
		t.Fatalf("want ErrInvalidMetadata, got %v", err)
	}
	if verdict.Reason != "too-many-headers" {
		t.Fatalf("verdict = %+v", verdict)
	}
}

func TestInspectNormalizesUppercaseKey(t *testing.T) {
	g := newMetaGuard()
	verdict, err := g.Inspect(map[string][]string{"X-Bad Key": {"v"}}, "10.0.0.1")
	if !errors.Is(err, impl.ErrInvalidMetadata) {
		t.Fatalf("want ErrInvalidMetadata, got %v", err)
	}
	if verdict.Key != "x-bad key" {
		t.Fatalf("verdict key = %q, want normalized lowercase", verdict.Key)
	}
}

func TestInspectRejectsNULByte(t *testing.T) {
	g := newMetaGuard()
	verdict, err := g.Inspect(map[string][]string{"x-trace-id": {"a\x00b"}}, "10.0.0.1")
	if !errors.Is(err, impl.ErrInvalidMetadata) {
		t.Fatalf("want ErrInvalidMetadata, got %v", err)
	}
	if verdict.Reason != "control-char" {
		t.Fatalf("verdict = %+v", verdict)
	}
}

func TestPeerBudgetEnforced(t *testing.T) {
	g := newMetaGuard()
	if err := g.SetBudget("10.0.0.1", 10); err != nil {
		t.Fatalf("set budget: %v", err)
	}
	if got := g.Budget("10.0.0.1"); got != 10 {
		t.Fatalf("budget = %d, want 10", got)
	}
	if _, err := g.Inspect(map[string][]string{"x-a": {"123456"}}, "10.0.0.1"); err != nil {
		t.Fatalf("first inspect: %v", err)
	}
	if got := g.Budget("10.0.0.1"); got != 4 {
		t.Fatalf("budget after inspect = %d, want 4", got)
	}
	verdict, err := g.Inspect(map[string][]string{"x-b": {"12345"}}, "10.0.0.1")
	if !errors.Is(err, impl.ErrInvalidMetadata) || verdict.Reason != "peer-budget" {
		t.Fatalf("overrun: verdict=%+v err=%v", verdict, err)
	}
	if got := g.Budget("10.0.0.1"); got != 4 {
		t.Fatalf("budget after rejection = %d, want 4", got)
	}
	if got := g.Stats().Calls; got != 1 {
		t.Fatalf("accepted calls = %d, want 1", got)
	}
}

func TestSetBudgetValidation(t *testing.T) {
	g := newMetaGuard()
	if err := g.SetBudget("", 10); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty peer: want ErrInvalidInput, got %v", err)
	}
	if err := g.SetBudget("10.0.0.1", -1); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("negative budget: want ErrInvalidInput, got %v", err)
	}
	if got := g.Budget("10.0.0.1"); got != -1 {
		t.Fatalf("unset budget = %d, want -1", got)
	}
	if err := g.SetBudget("10.0.0.1", 0); err != nil {
		t.Fatalf("zero budget: %v", err)
	}
	if got := g.Budget("10.0.0.1"); got != 0 {
		t.Fatalf("zero budget reported as %d", got)
	}
}

func TestAllowReflectionGating(t *testing.T) {
	g := newMetaGuard()
	if err := g.AllowReflection(reflectionService, adminCaller()); err != nil {
		t.Fatalf("admin caller denied: %v", err)
	}
	if !g.ReflectionAllowed(reflectionService, adminCaller()) {
		t.Fatalf("admin caller should be allowed")
	}
	viewer := impl.Identity{Tenant: "corp", Subject: "svc-view", Role: "viewer"}
	if err := g.AllowReflection(reflectionService, viewer); !errors.Is(err, impl.ErrReflectionDenied) {
		t.Fatalf("viewer: want ErrReflectionDenied, got %v", err)
	}
	if err := g.AllowReflection("", adminCaller()); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty service: want ErrInvalidInput, got %v", err)
	}
	if err := g.AllowReflection("corp.PayService", adminCaller()); !errors.Is(err, impl.ErrReflectionDenied) {
		t.Fatalf("unlisted service: want ErrReflectionDenied, got %v", err)
	}
	if got := g.Stats().Reflection; got != 4 {
		t.Fatalf("reflection checks = %d, want 4", got)
	}
}

func TestRecordRejectCountsRejectedVerdict(t *testing.T) {
	g := newMetaGuard()
	verdict, err := g.Inspect(map[string][]string{"bad key": {"v"}}, "10.0.0.1")
	if !errors.Is(err, impl.ErrInvalidMetadata) {
		t.Fatalf("setup inspect: %v", err)
	}
	if err := g.RecordReject(verdict); err != nil {
		t.Fatalf("record reject: %v", err)
	}
	if got := g.Rejects("10.0.0.1"); got != 1 {
		t.Fatalf("rejects = %d, want 1", got)
	}
	if got := g.Stats().Rejected; got != 1 {
		t.Fatalf("stats rejected = %d, want 1", got)
	}
	if err := g.RecordReject(impl.MetadataVerdict{Peer: "10.0.0.1", Allowed: true}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("allowed verdict: want ErrInvalidInput, got %v", err)
	}
	if got := g.Rejects("10.0.0.1"); got != 1 {
		t.Fatalf("rejects after invalid record = %d, want 1", got)
	}
}

func TestSnapshotRestoreKeepsBudget(t *testing.T) {
	g := newMetaGuard()
	if err := g.SetBudget("10.0.0.1", 100); err != nil {
		t.Fatalf("set budget: %v", err)
	}
	value := ""
	for i := 0; i < 20; i++ {
		value += "b"
	}
	if _, err := g.Inspect(map[string][]string{"x-a": {value}}, "10.0.0.1"); err != nil {
		t.Fatalf("inspect: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("snapshot: len=%d err=%v", len(data), err)
	}
	restored := newMetaGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := restored.Budget("10.0.0.1"); got != 80 {
		t.Fatalf("budget after restore = %d, want 80", got)
	}
	almost := ""
	for i := 0; i < 70; i++ {
		almost += "c"
	}
	if _, err := restored.Inspect(map[string][]string{"x-b": {almost}}, "10.0.0.1"); err != nil {
		t.Fatalf("inspect within restored budget: %v", err)
	}
	if got := restored.Budget("10.0.0.1"); got != 10 {
		t.Fatalf("budget after restored inspect = %d, want 10", got)
	}
}

func TestStatsAggregatesPeersAndBytes(t *testing.T) {
	g := newMetaGuard()
	if _, err := g.Inspect(map[string][]string{"x-a": {"abc"}}, "10.0.0.1"); err != nil {
		t.Fatalf("inspect peer 1: %v", err)
	}
	if _, err := g.Inspect(map[string][]string{"x-a": {"de"}}, "10.0.0.2"); err != nil {
		t.Fatalf("inspect peer 2: %v", err)
	}
	bad, err := g.Inspect(map[string][]string{"": {"v"}}, "10.0.0.2")
	if !errors.Is(err, impl.ErrInvalidMetadata) {
		t.Fatalf("setup reject: %v", err)
	}
	if err := g.RecordReject(bad); err != nil {
		t.Fatalf("record reject: %v", err)
	}
	stats := g.Stats()
	if stats.Peers != 2 || stats.Calls != 2 || stats.Bytes != 5 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestConcurrentInspectRespectsPeerBudget(t *testing.T) {
	g := newMetaGuard()
	if err := g.SetBudget("10.0.0.1", 100); err != nil {
		t.Fatalf("set budget: %v", err)
	}
	value := "0123456789"
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted, rejected := 0, 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Inspect(map[string][]string{"x-a": {value}}, "10.0.0.1")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				accepted++
			case errors.Is(err, impl.ErrInvalidMetadata):
				rejected++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()
	if accepted != 10 || rejected != 10 {
		t.Fatalf("accepted/rejected = %d/%d, want 10/10", accepted, rejected)
	}
	if got := g.Budget("10.0.0.1"); got != 0 {
		t.Fatalf("budget = %d, want 0", got)
	}
	if got := g.Stats().Calls; got != 10 {
		t.Fatalf("accepted calls = %d, want 10", got)
	}
}

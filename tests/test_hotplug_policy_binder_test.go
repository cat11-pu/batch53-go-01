package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-25"
)

func binderConfig() impl.Config {
	return impl.Config{PendingLimit: 8, MaxBindings: 4}
}

func classDefaultRule() impl.Rule {
	return impl.Rule{Class: "usb", Action: impl.RuleBind, Slot: "usb-default"}
}

func addEvent(path string, seq uint64) impl.DeviceEvent {
	return impl.DeviceEvent{
		Path:   path,
		Seq:    seq,
		Class:  "usb",
		Vendor: "acme",
		Model:  "kbd",
		Serial: "S1",
		Action: impl.ActionAdd,
		At:     time.Unix(1700000000+int64(seq), 0),
	}
}

func netEvent(path string, seq uint64) impl.DeviceEvent {
	ev := addEvent(path, seq)
	ev.Class = "net"
	ev.Vendor = "intel"
	ev.Model = "nic"
	return ev
}

func TestNewBinderAcceptsRuleAndReportsEmptyState(t *testing.T) {
	b := impl.NewBinder(binderConfig())
	st := b.Stats()
	if st.Rules != 0 || st.Events != 0 || st.Bound != 0 {
		t.Fatalf("fresh stats = %+v, want zero counters", st)
	}
	if got := b.Pending("usb"); got != nil {
		t.Fatalf("pending of a fresh binder = %+v, want nil", got)
	}
	if got := b.Explain("/devices/usb1"); got != "unbound" {
		t.Fatalf("explain of an unknown device = %q, want unbound", got)
	}
	if err := b.Bind("usb", classDefaultRule()); err != nil {
		t.Fatalf("bind class default rule: %v", err)
	}
	if got := b.Stats().Rules; got != 1 {
		t.Fatalf("rule counter = %d, want 1", got)
	}
}

func TestBindRejectsMalformedRule(t *testing.T) {
	b := impl.NewBinder(binderConfig())
	if err := b.Bind("", classDefaultRule()); !errors.Is(err, impl.ErrBadRule) {
		t.Fatalf("rule without a class = %v, want ErrBadRule", err)
	}
	bad := classDefaultRule()
	bad.Action = "notify"
	if err := b.Bind("usb", bad); !errors.Is(err, impl.ErrBadRule) {
		t.Fatalf("rule with an unknown action = %v, want ErrBadRule", err)
	}
	if err := b.Bind("usb", classDefaultRule()); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if err := b.Bind("usb", classDefaultRule()); !errors.Is(err, impl.ErrDuplicateRule) {
		t.Fatalf("identical rule twice = %v, want ErrDuplicateRule", err)
	}
	if got := b.Stats().Rules; got != 1 {
		t.Fatalf("rule counter = %d, want 1", got)
	}
}

func TestObserveDedupesSamePathSeq(t *testing.T) {
	b := impl.NewBinder(binderConfig())
	ev := addEvent("/devices/usb1", 1)
	if err := b.Observe(ev); err != nil {
		t.Fatalf("first add: %v", err)
	}
	if err := b.Observe(ev); err != nil {
		t.Fatalf("repeated add: %v", err)
	}
	st := b.Stats()
	if st.Events != 1 || st.Duplicates != 1 {
		t.Fatalf("stats = %+v, want one event and one duplicate", st)
	}
	if got := b.Pending("usb"); len(got) != 1 {
		t.Fatalf("pending = %+v, want one queued event", got)
	}
}

func TestObserveRejectsBadEvent(t *testing.T) {
	b := impl.NewBinder(binderConfig())
	bad := addEvent("/devices/usb1", 1)
	bad.Action = "change"
	if err := b.Observe(bad); !errors.Is(err, impl.ErrBadEvent) {
		t.Fatalf("event with an unknown action = %v, want ErrBadEvent", err)
	}
	bad = addEvent("/devices/usb1", 1)
	bad.Path = ""
	if err := b.Observe(bad); !errors.Is(err, impl.ErrBadEvent) {
		t.Fatalf("event without a path = %v, want ErrBadEvent", err)
	}
	bad = addEvent("/devices/usb1", 0)
	if err := b.Observe(bad); !errors.Is(err, impl.ErrBadEvent) {
		t.Fatalf("event with sequence 0 = %v, want ErrBadEvent", err)
	}
	bad = addEvent("/devices/usb1", 1)
	bad.Class = ""
	if err := b.Observe(bad); !errors.Is(err, impl.ErrBadEvent) {
		t.Fatalf("event without a class = %v, want ErrBadEvent", err)
	}
	if got := b.Stats().Events; got != 0 {
		t.Fatalf("event counter = %d, want 0", got)
	}
}

func TestApplyMatchesExplicitSeqFirst(t *testing.T) {
	b := impl.NewBinder(binderConfig())
	if err := b.Bind("usb", impl.Rule{Class: "usb", Seq: 7, Action: impl.RuleBind, Slot: "seq-slot"}); err != nil {
		t.Fatalf("bind seq rule: %v", err)
	}
	if err := b.Bind("usb", impl.Rule{Class: "usb", Model: "kbd", Action: impl.RuleBind, Slot: "model-slot"}); err != nil {
		t.Fatalf("bind model rule: %v", err)
	}
	if err := b.Bind("usb", classDefaultRule()); err != nil {
		t.Fatalf("bind class rule: %v", err)
	}
	ev := addEvent("/devices/usb1", 7)
	if err := b.Observe(ev); err != nil {
		t.Fatalf("observe: %v", err)
	}
	binding, err := b.Apply("/devices/usb1")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if binding.Slot != "seq-slot" || binding.DevPath != "/devices/usb1" || binding.Seq != 7 {
		t.Fatalf("binding = %+v, want the explicit sequence rule", binding)
	}
	if got := b.Stats().Bound; got != 1 {
		t.Fatalf("bound counter = %d, want 1", got)
	}
}

func TestApplyMatchesVendorThenClassDefault(t *testing.T) {
	b := impl.NewBinder(binderConfig())
	if err := b.Bind("usb", impl.Rule{Class: "usb", Vendor: "acme", Action: impl.RuleBind, Slot: "vendor-slot"}); err != nil {
		t.Fatalf("bind vendor rule: %v", err)
	}
	if err := b.Bind("usb", classDefaultRule()); err != nil {
		t.Fatalf("bind class rule: %v", err)
	}
	if err := b.Observe(addEvent("/devices/usb1", 1)); err != nil {
		t.Fatalf("observe acme device: %v", err)
	}
	binding, err := b.Apply("/devices/usb1")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if binding.Slot != "vendor-slot" {
		t.Fatalf("binding = %+v, want the vendor rule", binding)
	}
	other := addEvent("/devices/usb2", 1)
	other.Vendor = "globex"
	if err := b.Observe(other); err != nil {
		t.Fatalf("observe other device: %v", err)
	}
	binding, err = b.Apply("/devices/usb2")
	if err != nil {
		t.Fatalf("apply other device: %v", err)
	}
	if binding.Slot != "usb-default" {
		t.Fatalf("binding = %+v, want the class default slot", binding)
	}
}

func TestRejectRuleWins(t *testing.T) {
	b := impl.NewBinder(binderConfig())
	if err := b.Bind("usb", impl.Rule{Class: "usb", Model: "kbd", Action: impl.RuleReject}); err != nil {
		t.Fatalf("bind reject rule: %v", err)
	}
	if err := b.Bind("usb", classDefaultRule()); err != nil {
		t.Fatalf("bind class rule: %v", err)
	}
	if err := b.Observe(addEvent("/devices/usb1", 1)); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, err := b.Apply("/devices/usb1"); !errors.Is(err, impl.ErrRejected) {
		t.Fatalf("apply of a rejected device = %v, want ErrRejected", err)
	}
	if _, ok := b.Binding("/devices/usb1"); ok {
		t.Fatalf("rejected device ended up bound")
	}
	if got := b.Pending("usb"); len(got) != 0 {
		t.Fatalf("pending = %+v, want the rejected event consumed", got)
	}
	if got := b.Stats().Rejected; got != 1 {
		t.Fatalf("rejected counter = %d, want 1", got)
	}
}

func TestApplyKeepsUnmatchedEventPending(t *testing.T) {
	b := impl.NewBinder(binderConfig())
	if err := b.Observe(addEvent("/devices/usb1", 1)); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, err := b.Apply("/devices/usb1"); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("apply without any rule = %v, want ErrNoMatch", err)
	}
	if got := b.Pending("usb"); len(got) != 1 {
		t.Fatalf("pending = %+v, want the unmatched event kept", got)
	}
	if _, err := b.Apply("/devices/usb1"); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("second apply without any rule = %v, want ErrNoMatch", err)
	}
	if _, ok := b.Binding("/devices/usb1"); ok {
		t.Fatalf("unmatched device ended up bound")
	}
}

func TestApplyQuotaAndDuplicateBinding(t *testing.T) {
	cfg := binderConfig()
	cfg.MaxBindings = 1
	b := impl.NewBinder(cfg)
	if err := b.Bind("usb", classDefaultRule()); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if err := b.Observe(addEvent("/devices/usb1", 1)); err != nil {
		t.Fatalf("observe 1: %v", err)
	}
	if err := b.Observe(addEvent("/devices/usb1", 2)); err != nil {
		t.Fatalf("observe 2: %v", err)
	}
	if _, err := b.Apply("/devices/usb1"); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	if _, err := b.Apply("/devices/usb1"); !errors.Is(err, impl.ErrAlreadyBound) {
		t.Fatalf("apply of an already bound device = %v, want ErrAlreadyBound", err)
	}
	if err := b.Observe(addEvent("/devices/usb2", 1)); err != nil {
		t.Fatalf("observe second device: %v", err)
	}
	if _, err := b.Apply("/devices/usb2"); !errors.Is(err, impl.ErrQuotaFull) {
		t.Fatalf("apply above the binding cap = %v, want ErrQuotaFull", err)
	}
	if got := b.Pending("usb"); len(got) != 1 || got[0].Path != "/devices/usb2" {
		t.Fatalf("pending = %+v, want the refused device still queued", got)
	}
}

func TestDetachFreesBindingAndQuota(t *testing.T) {
	cfg := binderConfig()
	cfg.MaxBindings = 1
	b := impl.NewBinder(cfg)
	if err := b.Bind("usb", classDefaultRule()); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if err := b.Observe(addEvent("/devices/usb1", 1)); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, err := b.Apply("/devices/usb1"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if err := b.Detach("/devices/usb1", time.Unix(1700000100, 0)); err != nil {
		t.Fatalf("detach: %v", err)
	}
	if _, ok := b.Binding("/devices/usb1"); ok {
		t.Fatalf("binding survived the detach")
	}
	if got := b.Stats().Detached; got != 1 {
		t.Fatalf("detached counter = %d, want 1", got)
	}
	if err := b.Detach("/devices/usb1", time.Unix(1700000200, 0)); !errors.Is(err, impl.ErrNotBound) {
		t.Fatalf("detach of an unbound device = %v, want ErrNotBound", err)
	}
	if err := b.Observe(addEvent("/devices/usb2", 1)); err != nil {
		t.Fatalf("observe second device: %v", err)
	}
	if _, err := b.Apply("/devices/usb2"); err != nil {
		t.Fatalf("apply after the detach freed the quota: %v", err)
	}
}

func TestRemoveEventReleasesBinding(t *testing.T) {
	cfg := binderConfig()
	cfg.MaxBindings = 1
	b := impl.NewBinder(cfg)
	if err := b.Bind("usb", classDefaultRule()); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if err := b.Observe(addEvent("/devices/usb1", 1)); err != nil {
		t.Fatalf("observe add: %v", err)
	}
	if _, err := b.Apply("/devices/usb1"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	remove := addEvent("/devices/usb1", 2)
	remove.Action = impl.ActionRemove
	if err := b.Observe(remove); err != nil {
		t.Fatalf("observe remove: %v", err)
	}
	if _, ok := b.Binding("/devices/usb1"); ok {
		t.Fatalf("binding survived the remove event")
	}
	if got := b.Stats().Detached; got != 1 {
		t.Fatalf("detached counter = %d, want 1", got)
	}
	if err := b.Observe(addEvent("/devices/usb2", 1)); err != nil {
		t.Fatalf("observe second device: %v", err)
	}
	if _, err := b.Apply("/devices/usb2"); err != nil {
		t.Fatalf("apply after the remove freed the quota: %v", err)
	}
}

func TestPendingCapDropsOldest(t *testing.T) {
	cfg := binderConfig()
	cfg.PendingLimit = 2
	b := impl.NewBinder(cfg)
	for i, path := range []string{"/devices/usb1", "/devices/usb2", "/devices/usb3"} {
		if err := b.Observe(addEvent(path, uint64(i+1))); err != nil {
			t.Fatalf("observe %s: %v", path, err)
		}
	}
	pending := b.Pending("usb")
	if len(pending) != 2 || pending[0].Seq != 2 || pending[1].Seq != 3 {
		t.Fatalf("pending = %+v, want the two newest events", pending)
	}
	if got := b.Stats().Dropped; got != 1 {
		t.Fatalf("dropped counter = %d, want 1", got)
	}
	if got := b.Stats().Events; got != 3 {
		t.Fatalf("event counter = %d, want 3", got)
	}
}

func TestDrainRemovesInSeqOrderPerClass(t *testing.T) {
	b := impl.NewBinder(binderConfig())
	if err := b.Observe(addEvent("/devices/usb1", 1)); err != nil {
		t.Fatalf("observe usb 1: %v", err)
	}
	if err := b.Observe(addEvent("/devices/usb2", 2)); err != nil {
		t.Fatalf("observe usb 2: %v", err)
	}
	if err := b.Observe(addEvent("/devices/usb3", 3)); err != nil {
		t.Fatalf("observe usb 3: %v", err)
	}
	if err := b.Observe(netEvent("/devices/net1", 1)); err != nil {
		t.Fatalf("observe net 1: %v", err)
	}
	drained := b.Drain("usb", 2)
	if len(drained) != 2 || drained[0].Seq != 1 || drained[1].Seq != 2 {
		t.Fatalf("drained = %+v, want the two oldest usb events", drained)
	}
	left := b.Pending("usb")
	if len(left) != 1 || left[0].Seq != 3 {
		t.Fatalf("pending usb = %+v, want only sequence 3", left)
	}
	if got := b.Pending("net"); len(got) != 1 {
		t.Fatalf("pending net = %+v, want the untouched event", got)
	}
	if got := b.Drain("usb", 0); got != nil {
		t.Fatalf("drain with a non positive count = %+v, want nil", got)
	}
}

func TestStaleAddForSamePathRejected(t *testing.T) {
	b := impl.NewBinder(binderConfig())
	if err := b.Bind("usb", classDefaultRule()); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if err := b.Observe(addEvent("/devices/usb1", 5)); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, err := b.Apply("/devices/usb1"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if err := b.Observe(addEvent("/devices/usb1", 3)); !errors.Is(err, impl.ErrStaleEvent) {
		t.Fatalf("add behind the applied sequence = %v, want ErrStaleEvent", err)
	}
	if got := b.Pending("usb"); len(got) != 0 {
		t.Fatalf("pending = %+v, want the stale event dropped", got)
	}
	if binding, ok := b.Binding("/devices/usb1"); !ok || binding.Seq != 5 {
		t.Fatalf("binding = %+v ok=%v, want the original sequence 5", binding, ok)
	}
}

func TestConcurrentApplySameDeviceBindsOnce(t *testing.T) {
	cfg := binderConfig()
	cfg.MaxBindings = 2
	b := impl.NewBinder(cfg)
	if err := b.Bind("usb", classDefaultRule()); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if err := b.Observe(addEvent("/devices/usb1", 1)); err != nil {
		t.Fatalf("observe: %v", err)
	}
	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			_, errs[slot] = b.Apply("/devices/usb1")
		}(i)
	}
	wg.Wait()
	successes := 0
	for i, err := range errs {
		if err == nil {
			successes++
			continue
		}
		if !errors.Is(err, impl.ErrNoEvent) && !errors.Is(err, impl.ErrAlreadyBound) {
			t.Fatalf("worker %d: %v", i, err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful applies = %d, want exactly 1", successes)
	}
	if got := b.Stats().Bound; got != 1 {
		t.Fatalf("bound counter = %d, want 1", got)
	}
	if binding, ok := b.Binding("/devices/usb1"); !ok || binding.Slot != "usb-default" {
		t.Fatalf("binding = %+v ok=%v, want the class default slot", binding, ok)
	}
}

package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-24"
)

func chainConfig() impl.Config {
	return impl.Config{PCRs: 4, MaxEvents: 8}
}

func zeroDigest() impl.Digest {
	return impl.Digest(strings.Repeat("0", 64))
}

func eventDigest(fill byte) impl.Digest {
	return impl.Digest(hex.EncodeToString(bytes.Repeat([]byte{fill}, 32)))
}

func foldDigests(parts ...impl.Digest) impl.Digest {
	prev := zeroDigest()
	for _, part := range parts {
		prevRaw, _ := hex.DecodeString(string(prev))
		partRaw, _ := hex.DecodeString(string(part))
		h := sha256.New()
		h.Write(prevRaw)
		h.Write(partRaw)
		prev = impl.Digest(hex.EncodeToString(h.Sum(nil)))
	}
	return prev
}

func bootEvent(seq uint64, pcr int, stage string, fill byte) impl.PcrEvent {
	return impl.PcrEvent{
		Seq:    seq,
		PCR:    pcr,
		Stage:  stage,
		Type:   "measure",
		Digest: eventDigest(fill),
		At:     time.Unix(1700000000+int64(seq), 0),
	}
}

func TestExtendFoldsSinglePCRWithSha256(t *testing.T) {
	c := impl.NewChain(chainConfig())
	ev := bootEvent(1, 0, "boot", 0x11)
	got, err := c.Extend(0, ev)
	if err != nil {
		t.Fatalf("extend: %v", err)
	}
	want := foldDigests(ev.Digest)
	if got != want {
		t.Fatalf("extend returned %s, want %s", got, want)
	}
	if cur := c.PCRValue(0); cur != want {
		t.Fatalf("register 0 = %s, want %s", cur, want)
	}
	if got := c.Status().Events; got != 1 {
		t.Fatalf("event counter = %d, want 1", got)
	}
	if other := c.PCRValue(1); other != zeroDigest() {
		t.Fatalf("untouched register = %s, want the zero digest", other)
	}
}

func TestExtendRejectsOutOfRangePCR(t *testing.T) {
	c := impl.NewChain(chainConfig())
	if _, err := c.Extend(4, bootEvent(1, 4, "boot", 0x11)); !errors.Is(err, impl.ErrBadPCR) {
		t.Fatalf("extend above the register count = %v, want ErrBadPCR", err)
	}
	if _, err := c.Extend(-1, bootEvent(1, 0, "boot", 0x11)); !errors.Is(err, impl.ErrBadPCR) {
		t.Fatalf("extend with a negative register = %v, want ErrBadPCR", err)
	}
	if got := c.Status().Events; got != 0 {
		t.Fatalf("event counter = %d, want 0", got)
	}
}

func TestExtendRequiresContiguousSeq(t *testing.T) {
	c := impl.NewChain(chainConfig())
	if _, err := c.Extend(0, bootEvent(2, 0, "boot", 0x11)); !errors.Is(err, impl.ErrSeqGap) {
		t.Fatalf("extend starting at sequence 2 = %v, want ErrSeqGap", err)
	}
	if _, err := c.Extend(0, bootEvent(1, 0, "boot", 0x11)); err != nil {
		t.Fatalf("extend sequence 1: %v", err)
	}
	if _, err := c.Extend(0, bootEvent(3, 0, "boot", 0x22)); !errors.Is(err, impl.ErrSeqGap) {
		t.Fatalf("extend skipping sequence 2 = %v, want ErrSeqGap", err)
	}
	if _, err := c.Extend(0, bootEvent(0, 0, "boot", 0x33)); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("extend a sequence behind the log = %v, want ErrOutOfOrder", err)
	}
	conflict := bootEvent(1, 0, "boot", 0x44)
	if _, err := c.Extend(0, conflict); !errors.Is(err, impl.ErrSeqConflict) {
		t.Fatalf("extend a used sequence with another digest = %v, want ErrSeqConflict", err)
	}
}

func TestExtendDuplicateSeqIsIdempotent(t *testing.T) {
	c := impl.NewChain(chainConfig())
	ev := bootEvent(1, 0, "boot", 0x11)
	if _, err := c.Extend(0, ev); err != nil {
		t.Fatalf("first extend: %v", err)
	}
	value := c.PCRValue(0)
	if _, err := c.Extend(0, ev); err != nil {
		t.Fatalf("repeated extend: %v", err)
	}
	if cur := c.PCRValue(0); cur != value {
		t.Fatalf("register changed on a repeated event: %s -> %s", value, cur)
	}
	if got := c.Status().Events; got != 1 {
		t.Fatalf("event counter = %d, want 1", got)
	}
}

func TestExtendEnforcesLogLimitAndPoisonsChain(t *testing.T) {
	cfg := chainConfig()
	cfg.MaxEvents = 2
	c := impl.NewChain(cfg)
	if _, err := c.Extend(0, bootEvent(1, 0, "boot", 0x11)); err != nil {
		t.Fatalf("extend 1: %v", err)
	}
	if _, err := c.Extend(0, bootEvent(2, 0, "boot", 0x22)); err != nil {
		t.Fatalf("extend 2: %v", err)
	}
	if _, err := c.Extend(0, bootEvent(3, 0, "boot", 0x33)); !errors.Is(err, impl.ErrLogFull) {
		t.Fatalf("extend above the log cap = %v, want ErrLogFull", err)
	}
	if !c.Untrusted() || !c.Status().Untrusted {
		t.Fatalf("chain does not report itself as untrusted after the overflow")
	}
	if _, err := c.Extend(0, bootEvent(4, 0, "boot", 0x44)); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("extend after the overflow = %v, want ErrUntrusted", err)
	}
	if err := c.Gate("boot"); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("gate after the overflow = %v, want ErrUntrusted", err)
	}
	if err := c.Reset(); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if c.Untrusted() {
		t.Fatalf("reset left the chain untrusted")
	}
	if got := c.Status().Events; got != 0 {
		t.Fatalf("event counter after reset = %d, want 0", got)
	}
	if cur := c.PCRValue(0); cur != zeroDigest() {
		t.Fatalf("register after reset = %s, want the zero digest", cur)
	}
}

func TestExpectRejectsEmptyAndDuplicateStage(t *testing.T) {
	c := impl.NewChain(chainConfig())
	if err := c.Expect("", zeroDigest()); !errors.Is(err, impl.ErrBadStage) {
		t.Fatalf("expectation with an empty stage = %v, want ErrBadStage", err)
	}
	if err := c.Expect("boot", zeroDigest()); err != nil {
		t.Fatalf("expectation for boot: %v", err)
	}
	if err := c.Expect("boot", zeroDigest()); !errors.Is(err, impl.ErrDuplicateExpect) {
		t.Fatalf("second expectation for boot = %v, want ErrDuplicateExpect", err)
	}
	if got := c.Status().Stages; got != 1 {
		t.Fatalf("stage counter = %d, want 1", got)
	}
}

func TestGatePassesWhenStageValueMatches(t *testing.T) {
	c := impl.NewChain(chainConfig())
	if _, err := c.Extend(0, bootEvent(1, 0, "boot", 0x11)); err != nil {
		t.Fatalf("extend 1: %v", err)
	}
	if _, err := c.Extend(0, bootEvent(2, 0, "boot", 0x22)); err != nil {
		t.Fatalf("extend 2: %v", err)
	}
	want := foldDigests(eventDigest(0x11), eventDigest(0x22))
	if err := c.Expect("boot", want); err != nil {
		t.Fatalf("expectation: %v", err)
	}
	if err := c.Gate("boot"); err != nil {
		t.Fatalf("gate: %v", err)
	}
	if got := c.Status().Gated; got != "boot" {
		t.Fatalf("gated stage = %q, want boot", got)
	}
	rep, err := c.Attest("boot")
	if err != nil {
		t.Fatalf("attest: %v", err)
	}
	if !rep.Verified || rep.Stage != "boot" || rep.PCR != 0 || rep.Value != want || rep.Events != 2 {
		t.Fatalf("report = %+v, want boot verified at register 0 over two events", rep)
	}
}

func TestGateRejectsMismatchAndBlocksLaterStages(t *testing.T) {
	c := impl.NewChain(chainConfig())
	if _, err := c.Extend(0, bootEvent(1, 0, "boot", 0x11)); err != nil {
		t.Fatalf("extend boot: %v", err)
	}
	if _, err := c.Extend(1, bootEvent(2, 1, "app", 0x22)); err != nil {
		t.Fatalf("extend app: %v", err)
	}
	if err := c.Expect("boot", eventDigest(0xff)); err != nil {
		t.Fatalf("expectation for boot: %v", err)
	}
	if err := c.Expect("app", foldDigests(eventDigest(0x22))); err != nil {
		t.Fatalf("expectation for app: %v", err)
	}
	if err := c.Gate("boot"); !errors.Is(err, impl.ErrMeasurementMismatch) {
		t.Fatalf("gate with a wrong expectation = %v, want ErrMeasurementMismatch", err)
	}
	st := c.Status()
	if !st.Blocked || st.FirstBad != 1 {
		t.Fatalf("status = %+v, want blocked with the offending sequence 1", st)
	}
	if err := c.Gate("app"); !errors.Is(err, impl.ErrStageBlocked) {
		t.Fatalf("gate of a later stage after a mismatch = %v, want ErrStageBlocked", err)
	}
}

func TestGateRequiresStageOrder(t *testing.T) {
	c := impl.NewChain(chainConfig())
	if _, err := c.Extend(0, bootEvent(1, 0, "boot", 0x11)); err != nil {
		t.Fatalf("extend boot: %v", err)
	}
	if _, err := c.Extend(1, bootEvent(2, 1, "app", 0x22)); err != nil {
		t.Fatalf("extend app: %v", err)
	}
	if err := c.Expect("boot", foldDigests(eventDigest(0x11))); err != nil {
		t.Fatalf("expectation for boot: %v", err)
	}
	if err := c.Expect("app", foldDigests(eventDigest(0x22))); err != nil {
		t.Fatalf("expectation for app: %v", err)
	}
	if err := c.Gate("app"); !errors.Is(err, impl.ErrStageBlocked) {
		t.Fatalf("gate of app before boot = %v, want ErrStageBlocked", err)
	}
	if err := c.Gate("boot"); err != nil {
		t.Fatalf("gate of boot: %v", err)
	}
	if err := c.Gate("app"); err != nil {
		t.Fatalf("gate of app after boot: %v", err)
	}
	if got := c.Status().Gated; got != "app" {
		t.Fatalf("gated stage = %q, want app", got)
	}
}

func TestGateRejectsUnknownStage(t *testing.T) {
	c := impl.NewChain(chainConfig())
	if _, err := c.Extend(0, bootEvent(1, 0, "boot", 0x11)); err != nil {
		t.Fatalf("extend: %v", err)
	}
	if err := c.Gate("recovery"); !errors.Is(err, impl.ErrUnknownStage) {
		t.Fatalf("gate of a stage without an expectation = %v, want ErrUnknownStage", err)
	}
}

func TestReplayFoldsFromSequence(t *testing.T) {
	c := impl.NewChain(chainConfig())
	if _, err := c.Extend(0, bootEvent(1, 0, "boot", 0x11)); err != nil {
		t.Fatalf("extend 1: %v", err)
	}
	if _, err := c.Extend(1, bootEvent(2, 1, "boot", 0x22)); err != nil {
		t.Fatalf("extend 2: %v", err)
	}
	if _, err := c.Extend(0, bootEvent(3, 0, "boot", 0x33)); err != nil {
		t.Fatalf("extend 3: %v", err)
	}
	fromStart, err := c.Replay(0)
	if err != nil {
		t.Fatalf("replay from 0: %v", err)
	}
	if want := foldDigests(eventDigest(0x11), eventDigest(0x22), eventDigest(0x33)); fromStart != want {
		t.Fatalf("replay from 0 = %s, want %s", fromStart, want)
	}
	fromMiddle, err := c.Replay(1)
	if err != nil {
		t.Fatalf("replay from 1: %v", err)
	}
	if want := foldDigests(eventDigest(0x22), eventDigest(0x33)); fromMiddle != want {
		t.Fatalf("replay from 1 = %s, want %s", fromMiddle, want)
	}
	tail, err := c.Replay(3)
	if err != nil {
		t.Fatalf("replay from the last sequence: %v", err)
	}
	if tail != zeroDigest() {
		t.Fatalf("replay past the log = %s, want the zero digest", tail)
	}
	if _, err := c.Replay(4); !errors.Is(err, impl.ErrBadSeq) {
		t.Fatalf("replay from beyond the log = %v, want ErrBadSeq", err)
	}
}

func TestEventsFiltersByPCRAndLimit(t *testing.T) {
	c := impl.NewChain(chainConfig())
	if _, err := c.Extend(0, bootEvent(1, 0, "boot", 0x11)); err != nil {
		t.Fatalf("extend 1: %v", err)
	}
	if _, err := c.Extend(1, bootEvent(2, 1, "boot", 0x22)); err != nil {
		t.Fatalf("extend 2: %v", err)
	}
	if _, err := c.Extend(0, bootEvent(3, 0, "boot", 0x33)); err != nil {
		t.Fatalf("extend 3: %v", err)
	}
	last, err := c.Events(0, 2)
	if err != nil {
		t.Fatalf("events of register 0: %v", err)
	}
	if len(last) != 2 || last[0].Seq != 1 || last[1].Seq != 3 {
		t.Fatalf("events = %+v, want the last two of register 0 in order", last)
	}
	single, err := c.Events(1, 5)
	if err != nil {
		t.Fatalf("events of register 1: %v", err)
	}
	if len(single) != 1 || single[0].Seq != 2 {
		t.Fatalf("events = %+v, want only sequence 2", single)
	}
	empty, err := c.Events(2, 5)
	if err != nil {
		t.Fatalf("events of an untouched register: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("events of register 2 = %+v, want none", empty)
	}
	if _, err := c.Events(4, 1); !errors.Is(err, impl.ErrBadPCR) {
		t.Fatalf("events of an out of range register = %v, want ErrBadPCR", err)
	}
}

func TestAttestRequiresGatedStage(t *testing.T) {
	c := impl.NewChain(chainConfig())
	if _, err := c.Extend(0, bootEvent(1, 0, "boot", 0x11)); err != nil {
		t.Fatalf("extend: %v", err)
	}
	if err := c.Expect("boot", foldDigests(eventDigest(0x11))); err != nil {
		t.Fatalf("expectation: %v", err)
	}
	if _, err := c.Attest("boot"); !errors.Is(err, impl.ErrNotGated) {
		t.Fatalf("attest before the gate = %v, want ErrNotGated", err)
	}
	if err := c.Gate("boot"); err != nil {
		t.Fatalf("gate: %v", err)
	}
	rep, err := c.Attest("boot")
	if err != nil {
		t.Fatalf("attest: %v", err)
	}
	if !rep.Verified || rep.Value != foldDigests(eventDigest(0x11)) {
		t.Fatalf("report = %+v, want the gated value", rep)
	}
	if _, err := c.Attest("app"); !errors.Is(err, impl.ErrUnknownStage) {
		t.Fatalf("attest of a stage without an expectation = %v, want ErrUnknownStage", err)
	}
}

func TestSnapshotRestoreRoundTripAndCorruptPayload(t *testing.T) {
	c := impl.NewChain(chainConfig())
	if _, err := c.Extend(0, bootEvent(1, 0, "boot", 0x11)); err != nil {
		t.Fatalf("extend 1: %v", err)
	}
	if _, err := c.Extend(0, bootEvent(2, 0, "boot", 0x22)); err != nil {
		t.Fatalf("extend 2: %v", err)
	}
	want := foldDigests(eventDigest(0x11), eventDigest(0x22))
	if err := c.Expect("boot", want); err != nil {
		t.Fatalf("expectation: %v", err)
	}
	if err := c.Gate("boot"); err != nil {
		t.Fatalf("gate: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("snapshot returned an empty payload")
	}
	fresh := impl.NewChain(chainConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := fresh.PCRValue(0); got != want {
		t.Fatalf("restored register = %s, want %s", got, want)
	}
	if got := fresh.Status().Events; got != 2 {
		t.Fatalf("restored event counter = %d, want 2", got)
	}
	rep, err := fresh.Attest("boot")
	if err != nil {
		t.Fatalf("attest on the restored chain: %v", err)
	}
	if !rep.Verified || rep.Value != want {
		t.Fatalf("restored report = %+v, want the gated value", rep)
	}
	bad := append([]byte(nil), data...)
	bad[len(bad)/2] = 0x00
	broken := impl.NewChain(chainConfig())
	if err := broken.Restore(bad); !errors.Is(err, impl.ErrSnapshotCorrupt) {
		t.Fatalf("restore of a tampered snapshot = %v, want ErrSnapshotCorrupt", err)
	}
	if got := broken.Status().Events; got != 0 {
		t.Fatalf("tampered restore left %d events behind, want 0", got)
	}
}

func TestConcurrentExtendSameSeqAppliesOnce(t *testing.T) {
	c := impl.NewChain(chainConfig())
	ev := bootEvent(1, 0, "boot", 0x11)
	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			_, errs[slot] = c.Extend(0, ev)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: %v", i, err)
		}
	}
	if got := c.Status().Events; got != 1 {
		t.Fatalf("event counter = %d, want the concurrent extends to apply once", got)
	}
	if got := c.PCRValue(0); got != foldDigests(ev.Digest) {
		t.Fatalf("register = %s, want %s", got, foldDigests(ev.Digest))
	}
	if _, err := c.Extend(0, bootEvent(2, 0, "boot", 0x22)); err != nil {
		t.Fatalf("next extend after the concurrent batch: %v", err)
	}
}

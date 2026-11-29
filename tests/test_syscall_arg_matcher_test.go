package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-d-06"
)

func args6(index int, value uint64) [impl.ArgCount]uint64 {
	var a [impl.ArgCount]uint64
	a[index] = value
	return a
}

func TestNewMatcherRejectsNegativeSyscall(t *testing.T) {
	_, err := impl.NewMatcher([]impl.ArgRule{
		{Syscall: -1, Index: 0, Mask: 0xff, Value: 1, Action: impl.ActionAllow},
	})
	if !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("want ErrInvalidRule, got %v", err)
	}
}

func TestNewMatcherRejectsOutOfRangeIndex(t *testing.T) {
	_, err := impl.NewMatcher([]impl.ArgRule{
		{Syscall: 3, Index: impl.ArgCount, Mask: 0xff, Value: 1, Action: impl.ActionLog},
	})
	if !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("want ErrInvalidRule, got %v", err)
	}
}

func TestCompileBucketsBySyscallInOrder(t *testing.T) {
	prog, err := impl.Compile([]impl.ArgRule{
		{Syscall: 2, Index: 0, Mask: 0xff, Value: 0x10, Action: impl.ActionErrno, Errno: 13},
		{Syscall: 1, Index: 1, Mask: 0xffff, Value: 0x2, Action: impl.ActionLog},
		{Syscall: 2, Index: 1, Mask: 0xf, Value: 0x3, Action: impl.ActionKill},
	})
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if prog.Len() != 3 {
		t.Fatalf("want Len 3, got %d", prog.Len())
	}
	got := prog.Syscalls()
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("want syscalls [1 2], got %v", got)
	}
	bucket := prog.Rules(2)
	if len(bucket) != 2 {
		t.Fatalf("want 2 rules for nr 2, got %d", len(bucket))
	}
	if bucket[0].Value != 0x10 || bucket[0].Action != impl.ActionErrno {
		t.Fatalf("first bucket entry not preserved: %+v", bucket[0])
	}
	if bucket[1].Value != 0x3 || bucket[1].Action != impl.ActionKill {
		t.Fatalf("second bucket entry not preserved: %+v", bucket[1])
	}
	if extra := prog.Rules(9); len(extra) != 0 {
		t.Fatalf("want empty bucket, got %d entries", len(extra))
	}
}

func TestMatchUnmatchedSyscallReturnsAllowFalse(t *testing.T) {
	m, err := impl.NewMatcher([]impl.ArgRule{
		{Syscall: 10, Index: 0, Mask: 0xff, Value: 1, Action: impl.ActionKill},
	})
	if err != nil {
		t.Fatalf("new matcher: %v", err)
	}
	if act, ok := m.Match(11, args6(0, 1)); act != impl.ActionAllow || ok {
		t.Fatalf("want allow,false, got %v,%v", act, ok)
	}
	if act, ok := m.Match(10, args6(0, 1)); act != impl.ActionKill || !ok {
		t.Fatalf("want kill,true, got %v,%v", act, ok)
	}
}

func TestMatchMaskedArgMatchesExactly(t *testing.T) {
	m, err := impl.NewMatcher([]impl.ArgRule{
		{Syscall: 9, Index: 2, Mask: 0xffff, Value: 0x2, Action: impl.ActionErrno, Errno: 1},
	})
	if err != nil {
		t.Fatalf("new matcher: %v", err)
	}
	if act, ok := m.Match(9, args6(2, 0x10002)); act != impl.ActionErrno || !ok {
		t.Fatalf("masked match expected errno, got %v,%v", act, ok)
	}
	if act, ok := m.Match(9, args6(2, 0x10003)); act != impl.ActionAllow || ok {
		t.Fatalf("masked miss expected allow,false, got %v,%v", act, ok)
	}
}

func TestMatchPrefersRestrictiveOverAllow(t *testing.T) {
	m, err := impl.NewMatcher([]impl.ArgRule{
		{Syscall: 7, Index: 0, Mask: 0xffff, Value: 2, Action: impl.ActionAllow},
		{Syscall: 7, Index: 0, Mask: 0xf, Value: 2, Action: impl.ActionErrno, Errno: 13},
	})
	if err != nil {
		t.Fatalf("new matcher: %v", err)
	}
	if act, ok := m.Match(7, args6(0, 2)); act != impl.ActionErrno || !ok {
		t.Fatalf("want errno,true, got %v,%v", act, ok)
	}
}

func TestMatchFirstRestrictiveRuleWins(t *testing.T) {
	m, err := impl.NewMatcher([]impl.ArgRule{
		{Syscall: 5, Index: 0, Mask: 0xff, Value: 4, Action: impl.ActionErrno, Errno: 1},
		{Syscall: 5, Index: 0, Mask: 0xffff, Value: 4, Action: impl.ActionKill},
	})
	if err != nil {
		t.Fatalf("new matcher: %v", err)
	}
	if act, ok := m.Match(5, args6(0, 4)); act != impl.ActionErrno || !ok {
		t.Fatalf("want first restrictive errno, got %v,%v", act, ok)
	}
}

func TestMergeTakesStrictestAction(t *testing.T) {
	a, err := impl.Compile([]impl.ArgRule{
		{Syscall: 6, Index: 0, Mask: 0xff, Value: 1, Action: impl.ActionAllow},
	})
	if err != nil {
		t.Fatalf("compile a: %v", err)
	}
	b, err := impl.Compile([]impl.ArgRule{
		{Syscall: 6, Index: 0, Mask: 0xff, Value: 1, Action: impl.ActionKill},
	})
	if err != nil {
		t.Fatalf("compile b: %v", err)
	}
	merged, err := impl.Merge([]impl.Program{a, b})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if merged.Len() != 1 {
		t.Fatalf("want 1 merged rule, got %d", merged.Len())
	}
	bucket := merged.Rules(6)
	if len(bucket) != 1 || bucket[0].Action != impl.ActionKill {
		t.Fatalf("want strictest kill kept, got %+v", bucket)
	}
}

func TestMergeRejectsEmptyProgram(t *testing.T) {
	if _, err := impl.Merge(nil); !errors.Is(err, impl.ErrEmptyProgram) {
		t.Fatalf("nil stack: want ErrEmptyProgram, got %v", err)
	}
	if _, err := impl.Merge([]impl.Program{{}}); !errors.Is(err, impl.ErrEmptyProgram) {
		t.Fatalf("empty program: want ErrEmptyProgram, got %v", err)
	}
}

func TestMergePreservesFirstAppearanceOrder(t *testing.T) {
	a, err := impl.Compile([]impl.ArgRule{
		{Syscall: 10, Index: 0, Mask: 0xff, Value: 1, Action: impl.ActionAllow},
		{Syscall: 10, Index: 0, Mask: 0xff, Value: 2, Action: impl.ActionLog},
	})
	if err != nil {
		t.Fatalf("compile a: %v", err)
	}
	b, err := impl.Compile([]impl.ArgRule{
		{Syscall: 10, Index: 0, Mask: 0xff, Value: 2, Action: impl.ActionKill},
		{Syscall: 10, Index: 0, Mask: 0xff, Value: 3, Action: impl.ActionErrno, Errno: 1},
	})
	if err != nil {
		t.Fatalf("compile b: %v", err)
	}
	merged, err := impl.Merge([]impl.Program{a, b})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	bucket := merged.Rules(10)
	if len(bucket) != 3 {
		t.Fatalf("want 3 merged rules, got %d", len(bucket))
	}
	wantValues := []uint64{1, 2, 3}
	wantActions := []impl.Action{impl.ActionAllow, impl.ActionKill, impl.ActionErrno}
	for i := range bucket {
		if bucket[i].Value != wantValues[i] || bucket[i].Action != wantActions[i] {
			t.Fatalf("rule %d: want value %d action %v, got %+v", i, wantValues[i], wantActions[i], bucket[i])
		}
	}
}

func TestReloadSwapsEpoch(t *testing.T) {
	m, err := impl.NewMatcher([]impl.ArgRule{
		{Syscall: 3, Index: 0, Mask: 0xff, Value: 1, Action: impl.ActionKill},
	})
	if err != nil {
		t.Fatalf("new matcher: %v", err)
	}
	if got := m.Epoch(); got != 0 {
		t.Fatalf("want initial epoch 0, got %d", got)
	}
	epoch, err := m.Reload([]impl.ArgRule{
		{Syscall: 4, Index: 0, Mask: 0xff, Value: 1, Action: impl.ActionErrno, Errno: 1},
	})
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if epoch != 1 {
		t.Fatalf("want epoch 1, got %d", epoch)
	}
	if act, ok := m.Match(3, args6(0, 1)); act != impl.ActionAllow || ok {
		t.Fatalf("old rule still active: %v,%v", act, ok)
	}
	if act, ok := m.Match(4, args6(0, 1)); act != impl.ActionErrno || !ok {
		t.Fatalf("new rule not active: %v,%v", act, ok)
	}
	if got := m.Epoch(); got != 1 {
		t.Fatalf("Epoch want 1, got %d", got)
	}
	second, err := m.Reload([]impl.ArgRule{
		{Syscall: 4, Index: 0, Mask: 0xff, Value: 1, Action: impl.ActionLog},
	})
	if err != nil || second != 2 {
		t.Fatalf("second reload: epoch %d err %v", second, err)
	}
}

func TestReloadRejectsInvalidRules(t *testing.T) {
	m, err := impl.NewMatcher([]impl.ArgRule{
		{Syscall: 8, Index: 0, Mask: 0xff, Value: 1, Action: impl.ActionKill},
	})
	if err != nil {
		t.Fatalf("new matcher: %v", err)
	}
	if _, err := m.Reload([]impl.ArgRule{
		{Syscall: -5, Index: 0, Mask: 0xff, Value: 1, Action: impl.ActionAllow},
	}); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("want ErrInvalidRule, got %v", err)
	}
	if got := m.Epoch(); got != 0 {
		t.Fatalf("epoch changed on failed reload: %d", got)
	}
	if act, ok := m.Match(8, args6(0, 1)); act != impl.ActionKill || !ok {
		t.Fatalf("old program lost after failed reload: %v,%v", act, ok)
	}
}

func TestExplainListsCandidateRules(t *testing.T) {
	m, err := impl.NewMatcher([]impl.ArgRule{
		{Syscall: 12, Index: 0, Mask: 0xff, Value: 3, Action: impl.ActionAllow},
		{Syscall: 12, Index: 1, Mask: 0xffff, Value: 5, Action: impl.ActionLog},
		{Syscall: 12, Index: 2, Mask: 0xf, Value: 7, Action: impl.ActionErrno, Errno: 5},
	})
	if err != nil {
		t.Fatalf("new matcher: %v", err)
	}
	trace := m.Explain(12)
	if len(trace) != 3 {
		t.Fatalf("want 3 trace entries, got %d", len(trace))
	}
	for i, want := range []impl.Action{impl.ActionAllow, impl.ActionLog, impl.ActionErrno} {
		if trace[i].Seq != i {
			t.Fatalf("trace %d seq want %d, got %d", i, i, trace[i].Seq)
		}
		if trace[i].Action != want {
			t.Fatalf("trace %d action want %v, got %v", i, want, trace[i].Action)
		}
	}
	if len(m.Explain(13)) != 0 {
		t.Fatalf("unknown syscall should explain empty")
	}
}

func TestStatsCountsActionsAndEvictsRing(t *testing.T) {
	m, err := impl.NewMatcher([]impl.ArgRule{
		{Syscall: 9, Index: 0, Mask: 0xff, Value: 7, Action: impl.ActionKill},
	})
	if err != nil {
		t.Fatalf("new matcher: %v", err)
	}
	m.Match(9, args6(0, 7))
	m.Match(9, args6(0, 7))
	m.Match(8, args6(0, 7))
	stats := m.Stats()
	if stats.Evaluations != 3 || stats.Matched != 2 {
		t.Fatalf("want eval 3 matched 2, got %+v", stats)
	}
	if stats.Killed != 2 || stats.Allowed != 1 {
		t.Fatalf("want killed 2 allowed 1, got %+v", stats)
	}

	ring, err := impl.NewMatcher(nil)
	if err != nil {
		t.Fatalf("new empty matcher: %v", err)
	}
	for i := 0; i < impl.StatsRingCapacity+4; i++ {
		ring.Match(77, args6(0, 1))
	}
	rs := ring.Stats()
	if rs.Evaluations != impl.StatsRingCapacity+4 {
		t.Fatalf("want %d evaluations, got %d", impl.StatsRingCapacity+4, rs.Evaluations)
	}
	if rs.Evicted != 4 {
		t.Fatalf("want 4 evicted events, got %d", rs.Evicted)
	}
	recent := ring.Recent(2)
	if len(recent) != 2 {
		t.Fatalf("want 2 recent events, got %d", len(recent))
	}
	if recent[1].Syscall != 77 || recent[0].Seq >= recent[1].Seq {
		t.Fatalf("recent events not in oldest-first order: %+v", recent)
	}
}

func TestConcurrentMatchAndReload(t *testing.T) {
	m, err := impl.NewMatcher([]impl.ArgRule{
		{Syscall: 20, Index: 0, Mask: 0xff, Value: 1, Action: impl.ActionLog},
	})
	if err != nil {
		t.Fatalf("new matcher: %v", err)
	}
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for round := 0; round < 50; round++ {
				m.Match(20, args6(0, 1))
				if round%10 == 0 {
					_, _ = m.Reload([]impl.ArgRule{
						{Syscall: 20, Index: 0, Mask: 0xff, Value: 1, Action: impl.ActionLog},
					})
				}
			}
		}(worker)
	}
	wg.Wait()
	if got := m.Epoch(); got < 8 {
		t.Fatalf("want at least 8 successful reloads, got epoch %d", got)
	}
	stats := m.Stats()
	if stats.Evaluations != 8*50 {
		t.Fatalf("want 400 evaluations, got %d", stats.Evaluations)
	}
	if stats.Matched != 8*50 {
		t.Fatalf("want 400 matches, got %d", stats.Matched)
	}
}

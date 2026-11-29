package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-a-05"
)

func totpCode(secret []byte, step int64, digits int) string {
	var message [8]byte
	binary.BigEndian.PutUint64(message[:], uint64(step))
	mac := hmac.New(sha1.New, secret)
	mac.Write(message[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (int(sum[offset])&0x7f)<<24 |
		int(sum[offset+1])<<16 |
		int(sum[offset+2])<<8 |
		int(sum[offset+3])
	modulus := 1
	for i := 0; i < digits; i++ {
		modulus *= 10
	}
	code := strconv.Itoa(value % modulus)
	for len(code) < digits {
		code = "0" + code
	}
	return code
}

func stepOf(now time.Time) int64 {
	return now.Unix() / 30
}

func newGuard() *impl.TimeStep {
	return impl.NewTimeStep(impl.GuardConfig{
		Period:      30 * time.Second,
		Digits:      6,
		MaxDrift:    2,
		WindowSteps: 8,
	})
}

func enrollAccount(t *testing.T, guard *impl.TimeStep, account string) impl.Generation {
	t.Helper()
	gen, err := guard.Enroll(account, time.Now())
	if err != nil {
		t.Fatalf("enroll %s: %v", account, err)
	}
	return gen
}

func TestEnrollCreatesGeneration(t *testing.T) {
	guard := newGuard()
	now := time.Now()
	gen, err := guard.Enroll("acct-enroll", now)
	if err != nil {
		t.Fatalf("enroll: %v", err)
	}
	if gen.Epoch != 1 {
		t.Fatalf("epoch want 1 got %d", gen.Epoch)
	}
	if len(gen.Secret) != 20 {
		t.Fatalf("secret want 20 bytes got %d", len(gen.Secret))
	}
	if !gen.CreatedAt.Equal(now) {
		t.Fatalf("created at want %v got %v", now, gen.CreatedAt)
	}
	if _, err := guard.Enroll("acct-enroll", now); !errors.Is(err, impl.ErrAlreadyEnrolled) {
		t.Fatalf("want ErrAlreadyEnrolled, got %v", err)
	}
	accounts := guard.Accounts()
	if len(accounts) != 1 || accounts[0] != "acct-enroll" {
		t.Fatalf("accounts want [acct-enroll] got %v", accounts)
	}
	if _, err := guard.Enroll("", now); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("want ErrInvalidInput, got %v", err)
	}
}

func TestVerifyAcceptsCurrentStep(t *testing.T) {
	guard := newGuard()
	gen := enrollAccount(t, guard, "acct-current")
	now := time.Now()
	step := stepOf(now)
	verdict, err := guard.Verify("acct-current", totpCode(gen.Secret, step, 6), now)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !verdict.Valid {
		t.Fatal("verdict must be valid")
	}
	if verdict.Step != step {
		t.Fatalf("step want %d got %d", step, verdict.Step)
	}
	if verdict.Drift != 0 {
		t.Fatalf("drift want 0 got %d", verdict.Drift)
	}
	if verdict.Generation != 1 {
		t.Fatalf("generation want 1 got %d", verdict.Generation)
	}
}

func TestVerifyRejectsWrongCode(t *testing.T) {
	guard := newGuard()
	gen := enrollAccount(t, guard, "acct-wrong")
	now := time.Now()
	good := totpCode(gen.Secret, stepOf(now), 6)
	mutated := []byte(good)
	if mutated[0] == '9' {
		mutated[0] = '0'
	} else {
		mutated[0] = mutated[0] + 1
	}
	if string(mutated) == good {
		t.Fatal("mutation must change the code")
	}
	if _, err := guard.Verify("acct-wrong", string(mutated), now); !errors.Is(err, impl.ErrCodeMismatch) {
		t.Fatalf("want ErrCodeMismatch, got %v", err)
	}
}

func TestVerifyRejectsUnknownAccount(t *testing.T) {
	guard := newGuard()
	if _, err := guard.Verify("acct-missing", "123456", time.Now()); !errors.Is(err, impl.ErrAccountUnknown) {
		t.Fatalf("want ErrAccountUnknown, got %v", err)
	}
}

func TestVerifyRejectsReplaySameStep(t *testing.T) {
	guard := newGuard()
	gen := enrollAccount(t, guard, "acct-replay")
	now := time.Now()
	code := totpCode(gen.Secret, stepOf(now), 6)
	if _, err := guard.Verify("acct-replay", code, now); err != nil {
		t.Fatalf("first verify: %v", err)
	}
	if _, err := guard.Verify("acct-replay", code, now); !errors.Is(err, impl.ErrCodeReplay) {
		t.Fatalf("want ErrCodeReplay, got %v", err)
	}
}

func TestVerifyAcceptsDriftWithinWindow(t *testing.T) {
	guard := newGuard()
	backward := enrollAccount(t, guard, "acct-back")
	now := time.Now()
	step := stepOf(now)
	verdict, err := guard.Verify("acct-back", totpCode(backward.Secret, step-1, 6), now)
	if err != nil {
		t.Fatalf("verify backward: %v", err)
	}
	if !verdict.Valid || verdict.Step != step-1 || verdict.Drift != -1 {
		t.Fatalf("backward verdict mismatch: %+v", verdict)
	}
	forward := enrollAccount(t, guard, "acct-fwd")
	ahead, err := guard.Verify("acct-fwd", totpCode(forward.Secret, step+1, 6), now)
	if err != nil {
		t.Fatalf("verify forward: %v", err)
	}
	if !ahead.Valid || ahead.Step != step+1 || ahead.Drift != 1 {
		t.Fatalf("forward verdict mismatch: %+v", ahead)
	}
}

func TestVerifyRejectsCodeOutsideDrift(t *testing.T) {
	guard := newGuard()
	gen := enrollAccount(t, guard, "acct-outside")
	now := time.Now()
	step := stepOf(now)
	if _, err := guard.Verify("acct-outside", totpCode(gen.Secret, step+3, 6), now); !errors.Is(err, impl.ErrCodeMismatch) {
		t.Fatalf("ahead want ErrCodeMismatch, got %v", err)
	}
	if _, err := guard.Verify("acct-outside", totpCode(gen.Secret, step-3, 6), now); !errors.Is(err, impl.ErrCodeMismatch) {
		t.Fatalf("behind want ErrCodeMismatch, got %v", err)
	}
}

func TestSetDriftUpdatesWindow(t *testing.T) {
	guard := newGuard()
	gen := enrollAccount(t, guard, "acct-drift")
	if err := guard.SetDrift("acct-drift", 1); err != nil {
		t.Fatalf("set drift: %v", err)
	}
	if got, ok := guard.Drift("acct-drift"); !ok || got != 1 {
		t.Fatalf("drift want 1 got %d ok=%v", got, ok)
	}
	now := time.Now()
	step := stepOf(now)
	verdict, err := guard.Verify("acct-drift", totpCode(gen.Secret, step+1, 6), now)
	if err != nil {
		t.Fatalf("verify within new window: %v", err)
	}
	if verdict.Drift != 1 {
		t.Fatalf("drift want 1 got %d", verdict.Drift)
	}
	if err := guard.SetDrift("acct-drift", 3); !errors.Is(err, impl.ErrInvalidDrift) {
		t.Fatalf("want ErrInvalidDrift, got %v", err)
	}
	if err := guard.SetDrift("acct-drift", -1); !errors.Is(err, impl.ErrInvalidDrift) {
		t.Fatalf("want ErrInvalidDrift for negative, got %v", err)
	}
	if err := guard.SetDrift("acct-missing", 1); !errors.Is(err, impl.ErrAccountUnknown) {
		t.Fatalf("want ErrAccountUnknown, got %v", err)
	}
}

func TestRotateSecretStartsFreshWindow(t *testing.T) {
	guard := newGuard()
	first := enrollAccount(t, guard, "acct-rotate")
	now := time.Now()
	step := stepOf(now)
	if _, err := guard.Verify("acct-rotate", totpCode(first.Secret, step, 6), now); err != nil {
		t.Fatalf("verify before rotate: %v", err)
	}
	second, err := guard.RotateSecret("acct-rotate")
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if second.Epoch != 2 {
		t.Fatalf("epoch want 2 got %d", second.Epoch)
	}
	if bytes.Equal(second.Secret, first.Secret) {
		t.Fatal("secret was not rotated")
	}
	if _, err := guard.Verify("acct-rotate", totpCode(first.Secret, step, 6), now); !errors.Is(err, impl.ErrCodeMismatch) {
		t.Fatalf("old secret want ErrCodeMismatch, got %v", err)
	}
	verdict, err := guard.Verify("acct-rotate", totpCode(second.Secret, step, 6), now)
	if err != nil {
		t.Fatalf("verify with new secret: %v", err)
	}
	if verdict.Generation != 2 {
		t.Fatalf("generation want 2 got %d", verdict.Generation)
	}
}

func TestRotateSecretRejectsUnknownAccount(t *testing.T) {
	guard := newGuard()
	if _, err := guard.RotateSecret("acct-missing"); !errors.Is(err, impl.ErrAccountUnknown) {
		t.Fatalf("want ErrAccountUnknown, got %v", err)
	}
}

func TestPruneRemovesExpiredSteps(t *testing.T) {
	guard := impl.NewTimeStep(impl.GuardConfig{Period: 30 * time.Second, Digits: 6, MaxDrift: 1, WindowSteps: 1})
	gen := enrollAccount(t, guard, "acct-prune")
	now := time.Now()
	step := stepOf(now)
	if _, err := guard.Verify("acct-prune", totpCode(gen.Secret, step, 6), now); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if got := guard.Prune(now); got != 0 {
		t.Fatalf("prune at same step want 0 got %d", got)
	}
	later := now.Add(2 * time.Minute)
	laterStep := stepOf(later)
	if _, err := guard.Verify("acct-prune", totpCode(gen.Secret, laterStep, 6), later); err != nil {
		t.Fatalf("verify later: %v", err)
	}
	if got := guard.Prune(later); got != 1 {
		t.Fatalf("prune later want 1 got %d", got)
	}
	steps := guard.UsedSteps("acct-prune")
	if len(steps) != 1 || steps[0] != laterStep {
		t.Fatalf("used steps want [%d] got %v", laterStep, steps)
	}
}

func TestUsedStepsSortedAscending(t *testing.T) {
	guard := newGuard()
	gen := enrollAccount(t, guard, "acct-used")
	now := time.Now()
	early := stepOf(now)
	if _, err := guard.Verify("acct-used", totpCode(gen.Secret, early, 6), now); err != nil {
		t.Fatalf("verify early: %v", err)
	}
	later := now.Add(3 * time.Minute)
	late := stepOf(later)
	if _, err := guard.Verify("acct-used", totpCode(gen.Secret, late, 6), later); err != nil {
		t.Fatalf("verify late: %v", err)
	}
	steps := guard.UsedSteps("acct-used")
	if len(steps) != 2 || steps[0] != early || steps[1] != late {
		t.Fatalf("used steps want [%d %d] got %v", early, late, steps)
	}
}

func TestSnapshotRestoreKeepsReplayState(t *testing.T) {
	guard := newGuard()
	gen := enrollAccount(t, guard, "acct-snap")
	now := time.Now()
	step := stepOf(now)
	code := totpCode(gen.Secret, step, 6)
	if _, err := guard.Verify("acct-snap", code, now); err != nil {
		t.Fatalf("verify: %v", err)
	}
	blob, err := guard.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newGuard()
	if err := restored.Restore(blob); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := restored.Verify("acct-snap", code, now); !errors.Is(err, impl.ErrCodeReplay) {
		t.Fatalf("want ErrCodeReplay after restore, got %v", err)
	}
	later := now.Add(time.Minute)
	if _, err := restored.Verify("acct-snap", totpCode(gen.Secret, stepOf(later), 6), later); err != nil {
		t.Fatalf("restored secret must stay usable, got %v", err)
	}
}

func TestConcurrentVerifySingleWinner(t *testing.T) {
	guard := newGuard()
	gen := enrollAccount(t, guard, "acct-race")
	now := time.Now()
	code := totpCode(gen.Secret, stepOf(now), 6)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = guard.Verify("acct-race", code, now)
		}(i)
	}
	wg.Wait()
	success := 0
	replayed := 0
	for _, err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrCodeReplay):
			replayed++
		}
	}
	if success != 1 || replayed != workers-1 {
		t.Fatalf("want 1 winner and %d replays, got success=%d replayed=%d errors=%v", workers-1, success, replayed, errs)
	}
}

func TestRestoreRejectsInvalidPayload(t *testing.T) {
	guard := newGuard()
	if err := guard.Restore([]byte("{")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("want ErrInvalidSnapshot, got %v", err)
	}
}

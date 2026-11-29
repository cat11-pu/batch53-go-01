package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-c-13"
)

func testConfig() impl.RingConfig {
	return impl.RingConfig{
		KeyTTL:             24 * time.Hour,
		MaxDecrypts:        100000,
		EarlyDataSkew:      10 * time.Second,
		OverlapGenerations: 2,
	}
}

func testBase() time.Time {
	return time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
}

func TestNewRingStartsWithSingleActiveGeneration(t *testing.T) {
	r := impl.NewRing(testConfig())
	gens := r.Generations()
	if len(gens) != 1 {
		t.Fatalf("want 1 generation, got %d", len(gens))
	}
	if r.ActiveKeyID() == "" {
		t.Fatal("active key id is empty")
	}
	if gens[0].ID != r.ActiveKeyID() {
		t.Fatalf("generation %q is not active %q", gens[0].ID, r.ActiveKeyID())
	}
	if gens[0].Retired {
		t.Fatal("initial generation reported retired")
	}
}

func TestEncryptUsesActiveGeneration(t *testing.T) {
	r := impl.NewRing(testConfig())
	base := testBase()
	tk, err := r.Encrypt([]byte("session-material"), base)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if tk.KeyID != r.ActiveKeyID() {
		t.Fatalf("ticket key %q, active %q", tk.KeyID, r.ActiveKeyID())
	}
	if !tk.IssuedAt.Equal(base) {
		t.Fatalf("want issued at %v, got %v", base, tk.IssuedAt)
	}
	if tk.EarlyData {
		t.Fatal("freshly sealed ticket marked as early data")
	}
}

func TestEncryptRejectsEmptyPayload(t *testing.T) {
	r := impl.NewRing(testConfig())
	if _, err := r.Encrypt(nil, testBase()); !errors.Is(err, impl.ErrEmptyPlaintext) {
		t.Fatalf("want ErrEmptyPlaintext, got %v", err)
	}
	if _, err := r.Encrypt([]byte{}, testBase()); !errors.Is(err, impl.ErrEmptyPlaintext) {
		t.Fatalf("want ErrEmptyPlaintext for empty slice, got %v", err)
	}
}

func TestDecryptRoundTrip(t *testing.T) {
	r := impl.NewRing(testConfig())
	base := testBase()
	plain := []byte("ticket-payload-42")
	tk, err := r.Encrypt(plain, base)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	got, err := r.Decrypt(tk, base.Add(time.Minute))
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if string(got) != string(plain) {
		t.Fatalf("want %q, got %q", plain, got)
	}
}

func TestDecryptUnknownKeyRejected(t *testing.T) {
	r := impl.NewRing(testConfig())
	stray := impl.SealedTicket{KeyID: impl.KeyID("ghost-generation"), Payload: []byte("x"), IssuedAt: testBase()}
	if _, err := r.Decrypt(stray, testBase()); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("want ErrKeyUnknown, got %v", err)
	}
}

func TestDecryptAfterRotateWithinOverlap(t *testing.T) {
	r := impl.NewRing(testConfig())
	base := testBase()
	tk, err := r.Encrypt([]byte("issued-before-rotate"), base)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	oldActive := r.ActiveKeyID()
	newID, err := r.Rotate(base.Add(time.Minute))
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if newID == oldActive {
		t.Fatalf("rotate reused generation %q", oldActive)
	}
	if r.ActiveKeyID() != newID {
		t.Fatalf("active %q, want %q", r.ActiveKeyID(), newID)
	}
	got, err := r.Decrypt(tk, base.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("decrypt after rotate: %v", err)
	}
	if string(got) != "issued-before-rotate" {
		t.Fatalf("payload mismatch: %q", got)
	}
}

func TestRotateAddsNewestActiveGeneration(t *testing.T) {
	r := impl.NewRing(testConfig())
	base := testBase()
	oldID := r.ActiveKeyID()
	newID, err := r.Rotate(base)
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	gens := r.Generations()
	if len(gens) != 2 {
		t.Fatalf("want 2 generations, got %d", len(gens))
	}
	if gens[0].ID != oldID {
		t.Fatalf("oldest generation %q, want %q", gens[0].ID, oldID)
	}
	if gens[1].ID != newID {
		t.Fatalf("newest generation %q, want %q", gens[1].ID, newID)
	}
	if gens[1].Retired {
		t.Fatal("new generation marked retired")
	}
	if !gens[1].IssuedAt.Equal(base) {
		t.Fatalf("new generation issued at %v, want %v", gens[1].IssuedAt, base)
	}
}

func TestDecryptExpiredGenerationRejected(t *testing.T) {
	r := impl.NewRing(testConfig())
	base := testBase()
	tk, err := r.Encrypt([]byte("stale"), base)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if _, err := r.Decrypt(tk, base.Add(24*time.Hour+time.Second)); !errors.Is(err, impl.ErrTicketTooOld) {
		t.Fatalf("want ErrTicketTooOld, got %v", err)
	}
}

func TestRetireActiveKeyRejected(t *testing.T) {
	r := impl.NewRing(testConfig())
	base := testBase()
	tk, err := r.Encrypt([]byte("still-live"), base)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	oldID := tk.KeyID
	newID, err := r.Rotate(base.Add(time.Minute))
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if r.Retire(newID) {
		t.Fatal("active generation must not be retired directly")
	}
	if r.IsRetired(newID) {
		t.Fatal("active generation reported retired")
	}
	if !r.Retire(oldID) {
		t.Fatalf("retire %q after rotate reported failure", oldID)
	}
	if !r.IsRetired(oldID) {
		t.Fatal("old generation not reported as retired")
	}
	if r.IsRetired(newID) {
		t.Fatal("retiring the old generation also retired the active one")
	}
}

func TestRetireUnknownKeyReturnsFalse(t *testing.T) {
	r := impl.NewRing(testConfig())
	base := testBase()
	tk, err := r.Encrypt([]byte("survivor"), base)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if _, err := r.Rotate(base.Add(time.Minute)); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if r.Retire(impl.KeyID("does-not-exist")) {
		t.Fatal("retiring an unknown generation reported success")
	}
	if _, err := r.Decrypt(tk, base.Add(2*time.Minute)); err != nil {
		t.Fatalf("unknown retire disturbed the live generation: %v", err)
	}
}

func TestDecryptRejectsRetiredGeneration(t *testing.T) {
	r := impl.NewRing(testConfig())
	base := testBase()
	tk, err := r.Encrypt([]byte("old-generation"), base)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	oldID := tk.KeyID
	if _, err := r.Rotate(base.Add(time.Minute)); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if !r.Retire(oldID) {
		t.Fatalf("retire %q reported failure", oldID)
	}
	if !r.IsRetired(oldID) {
		t.Fatal("retired generation not reported as retired")
	}
	if _, err := r.Decrypt(tk, base.Add(2*time.Minute)); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("want ErrKeyRetired, got %v", err)
	}
}

func TestAllowEarlyDataBeyondSkewRejected(t *testing.T) {
	r := impl.NewRing(testConfig())
	base := testBase()
	tk, err := r.Encrypt([]byte("zero-rtt"), base)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	tk.EarlyData = true
	if r.AllowEarlyData(tk, base.Add(10*time.Second+time.Millisecond)) {
		t.Fatal("early data accepted beyond skew window")
	}
}

func TestEarlyDataDeniedAllowsOneRTTRecovery(t *testing.T) {
	r := impl.NewRing(testConfig())
	base := testBase()
	tk, err := r.Encrypt([]byte("resume-me"), base)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	tk.EarlyData = true
	if r.AllowEarlyData(tk, base.Add(30*time.Second)) {
		t.Fatal("stale early data accepted")
	}
	got, err := r.Decrypt(tk, base.Add(30*time.Second))
	if err != nil {
		t.Fatalf("full handshake decrypt: %v", err)
	}
	if string(got) != "resume-me" {
		t.Fatalf("payload mismatch: %q", got)
	}
}

func TestSnapshotRestoreKeepsTicketsDecryptable(t *testing.T) {
	r := impl.NewRing(testConfig())
	base := testBase()
	tk, err := r.Encrypt([]byte("carry-over"), base)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if _, err := r.Rotate(base.Add(time.Minute)); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	state, err := r.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := impl.NewRing(testConfig())
	if err := restored.Restore(state); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if restored.ActiveKeyID() != r.ActiveKeyID() {
		t.Fatalf("restored active %q, want %q", restored.ActiveKeyID(), r.ActiveKeyID())
	}
	got, err := restored.Decrypt(tk, base.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("decrypt on restored ring: %v", err)
	}
	if string(got) != "carry-over" {
		t.Fatalf("payload mismatch: %q", got)
	}
}

func TestConcurrentEncryptDecryptAndSnapshot(t *testing.T) {
	r := impl.NewRing(testConfig())
	base := testBase()
	const workers = 8
	const rounds = 10
	var mu sync.Mutex
	var failures []error
	fail := func(err error) {
		mu.Lock()
		failures = append(failures, err)
		mu.Unlock()
	}
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < rounds; j++ {
				tk, err := r.Encrypt([]byte("concurrent-payload"), base)
				if err != nil {
					fail(err)
					continue
				}
				got, err := r.Decrypt(tk, base.Add(time.Minute))
				if err != nil {
					fail(err)
					continue
				}
				if string(got) != "concurrent-payload" {
					fail(errors.New("payload mismatch under concurrency"))
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < rounds; j++ {
			st, err := r.Snapshot()
			if err != nil {
				fail(err)
				continue
			}
			if len(st.Generations) == 0 {
				fail(errors.New("snapshot lost all generations"))
			}
		}
	}()
	wg.Wait()
	for _, err := range failures {
		t.Fatalf("concurrent pass: %v", err)
	}
}

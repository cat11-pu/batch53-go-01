package task

import (
	"bytes"
	"errors"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-d-30"
)

var bootNow = time.Date(2026, 3, 4, 11, 0, 0, 0, time.UTC)

func newMachine(clock func() time.Time) *impl.Machine {
	return impl.NewMachine(impl.Config{MaxAllowList: 8, Now: clock})
}

func frozenMachine() *impl.Machine {
	return newMachine(func() time.Time { return bootNow })
}

func key(name, data string) impl.VarKey {
	return impl.VarKey{Name: name, Data: []byte(data), Attributes: 7}
}

func kekProof() []impl.Proof {
	return []impl.Proof{{Kind: "kek-auth", Value: "aead-1"}}
}

func deployProofs() []impl.Proof {
	return []impl.Proof{
		{Kind: "db-sign", Value: "sig-db"},
		{Kind: "policy-sign", Value: "sig-policy"},
	}
}

func TestInitialStateDisabled(t *testing.T) {
	m := frozenMachine()
	stage, err := m.State()
	if err != nil {
		t.Fatalf("state: want nil error, got %v", err)
	}
	if stage != impl.StageDisabled {
		t.Fatalf("want StageDisabled, got %v", stage)
	}
}

func TestAdvanceRequiresPlatformKey(t *testing.T) {
	m := frozenMachine()
	if err := m.Advance(impl.StageSetup, nil); !errors.Is(err, impl.ErrKeysIncomplete) {
		t.Fatalf("want ErrKeysIncomplete, got %v", err)
	}
}

func TestAdvanceToSetupWithPlatformKey(t *testing.T) {
	m := frozenMachine()
	if err := m.Enroll(key("PK", "pk-A")); err != nil {
		t.Fatalf("enroll pk: %v", err)
	}
	if err := m.Advance(impl.StageSetup, nil); err != nil {
		t.Fatalf("advance setup: want nil error, got %v", err)
	}
	stage, err := m.State()
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if stage != impl.StageSetup {
		t.Fatalf("want StageSetup, got %v", stage)
	}
}

func TestAdvanceSkipsStageRejected(t *testing.T) {
	m := frozenMachine()
	if err := m.Advance(impl.StageUser, kekProof()); !errors.Is(err, impl.ErrIllegalTransition) {
		t.Fatalf("want ErrIllegalTransition, got %v", err)
	}
}

func TestAdvanceSameStageIdempotent(t *testing.T) {
	m := frozenMachine()
	if err := m.Enroll(key("PK", "pk-A")); err != nil {
		t.Fatalf("enroll pk: %v", err)
	}
	if err := m.Advance(impl.StageSetup, nil); err != nil {
		t.Fatalf("advance setup: %v", err)
	}
	if err := m.Advance(impl.StageSetup, nil); err != nil {
		t.Fatalf("repeat advance: %v", err)
	}
	stage, count := m.Profile()
	if stage != impl.StageSetup || count != 1 {
		t.Fatalf("want profile (StageSetup,1), got (%v,%d)", stage, count)
	}
}

func TestAdvanceDeployRequiresDBKey(t *testing.T) {
	m := frozenMachine()
	if err := m.Enroll(key("PK", "pk-A")); err != nil {
		t.Fatalf("enroll pk: %v", err)
	}
	if err := m.Enroll(key("KEK", "kek-A")); err != nil {
		t.Fatalf("enroll kek: %v", err)
	}
	if err := m.Advance(impl.StageSetup, nil); err != nil {
		t.Fatalf("advance setup: %v", err)
	}
	if err := m.Advance(impl.StageUser, kekProof()); err != nil {
		t.Fatalf("advance user: %v", err)
	}
	if err := m.Advance(impl.StageDeploy, deployProofs()); !errors.Is(err, impl.ErrKeysIncomplete) {
		t.Fatalf("want ErrKeysIncomplete, got %v", err)
	}
}

func TestAdvanceDeployRequiresProofs(t *testing.T) {
	m := frozenMachine()
	for _, k := range []impl.VarKey{key("PK", "pk-A"), key("KEK", "kek-A"), key("db", "db-A")} {
		if err := m.Enroll(k); err != nil {
			t.Fatalf("enroll %s: %v", k.Name, err)
		}
	}
	if err := m.Advance(impl.StageSetup, nil); err != nil {
		t.Fatalf("advance setup: %v", err)
	}
	if err := m.Advance(impl.StageUser, kekProof()); err != nil {
		t.Fatalf("advance user: %v", err)
	}
	if err := m.Advance(impl.StageDeploy, nil); !errors.Is(err, impl.ErrStaleProof) {
		t.Fatalf("want ErrStaleProof, got %v", err)
	}
}

func TestAdvanceToUserRequiresKEK(t *testing.T) {
	m := frozenMachine()
	if err := m.Enroll(key("PK", "pk-A")); err != nil {
		t.Fatalf("enroll pk: %v", err)
	}
	if err := m.Advance(impl.StageSetup, nil); err != nil {
		t.Fatalf("advance setup: %v", err)
	}
	if err := m.Advance(impl.StageUser, kekProof()); !errors.Is(err, impl.ErrKeysIncomplete) {
		t.Fatalf("want ErrKeysIncomplete, got %v", err)
	}
}

func TestEnrollOutsideSetupRejected(t *testing.T) {
	m := frozenMachine()
	if err := m.Enroll(key("PK", "pk-A")); err != nil {
		t.Fatalf("enroll pk: %v", err)
	}
	if err := m.Enroll(key("KEK", "kek-A")); err != nil {
		t.Fatalf("enroll kek: %v", err)
	}
	if err := m.Advance(impl.StageSetup, nil); err != nil {
		t.Fatalf("advance setup: %v", err)
	}
	if err := m.Advance(impl.StageUser, kekProof()); err != nil {
		t.Fatalf("advance user: %v", err)
	}
	if err := m.Enroll(key("db", "db-A")); !errors.Is(err, impl.ErrIllegalTransition) {
		t.Fatalf("want ErrIllegalTransition, got %v", err)
	}
}

func TestEnrollRespectsAllowListLimit(t *testing.T) {
	m2 := impl.NewMachine(impl.Config{MaxAllowList: 2, Now: func() time.Time { return bootNow }})
	if err := m2.Enroll(key("PK", "pk-A")); err != nil {
		t.Fatalf("enroll pk: %v", err)
	}
	if err := m2.Enroll(key("KEK", "kek-A")); err != nil {
		t.Fatalf("enroll kek: %v", err)
	}
	if err := m2.Enroll(key("db", "db-A")); !errors.Is(err, impl.ErrAllowListFull) {
		t.Fatalf("want ErrAllowListFull, got %v", err)
	}
}

func TestEnrollDuplicatePlatformKeyRejected(t *testing.T) {
	m := frozenMachine()
	if err := m.Enroll(key("PK", "pk-A")); err != nil {
		t.Fatalf("enroll pk: %v", err)
	}
	if err := m.Enroll(key("PK", "pk-B")); !errors.Is(err, impl.ErrBadOrder) {
		t.Fatalf("want ErrBadOrder, got %v", err)
	}
}

func TestResetWithValidTicket(t *testing.T) {
	m := frozenMachine()
	if err := m.Enroll(key("PK", "pk-A")); err != nil {
		t.Fatalf("enroll pk: %v", err)
	}
	if err := m.Advance(impl.StageSetup, nil); err != nil {
		t.Fatalf("advance setup: %v", err)
	}
	ticket, err := m.Ticket(time.Minute)
	if err != nil {
		t.Fatalf("ticket: %v", err)
	}
	if ticket.ID != "tkt-1" || ticket.Stage != impl.StageSetup {
		t.Fatalf("unexpected ticket: %+v", ticket)
	}
	if err := m.Reset(ticket); err != nil {
		t.Fatalf("reset: want nil error, got %v", err)
	}
	stage, err := m.State()
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if stage != impl.StageDisabled {
		t.Fatalf("want StageDisabled after reset, got %v", stage)
	}
}

func TestResetExpiredTicketRejected(t *testing.T) {
	clock := bootNow
	m := newMachine(func() time.Time { return clock })
	if err := m.Enroll(key("PK", "pk-A")); err != nil {
		t.Fatalf("enroll pk: %v", err)
	}
	if err := m.Advance(impl.StageSetup, nil); err != nil {
		t.Fatalf("advance setup: %v", err)
	}
	ticket, err := m.Ticket(time.Minute)
	if err != nil {
		t.Fatalf("ticket: %v", err)
	}
	clock = bootNow.Add(2 * time.Minute)
	if err := m.Reset(ticket); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("want ErrTicketExpired, got %v", err)
	}
	stage, err := m.State()
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if stage != impl.StageSetup {
		t.Fatalf("state must stay Setup, got %v", stage)
	}
}

func TestReconcileReportsDrift(t *testing.T) {
	m := frozenMachine()
	if err := m.Enroll(key("PK", "pk-A")); err != nil {
		t.Fatalf("enroll pk: %v", err)
	}
	drifts := m.Reconcile([]impl.VarState{{Name: "PK", Data: []byte("pk-X"), Attributes: 7}})
	if len(drifts) != 1 {
		t.Fatalf("want 1 drift, got %d", len(drifts))
	}
	if drifts[0].Name != "PK" || !bytes.Equal(drifts[0].Want, []byte("pk-A")) || !bytes.Equal(drifts[0].Got, []byte("pk-X")) {
		t.Fatalf("unexpected drift: %+v", drifts[0])
	}
	stage, err := m.State()
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if stage != impl.StageDisabled {
		t.Fatalf("reconcile must not change stage, got %v", stage)
	}
}

func TestExplainDeployGates(t *testing.T) {
	m := frozenMachine()
	for _, k := range []impl.VarKey{key("PK", "pk-A"), key("KEK", "kek-A"), key("db", "db-A")} {
		if err := m.Enroll(k); err != nil {
			t.Fatalf("enroll %s: %v", k.Name, err)
		}
	}
	gates := m.Explain(impl.StageDeploy)
	if len(gates) != 3 {
		t.Fatalf("want 3 gates, got %d", len(gates))
	}
	want := []string{"PK", "KEK", "db"}
	for i, name := range want {
		if gates[i].Name != name {
			t.Fatalf("gate %d want %s, got %s", i, name, gates[i].Name)
		}
		if !gates[i].Satisfied || gates[i].Stage != impl.StageDeploy {
			t.Fatalf("gate %d not satisfied: %+v", i, gates[i])
		}
	}
}

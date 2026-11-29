package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch53-go-safety-a-03"
)

func meshRoot() impl.CertRef {
	return impl.CertRef{Fingerprint: "fp-ca-a", Subject: "CN=Mesh Root CA", Issuer: "CN=Mesh Root CA"}
}

func legacyRoot() impl.CertRef {
	return impl.CertRef{Fingerprint: "fp-ca-b", Subject: "CN=Legacy CA", Issuer: "CN=Legacy CA"}
}

func nodeLeaf() impl.CertRef {
	return impl.CertRef{Fingerprint: "fp-leaf-1", Subject: "CN=node-1.mesh.internal", Issuer: "CN=Mesh Root CA"}
}

func newRotator() *impl.TrustGeneration {
	return impl.NewTrustGeneration(impl.RotatorConfig{MaxCertsPerBundle: 4, MaxChainLen: 3, MaxConns: 4})
}

func TestStageCreatesPendingGeneration(t *testing.T) {
	rotator := newRotator()
	gen, err := rotator.Stage([]impl.CertRef{meshRoot()})
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	if gen.ID != "gen-000001" {
		t.Fatalf("id want gen-000001 got %q", gen.ID)
	}
	if gen.Number != 1 {
		t.Fatalf("number want 1 got %d", gen.Number)
	}
	if gen.Status != impl.GenPending {
		t.Fatalf("status want %q got %q", impl.GenPending, gen.Status)
	}
	if len(gen.Certs) != 1 || gen.Certs[0].Fingerprint != "fp-ca-a" {
		t.Fatalf("certs not copied: %+v", gen.Certs)
	}
	states := rotator.Generations()
	if len(states) != 1 || states[0].Status != impl.GenPending {
		t.Fatalf("generations: %+v", states)
	}
}

func TestStageRejectsEmptyBundle(t *testing.T) {
	rotator := newRotator()
	if _, err := rotator.Stage(nil); !errors.Is(err, impl.ErrBundleEmpty) {
		t.Fatalf("want ErrBundleEmpty, got %v", err)
	}
	if _, err := rotator.Stage([]impl.CertRef{}); !errors.Is(err, impl.ErrBundleEmpty) {
		t.Fatalf("want ErrBundleEmpty for empty slice, got %v", err)
	}
}

func TestStageRejectsDuplicateCert(t *testing.T) {
	rotator := newRotator()
	bundle := []impl.CertRef{meshRoot(), {Fingerprint: "fp-ca-a", Subject: "CN=Mesh Root CA Old", Issuer: "CN=Mesh Root CA Old"}}
	if _, err := rotator.Stage(bundle); !errors.Is(err, impl.ErrDuplicateCert) {
		t.Fatalf("want ErrDuplicateCert, got %v", err)
	}
	if got := len(rotator.Generations()); got != 0 {
		t.Fatalf("rejected bundle left %d generations", got)
	}
}

func TestGenerationIDsMonotonic(t *testing.T) {
	rotator := newRotator()
	first, err := rotator.Stage([]impl.CertRef{meshRoot()})
	if err != nil {
		t.Fatalf("stage first: %v", err)
	}
	second, err := rotator.Stage([]impl.CertRef{legacyRoot()})
	if err != nil {
		t.Fatalf("stage second: %v", err)
	}
	third, err := rotator.Stage([]impl.CertRef{meshRoot()})
	if err != nil {
		t.Fatalf("stage third: %v", err)
	}
	if first.ID != "gen-000001" || second.ID != "gen-000002" || third.ID != "gen-000003" {
		t.Fatalf("ids want gen-000001..gen-000003, got %q %q %q", first.ID, second.ID, third.ID)
	}
	states := rotator.Generations()
	if len(states) != 3 {
		t.Fatalf("want 3 generations got %d", len(states))
	}
	for i, want := range []int{1, 2, 3} {
		if states[i].Number != want {
			t.Fatalf("state %d number want %d got %d", i, want, states[i].Number)
		}
	}
}

func TestActivateSwitchesActiveGeneration(t *testing.T) {
	rotator := newRotator()
	first, err := rotator.Stage([]impl.CertRef{meshRoot()})
	if err != nil {
		t.Fatalf("stage first: %v", err)
	}
	second, err := rotator.Stage([]impl.CertRef{legacyRoot()})
	if err != nil {
		t.Fatalf("stage second: %v", err)
	}
	if err := rotator.Activate(first.ID); err != nil {
		t.Fatalf("activate first: %v", err)
	}
	if got, ok := rotator.ActiveGeneration(); !ok || got != first.ID {
		t.Fatalf("active want %q got %q ok=%v", first.ID, got, ok)
	}
	if state, ok := rotator.Generation(first.ID); !ok || state.Status != impl.GenActive {
		t.Fatalf("first want active got %v ok=%v", state.Status, ok)
	}
	if err := rotator.Activate(second.ID); err != nil {
		t.Fatalf("activate second: %v", err)
	}
	if got, ok := rotator.ActiveGeneration(); !ok || got != second.ID {
		t.Fatalf("active want %q got %q ok=%v", second.ID, got, ok)
	}
	old, _ := rotator.Generation(first.ID)
	if old.Status != impl.GenDraining {
		t.Fatalf("previous generation want draining got %q", old.Status)
	}
	cur, _ := rotator.Generation(second.ID)
	if cur.Status != impl.GenActive {
		t.Fatalf("new generation want active got %q", cur.Status)
	}
}

func TestActivateRetiredGenerationRejected(t *testing.T) {
	rotator := newRotator()
	gen, err := rotator.Stage([]impl.CertRef{meshRoot()})
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	if err := rotator.Activate(gen.ID); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if err := rotator.Drain(gen.ID, time.Now()); err != nil {
		t.Fatalf("drain: %v", err)
	}
	if err := rotator.Retire(gen.ID); err != nil {
		t.Fatalf("retire: %v", err)
	}
	if err := rotator.Activate(gen.ID); !errors.Is(err, impl.ErrRollbackForbidden) {
		t.Fatalf("want ErrRollbackForbidden, got %v", err)
	}
	if state, _ := rotator.Generation(gen.ID); state.Status != impl.GenRetired {
		t.Fatalf("status want retired got %q", state.Status)
	}
}

func TestActivateUnknownGenerationRejected(t *testing.T) {
	rotator := newRotator()
	if err := rotator.Activate("gen-404404"); !errors.Is(err, impl.ErrGenerationUnknown) {
		t.Fatalf("want ErrGenerationUnknown, got %v", err)
	}
}

func TestDrainStateTransitions(t *testing.T) {
	rotator := newRotator()
	gen, err := rotator.Stage([]impl.CertRef{meshRoot()})
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	if err := rotator.Drain(gen.ID, time.Now().Add(time.Minute)); !errors.Is(err, impl.ErrInvalidTransition) {
		t.Fatalf("drain pending want ErrInvalidTransition, got %v", err)
	}
	if err := rotator.Activate(gen.ID); err != nil {
		t.Fatalf("activate: %v", err)
	}
	deadline := time.Now().Add(2 * time.Minute)
	if err := rotator.Drain(gen.ID, deadline); err != nil {
		t.Fatalf("drain active: %v", err)
	}
	state, _ := rotator.Generation(gen.ID)
	if state.Status != impl.GenDraining {
		t.Fatalf("status want draining got %q", state.Status)
	}
	if !state.DrainDeadline.Equal(deadline) {
		t.Fatalf("deadline want %v got %v", deadline, state.DrainDeadline)
	}
	if err := rotator.Drain(gen.ID, time.Now()); !errors.Is(err, impl.ErrInvalidTransition) {
		t.Fatalf("drain twice want ErrInvalidTransition, got %v", err)
	}
}

func TestRetireRequiresNoInFlight(t *testing.T) {
	rotator := newRotator()
	gen, err := rotator.Stage([]impl.CertRef{meshRoot()})
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	if err := rotator.Activate(gen.ID); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if err := rotator.Drain(gen.ID, time.Now().Add(time.Minute)); err != nil {
		t.Fatalf("drain: %v", err)
	}
	if err := rotator.AttachConn(gen.ID); err != nil {
		t.Fatalf("attach: %v", err)
	}
	if state, _ := rotator.Generation(gen.ID); state.InFlight != 1 {
		t.Fatalf("in flight want 1 got %d", state.InFlight)
	}
	if err := rotator.Retire(gen.ID); !errors.Is(err, impl.ErrInFlightDrain) {
		t.Fatalf("want ErrInFlightDrain, got %v", err)
	}
	if err := rotator.DetachConn(gen.ID); err != nil {
		t.Fatalf("detach: %v", err)
	}
	if err := rotator.Retire(gen.ID); err != nil {
		t.Fatalf("retire: %v", err)
	}
	if state, _ := rotator.Generation(gen.ID); state.Status != impl.GenRetired {
		t.Fatalf("status want retired got %q", state.Status)
	}
	if _, err := rotator.CheckPeer(gen.ID, []impl.CertRef{nodeLeaf(), meshRoot()}); !errors.Is(err, impl.ErrGenerationNotActive) {
		t.Fatalf("check retired want ErrGenerationNotActive, got %v", err)
	}
	if err := rotator.AttachConn(gen.ID); !errors.Is(err, impl.ErrGenerationNotActive) {
		t.Fatalf("attach retired want ErrGenerationNotActive, got %v", err)
	}
}

func TestCheckPeerAcceptsTrustedChain(t *testing.T) {
	rotator := newRotator()
	gen, err := rotator.Stage([]impl.CertRef{meshRoot()})
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	if err := rotator.Activate(gen.ID); err != nil {
		t.Fatalf("activate: %v", err)
	}
	identity, err := rotator.CheckPeer(gen.ID, []impl.CertRef{nodeLeaf(), meshRoot()})
	if err != nil {
		t.Fatalf("check peer: %v", err)
	}
	if identity.GenerationID != gen.ID {
		t.Fatalf("generation want %q got %q", gen.ID, identity.GenerationID)
	}
	if identity.LeafSubject != "CN=node-1.mesh.internal" || identity.LeafFingerprint != "fp-leaf-1" {
		t.Fatalf("identity mismatch: %+v", identity)
	}
	if identity.AnchorFingerprint != "fp-ca-a" {
		t.Fatalf("anchor want fp-ca-a got %q", identity.AnchorFingerprint)
	}
}

func TestCheckPeerRejectsUntrustedAnchor(t *testing.T) {
	rotator := newRotator()
	gen, err := rotator.Stage([]impl.CertRef{meshRoot()})
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	if err := rotator.Activate(gen.ID); err != nil {
		t.Fatalf("activate: %v", err)
	}
	foreign := impl.CertRef{Fingerprint: "fp-leaf-2", Subject: "CN=node-2.mesh.internal", Issuer: "CN=Legacy CA"}
	if _, err := rotator.CheckPeer(gen.ID, []impl.CertRef{foreign, legacyRoot()}); !errors.Is(err, impl.ErrUntrustedAnchor) {
		t.Fatalf("want ErrUntrustedAnchor, got %v", err)
	}
}

func TestCheckPeerRejectsBrokenChain(t *testing.T) {
	rotator := newRotator()
	gen, err := rotator.Stage([]impl.CertRef{meshRoot()})
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	if err := rotator.Activate(gen.ID); err != nil {
		t.Fatalf("activate: %v", err)
	}
	orphan := impl.CertRef{Fingerprint: "fp-leaf-3", Subject: "CN=node-3.mesh.internal", Issuer: "CN=Unknown CA"}
	if _, err := rotator.CheckPeer(gen.ID, []impl.CertRef{orphan, meshRoot()}); !errors.Is(err, impl.ErrChainBroken) {
		t.Fatalf("want ErrChainBroken, got %v", err)
	}
}

func TestCheckPeerRejectsBadChainLength(t *testing.T) {
	rotator := newRotator()
	gen, err := rotator.Stage([]impl.CertRef{meshRoot()})
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	if err := rotator.Activate(gen.ID); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if _, err := rotator.CheckPeer(gen.ID, []impl.CertRef{meshRoot()}); !errors.Is(err, impl.ErrChainTooShort) {
		t.Fatalf("want ErrChainTooShort, got %v", err)
	}
	long := []impl.CertRef{
		nodeLeaf(),
		{Fingerprint: "fp-int-1", Subject: "CN=Mesh Intermediate 1", Issuer: "CN=Mesh Intermediate 2"},
		{Fingerprint: "fp-int-2", Subject: "CN=Mesh Intermediate 2", Issuer: "CN=Mesh Root CA"},
		meshRoot(),
	}
	if _, err := rotator.CheckPeer(gen.ID, long); !errors.Is(err, impl.ErrChainTooLong) {
		t.Fatalf("want ErrChainTooLong, got %v", err)
	}
}

func TestActivateRejectsThirdLiveGeneration(t *testing.T) {
	rotator := newRotator()
	first, err := rotator.Stage([]impl.CertRef{meshRoot()})
	if err != nil {
		t.Fatalf("stage first: %v", err)
	}
	second, err := rotator.Stage([]impl.CertRef{legacyRoot()})
	if err != nil {
		t.Fatalf("stage second: %v", err)
	}
	third, err := rotator.Stage([]impl.CertRef{meshRoot()})
	if err != nil {
		t.Fatalf("stage third: %v", err)
	}
	if err := rotator.Activate(first.ID); err != nil {
		t.Fatalf("activate first: %v", err)
	}
	if err := rotator.Activate(second.ID); err != nil {
		t.Fatalf("activate second: %v", err)
	}
	if err := rotator.Activate(third.ID); !errors.Is(err, impl.ErrTooManyGenerations) {
		t.Fatalf("want ErrTooManyGenerations, got %v", err)
	}
	if state, ok := rotator.Generation(third.ID); !ok || state.Status != impl.GenPending {
		t.Fatalf("rejected generation want pending got %v ok=%v", state.Status, ok)
	}
}

func TestSnapshotRestoreKeepsGenerationStates(t *testing.T) {
	rotator := newRotator()
	first, err := rotator.Stage([]impl.CertRef{meshRoot()})
	if err != nil {
		t.Fatalf("stage first: %v", err)
	}
	second, err := rotator.Stage([]impl.CertRef{legacyRoot()})
	if err != nil {
		t.Fatalf("stage second: %v", err)
	}
	if err := rotator.Activate(first.ID); err != nil {
		t.Fatalf("activate first: %v", err)
	}
	if err := rotator.Activate(second.ID); err != nil {
		t.Fatalf("activate second: %v", err)
	}
	blob, err := rotator.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newRotator()
	if err := restored.Restore(blob); err != nil {
		t.Fatalf("restore: %v", err)
	}
	old, ok := restored.Generation(first.ID)
	if !ok || old.Status != impl.GenDraining {
		t.Fatalf("restored old generation want draining got %v ok=%v", old.Status, ok)
	}
	cur, ok := restored.Generation(second.ID)
	if !ok || cur.Status != impl.GenActive {
		t.Fatalf("restored active generation want active got %v ok=%v", cur.Status, ok)
	}
	if got, ok := restored.ActiveGeneration(); !ok || got != second.ID {
		t.Fatalf("active want %q got %q ok=%v", second.ID, got, ok)
	}
	next, err := restored.Stage([]impl.CertRef{meshRoot()})
	if err != nil {
		t.Fatalf("stage after restore: %v", err)
	}
	if next.ID != "gen-000003" {
		t.Fatalf("next id want gen-000003 got %q", next.ID)
	}
}

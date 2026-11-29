package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-a-03"
)

func chargeCfg() impl.ChargeConfig {
	return impl.ChargeConfig{MaxSkills: 8}
}

func chargeSpec(max int, recharge int64, group impl.GroupID, cooldown int64) impl.ChargeSpec {
	return impl.ChargeSpec{Max: max, RechargeMS: recharge, Group: group, CooldownMS: cooldown}
}

func registerOK(t *testing.T, b *impl.ChargeBook, skill impl.SkillID, spec impl.ChargeSpec) {
	t.Helper()
	if err := b.Register(skill, spec); err != nil {
		t.Fatalf("register %q: %v", skill, err)
	}
}

func TestRegisterStartsFull(t *testing.T) {
	b := impl.NewChargeBook(chargeCfg())
	registerOK(t, b, "fireball", chargeSpec(3, 1000, "", 0))
	if got := b.Charges("fireball"); got != 3 {
		t.Fatalf("charges = %d, want a full 3", got)
	}
	if at, ok := b.NextRecharge("fireball"); ok {
		t.Fatalf("full skill reports a pending recharge at %d", at)
	}
	if got := b.Skills(); len(got) != 1 || got[0] != "fireball" {
		t.Fatalf("skills = %v, want [fireball]", got)
	}
	if got := b.LastSettled(); got != 0 {
		t.Fatalf("last settled = %d, want 0", got)
	}
}

func TestRegisterValidatesSpec(t *testing.T) {
	b := impl.NewChargeBook(chargeCfg())
	if err := b.Register("zero", chargeSpec(0, 1000, "", 0)); !errors.Is(err, impl.ErrBadSpec) {
		t.Fatalf("zero max: want ErrBadSpec, got %v", err)
	}
	if err := b.Register("slow", chargeSpec(1, 0, "", 0)); !errors.Is(err, impl.ErrBadSpec) {
		t.Fatalf("zero recharge: want ErrBadSpec, got %v", err)
	}
	if err := b.Register("negative", chargeSpec(1, 1000, "", -1)); !errors.Is(err, impl.ErrBadSpec) {
		t.Fatalf("negative cooldown: want ErrBadSpec, got %v", err)
	}
	registerOK(t, b, "fireball", chargeSpec(2, 1000, "", 0))
	if err := b.Register("fireball", chargeSpec(2, 1000, "", 0)); !errors.Is(err, impl.ErrSkillExists) {
		t.Fatalf("duplicate: want ErrSkillExists, got %v", err)
	}
	tiny := impl.NewChargeBook(impl.ChargeConfig{MaxSkills: 1})
	registerOK(t, tiny, "first", chargeSpec(1, 1000, "", 0))
	if err := tiny.Register("second", chargeSpec(1, 1000, "", 0)); !errors.Is(err, impl.ErrSkillLimit) {
		t.Fatalf("over the skill limit: want ErrSkillLimit, got %v", err)
	}
}

func TestCastConsumesOneCharge(t *testing.T) {
	b := impl.NewChargeBook(chargeCfg())
	registerOK(t, b, "fireball", chargeSpec(3, 1000, "", 0))
	cost, err := b.Cast("fireball", 500)
	if err != nil {
		t.Fatalf("cast: %v", err)
	}
	if cost.Skill != "fireball" || cost.Left != 2 {
		t.Fatalf("cost = %+v, want fireball with 2 charges left", cost)
	}
	if cost.Group != "" || cost.LockUntil != 0 {
		t.Fatalf("cost = %+v, want no cooldown group lock", cost)
	}
	if got := b.Charges("fireball"); got != 2 {
		t.Fatalf("charges = %d, want 2", got)
	}
}

func TestCastRejectsNoCharge(t *testing.T) {
	b := impl.NewChargeBook(chargeCfg())
	registerOK(t, b, "slam", chargeSpec(1, 1000, "", 0))
	if _, err := b.Cast("slam", 100); err != nil {
		t.Fatalf("first cast: %v", err)
	}
	if _, err := b.Cast("slam", 200); !errors.Is(err, impl.ErrNoCharge) {
		t.Fatalf("second cast: want ErrNoCharge, got %v", err)
	}
	if got := b.Charges("slam"); got != 0 {
		t.Fatalf("charges = %d, want 0", got)
	}
}

func TestCastUnknownSkill(t *testing.T) {
	b := impl.NewChargeBook(chargeCfg())
	if _, err := b.Cast("ghost", 10); !errors.Is(err, impl.ErrUnknownSkill) {
		t.Fatalf("want ErrUnknownSkill, got %v", err)
	}
	registerOK(t, b, "fireball", chargeSpec(1, 1000, "", 0))
	if _, err := b.Cast("ghost", 10); !errors.Is(err, impl.ErrUnknownSkill) {
		t.Fatalf("with one registered skill: want ErrUnknownSkill, got %v", err)
	}
}

func TestGroupLockedAfterCast(t *testing.T) {
	b := impl.NewChargeBook(chargeCfg())
	registerOK(t, b, "burst", chargeSpec(2, 1000, "offensive", 2000))
	cost, err := b.Cast("burst", 1500)
	if err != nil {
		t.Fatalf("cast: %v", err)
	}
	if cost.Group != "offensive" || cost.LockUntil != 3500 {
		t.Fatalf("cost = %+v, want group offensive locked until 3500", cost)
	}
	if !b.GroupLocked("offensive", 2000) {
		t.Fatal("group is not locked inside the cooldown window")
	}
	if b.GroupLocked("offensive", 3500) {
		t.Fatal("group is still locked at the expiry time")
	}
	if b.GroupLocked("other", 2000) {
		t.Fatal("an unrelated group reports a lock")
	}
}

func TestAdvanceRechargesAtIntervals(t *testing.T) {
	b := impl.NewChargeBook(chargeCfg())
	registerOK(t, b, "fireball", chargeSpec(2, 1000, "", 0))
	if _, err := b.Cast("fireball", 0); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if ev := b.Advance(999); len(ev) != 0 {
		t.Fatalf("advance before the period emitted %+v", ev)
	}
	if got := b.Charges("fireball"); got != 1 {
		t.Fatalf("charges = %d, want 1", got)
	}
	ev := b.Advance(1000)
	if len(ev) != 1 {
		t.Fatalf("events = %+v, want exactly one recharge", ev)
	}
	if ev[0].Skill != "fireball" || ev[0].At != 1000 || ev[0].Charges != 2 {
		t.Fatalf("event = %+v, want fireball at 1000 with 2 charges", ev[0])
	}
	if got := b.Charges("fireball"); got != 2 {
		t.Fatalf("charges = %d, want 2", got)
	}
}

func TestAdvanceCapsOverflow(t *testing.T) {
	b := impl.NewChargeBook(chargeCfg())
	registerOK(t, b, "fireball", chargeSpec(2, 1000, "", 0))
	for i := 0; i < 2; i++ {
		if _, err := b.Cast("fireball", 0); err != nil {
			t.Fatalf("cast %d: %v", i, err)
		}
	}
	ev := b.Advance(4000)
	if len(ev) != 2 {
		t.Fatalf("events = %d, want 2 (the overflow must be dropped)", len(ev))
	}
	if got := b.Charges("fireball"); got != 2 {
		t.Fatalf("charges = %d, want the cap 2", got)
	}
	if at, ok := b.NextRecharge("fireball"); ok {
		t.Fatalf("full skill still reports a pending recharge at %d", at)
	}
}

func TestAdvanceAccumulatesPeriods(t *testing.T) {
	b := impl.NewChargeBook(chargeCfg())
	registerOK(t, b, "fireball", chargeSpec(3, 1000, "", 0))
	for i := 0; i < 3; i++ {
		if _, err := b.Cast("fireball", 0); err != nil {
			t.Fatalf("cast %d: %v", i, err)
		}
	}
	ev := b.Advance(3500)
	if len(ev) != 3 {
		t.Fatalf("events = %d, want 3 regains inside the elapsed window", len(ev))
	}
	for i, e := range ev {
		if e.At != int64(1000*(i+1)) {
			t.Fatalf("event %d at %d, want %d", i, e.At, 1000*(i+1))
		}
	}
	if got := b.Charges("fireball"); got != 3 {
		t.Fatalf("charges = %d, want 3", got)
	}
}

func TestNextRechargeTracksAnchor(t *testing.T) {
	b := impl.NewChargeBook(chargeCfg())
	registerOK(t, b, "fireball", chargeSpec(2, 1000, "", 0))
	if _, err := b.Cast("fireball", 0); err != nil {
		t.Fatalf("cast: %v", err)
	}
	at, ok := b.NextRecharge("fireball")
	if !ok || at != 1000 {
		t.Fatalf("next recharge = %d ok=%v, want 1000 true", at, ok)
	}
	b.Advance(1000)
	if at, ok := b.NextRecharge("fireball"); ok {
		t.Fatalf("full skill still reports a pending recharge at %d", at)
	}
}

func TestResetRestoresFull(t *testing.T) {
	b := impl.NewChargeBook(chargeCfg())
	registerOK(t, b, "fireball", chargeSpec(2, 1000, "", 0))
	if _, err := b.Cast("fireball", 0); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if err := b.Reset("fireball"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if got := b.Charges("fireball"); got != 2 {
		t.Fatalf("charges = %d, want 2", got)
	}
	if at, ok := b.NextRecharge("fireball"); ok {
		t.Fatalf("reset skill still reports a pending recharge at %d", at)
	}
	if err := b.Reset("ghost"); !errors.Is(err, impl.ErrUnknownSkill) {
		t.Fatalf("unknown reset: want ErrUnknownSkill, got %v", err)
	}
}

func TestSnapshotRestoreKeepsCharges(t *testing.T) {
	b := impl.NewChargeBook(chargeCfg())
	registerOK(t, b, "fireball", chargeSpec(2, 1000, "", 0))
	if _, err := b.Cast("fireball", 0); err != nil {
		t.Fatalf("cast: %v", err)
	}
	b.Advance(500)
	snap := b.Snapshot()
	if snap.SettledMS != 500 {
		t.Fatalf("settled = %d, want 500", snap.SettledMS)
	}
	if len(snap.States) != 1 || snap.States[0].Skill != "fireball" || snap.States[0].Charges != 1 {
		t.Fatalf("states = %+v, want fireball with 1 charge", snap.States)
	}
	restored := impl.NewChargeBook(chargeCfg())
	registerOK(t, restored, "fireball", chargeSpec(2, 1000, "", 0))
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := restored.Charges("fireball"); got != 1 {
		t.Fatalf("charges = %d, want 1", got)
	}
	if got := restored.LastSettled(); got != 500 {
		t.Fatalf("settled = %d, want 500", got)
	}
	if at, ok := restored.NextRecharge("fireball"); !ok || at != 1000 {
		t.Fatalf("next recharge = %d ok=%v, want 1000 true", at, ok)
	}
	broken := impl.ChargeSnapshot{
		SettledMS: snap.SettledMS,
		States:    []impl.ChargeState{snap.States[0], snap.States[0]},
	}
	if err := restored.Restore(broken); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("duplicate states: want ErrBadSnapshot, got %v", err)
	}
}

func TestRestoreThenAdvanceCatchesUp(t *testing.T) {
	b := impl.NewChargeBook(chargeCfg())
	registerOK(t, b, "fireball", chargeSpec(2, 1000, "", 0))
	if _, err := b.Cast("fireball", 0); err != nil {
		t.Fatalf("cast: %v", err)
	}
	if ev := b.Advance(500); len(ev) != 0 {
		t.Fatalf("early advance emitted %+v", ev)
	}
	snap := b.Snapshot()
	restored := impl.NewChargeBook(chargeCfg())
	registerOK(t, restored, "fireball", chargeSpec(2, 1000, "", 0))
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	ev := restored.Advance(2000)
	if len(ev) != 1 {
		t.Fatalf("events = %d, want 1 catch-up regain", len(ev))
	}
	if ev[0].At != 1000 || ev[0].Charges != 2 {
		t.Fatalf("event = %+v, want a regain at 1000 up to 2 charges", ev[0])
	}
}

func TestSkillsListing(t *testing.T) {
	b := impl.NewChargeBook(chargeCfg())
	registerOK(t, b, "b-skill", chargeSpec(1, 1000, "", 0))
	registerOK(t, b, "a-skill", chargeSpec(1, 1000, "", 0))
	b.Register("b-skill", chargeSpec(1, 1000, "", 0))
	got := b.Skills()
	if len(got) != 2 || got[0] != "b-skill" || got[1] != "a-skill" {
		t.Fatalf("skills = %v, want registration order [b-skill a-skill]", got)
	}
}

func TestConcurrentCastIsAtomic(t *testing.T) {
	b := impl.NewChargeBook(chargeCfg())
	registerOK(t, b, "fireball", chargeSpec(4, 1000, "", 0))
	const workers = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	rejected := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := b.Cast("fireball", 0)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, impl.ErrNoCharge):
				rejected++
			default:
				t.Errorf("worker %d: unexpected error %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	if ok != 4 || rejected != 4 {
		t.Fatalf("successes=%d rejected=%d, want 4 and 4", ok, rejected)
	}
	if got := b.Charges("fireball"); got != 0 {
		t.Fatalf("charges = %d, want 0", got)
	}
}

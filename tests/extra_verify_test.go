package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-c-13"
)

func smallCfg() impl.TimestampConfig {
	return impl.TimestampConfig{
		WrapPeriod:          1000,
		MaxJump:             5000,
		MaxWrapBase:         3000,
		RegressionTolerance: 2,
	}
}

func TestExtraHalfPeriodDeterminism(t *testing.T) {
	for trial := 0; trial < 5; trial++ {
		// 负半周期固定归入回绕
		a := impl.NewTimestamp(smallCfg())
		if _, err := a.Unwrap(600); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Unwrap(100); err != nil {
			t.Fatalf("minus-half must wrap, got %v", err)
		}
		if base := a.WrapBase(); base != 1000 {
			t.Fatalf("minus-half wrap base: %d", base)
		}

		// 正半周期固定归入普通分支
		b := impl.NewTimestamp(smallCfg())
		if _, err := b.Unwrap(100); err != nil {
			t.Fatal(err)
		}
		if got, err := b.Unwrap(600); err != nil || got != 600 {
			t.Fatalf("plus-half must be normal: got %d, %v", got, err)
		}
		if base := b.WrapBase(); base != 0 {
			t.Fatalf("plus-half must not wrap: base %d", base)
		}
	}
}

func TestExtraWrapBaseHardLimit(t *testing.T) {
	cfg := smallCfg()
	cfg.MaxWrapBase = 1000
	ts := impl.NewTimestamp(cfg)
	if _, err := ts.Unwrap(900); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.Unwrap(100); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.Unwrap(900); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.Unwrap(100); !errors.Is(err, impl.ErrWrapBaseExceeded) {
		t.Fatalf("want ErrWrapBaseExceeded, got %v", err)
	}
	if base := ts.WrapBase(); base != 1000 {
		t.Fatalf("state must stay unchanged, base %d", base)
	}
}

func TestExtraWrapThenDiscontinuityNoDoubleFix(t *testing.T) {
	ts := impl.NewTimestamp(smallCfg())
	if _, err := ts.Unwrap(900); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.Unwrap(100); err != nil {
		t.Fatal(err)
	}
	if err := ts.MarkDiscontinuity(); err != nil {
		t.Fatal(err)
	}
	got, err := ts.Unwrap(50)
	if err != nil {
		t.Fatal(err)
	}
	if got != 1101 {
		t.Fatalf("reanchor want 1101, got %d", got)
	}
	if base := ts.WrapBase(); base != 1000 {
		t.Fatalf("reanchor must not add another period: base %d", base)
	}
	next, err := ts.Unwrap(60)
	if err != nil || next != 1111 {
		t.Fatalf("post-anchor sample want 1111, got %d, %v", next, err)
	}
	if ts.Discontinuities() != 1 {
		t.Fatalf("discontinuities: %d", ts.Discontinuities())
	}
}

func TestExtraTracksIsolated(t *testing.T) {
	a := impl.NewTimestamp(smallCfg())
	b := impl.NewTimestamp(smallCfg())
	if err := a.SetWrapEpoch(1000); err != nil {
		t.Fatal(err)
	}
	if off := b.Offset(); off != 0 {
		t.Fatalf("epoch on track a leaked into track b: %d", off)
	}
	if got, err := b.Unwrap(42); err != nil || got != 42 {
		t.Fatalf("track b first sample: got %d, %v", got, err)
	}
}

func TestExtraMarkBeforeFirstSample(t *testing.T) {
	ts := impl.NewTimestamp(smallCfg())
	if err := ts.MarkDiscontinuity(); err != nil {
		t.Fatal(err)
	}
	first, err := ts.Unwrap(100)
	if err != nil || first != 100 {
		t.Fatalf("first sample: got %d, %v", first, err)
	}
	second, err := ts.Unwrap(110)
	if err != nil || second != 110 {
		t.Fatalf("second sample must be normal, not reanchored: got %d, %v", second, err)
	}
	if ts.Discontinuities() != 1 {
		t.Fatalf("discontinuities: %d", ts.Discontinuities())
	}
}

func TestExtraRestoreEquivalence(t *testing.T) {
	seq := []uint64{900, 100, 105, 90, 200, 300}
	src := impl.NewTimestamp(smallCfg())
	if err := src.ObserveProgramClock(50); err != nil {
		t.Fatal(err)
	}
	if err := src.SetWrapEpoch(10); err != nil {
		t.Fatal(err)
	}
	for _, v := range seq {
		if _, err := src.Unwrap(v); err != nil {
			t.Fatal(err)
		}
	}
	snap := src.Snapshot()

	// 参考实现：从头重放整条序列
	ref := impl.NewTimestamp(smallCfg())
	if err := ref.ObserveProgramClock(50); err != nil {
		t.Fatal(err)
	}
	if err := ref.SetWrapEpoch(10); err != nil {
		t.Fatal(err)
	}
	for _, v := range seq {
		if _, err := ref.Unwrap(v); err != nil {
			t.Fatal(err)
		}
	}

	dst := impl.NewTimestamp(smallCfg())
	if err := dst.Restore(snap); err != nil {
		t.Fatal(err)
	}
	more := []uint64{310, 400, 900, 50, 60}
	var refOuts, dstOuts []int64
	for _, v := range more {
		r, err := ref.Unwrap(v)
		if err != nil {
			t.Fatalf("ref unwrap %d: %v", v, err)
		}
		d, err := dst.Unwrap(v)
		if err != nil {
			t.Fatalf("dst unwrap %d: %v", v, err)
		}
		refOuts = append(refOuts, r)
		dstOuts = append(dstOuts, d)
	}
	for i := range refOuts {
		if refOuts[i] != dstOuts[i] {
			t.Fatalf("divergence at %d: ref %d dst %d", i, refOuts[i], dstOuts[i])
		}
	}
	if ref.Snapshot() != dst.Snapshot() {
		t.Fatalf("final snapshots differ:\nref=%+v\ndst=%+v", ref.Snapshot(), dst.Snapshot())
	}
}

func TestExtraBadSnapshotVariants(t *testing.T) {
	ts := impl.NewTimestamp(smallCfg())
	if _, err := ts.Unwrap(100); err != nil {
		t.Fatal(err)
	}
	bad := []impl.UnwrapSnapshot{
		{Discontinuities: -1},
		{LastRaw: 1000},
		{HasPCR: true, LastPCR: 1000, PCRBase: 1},
		{HasPCR: true, LastPCR: 1, PCRBase: -1},
	}
	for i, s := range bad {
		if err := ts.Restore(s); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("case %d: want ErrBadSnapshot, got %v", i, err)
		}
	}
	if off := ts.Offset(); off != 0 {
		t.Fatalf("failed restore mutated state: offset %d", off)
	}
	if err := ts.Restore(impl.UnwrapSnapshot{Seen: true, LastRaw: 50, LastOutput: 50, WrapBase: 1000}); err != nil {
		t.Fatalf("valid restore: %v", err)
	}
	if base := ts.WrapBase(); base != 1000 {
		t.Fatalf("restored base: %d", base)
	}
}

func TestExtraConcurrentAccess(t *testing.T) {
	ts := impl.NewTimestamp(smallCfg())
	stop := make(chan struct{})
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := uint64(0); ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			_, _ = ts.Unwrap(i % 999)
			if i%50 == 0 {
				_ = ts.MarkDiscontinuity()
			}
		}
	}()

	for r := 0; r < 3; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = ts.Snapshot()
				_, _, _ = ts.Offset(), ts.Regressions(), ts.Discontinuities()
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			_ = ts.ObserveProgramClock(uint64(i) % 999)
		}
	}()

	for i := 0; i < 200; i++ {
		snap := ts.Snapshot()
		_ = ts.Restore(snap)
	}
	close(stop)
	wg.Wait()
}

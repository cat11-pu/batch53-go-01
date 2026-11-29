package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch53-go-game-a-09"
)

func delayCfg() impl.DelayConfig {
	return impl.DelayConfig{
		DefaultDelay: 3000 * time.Millisecond,
		MinDelay:     500 * time.Millisecond,
		MaxDelay:     8000 * time.Millisecond,
		MaxBytes:     4096,
		CursorTTL:    5 * time.Second,
	}
}

func pushSpectate(t *testing.T, buf *impl.DelayBuffer, id string, seq, at int64, payload string) impl.EventID {
	t.Helper()
	ev := impl.SpectateEvent{ID: impl.EventID(id), Seq: seq, Kind: "kill", Payload: payload, At: at}
	if err := buf.Push(ev, at); err != nil {
		t.Fatalf("push %s: %v", id, err)
	}
	return ev.ID
}

func seqs(events []impl.SpectateEvent) []int64 {
	out := make([]int64, len(events))
	for i, ev := range events {
		out[i] = ev.Seq
	}
	return out
}

func TestPushRejectsOutOfOrderSeq(t *testing.T) {
	buf := impl.NewDelayBuffer(delayCfg())
	pushSpectate(t, buf, "e1", 1, 1000, "aa")
	if err := buf.Push(impl.SpectateEvent{ID: "e0", Seq: 0, At: 1000}, 1000); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("want ErrOutOfOrder, got %v", err)
	}
	if err := buf.Push(impl.SpectateEvent{ID: "e1b", Seq: 1, At: 1000}, 1000); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("want ErrDuplicateEvent, got %v", err)
	}
	if got := buf.Len(); got != 1 {
		t.Fatalf("len = %d, want 1", got)
	}
}

func TestPushTracksHeadAndBytes(t *testing.T) {
	buf := impl.NewDelayBuffer(delayCfg())
	pushSpectate(t, buf, "e1", 1, 1000, "aaaa")
	pushSpectate(t, buf, "e2", 2, 2000, "bbbbbb")
	if got := buf.Head(); got != 2 {
		t.Fatalf("head = %d, want 2", got)
	}
	if got := buf.Len(); got != 2 {
		t.Fatalf("len = %d, want 2", got)
	}
	if got := buf.Bytes(); got != 10 {
		t.Fatalf("bytes = %d, want 10", got)
	}
}

func TestPollPlaysEventsBehindDelay(t *testing.T) {
	buf := impl.NewDelayBuffer(delayCfg())
	pushSpectate(t, buf, "e1", 1, 1000, "a")
	pushSpectate(t, buf, "e2", 2, 2000, "b")
	pushSpectate(t, buf, "e3", 3, 3000, "c")
	if got := buf.Poll("v1", 4000); len(got) != 0 {
		t.Fatalf("join poll = %v, want empty at playback floor", seqs(got))
	}
	if got := buf.Poll("v1", 4600); len(got) != 0 {
		t.Fatalf("poll at 4600 = %v, want empty", seqs(got))
	}
	if got := buf.Poll("v1", 5000); len(got) != 1 || got[0].Seq != 2 {
		t.Fatalf("poll at 5000 = %v, want seq 2 only", seqs(got))
	}
	if got := buf.Poll("v1", 5000); len(got) != 0 {
		t.Fatalf("repeated poll = %v, want empty", seqs(got))
	}
}

func TestPollDeliversInSeqOrderWithoutDuplicates(t *testing.T) {
	buf := impl.NewDelayBuffer(delayCfg())
	for i := int64(1); i <= 5; i++ {
		pushSpectate(t, buf, "e"+string(rune('0'+i)), i, i*1000, "x")
	}
	if got := buf.Poll("v1", 2000); len(got) != 0 {
		t.Fatalf("poll at 2000 = %v, want empty", seqs(got))
	}
	first := buf.Poll("v1", 4000)
	if len(first) != 1 || first[0].Seq != 1 {
		t.Fatalf("poll at 4000 = %v, want seq 1", seqs(first))
	}
	second := buf.Poll("v1", 5000)
	if len(second) != 1 || second[0].Seq != 2 {
		t.Fatalf("poll at 5000 = %v, want seq 2", seqs(second))
	}
	if got := buf.Poll("v1", 5500); len(got) != 0 {
		t.Fatalf("poll at 5500 = %v, want empty", seqs(got))
	}
}

func TestSetDelayCatchUpKeepsKeyEvents(t *testing.T) {
	buf := impl.NewDelayBuffer(delayCfg())
	pushSpectate(t, buf, "e1", 1, 1000, "a")
	pushSpectate(t, buf, "e2", 2, 2000, "b")
	pushSpectate(t, buf, "e3", 3, 3000, "c")
	pushSpectate(t, buf, "e4", 4, 4000, "d")
	if err := buf.MarkKey("e3"); err != nil {
		t.Fatalf("mark key: %v", err)
	}
	if got := buf.Poll("v1", 5000); len(got) != 0 {
		t.Fatalf("join poll = %v, want empty", seqs(got))
	}
	if err := buf.SetDelay("v1", 500*time.Millisecond); err != nil {
		t.Fatalf("set delay: %v", err)
	}
	got := buf.Poll("v1", 5000)
	if len(got) != 2 || got[0].Seq != 3 || got[1].Seq != 4 {
		t.Fatalf("catch-up poll = %v, want seq 3 and 4", seqs(got))
	}
	if !got[0].Key {
		t.Fatalf("marked key event must stay flagged: %+v", got[0])
	}
}

func TestSetDelayRejectsOutOfRange(t *testing.T) {
	buf := impl.NewDelayBuffer(delayCfg())
	pushSpectate(t, buf, "e1", 1, 1000, "a")
	buf.Poll("v1", 4000)
	if n := len(buf.Cursors()); n != 1 {
		t.Fatalf("cursors = %d, want 1", n)
	}
	if err := buf.SetDelay("v1", 100*time.Millisecond); !errors.Is(err, impl.ErrInvalidDelay) {
		t.Fatalf("below min: want ErrInvalidDelay, got %v", err)
	}
	if err := buf.SetDelay("v1", 10*time.Second); !errors.Is(err, impl.ErrInvalidDelay) {
		t.Fatalf("above max: want ErrInvalidDelay, got %v", err)
	}
}

func TestMarkKeyRequiresKnownEvent(t *testing.T) {
	buf := impl.NewDelayBuffer(delayCfg())
	pushSpectate(t, buf, "e1", 1, 1000, "a")
	if err := buf.MarkKey("missing"); !errors.Is(err, impl.ErrUnknownEvent) {
		t.Fatalf("want ErrUnknownEvent, got %v", err)
	}
	if err := buf.MarkKey("e1"); err != nil {
		t.Fatalf("mark key: %v", err)
	}
	frames := buf.Frames()
	if len(frames) != 1 || !frames[0].Key {
		t.Fatalf("frames = %+v, want single key frame", frames)
	}
}

func TestTrimKeepsKeyEvents(t *testing.T) {
	buf := impl.NewDelayBuffer(delayCfg())
	pushSpectate(t, buf, "e1", 1, 1000, "aaaaa")
	pushSpectate(t, buf, "e2", 2, 2000, "bbbbb")
	if err := buf.MarkKey("e2"); err != nil {
		t.Fatalf("mark key: %v", err)
	}
	if got := buf.Poll("v1", 5000); len(got) != 2 || got[0].Seq != 1 || got[1].Seq != 2 {
		t.Fatalf("poll = %v, want seq 1 and 2", seqs(got))
	}
	if removed := buf.Trim(5000); removed != 1 {
		t.Fatalf("trimmed = %d, want 1", removed)
	}
	if got := buf.Len(); got != 1 {
		t.Fatalf("len = %d, want 1", got)
	}
	frames := buf.Frames()
	if len(frames) != 1 || frames[0].EventID != "e2" || !frames[0].Key {
		t.Fatalf("remaining frames = %+v", frames)
	}
}

func TestTrimKeepsUnconsumedEvents(t *testing.T) {
	buf := impl.NewDelayBuffer(delayCfg())
	pushSpectate(t, buf, "e1", 1, 1000, "a")
	pushSpectate(t, buf, "e2", 2, 2000, "b")
	if removed := buf.Trim(10000); removed != 0 {
		t.Fatalf("trimmed = %d, want 0", removed)
	}
	if got := buf.Len(); got != 2 {
		t.Fatalf("len = %d, want 2", got)
	}
}

func TestDuplicateJoinKeepsSingleCursor(t *testing.T) {
	buf := impl.NewDelayBuffer(delayCfg())
	pushSpectate(t, buf, "e1", 1, 1000, "a")
	buf.Poll("v1", 5000)
	buf.Poll("v1", 5000)
	cursors := buf.Cursors()
	if len(cursors) != 1 {
		t.Fatalf("cursors = %d, want 1", len(cursors))
	}
	if cursors[0].Viewer != "v1" {
		t.Fatalf("cursor viewer = %q, want v1", cursors[0].Viewer)
	}
}

func TestLeaveAndResumeWithinTTL(t *testing.T) {
	buf := impl.NewDelayBuffer(delayCfg())
	pushSpectate(t, buf, "e1", 1, 1000, "a")
	pushSpectate(t, buf, "e2", 2, 2000, "b")
	pushSpectate(t, buf, "e3", 3, 3000, "c")
	pushSpectate(t, buf, "e4", 4, 4000, "d")
	if got := buf.Poll("v1", 5000); len(got) != 0 {
		t.Fatalf("join poll = %v, want empty", seqs(got))
	}
	if err := buf.Leave("v1", 5000); err != nil {
		t.Fatalf("leave: %v", err)
	}
	if buf.Cursor("v1").Alive {
		t.Fatal("cursor must be marked away after leave")
	}
	got := buf.Poll("v1", 6500)
	if len(got) != 1 || got[0].Seq != 3 {
		t.Fatalf("resume poll = %v, want seq 3 only", seqs(got))
	}
	if !buf.Cursor("v1").Alive {
		t.Fatal("cursor must be alive after resume")
	}
	if n := len(buf.Cursors()); n != 1 {
		t.Fatalf("cursors = %d, want 1", n)
	}
}

func TestLeaveBeyondTTLStartsFreshAtHead(t *testing.T) {
	buf := impl.NewDelayBuffer(delayCfg())
	pushSpectate(t, buf, "e1", 1, 1000, "a")
	pushSpectate(t, buf, "e2", 2, 2000, "b")
	pushSpectate(t, buf, "e3", 3, 3000, "c")
	pushSpectate(t, buf, "e4", 4, 4000, "d")
	buf.Poll("v1", 5000)
	if err := buf.Leave("v1", 5000); err != nil {
		t.Fatalf("leave: %v", err)
	}
	if got := buf.Poll("v1", 12000); len(got) != 0 {
		t.Fatalf("fresh poll = %v, want empty at head", seqs(got))
	}
	cur := buf.Cursor("v1")
	if cur.Pos != 4 {
		t.Fatalf("pos = %d, want 4 (head minus delay)", cur.Pos)
	}
	if cur.Delay != 3000*time.Millisecond {
		t.Fatalf("delay = %v, want default 3s", cur.Delay)
	}
}

func TestCursorInfoReportsHeadAndDelay(t *testing.T) {
	buf := impl.NewDelayBuffer(delayCfg())
	pushSpectate(t, buf, "e1", 1, 1000, "a")
	pushSpectate(t, buf, "e2", 2, 2000, "b")
	pushSpectate(t, buf, "e3", 3, 3000, "c")
	buf.Poll("v1", 4000)
	cur := buf.Cursor("v1")
	if cur.Viewer != "v1" || cur.Head != 3 || cur.Pos != 1 || !cur.Alive {
		t.Fatalf("cursor = %+v", cur)
	}
	if cur.Delay != 3000*time.Millisecond {
		t.Fatalf("delay = %v, want 3s", cur.Delay)
	}
}

func TestPushRejectsWhenBufferFullWithoutTrimmable(t *testing.T) {
	cfg := delayCfg()
	cfg.MaxBytes = 20
	buf := impl.NewDelayBuffer(cfg)
	pushSpectate(t, buf, "e1", 1, 1000, "0123456789")
	pushSpectate(t, buf, "e2", 2, 2000, "abcdefghij")
	if err := buf.MarkKey("e1"); err != nil {
		t.Fatalf("mark e1: %v", err)
	}
	if err := buf.MarkKey("e2"); err != nil {
		t.Fatalf("mark e2: %v", err)
	}
	if err := buf.Push(impl.SpectateEvent{ID: "e3", Seq: 3, At: 3000, Payload: "xyzab"}, 3000); !errors.Is(err, impl.ErrBufferFull) {
		t.Fatalf("want ErrBufferFull, got %v", err)
	}
	if got := buf.Len(); got != 2 {
		t.Fatalf("len = %d, want 2", got)
	}
	if got := buf.Bytes(); got != 20 {
		t.Fatalf("bytes = %d, want 20", got)
	}
}

func TestFramesExposeBufferState(t *testing.T) {
	buf := impl.NewDelayBuffer(delayCfg())
	pushSpectate(t, buf, "e1", 1, 1000, "hello")
	frames := buf.Frames()
	if len(frames) != 1 {
		t.Fatalf("frames = %d, want 1", len(frames))
	}
	if frames[0].EventID != "e1" || frames[0].Bytes != 5 || frames[0].Key || frames[0].Consumed != 0 {
		t.Fatalf("frame = %+v", frames[0])
	}
	if err := buf.MarkKey("e1"); err != nil {
		t.Fatalf("mark key: %v", err)
	}
	if !buf.Frames()[0].Key {
		t.Fatalf("frame key flag not updated: %+v", buf.Frames()[0])
	}
}

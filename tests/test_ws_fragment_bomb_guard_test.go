package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-c-r2"
)

func newBomb() *impl.FragmentBombGuard {
	return impl.NewFragmentBombGuard(impl.BombConfig{
		MaxMessageBytes:   4096,
		MaxFragments:      4,
		MaxExpansionRatio: 8,
		MaxPendingPerConn: 2,
		DecompressSize: func(payload []byte) (int, error) {
			return len(payload) * 2, nil
		},
	})
}

func TestBeginMessageReturnsTicket(t *testing.T) {
	g := newBomb()
	ticket, err := g.BeginMessage("conn-a", 0x2, false)
	if err != nil {
		t.Fatalf("begin message: %v", err)
	}
	if ticket.ConnID != "conn-a" || ticket.Opcode != 0x2 || ticket.Compressed {
		t.Fatalf("ticket not bound to request: %+v", ticket)
	}
	if ticket.ID == 0 {
		t.Fatalf("ticket id must be assigned")
	}
	if got := g.PendingMessages("conn-a"); got != 1 {
		t.Fatalf("pending messages = %d, want 1", got)
	}
	if got := g.Stats().ActiveMessages; got != 1 {
		t.Fatalf("active messages = %d, want 1", got)
	}
}

func TestBeginMessageRejectsInvalidInput(t *testing.T) {
	g := newBomb()
	if _, err := g.BeginMessage("", 0x2, false); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty connID: want ErrInvalidInput, got %v", err)
	}
	if _, err := g.BeginMessage("conn-a", 0x9, false); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("control opcode: want ErrInvalidInput, got %v", err)
	}
	if _, err := g.BeginMessage("conn-a", 0x0, false); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("continuation opcode: want ErrInvalidInput, got %v", err)
	}
	if got := g.PendingMessages("conn-a"); got != 0 {
		t.Fatalf("pending messages = %d, want 0", got)
	}
}

func TestAppendFrameAssemblesBinary(t *testing.T) {
	g := newBomb()
	ticket, err := g.BeginMessage("conn-a", 0x2, false)
	if err != nil {
		t.Fatalf("begin message: %v", err)
	}
	first, err := g.AppendFrame(ticket, []byte("abcd"), false)
	if err != nil {
		t.Fatalf("first frame: %v", err)
	}
	if first.Complete || first.Bytes != 4 || first.Fragments != 1 || first.ConnID != "conn-a" {
		t.Fatalf("first assembly = %+v", first)
	}
	second, err := g.AppendFrame(ticket, []byte("efgh"), true)
	if err != nil {
		t.Fatalf("second frame: %v", err)
	}
	if !second.Complete || second.Bytes != 8 || second.Fragments != 2 || second.Opcode != 0x2 {
		t.Fatalf("second assembly = %+v", second)
	}
	if got := g.PendingMessages("conn-a"); got != 0 {
		t.Fatalf("pending messages = %d, want 0", got)
	}
	if got := g.Stats().ReassembledBytes; got != 8 {
		t.Fatalf("reassembled bytes = %d, want 8", got)
	}
}

func TestAppendFrameRejectsUnknownOrClosedTicket(t *testing.T) {
	g := newBomb()
	if _, err := g.AppendFrame(impl.MessageTicket{ID: 99, ConnID: "conn-a", Opcode: 0x2}, []byte("x"), true); !errors.Is(err, impl.ErrMessageUnknown) {
		t.Fatalf("unknown ticket: want ErrMessageUnknown, got %v", err)
	}
	ticket, err := g.BeginMessage("conn-a", 0x1, false)
	if err != nil {
		t.Fatalf("begin message: %v", err)
	}
	if _, err := g.AppendFrame(ticket, []byte("done"), true); err != nil {
		t.Fatalf("finish message: %v", err)
	}
	if _, err := g.AppendFrame(ticket, []byte("late"), true); !errors.Is(err, impl.ErrMessageClosed) {
		t.Fatalf("late frame: want ErrMessageClosed, got %v", err)
	}
	if got := g.Stats().ReassembledBytes; got != 4 {
		t.Fatalf("reassembled bytes = %d, want 4", got)
	}
}

func TestFragmentLimitDropsMessage(t *testing.T) {
	g := impl.NewFragmentBombGuard(impl.BombConfig{
		MaxMessageBytes:   4096,
		MaxFragments:      2,
		MaxExpansionRatio: 8,
		MaxPendingPerConn: 2,
	})
	ticket, err := g.BeginMessage("conn-a", 0x2, false)
	if err != nil {
		t.Fatalf("begin message: %v", err)
	}
	if _, err := g.AppendFrame(ticket, []byte("a"), false); err != nil {
		t.Fatalf("frame 1: %v", err)
	}
	if _, err := g.AppendFrame(ticket, []byte("b"), false); err != nil {
		t.Fatalf("frame 2: %v", err)
	}
	if _, err := g.AppendFrame(ticket, []byte("c"), false); !errors.Is(err, impl.ErrFragmentLimit) {
		t.Fatalf("frame 3: want ErrFragmentLimit, got %v", err)
	}
	if got := g.PendingMessages("conn-a"); got != 0 {
		t.Fatalf("pending messages = %d, want 0", got)
	}
	if got := g.Stats().RejectedMessages; got != 1 {
		t.Fatalf("rejected messages = %d, want 1", got)
	}
	log := g.AuditLog()
	if len(log) != 1 || log[0].ConnID != "conn-a" || log[0].Kind != "reject" || log[0].Reason != "fragment-limit" {
		t.Fatalf("audit log = %+v", log)
	}
}

func TestMessageByteLimitDropsMessage(t *testing.T) {
	g := impl.NewFragmentBombGuard(impl.BombConfig{
		MaxMessageBytes:   5,
		MaxFragments:      8,
		MaxExpansionRatio: 8,
		MaxPendingPerConn: 2,
	})
	ticket, err := g.BeginMessage("conn-a", 0x2, false)
	if err != nil {
		t.Fatalf("begin message: %v", err)
	}
	if _, err := g.AppendFrame(ticket, []byte("0123456789"), true); !errors.Is(err, impl.ErrMessageByteLimit) {
		t.Fatalf("oversize frame: want ErrMessageByteLimit, got %v", err)
	}
	if got := g.PendingMessages("conn-a"); got != 0 {
		t.Fatalf("pending messages = %d, want 0", got)
	}
	if got := g.Stats().RejectedMessages; got != 1 {
		t.Fatalf("rejected messages = %d, want 1", got)
	}
	if got := g.Stats().ReassembledBytes; got != 0 {
		t.Fatalf("reassembled bytes = %d, want 0", got)
	}
}

func TestExpansionLimitDropsCompressedMessage(t *testing.T) {
	g := impl.NewFragmentBombGuard(impl.BombConfig{
		MaxMessageBytes:   4096,
		MaxFragments:      8,
		MaxExpansionRatio: 2,
		MaxPendingPerConn: 2,
		DecompressSize: func(payload []byte) (int, error) {
			return 64, nil
		},
	})
	ticket, err := g.BeginMessage("conn-a", 0x2, true)
	if err != nil {
		t.Fatalf("begin message: %v", err)
	}
	if _, err := g.AppendFrame(ticket, []byte("compressed"), true); !errors.Is(err, impl.ErrExpansionLimit) {
		t.Fatalf("bomb frame: want ErrExpansionLimit, got %v", err)
	}
	if got := g.PendingMessages("conn-a"); got != 0 {
		t.Fatalf("pending messages = %d, want 0", got)
	}
	if got := g.Stats().RejectedMessages; got != 1 {
		t.Fatalf("rejected messages = %d, want 1", got)
	}
}

func TestBeginMessageEnforcesPendingLimit(t *testing.T) {
	g := impl.NewFragmentBombGuard(impl.BombConfig{
		MaxMessageBytes:   4096,
		MaxFragments:      4,
		MaxExpansionRatio: 8,
		MaxPendingPerConn: 1,
	})
	if _, err := g.BeginMessage("conn-a", 0x2, false); err != nil {
		t.Fatalf("first begin: %v", err)
	}
	if _, err := g.BeginMessage("conn-a", 0x1, false); !errors.Is(err, impl.ErrMessageLimit) {
		t.Fatalf("second begin: want ErrMessageLimit, got %v", err)
	}
	if got := g.PendingMessages("conn-a"); got != 1 {
		t.Fatalf("pending messages = %d, want 1", got)
	}
}

func TestInterleaveControlCountsAndRequiresKnownConn(t *testing.T) {
	g := newBomb()
	if _, err := g.BeginMessage("conn-a", 0x2, false); err != nil {
		t.Fatalf("begin message: %v", err)
	}
	if err := g.InterleaveControl("conn-a", impl.ControlFrame{Opcode: 0x9, Payload: []byte("ping")}); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if err := g.InterleaveControl("conn-a", impl.ControlFrame{Opcode: 0x8}); err != nil {
		t.Fatalf("close frame: %v", err)
	}
	if got := g.Stats().ControlFrames; got != 2 {
		t.Fatalf("control frames = %d, want 2", got)
	}
	if got := g.PendingMessages("conn-a"); got != 1 {
		t.Fatalf("pending messages = %d, want 1", got)
	}
	if err := g.InterleaveControl("ghost", impl.ControlFrame{Opcode: 0x9}); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("unknown conn: want ErrConnNotFound, got %v", err)
	}
}

func TestInterleaveControlRejectsDataOpcode(t *testing.T) {
	g := newBomb()
	if _, err := g.BeginMessage("conn-a", 0x2, false); err != nil {
		t.Fatalf("begin message: %v", err)
	}
	if err := g.InterleaveControl("conn-a", impl.ControlFrame{Opcode: 0x1}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("data opcode: want ErrInvalidInput, got %v", err)
	}
	if err := g.InterleaveControl("", impl.ControlFrame{Opcode: 0x9}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty connID: want ErrInvalidInput, got %v", err)
	}
}

func TestAbortDropsMessageAndAudits(t *testing.T) {
	g := newBomb()
	ticket, err := g.BeginMessage("conn-a", 0x2, false)
	if err != nil {
		t.Fatalf("begin message: %v", err)
	}
	if _, err := g.AppendFrame(ticket, []byte("abc"), false); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := g.Abort(ticket, "policy"); err != nil {
		t.Fatalf("abort: %v", err)
	}
	if got := g.PendingMessages("conn-a"); got != 0 {
		t.Fatalf("pending messages = %d, want 0", got)
	}
	if got := g.Stats().AbortedMessages; got != 1 {
		t.Fatalf("aborted messages = %d, want 1", got)
	}
	log := g.AuditLog()
	if len(log) != 1 || log[0].Kind != "abort" || log[0].Reason != "policy" {
		t.Fatalf("audit log = %+v", log)
	}
	if err := g.Abort(ticket, "policy"); !errors.Is(err, impl.ErrMessageClosed) {
		t.Fatalf("second abort: want ErrMessageClosed, got %v", err)
	}
	if err := g.Abort(impl.MessageTicket{ID: 77, ConnID: "conn-a"}, "policy"); !errors.Is(err, impl.ErrMessageUnknown) {
		t.Fatalf("unknown ticket: want ErrMessageUnknown, got %v", err)
	}
}

func TestCompleteMessageUpdatesStats(t *testing.T) {
	g := newBomb()
	ticket, err := g.BeginMessage("conn-a", 0x2, false)
	if err != nil {
		t.Fatalf("begin message: %v", err)
	}
	assembly, err := g.AppendFrame(ticket, []byte("hello"), true)
	if err != nil {
		t.Fatalf("finish: %v", err)
	}
	if !assembly.Complete || assembly.Bytes != 5 || assembly.Fragments != 1 {
		t.Fatalf("assembly = %+v", assembly)
	}
	stats := g.Stats()
	if stats.ActiveMessages != 0 || stats.ReassembledBytes != 5 {
		t.Fatalf("stats = %+v", stats)
	}
	if got := g.PendingBytes("conn-a"); got != 0 {
		t.Fatalf("pending bytes = %d, want 0", got)
	}
}

func TestCloseConnDropsPendingMessages(t *testing.T) {
	g := newBomb()
	for _, connID := range []string{"conn-a", "conn-b"} {
		ticket, err := g.BeginMessage(connID, 0x2, false)
		if err != nil {
			t.Fatalf("begin %s: %v", connID, err)
		}
		if _, err := g.AppendFrame(ticket, []byte("xx"), false); err != nil {
			t.Fatalf("append %s: %v", connID, err)
		}
	}
	if err := g.CloseConn("conn-a", "reset"); err != nil {
		t.Fatalf("close conn-a: %v", err)
	}
	if got := g.PendingMessages("conn-a"); got != 0 {
		t.Fatalf("pending conn-a = %d, want 0", got)
	}
	if got := g.PendingMessages("conn-b"); got != 1 {
		t.Fatalf("pending conn-b = %d, want 1", got)
	}
	if got := g.Stats().RejectedMessages; got != 1 {
		t.Fatalf("rejected messages = %d, want 1", got)
	}
	if err := g.CloseConn("ghost", "reset"); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("unknown conn: want ErrConnNotFound, got %v", err)
	}
}

func TestSnapshotRestoreKeepsPartialMessage(t *testing.T) {
	g := newBomb()
	ticket, err := g.BeginMessage("conn-a", 0x2, false)
	if err != nil {
		t.Fatalf("begin message: %v", err)
	}
	if _, err := g.AppendFrame(ticket, []byte("abc"), false); err != nil {
		t.Fatalf("append: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("snapshot: len=%d err=%v", len(data), err)
	}
	restored := impl.NewFragmentBombGuard(impl.BombConfig{
		MaxMessageBytes:   4096,
		MaxFragments:      4,
		MaxExpansionRatio: 8,
		MaxPendingPerConn: 2,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := restored.PendingMessages("conn-a"); got != 1 {
		t.Fatalf("pending messages = %d, want 1", got)
	}
	if got := restored.PendingBytes("conn-a"); got != 3 {
		t.Fatalf("pending bytes = %d, want 3", got)
	}
	assembly, err := restored.AppendFrame(ticket, []byte("de"), true)
	if err != nil {
		t.Fatalf("finish after restore: %v", err)
	}
	if !assembly.Complete || assembly.Bytes != 5 || assembly.Fragments != 2 {
		t.Fatalf("assembly after restore = %+v", assembly)
	}
	if got := restored.Stats().ReassembledBytes; got != 5 {
		t.Fatalf("reassembled bytes = %d, want 5", got)
	}
}

func TestConcurrentConnectionsAssembleIndependently(t *testing.T) {
	g := newBomb()
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			connID := fmt.Sprintf("conn-%02d", i)
			ticket, err := g.BeginMessage(connID, 0x2, false)
			if err != nil {
				t.Errorf("begin %s: %v", connID, err)
				return
			}
			assembly, err := g.AppendFrame(ticket, []byte("data"), true)
			if err != nil {
				t.Errorf("append %s: %v", connID, err)
				return
			}
			if !assembly.Complete || assembly.Bytes != 4 {
				t.Errorf("assembly %s = %+v", connID, assembly)
			}
		}(i)
	}
	wg.Wait()
	stats := g.Stats()
	if stats.ReassembledBytes != 40 || stats.ActiveMessages != 0 {
		t.Fatalf("stats = %+v", stats)
	}
}

package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-game-b-15"
)

func completePage(t *testing.T, s *impl.TextureStreamer, texID uint32, mip, page, prio int) impl.PageTicket {
	t.Helper()
	ticket, err := s.Request(texID, mip, page, prio)
	if err != nil {
		t.Fatalf("request %d/%d/%d: %v", texID, mip, page, err)
	}
	if err := s.Complete(ticket, impl.PageData{Bytes: []byte{0xAB}}); err != nil {
		t.Fatalf("complete %d/%d/%d: %v", texID, mip, page, err)
	}
	return ticket
}

func TestRequestRejectsInvalidPageAndTexture(t *testing.T) {
	s := impl.NewStreamer(impl.StreamCaps{MaxResident: 8, MaxPerTexture: 4, MaxEvictPerComplete: 2})
	if _, err := s.Request(0, 0, 0, 1); !errors.Is(err, impl.ErrInvalidTexture) {
		t.Fatalf("zero texture: want ErrInvalidTexture, got %v", err)
	}
	if _, err := s.Request(1, -1, 0, 1); !errors.Is(err, impl.ErrInvalidPage) {
		t.Fatalf("negative mip: want ErrInvalidPage, got %v", err)
	}
	if _, err := s.Request(1, 0, -3, 1); !errors.Is(err, impl.ErrInvalidPage) {
		t.Fatalf("negative page: want ErrInvalidPage, got %v", err)
	}
	if got := s.Stats().Pending; got != 0 {
		t.Fatalf("rejected requests left %d pending", got)
	}
}

func TestRequestRejectsInvalidPriority(t *testing.T) {
	s := impl.NewStreamer(impl.StreamCaps{MaxResident: 8, MaxPerTexture: 4, MaxEvictPerComplete: 2})
	if _, err := s.Request(1, 0, 0, 10); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("priority 10: want ErrInvalidPriority, got %v", err)
	}
	if _, err := s.Request(1, 0, 0, -1); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("priority -1: want ErrInvalidPriority, got %v", err)
	}
}

func TestRequestMergesSamePage(t *testing.T) {
	s := impl.NewStreamer(impl.StreamCaps{MaxResident: 8, MaxPerTexture: 4, MaxEvictPerComplete: 2})
	first, err := s.Request(4, 0, 2, 1)
	if err != nil {
		t.Fatalf("first request: %v", err)
	}
	second, err := s.Request(4, 0, 2, 7)
	if err != nil {
		t.Fatalf("second request: %v", err)
	}
	if first != second {
		t.Fatalf("same page must share one ticket: %+v vs %+v", first, second)
	}
	if got := s.Pending(4); got != 1 {
		t.Fatalf("pending = %d, want 1", got)
	}
}

func TestCompleteAddsResident(t *testing.T) {
	s := impl.NewStreamer(impl.StreamCaps{MaxResident: 8, MaxPerTexture: 4, MaxEvictPerComplete: 2})
	ticket, err := s.Request(3, 1, 4, 2)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if err := s.Complete(ticket, impl.PageData{Bytes: []byte{1, 2, 3}}); err != nil {
		t.Fatalf("complete: %v", err)
	}
	refs := s.Resident(3)
	if len(refs) != 1 {
		t.Fatalf("resident = %d pages, want 1", len(refs))
	}
	ref := refs[0]
	if ref.TexID != 3 || ref.Mip != 1 || ref.Page != 4 || ref.Priority != 2 {
		t.Fatalf("resident ref = %+v", ref)
	}
	st := s.Stats()
	if st.Resident != 1 || st.Completed != 1 || st.Pending != 0 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestCompleteUnknownTicket(t *testing.T) {
	s := impl.NewStreamer(impl.StreamCaps{MaxResident: 8, MaxPerTexture: 4, MaxEvictPerComplete: 2})
	ghost := impl.PageTicket{TexID: 42, Mip: 0, Page: 0, Gen: 1}
	if err := s.Complete(ghost, impl.PageData{}); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("want ErrUnknownTicket, got %v", err)
	}
	if got := s.Stats().Resident; got != 0 {
		t.Fatalf("resident = %d, want 0", got)
	}
}

func TestCancelThenLateCompleteDropped(t *testing.T) {
	s := impl.NewStreamer(impl.StreamCaps{MaxResident: 8, MaxPerTexture: 4, MaxEvictPerComplete: 2})
	ticket, err := s.Request(5, 0, 0, 4)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if err := s.Cancel(ticket); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if err := s.Complete(ticket, impl.PageData{Bytes: []byte{1}}); !errors.Is(err, impl.ErrStaleTicket) {
		t.Fatalf("late complete: want ErrStaleTicket, got %v", err)
	}
	if refs := s.Resident(5); len(refs) != 0 {
		t.Fatalf("cancelled page became resident: %+v", refs)
	}
	if got := s.Stats().Dropped; got != 1 {
		t.Fatalf("dropped = %d, want 1", got)
	}
}

func TestCancelIsIdempotent(t *testing.T) {
	s := impl.NewStreamer(impl.StreamCaps{MaxResident: 8, MaxPerTexture: 4, MaxEvictPerComplete: 2})
	ticket, err := s.Request(6, 0, 1, 3)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if err := s.Cancel(ticket); err != nil {
		t.Fatalf("first cancel: %v", err)
	}
	if err := s.Cancel(ticket); err != nil {
		t.Fatalf("repeated cancel must be a no-op, got %v", err)
	}
	ghost := impl.PageTicket{TexID: 6, Mip: 0, Page: 9, Gen: 77}
	if err := s.Cancel(ghost); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("want ErrUnknownTicket, got %v", err)
	}
}

func TestCompleteTwiceRejected(t *testing.T) {
	s := impl.NewStreamer(impl.StreamCaps{MaxResident: 8, MaxPerTexture: 4, MaxEvictPerComplete: 2})
	ticket, err := s.Request(2, 0, 0, 5)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if err := s.Complete(ticket, impl.PageData{Bytes: []byte{1}}); err != nil {
		t.Fatalf("first complete: %v", err)
	}
	if err := s.Complete(ticket, impl.PageData{Bytes: []byte{2}}); !errors.Is(err, impl.ErrTicketState) {
		t.Fatalf("second complete: want ErrTicketState, got %v", err)
	}
	if got := s.Stats().Resident; got != 1 {
		t.Fatalf("resident = %d, want 1", got)
	}
}

func TestResidentLimitEvictsLowestPriority(t *testing.T) {
	s := impl.NewStreamer(impl.StreamCaps{MaxResident: 2, MaxPerTexture: 2, MaxEvictPerComplete: 1})
	completePage(t, s, 7, 0, 0, 5)
	completePage(t, s, 7, 0, 1, 2)
	completePage(t, s, 7, 0, 2, 9)
	refs := s.Resident(7)
	if len(refs) != 2 {
		t.Fatalf("resident = %d pages, want 2", len(refs))
	}
	if refs[0].Page != 0 || refs[1].Page != 2 {
		t.Fatalf("lowest priority page must be evicted: %+v", refs)
	}
	if got := s.Stats().Evicted; got != 1 {
		t.Fatalf("evicted = %d, want 1", got)
	}
}

func TestCompleteRejectedWhenEvictBudgetExhausted(t *testing.T) {
	s := impl.NewStreamer(impl.StreamCaps{MaxResident: 1, MaxPerTexture: 1, MaxEvictPerComplete: 0})
	completePage(t, s, 8, 0, 0, 4)
	next, err := s.Request(8, 0, 1, 6)
	if err != nil {
		t.Fatalf("request next: %v", err)
	}
	if err := s.Complete(next, impl.PageData{Bytes: []byte{1}}); !errors.Is(err, impl.ErrResidentFull) {
		t.Fatalf("want ErrResidentFull, got %v", err)
	}
	refs := s.Resident(8)
	if len(refs) != 1 || refs[0].Page != 0 {
		t.Fatalf("failed complete changed residency: %+v", refs)
	}
}

func TestEvictRejectsBadRequests(t *testing.T) {
	s := impl.NewStreamer(impl.StreamCaps{MaxResident: 8, MaxPerTexture: 4, MaxEvictPerComplete: 2})
	if _, err := s.Evict(9, 0); !errors.Is(err, impl.ErrInvalidPage) {
		t.Fatalf("zero pages: want ErrInvalidPage, got %v", err)
	}
	if _, err := s.Evict(9, 1); !errors.Is(err, impl.ErrNoResidentPage) {
		t.Fatalf("want ErrNoResidentPage, got %v", err)
	}
}

func TestEvictReturnsLowestPriorityFirst(t *testing.T) {
	s := impl.NewStreamer(impl.StreamCaps{MaxResident: 4, MaxPerTexture: 4, MaxEvictPerComplete: 2})
	completePage(t, s, 11, 0, 0, 1)
	completePage(t, s, 11, 0, 1, 7)
	completePage(t, s, 11, 0, 2, 3)
	gone, err := s.Evict(11, 2)
	if err != nil {
		t.Fatalf("evict: %v", err)
	}
	if len(gone) != 2 {
		t.Fatalf("evicted %d pages, want 2", len(gone))
	}
	if gone[0].Page != 0 || gone[1].Page != 2 {
		t.Fatalf("eviction order = %+v, want pages 0 then 2", gone)
	}
	refs := s.Resident(11)
	if len(refs) != 1 || refs[0].Page != 1 || refs[0].Priority != 7 {
		t.Fatalf("remaining residency = %+v", refs)
	}
}

func TestConcurrentCompleteOnlyOnce(t *testing.T) {
	s := impl.NewStreamer(impl.StreamCaps{MaxResident: 4, MaxPerTexture: 4, MaxEvictPerComplete: 2})
	ticket, err := s.Request(12, 0, 0, 5)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	var okCount, rejectCount int
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := s.Complete(ticket, impl.PageData{Bytes: []byte{1}})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				okCount++
			case errors.Is(err, impl.ErrTicketState), errors.Is(err, impl.ErrStaleTicket):
				rejectCount++
			}
		}()
	}
	wg.Wait()
	if okCount != 1 || rejectCount != 7 {
		t.Fatalf("ok=%d rejected=%d, want 1 and 7", okCount, rejectCount)
	}
	if got := s.Stats().Resident; got != 1 {
		t.Fatalf("resident = %d, want 1", got)
	}
}

func TestRestoreKeepsGenerationMonotonic(t *testing.T) {
	s := impl.NewStreamer(impl.StreamCaps{MaxResident: 4, MaxPerTexture: 4, MaxEvictPerComplete: 2})
	first := completePage(t, s, 13, 0, 0, 3)
	snap := s.Snapshot()
	if err := s.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	next, err := s.Request(13, 0, 1, 2)
	if err != nil {
		t.Fatalf("request after restore: %v", err)
	}
	if next.Gen <= first.Gen {
		t.Fatalf("generation went backwards after restore: %d then %d", first.Gen, next.Gen)
	}
	if got := s.Stats().Resident; got != 1 {
		t.Fatalf("resident after restore = %d, want 1", got)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	s := impl.NewStreamer(impl.StreamCaps{MaxResident: 4, MaxPerTexture: 4, MaxEvictPerComplete: 2})
	completePage(t, s, 14, 0, 0, 2)
	before := s.Stats()
	dup := impl.PageRef{TexID: 14, Mip: 0, Page: 0, Priority: 2, Gen: 1}
	bad := impl.StreamSnapshot{
		NextGen:  5,
		Resident: []impl.PageRef{dup, dup},
	}
	if err := s.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("duplicate residency: want ErrBadSnapshot, got %v", err)
	}
	zeroGen := impl.StreamSnapshot{NextGen: 0}
	if err := s.Restore(zeroGen); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("zero generation: want ErrBadSnapshot, got %v", err)
	}
	after := s.Stats()
	if after != before {
		t.Fatalf("rejected restore changed stats: %+v -> %+v", before, after)
	}
	if refs := s.Resident(14); len(refs) != 1 {
		t.Fatalf("residency lost after rejected restore: %+v", refs)
	}
}

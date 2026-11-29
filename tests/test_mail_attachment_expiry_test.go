package task

import (
	"errors"
	"testing"

	impl "gsb/batch53-go-game-a-15"
)

func newBox() *impl.Mailbox {
	return impl.NewMailbox(impl.MailConfig{MaxMails: 8, MaxAttachBytes: 1000, DayMillis: 1000})
}

func attach(id uint64, bytes int, expire impl.UnixMilli) impl.Attachment {
	return impl.Attachment{ID: impl.AttachID(id), Name: "item", Bytes: bytes, ExpireAt: expire}
}

func wantAttachIDs(t *testing.T, got, want []impl.AttachID) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("attachments = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("attachments = %v, want %v", got, want)
		}
	}
}

func findMail(t *testing.T, box *impl.Mailbox, title string) impl.Mail {
	t.Helper()
	for _, m := range box.List(impl.MailFilter{}) {
		if m.Title == title {
			return m
		}
	}
	t.Fatalf("mail %q not found", title)
	return impl.Mail{}
}

func TestDeliverAssignsIncreasingIDs(t *testing.T) {
	box := newBox()
	first, err := box.Deliver(impl.Mail{Title: "a", Attachments: []impl.Attachment{attach(1, 10, 5000)}}, 1000)
	if err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	second, err := box.Deliver(impl.Mail{Title: "b", Attachments: []impl.Attachment{attach(2, 10, 5000)}}, 1001)
	if err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if first != 1 || second != 2 {
		t.Fatalf("mail ids = %d,%d, want 1,2", first, second)
	}
	if n := box.Count(); n != 2 {
		t.Fatalf("count = %d, want 2", n)
	}
}

func TestDeliverComputesDayBoundaryExpiry(t *testing.T) {
	box := newBox()
	if _, err := box.Deliver(impl.Mail{Title: "auto", Attachments: []impl.Attachment{attach(1, 10, 0)}}, 1000); err != nil {
		t.Fatalf("Deliver auto: %v", err)
	}
	if _, err := box.Deliver(impl.Mail{Title: "fixed", Attachments: []impl.Attachment{attach(2, 10, 1500)}}, 1200); err != nil {
		t.Fatalf("Deliver fixed: %v", err)
	}
	auto := findMail(t, box, "auto")
	if len(auto.Attachments) != 1 || auto.Attachments[0].ExpireAt != 2000 {
		t.Fatalf("auto expire = %+v, want 2000", auto.Attachments)
	}
	fixed := findMail(t, box, "fixed")
	if len(fixed.Attachments) != 1 || fixed.Attachments[0].ExpireAt != 1500 {
		t.Fatalf("fixed expire = %+v, want 1500", fixed.Attachments)
	}
}

func TestClaimMarksAttachmentsAndSumsBytes(t *testing.T) {
	box := newBox()
	mailID, err := box.Deliver(impl.Mail{Title: "reward", Attachments: []impl.Attachment{
		attach(1, 100, 5000),
		attach(2, 200, 5000),
	}}, 1000)
	if err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	res, err := box.Claim(mailID, []impl.AttachID{1, 2}, 2000)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	wantAttachIDs(t, res.Claimed, []impl.AttachID{1, 2})
	if res.Bytes != 300 {
		t.Fatalf("bytes = %d, want 300", res.Bytes)
	}
	wantAttachIDs(t, box.Unclaimed(mailID), nil)
}

func TestClaimTwiceReturnsAlreadyClaimed(t *testing.T) {
	box := newBox()
	mailID, err := box.Deliver(impl.Mail{Title: "dup", Attachments: []impl.Attachment{attach(7, 50, 5000)}}, 1000)
	if err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if _, err := box.Claim(mailID, []impl.AttachID{7}, 2000); err != nil {
		t.Fatalf("first Claim: %v", err)
	}
	res, err := box.Claim(mailID, []impl.AttachID{7}, 2000)
	if err != nil {
		t.Fatalf("second Claim: %v", err)
	}
	if len(res.Claimed) != 0 {
		t.Fatalf("claimed = %v, want none", res.Claimed)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].ID != 7 || res.Skipped[0].Code != impl.SkipClaimed {
		t.Fatalf("skipped = %+v", res.Skipped)
	}
}

func TestClaimExpiredAttachmentSkipped(t *testing.T) {
	box := newBox()
	mailID, err := box.Deliver(impl.Mail{Title: "old", Attachments: []impl.Attachment{attach(3, 40, 2000)}}, 1000)
	if err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	res, err := box.Claim(mailID, []impl.AttachID{3}, 2500)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if len(res.Claimed) != 0 {
		t.Fatalf("claimed = %v, want none", res.Claimed)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Code != impl.SkipExpired {
		t.Fatalf("skipped = %+v", res.Skipped)
	}
}

func TestClaimUnknownMailIsRejected(t *testing.T) {
	box := newBox()
	if _, err := box.Claim(99, []impl.AttachID{1}, 1000); !errors.Is(err, impl.ErrMailUnknown) {
		t.Fatalf("want ErrMailUnknown, got %v", err)
	}
}

func TestClaimUnknownAttachmentIsRejected(t *testing.T) {
	box := newBox()
	mailID, err := box.Deliver(impl.Mail{Title: "x", Attachments: []impl.Attachment{attach(1, 10, 5000)}}, 1000)
	if err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if _, err := box.Claim(mailID, []impl.AttachID{9}, 2000); !errors.Is(err, impl.ErrAttachUnknown) {
		t.Fatalf("want ErrAttachUnknown, got %v", err)
	}
	wantAttachIDs(t, box.Unclaimed(mailID), []impl.AttachID{1})
}

func TestClaimAllCoversAllMails(t *testing.T) {
	box := newBox()
	if _, err := box.Deliver(impl.Mail{Title: "m1", Attachments: []impl.Attachment{attach(1, 10, 5000), attach(2, 20, 5000)}}, 1000); err != nil {
		t.Fatalf("Deliver m1: %v", err)
	}
	if _, err := box.Deliver(impl.Mail{Title: "m2", Attachments: []impl.Attachment{attach(3, 30, 5000)}}, 1001); err != nil {
		t.Fatalf("Deliver m2: %v", err)
	}
	res, err := box.ClaimAll(2000)
	if err != nil {
		t.Fatalf("ClaimAll: %v", err)
	}
	if len(res.Claimed) != 3 || res.Bytes != 60 {
		t.Fatalf("claimed = %v bytes = %d, want 3 and 60", res.Claimed, res.Bytes)
	}
	again, err := box.ClaimAll(2000)
	if err != nil {
		t.Fatalf("second ClaimAll: %v", err)
	}
	if len(again.Claimed) != 0 || len(again.Skipped) != 3 {
		t.Fatalf("second claimed = %v skipped = %v", again.Claimed, again.Skipped)
	}
}

func TestExpireCountsNewlyExpiredAttachments(t *testing.T) {
	box := newBox()
	if _, err := box.Deliver(impl.Mail{Title: "e", Attachments: []impl.Attachment{attach(1, 10, 2000), attach(2, 20, 2000)}}, 1000); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if n := box.Expire(1999); n != 0 {
		t.Fatalf("expire before deadline = %d, want 0", n)
	}
	if n := box.Expire(2001); n != 2 {
		t.Fatalf("expire after deadline = %d, want 2", n)
	}
	if n := box.Expire(3000); n != 0 {
		t.Fatalf("second expire = %d, want 0", n)
	}
}

func TestListFiltersUnclaimedMails(t *testing.T) {
	box := newBox()
	first, err := box.Deliver(impl.Mail{Title: "taken", Attachments: []impl.Attachment{attach(1, 10, 5000)}}, 1000)
	if err != nil {
		t.Fatalf("Deliver first: %v", err)
	}
	if _, err := box.Deliver(impl.Mail{Title: "open", Attachments: []impl.Attachment{attach(2, 20, 5000)}}, 1001); err != nil {
		t.Fatalf("Deliver second: %v", err)
	}
	if _, err := box.Claim(first, []impl.AttachID{1}, 2000); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	got := box.List(impl.MailFilter{OnlyUnclaimed: true})
	if len(got) != 1 || got[0].Title != "open" {
		t.Fatalf("list = %+v, want only open", got)
	}
}

func TestListIncludesExpiredWhenAsked(t *testing.T) {
	box := newBox()
	if _, err := box.Deliver(impl.Mail{Title: "gone", Attachments: []impl.Attachment{attach(1, 10, 2000)}}, 1000); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if n := box.Expire(2001); n != 1 {
		t.Fatalf("expire = %d, want 1", n)
	}
	if got := box.List(impl.MailFilter{}); len(got) != 0 {
		t.Fatalf("default list = %+v, want empty", got)
	}
	got := box.List(impl.MailFilter{IncludeExpired: true})
	if len(got) != 1 || got[0].Title != "gone" {
		t.Fatalf("list with expired = %+v", got)
	}
	if len(got[0].Attachments) != 1 || got[0].Attachments[0].Claimed {
		t.Fatalf("expired attachment view = %+v", got[0].Attachments)
	}
}

func TestPurgeRemovesFullyExpiredMails(t *testing.T) {
	box := newBox()
	if _, err := box.Deliver(impl.Mail{Title: "dead", Attachments: []impl.Attachment{attach(1, 10, 2000)}}, 1000); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if n := box.Expire(2001); n != 1 {
		t.Fatalf("expire = %d, want 1", n)
	}
	if n := box.Purge(2001); n != 1 {
		t.Fatalf("purge = %d, want 1", n)
	}
	if n := box.Count(); n != 0 {
		t.Fatalf("count after purge = %d, want 0", n)
	}
	if got := box.List(impl.MailFilter{IncludeExpired: true}); len(got) != 0 {
		t.Fatalf("list after purge = %+v, want empty", got)
	}
}

func TestMailboxEvictsOldestNonCritical(t *testing.T) {
	box := impl.NewMailbox(impl.MailConfig{MaxMails: 2, MaxAttachBytes: 1000, DayMillis: 1000})
	for i, title := range []string{"oldest", "middle", "newest"} {
		if _, err := box.Deliver(impl.Mail{Title: title, Attachments: []impl.Attachment{attach(uint64(i+1), 10, 5000)}}, impl.UnixMilli(1000+i)); err != nil {
			t.Fatalf("Deliver %s: %v", title, err)
		}
	}
	if n := box.Count(); n != 2 {
		t.Fatalf("count = %d, want 2", n)
	}
	got := box.List(impl.MailFilter{})
	if len(got) != 2 || got[0].Title != "middle" || got[1].Title != "newest" {
		t.Fatalf("list = %+v, want middle,newest", got)
	}
}

func TestCriticalMailBlocksEviction(t *testing.T) {
	box := impl.NewMailbox(impl.MailConfig{MaxMails: 1, MaxAttachBytes: 1000, DayMillis: 1000})
	if _, err := box.Deliver(impl.Mail{Title: "important", Critical: true, Attachments: []impl.Attachment{attach(1, 10, 5000)}}, 1000); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if _, err := box.Deliver(impl.Mail{Title: "extra", Attachments: []impl.Attachment{attach(2, 10, 5000)}}, 1001); !errors.Is(err, impl.ErrMailboxFull) {
		t.Fatalf("want ErrMailboxFull, got %v", err)
	}
	if n := box.Count(); n != 1 {
		t.Fatalf("count = %d, want 1", n)
	}
	got := box.List(impl.MailFilter{})
	if len(got) != 1 || got[0].Title != "important" {
		t.Fatalf("list = %+v", got)
	}
}

func TestUnclaimedListsRemainingAttachments(t *testing.T) {
	box := newBox()
	mailID, err := box.Deliver(impl.Mail{Title: "multi", Attachments: []impl.Attachment{
		attach(1, 10, 5000),
		attach(2, 20, 5000),
		attach(3, 30, 5000),
	}}, 1000)
	if err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if _, err := box.Claim(mailID, []impl.AttachID{1}, 2000); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	wantAttachIDs(t, box.Unclaimed(mailID), []impl.AttachID{2, 3})
}

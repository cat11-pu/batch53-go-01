package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	ErrMailUnknown   = errors.New("mail unknown")
	ErrAttachUnknown = errors.New("attachment unknown")
	ErrMailboxFull   = errors.New("mailbox full")
	ErrInvalidMail   = errors.New("invalid mail")
)

// 领取结果中跳过附件的两种原因码。
const (
	SkipExpired = "expired"
	SkipClaimed = "already_claimed"
)

// UnixMilli 是毫秒级时间戳。
type UnixMilli int64

// MailID 是邮件编号，从 1 起递增。
type MailID uint64

// AttachID 是附件编号。
type AttachID uint64

// Attachment 是邮件里的一个附件。
type Attachment struct {
	ID       AttachID
	Name     string
	Bytes    int
	ExpireAt UnixMilli
	Claimed  bool
	expired  bool
}

// Mail 是一封待投递的邮件。
type Mail struct {
	Title       string
	Sender      string
	Critical    bool
	Attachments []Attachment
}

// SkippedAttachment 记录未领取附件的原因码。
type SkippedAttachment struct {
	ID   AttachID
	Code string
}

// ClaimResult 是一次领取的结算结果。
type ClaimResult struct {
	Claimed []AttachID
	Bytes   int
	Skipped []SkippedAttachment
}

// MailFilter 是邮件列表的过滤条件。
type MailFilter struct {
	OnlyUnclaimed  bool
	IncludeExpired bool
	Sender         string
}

// MailConfig 是邮箱条数上限、附件总字节上限与服务器日界长度。
type MailConfig struct {
	MaxMails       int
	MaxAttachBytes int
	DayMillis      UnixMilli
}

// storedMail 是邮箱内部保存的邮件，附件按投递顺序排列。
type storedMail struct {
	Mail
	id      MailID
	evictNo uint64
}

// evictOrder 给淘汰候选按投递顺序排序，关键邮件不会出现在候选里。
type evictOrder []*storedMail

func (e evictOrder) Len() int           { return len(e) }
func (e evictOrder) Less(i, j int) bool { return e[i].evictNo < e[j].evictNo }
func (e evictOrder) Swap(i, j int)      { e[i], e[j] = e[j], e[i] }

// MailAttachment 维护邮件、附件过期时刻与领取状态。
type MailAttachment struct {
	mu           sync.Mutex
	cfg          MailConfig
	mails        []*storedMail
	nextMailID   MailID
	nextAttachID AttachID
	clock        UnixMilli
}

// Mailbox 是对外暴露的邮箱类型别名。
type Mailbox = MailAttachment

// NewMailbox 建立邮箱。
func NewMailbox(cfg MailConfig) *Mailbox {
	return &Mailbox{
		cfg:          cfg,
		nextMailID:   1,
		nextAttachID: 1,
	}
}

// Deliver 投递一封邮件并返回邮件编号。
func (m *MailAttachment) Deliver(mail Mail, now UnixMilli) (MailID, error) {
	if len(mail.Attachments) == 0 {
		return 0, ErrInvalidMail
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if now > m.clock {
		m.clock = now
	}

	stored := &storedMail{
		Mail: Mail{
			Title:       mail.Title,
			Sender:      mail.Sender,
			Critical:    mail.Critical,
			Attachments: make([]Attachment, len(mail.Attachments)),
		},
		id:      m.nextMailID,
		evictNo: uint64(m.nextMailID),
	}

	maxExplicit := AttachID(0)
	for i, att := range mail.Attachments {
		att.Claimed = false
		att.expired = false
		if att.ExpireAt == 0 {
			att.ExpireAt = (now/m.cfg.DayMillis + 1) * m.cfg.DayMillis
		}
		stored.Attachments[i] = att
		if att.ID > maxExplicit {
			maxExplicit = att.ID
		}
	}

	// 未填编号的附件按邮箱内递增序号补齐，并保证后续编号不与显式编号冲突。
	for i := range stored.Attachments {
		if stored.Attachments[i].ID == 0 {
			stored.Attachments[i].ID = m.nextAttachID
		}
		if stored.Attachments[i].ID >= m.nextAttachID {
			m.nextAttachID = stored.Attachments[i].ID + 1
		}
	}
	if maxExplicit >= m.nextAttachID {
		m.nextAttachID = maxExplicit + 1
	}

	incomingBytes := mailBytes(stored)

	// 先在工作副本上模拟淘汰，腾不出空间时不改动现有邮件。
	working := make([]*storedMail, len(m.mails))
	copy(working, m.mails)
	currentBytes := m.attachBytesLocked()

	for (m.cfg.MaxMails > 0 && len(working)+1 > m.cfg.MaxMails) ||
		(m.cfg.MaxAttachBytes > 0 && currentBytes+incomingBytes > m.cfg.MaxAttachBytes) {
		oldest := oldestEvictable(working)
		if oldest < 0 {
			return 0, ErrMailboxFull
		}
		currentBytes -= mailBytes(working[oldest])
		working = append(working[:oldest], working[oldest+1:]...)
	}

	m.mails = append(working, stored)
	m.nextMailID++
	return stored.id, nil
}

// Claim 领取一封邮件里指定的附件。
func (m *MailAttachment) Claim(mailID MailID, attIDs []AttachID, now UnixMilli) (ClaimResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if now > m.clock {
		m.clock = now
	}

	target := m.findMailLocked(mailID)
	if target == nil {
		return ClaimResult{}, ErrMailUnknown
	}

	// 未知附件校验在前，任何错误下都不改动状态。
	for _, id := range attIDs {
		if findAttachment(target, id) < 0 {
			return ClaimResult{}, ErrAttachUnknown
		}
	}

	result := ClaimResult{Claimed: []AttachID{}, Skipped: []SkippedAttachment{}}
	for _, id := range attIDs {
		idx := findAttachment(target, id)
		att := &target.Attachments[idx]
		switch {
		case att.Claimed:
			result.Skipped = append(result.Skipped, SkippedAttachment{ID: id, Code: SkipClaimed})
		case att.expired || now >= att.ExpireAt:
			result.Skipped = append(result.Skipped, SkippedAttachment{ID: id, Code: SkipExpired})
		default:
			att.Claimed = true
			result.Claimed = append(result.Claimed, id)
			result.Bytes += att.Bytes
		}
	}
	return result, nil
}

// ClaimAll 领取全部邮件里可领的附件。
func (m *MailAttachment) ClaimAll(now UnixMilli) (ClaimResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if now > m.clock {
		m.clock = now
	}

	result := ClaimResult{Claimed: []AttachID{}, Skipped: []SkippedAttachment{}}
	for _, mail := range m.mails {
		for i := range mail.Attachments {
			att := &mail.Attachments[i]
			switch {
			case att.Claimed:
				result.Skipped = append(result.Skipped, SkippedAttachment{ID: att.ID, Code: SkipClaimed})
			case att.expired || now >= att.ExpireAt:
				result.Skipped = append(result.Skipped, SkippedAttachment{ID: att.ID, Code: SkipExpired})
			default:
				att.Claimed = true
				result.Claimed = append(result.Claimed, att.ID)
				result.Bytes += att.Bytes
			}
		}
	}
	return result, nil
}

// Expire 扫描并标记已过期的附件，返回新标记条数。
func (m *MailAttachment) Expire(now UnixMilli) int {
	m.mu.Lock()
	defer m.mu.Unlock()

	if now > m.clock {
		m.clock = now
	}

	newly := 0
	for _, mail := range m.mails {
		for i := range mail.Attachments {
			att := &mail.Attachments[i]
			if !att.Claimed && !att.expired && now >= att.ExpireAt {
				att.expired = true
				newly++
			}
		}
	}
	return newly
}

// List 按投递顺序返回满足过滤条件的邮件。
func (m *MailAttachment) List(filter MailFilter) []Mail {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]Mail, 0, len(m.mails))
	for _, mail := range m.mails {
		if filter.Sender != "" && mail.Sender != filter.Sender {
			continue
		}

		allExpired := true
		hasUnclaimedOpen := false
		for i := range mail.Attachments {
			att := &mail.Attachments[i]
			isExpired := att.expired || m.clock >= att.ExpireAt
			if !isExpired {
				allExpired = false
			}
			if !att.Claimed && !isExpired {
				hasUnclaimedOpen = true
			}
		}

		if !filter.IncludeExpired && allExpired {
			continue
		}
		if filter.OnlyUnclaimed && !hasUnclaimedOpen {
			continue
		}
		out = append(out, cloneMail(mail.Mail))
	}
	return out
}

// Purge 物理删除附件全部过期的邮件并返回条数。
func (m *MailAttachment) Purge(now UnixMilli) int {
	m.mu.Lock()
	defer m.mu.Unlock()

	if now > m.clock {
		m.clock = now
	}

	kept := make([]*storedMail, 0, len(m.mails))
	removed := 0
	for _, mail := range m.mails {
		if m.isExpiredLocked(mail, now) {
			removed++
			continue
		}
		kept = append(kept, mail)
	}
	m.mails = kept
	return removed
}

// Unclaimed 返回某封邮件里尚未领取的附件编号。
func (m *MailAttachment) Unclaimed(mailID MailID) []AttachID {
	m.mu.Lock()
	defer m.mu.Unlock()

	target := m.findMailLocked(mailID)
	if target == nil {
		return nil
	}

	out := []AttachID{}
	for i := range target.Attachments {
		if !target.Attachments[i].Claimed {
			out = append(out, target.Attachments[i].ID)
		}
	}
	return out
}

// Bytes 返回邮箱内附件总字节数。
func (m *MailAttachment) Bytes() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.attachBytesLocked()
}

// Count 返回邮箱内邮件条数。
func (m *MailAttachment) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.mails)
}

// IsExpired 报告某封邮件的附件是否全部过期。
func (m *MailAttachment) IsExpired(mailID MailID, now UnixMilli) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	target := m.findMailLocked(mailID)
	if target == nil {
		return false
	}
	return m.isExpiredLocked(target, now)
}

func (m *MailAttachment) findMailLocked(mailID MailID) *storedMail {
	for _, mail := range m.mails {
		if mail.id == mailID {
			return mail
		}
	}
	return nil
}

// isExpiredLocked 判断一封邮件的附件是否全部到达过期时刻（已领附件不阻止判定）。
func (m *MailAttachment) isExpiredLocked(mail *storedMail, now UnixMilli) bool {
	if now > m.clock {
		m.clock = now
	}
	for i := range mail.Attachments {
		att := &mail.Attachments[i]
		if !att.expired && now < att.ExpireAt {
			return false
		}
	}
	return true
}

func (m *MailAttachment) attachBytesLocked() int {
	total := 0
	for _, mail := range m.mails {
		total += mailBytes(mail)
	}
	return total
}

func mailBytes(mail *storedMail) int {
	total := 0
	for i := range mail.Attachments {
		total += mail.Attachments[i].Bytes
	}
	return total
}

func findAttachment(mail *storedMail, id AttachID) int {
	for i := range mail.Attachments {
		if mail.Attachments[i].ID == id {
			return i
		}
	}
	return -1
}

// oldestEvictable 返回最旧的可淘汰（非关键）邮件下标，全部关键时返回 -1。
func oldestEvictable(mails []*storedMail) int {
	candidates := make([]*storedMail, 0, len(mails))
	for _, mail := range mails {
		if !mail.Critical {
			candidates = append(candidates, mail)
		}
	}
	if len(candidates) == 0 {
		return -1
	}
	sort.Sort(evictOrder(candidates))
	for i, mail := range mails {
		if mail == candidates[0] {
			return i
		}
	}
	return -1
}

func cloneMail(mail Mail) Mail {
	clone := mail
	clone.Attachments = append([]Attachment(nil), mail.Attachments...)
	return clone
}

package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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

// MailAttachment 维护邮件、附件过期时刻与领取状态。
type MailAttachment struct {
	cfg MailConfig
}

// Mailbox 是对外暴露的邮箱类型别名。
type Mailbox = MailAttachment

// NewMailbox 建立邮箱。
func NewMailbox(cfg MailConfig) *Mailbox {
	return &Mailbox{cfg: cfg}
}

// Deliver 投递一封邮件并返回邮件编号。
func (m *MailAttachment) Deliver(mail Mail, now UnixMilli) (MailID, error) {
	return 0, errNotImplemented
}

// Claim 领取一封邮件里指定的附件。
func (m *MailAttachment) Claim(mailID MailID, attIDs []AttachID, now UnixMilli) (ClaimResult, error) {
	return ClaimResult{}, errNotImplemented
}

// ClaimAll 领取全部邮件里可领的附件。
func (m *MailAttachment) ClaimAll(now UnixMilli) (ClaimResult, error) {
	return ClaimResult{}, errNotImplemented
}

// Expire 扫描并标记已过期的附件，返回新标记条数。
func (m *MailAttachment) Expire(now UnixMilli) int {
	return 0
}

// List 按投递顺序返回满足过滤条件的邮件。
func (m *MailAttachment) List(filter MailFilter) []Mail {
	return nil
}

// Purge 物理删除附件全部过期的邮件并返回条数。
func (m *MailAttachment) Purge(now UnixMilli) int {
	return 0
}

// Unclaimed 返回某封邮件里尚未领取的附件编号。
func (m *MailAttachment) Unclaimed(mailID MailID) []AttachID {
	return nil
}

// Bytes 返回邮箱内附件总字节数。
func (m *MailAttachment) Bytes() int {
	return 0
}

// Count 返回邮箱内邮件条数。
func (m *MailAttachment) Count() int {
	return 0
}

// IsExpired 报告某封邮件的附件是否全部过期。
func (m *MailAttachment) IsExpired(mailID MailID, now UnixMilli) bool {
	return false
}

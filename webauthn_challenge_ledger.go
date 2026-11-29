package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidInput         = errors.New("invalid input")
	ErrHandleConflict       = errors.New("user handle already bound")
	ErrHandleUnknown        = errors.New("user handle unknown")
	ErrQuotaExceeded        = errors.New("outstanding challenge quota exceeded")
	ErrTooManyCredentials   = errors.New("too many allowed credentials")
	ErrTicketUnknown        = errors.New("challenge ticket unknown")
	ErrTicketExpired        = errors.New("challenge ticket expired")
	ErrTicketConsumed       = errors.New("challenge ticket already consumed")
	ErrRPIDMismatch         = errors.New("relying party id mismatch")
	ErrUserHandleMismatch   = errors.New("user handle mismatch")
	ErrCredentialNotAllowed = errors.New("credential not in allow list")
	ErrCredentialUnknown    = errors.New("credential unknown")
	ErrCounterReplay        = errors.New("signature counter replay")
	ErrInvalidSnapshot      = errors.New("invalid snapshot")
)

// LedgerConfig 是挑战登记簿的容量配置。
type LedgerConfig struct {
	MaxOutstandingPerRP   int
	MaxAllowedCredentials int
}

// CredentialID 是凭据标识。
type CredentialID string

// Subject 是解析出的主体。
type Subject struct {
	ID          string
	RPID        string
	DisplayName string
}

// Assertion 是浏览器端提交的断言。
type Assertion struct {
	CredentialID CredentialID
	Signature    string
	Counter      uint32
	ClientTime   time.Time
}

// Ceremony 是一次成功消费的仪式结果。
type Ceremony struct {
	TicketID     string
	RPID         string
	Subject      Subject
	CredentialID CredentialID
	Challenge    string
	ConsumedAt   time.Time
}

// ChallengeTicket 既承载一张挑战票据的字段，也持有同一份登记簿状态。
type ChallengeTicket struct {
	TicketID           string
	RPID               string
	UserHandle         string
	Challenge          string
	AllowedCredentials []CredentialID
	ExpiresAt          time.Time

	state *ledgerState
}

type ledgerState struct {
	mu          sync.Mutex
	cfg         LedgerConfig
	subjects    map[string]map[string]Subject
	credentials map[CredentialID]*credentialRecord
	tickets     map[string]*ticketRecord
}

type ticketStatus string

const (
	ticketPending  ticketStatus = "pending"
	ticketConsumed ticketStatus = "consumed"
	ticketExpired  ticketStatus = "expired"
)

type credentialRecord struct {
	RPID    string
	Handle  string
	Counter uint32
}

type ticketRecord struct {
	TicketID           string
	RPID               string
	UserHandle         string
	Challenge          string
	AllowedCredentials []CredentialID
	ExpiresAt          time.Time
	Status             ticketStatus
}

// NewChallengeTicket 建立挑战登记簿。
func NewChallengeTicket(cfg LedgerConfig) *ChallengeTicket {
	return &ChallengeTicket{state: &ledgerState{
		cfg:         cfg,
		subjects:    make(map[string]map[string]Subject),
		credentials: make(map[CredentialID]*credentialRecord),
		tickets:     make(map[string]*ticketRecord),
	}}
}

// RegisterSubject 在同一 rpID 下登记 userHandle 与主体的绑定。
func (t *ChallengeTicket) RegisterSubject(rpID, handle, displayName string) (Subject, error) {
	if rpID == "" || handle == "" {
		return Subject{}, ErrInvalidInput
	}
	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	if t.state.subjects[rpID] == nil {
		t.state.subjects[rpID] = make(map[string]Subject)
	}
	if _, exists := t.state.subjects[rpID][handle]; exists {
		return Subject{}, ErrHandleConflict
	}
	id, err := randomToken("subj-", 16)
	if err != nil {
		return Subject{}, err
	}
	subject := Subject{ID: id, RPID: rpID, DisplayName: displayName}
	t.state.subjects[rpID][handle] = subject
	return subject, nil
}

// RegisterCredential 把凭据登记到某个 userHandle 名下。
func (t *ChallengeTicket) RegisterCredential(rpID string, cred CredentialID, handle string) error {
	if rpID == "" || handle == "" || cred == "" {
		return ErrInvalidInput
	}
	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	if _, ok := t.state.subjects[rpID][handle]; !ok {
		return ErrHandleUnknown
	}
	if _, exists := t.state.credentials[cred]; exists {
		return nil
	}
	t.state.credentials[cred] = &credentialRecord{RPID: rpID, Handle: handle}
	return nil
}

// Issue 签发一张与 rpID、userHandle、允许凭据集合绑定的挑战。
func (t *ChallengeTicket) Issue(rpID, userHandle string, allow []CredentialID, ttl time.Duration) (ChallengeTicket, error) {
	if rpID == "" {
		return ChallengeTicket{}, ErrInvalidInput
	}
	if userHandle == "" && len(allow) > 0 {
		return ChallengeTicket{}, ErrInvalidInput
	}
	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	if t.state.cfg.MaxAllowedCredentials > 0 && len(allow) > t.state.cfg.MaxAllowedCredentials {
		return ChallengeTicket{}, ErrTooManyCredentials
	}
	now := time.Now()
	if t.state.cfg.MaxOutstandingPerRP > 0 &&
		t.state.outstandingLocked(rpID, now) >= t.state.cfg.MaxOutstandingPerRP {
		return ChallengeTicket{}, ErrQuotaExceeded
	}
	ticketID, err := t.state.uniqueTicketIDLocked()
	if err != nil {
		return ChallengeTicket{}, err
	}
	challenge, err := t.state.uniqueChallengeLocked()
	if err != nil {
		return ChallengeTicket{}, err
	}
	rec := &ticketRecord{
		TicketID:           ticketID,
		RPID:               rpID,
		UserHandle:         userHandle,
		Challenge:          challenge,
		AllowedCredentials: append([]CredentialID(nil), allow...),
		ExpiresAt:          now.Add(ttl),
		Status:             ticketPending,
	}
	t.state.tickets[ticketID] = rec
	return ChallengeTicket{
		TicketID:           rec.TicketID,
		RPID:               rec.RPID,
		UserHandle:         rec.UserHandle,
		Challenge:          rec.Challenge,
		AllowedCredentials: append([]CredentialID(nil), rec.AllowedCredentials...),
		ExpiresAt:          rec.ExpiresAt,
		state:              t.state,
	}, nil
}

// Consume 消费一张挑战并返回仪式结果。
func (t *ChallengeTicket) Consume(ticketID, rpID, userHandle string, assertion Assertion) (Ceremony, error) {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	rec, ok := t.state.tickets[ticketID]
	if !ok {
		return Ceremony{}, ErrTicketUnknown
	}
	switch rec.Status {
	case ticketConsumed:
		return Ceremony{}, ErrTicketConsumed
	case ticketExpired:
		return Ceremony{}, ErrTicketExpired
	}
	now := assertion.ClientTime
	if !now.Before(rec.ExpiresAt) {
		rec.Status = ticketExpired
		return Ceremony{}, ErrTicketExpired
	}
	if !rpIDMatches(rec.RPID, rpID) {
		return Ceremony{}, ErrRPIDMismatch
	}
	if rec.UserHandle != "" && userHandle != rec.UserHandle {
		return Ceremony{}, ErrUserHandleMismatch
	}
	if len(rec.AllowedCredentials) > 0 && !credentialAllowed(rec.AllowedCredentials, assertion.CredentialID) {
		return Ceremony{}, ErrCredentialNotAllowed
	}
	cred, ok := t.state.credentials[assertion.CredentialID]
	if !ok {
		return Ceremony{}, ErrCredentialUnknown
	}
	if assertion.Counter <= cred.Counter {
		return Ceremony{}, ErrCounterReplay
	}

	var subject Subject
	if rec.UserHandle != "" {
		subject, ok = t.state.subjects[rec.RPID][rec.UserHandle]
	} else {
		subject, ok = t.state.subjects[cred.RPID][cred.Handle]
	}
	if !ok {
		return Ceremony{}, ErrHandleUnknown
	}

	cred.Counter = assertion.Counter
	rec.Status = ticketConsumed
	return Ceremony{
		TicketID:     rec.TicketID,
		RPID:         rec.RPID,
		Subject:      subject,
		CredentialID: assertion.CredentialID,
		Challenge:    rec.Challenge,
		ConsumedAt:   now,
	}, nil
}

// Cancel 作废一张尚未消费的挑战。
func (t *ChallengeTicket) Cancel(ticketID string) error {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	rec, ok := t.state.tickets[ticketID]
	if !ok {
		return ErrTicketUnknown
	}
	if rec.Status == ticketConsumed {
		return ErrTicketConsumed
	}
	delete(t.state.tickets, ticketID)
	return nil
}

// Outstanding 返回某 rpID 尚未消费且未过期的挑战数量。
func (t *ChallengeTicket) Outstanding(rpID string) int {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()
	return t.state.outstandingLocked(rpID, time.Now())
}

// Sweep 清理已过期的挑战并返回清理条数。
func (t *ChallengeTicket) Sweep(now time.Time) int {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	swept := 0
	for id, rec := range t.state.tickets {
		if rec.Status == ticketPending && !now.Before(rec.ExpiresAt) {
			delete(t.state.tickets, id)
			swept++
		}
	}
	return swept
}

// ResolveUserHandle 在同一 rpID 下把 userHandle 解析为主体。
func (t *ChallengeTicket) ResolveUserHandle(rpID, handle string) (Subject, error) {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	subject, ok := t.state.subjects[rpID][handle]
	if !ok {
		return Subject{}, ErrHandleUnknown
	}
	return subject, nil
}

// Snapshot 导出登记簿状态。
func (t *ChallengeTicket) Snapshot() ([]byte, error) {
	t.state.mu.Lock()
	defer t.state.mu.Unlock()

	snap := snapshotData{
		Config:   t.state.cfg,
		Subjects: make(map[string]map[string]Subject, len(t.state.subjects)),
	}
	for rpID, handles := range t.state.subjects {
		copied := make(map[string]Subject, len(handles))
		for handle, subject := range handles {
			copied[handle] = subject
		}
		snap.Subjects[rpID] = copied
	}
	for id, cred := range t.state.credentials {
		snap.Credentials = append(snap.Credentials, snapshotCredential{
			ID:      id,
			RPID:    cred.RPID,
			Handle:  cred.Handle,
			Counter: cred.Counter,
		})
	}
	for _, rec := range t.state.tickets {
		snap.Tickets = append(snap.Tickets, snapshotTicket{
			TicketID:           rec.TicketID,
			RPID:               rec.RPID,
			UserHandle:         rec.UserHandle,
			Challenge:          rec.Challenge,
			AllowedCredentials: append([]CredentialID(nil), rec.AllowedCredentials...),
			ExpiresAt:          rec.ExpiresAt,
			Status:             string(rec.Status),
		})
	}
	return json.Marshal(snap)
}

// Restore 用导出内容重建登记簿状态。
func (t *ChallengeTicket) Restore(data []byte) error {
	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}

	subjects := make(map[string]map[string]Subject, len(snap.Subjects))
	for rpID, handles := range snap.Subjects {
		copied := make(map[string]Subject, len(handles))
		for handle, subject := range handles {
			copied[handle] = subject
		}
		subjects[rpID] = copied
	}
	credentials := make(map[CredentialID]*credentialRecord, len(snap.Credentials))
	for _, entry := range snap.Credentials {
		if entry.ID == "" {
			return ErrInvalidSnapshot
		}
		credentials[entry.ID] = &credentialRecord{
			RPID:    entry.RPID,
			Handle:  entry.Handle,
			Counter: entry.Counter,
		}
	}
	tickets := make(map[string]*ticketRecord, len(snap.Tickets))
	for _, entry := range snap.Tickets {
		if entry.TicketID == "" {
			return ErrInvalidSnapshot
		}
		switch ticketStatus(entry.Status) {
		case ticketPending, ticketConsumed, ticketExpired:
		default:
			return ErrInvalidSnapshot
		}
		tickets[entry.TicketID] = &ticketRecord{
			TicketID:           entry.TicketID,
			RPID:               entry.RPID,
			UserHandle:         entry.UserHandle,
			Challenge:          entry.Challenge,
			AllowedCredentials: append([]CredentialID(nil), entry.AllowedCredentials...),
			ExpiresAt:          entry.ExpiresAt,
			Status:             ticketStatus(entry.Status),
		}
	}

	t.state.mu.Lock()
	defer t.state.mu.Unlock()
	t.state.cfg = snap.Config
	t.state.subjects = subjects
	t.state.credentials = credentials
	t.state.tickets = tickets
	return nil
}

type snapshotCredential struct {
	ID      CredentialID `json:"id"`
	RPID    string       `json:"rpId"`
	Handle  string       `json:"handle"`
	Counter uint32       `json:"counter"`
}

type snapshotTicket struct {
	TicketID           string         `json:"ticketId"`
	RPID               string         `json:"rpId"`
	UserHandle         string         `json:"userHandle"`
	Challenge          string         `json:"challenge"`
	AllowedCredentials []CredentialID `json:"allowedCredentials"`
	ExpiresAt          time.Time      `json:"expiresAt"`
	Status             string         `json:"status"`
}

type snapshotData struct {
	Config      LedgerConfig                  `json:"config"`
	Subjects    map[string]map[string]Subject `json:"subjects"`
	Credentials []snapshotCredential          `json:"credentials"`
	Tickets     []snapshotTicket              `json:"tickets"`
}

func (s *ledgerState) outstandingLocked(rpID string, now time.Time) int {
	count := 0
	for _, rec := range s.tickets {
		if rec.RPID == rpID && rec.Status == ticketPending && now.Before(rec.ExpiresAt) {
			count++
		}
	}
	return count
}

func (s *ledgerState) uniqueTicketIDLocked() (string, error) {
	for {
		id, err := randomToken("tkt-", 16)
		if err != nil {
			return "", err
		}
		if _, exists := s.tickets[id]; !exists {
			return id, nil
		}
	}
}

func (s *ledgerState) uniqueChallengeLocked() (string, error) {
	for {
		challenge, err := randomToken("", 32)
		if err != nil {
			return "", err
		}
		duplicate := false
		for _, rec := range s.tickets {
			if rec.Challenge == challenge {
				duplicate = true
				break
			}
		}
		if !duplicate {
			return challenge, nil
		}
	}
}

func randomToken(prefix string, size int) (string, error) {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(buf), nil
}

func rpIDMatches(bound, presented string) bool {
	if presented == "" {
		return false
	}
	if bound == presented {
		return true
	}
	return strings.HasSuffix(bound, "."+presented)
}

func credentialAllowed(allow []CredentialID, cred CredentialID) bool {
	for _, allowed := range allow {
		if allowed == cred {
			return true
		}
	}
	return false
}

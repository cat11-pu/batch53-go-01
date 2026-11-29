package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"
)

var (
	ErrInvalidSession  = errors.New("invalid session input")
	ErrInvalidSubject  = errors.New("invalid subject")
	ErrSessionUnknown  = errors.New("session unknown")
	ErrSessionExpired  = errors.New("session expired")
	ErrSessionRevoked  = errors.New("session revoked")
	ErrSubjectLimit    = errors.New("too many sessions for subject")
	ErrTombstoneLimit  = errors.New("too many tombstones")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
)

// EpochConfig 是会话登记簿的时限与容量配置。
type EpochConfig struct {
	IdleTimeout           time.Duration
	AbsoluteTTL           time.Duration
	TombstoneTTL          time.Duration
	MaxSessionsPerSubject int
	MaxTombstones         int
	AttributeAllowlist    []string
}

// SessionPhase 区分匿名阶段与已认证阶段。
type SessionPhase string

const (
	PhaseAnon   SessionPhase = "anon"
	PhaseAuthed SessionPhase = "authed"
)

// AnonSession 是建立匿名会话时提交的输入。
type AnonSession struct {
	Attributes map[string]string
	Now        time.Time
}

// SessionEpoch 既承载一条会话的字段，也持有同一份登记簿状态。
type SessionEpoch struct {
	ID         string
	Subject    string
	Phase      SessionPhase
	CreatedAt  time.Time
	LastSeen   time.Time
	ExpiresAt  time.Time
	Attributes map[string]string

	state *epochState
}

type epochState struct {
	mu       sync.Mutex
	cfg      EpochConfig
	records  map[string]*sessionRecord
	graves   map[string]*tombstone
	subjects map[string]map[string]struct{}
	nextSeq  uint64
}

type sessionRecord struct {
	ID         string
	Subject    string
	Phase      SessionPhase
	CreatedAt  time.Time
	LastSeen   time.Time
	ExpiresAt  time.Time
	Attributes map[string]string
}

type tombstone struct {
	ID        string
	Reason    string
	RevokedAt time.Time
	ExpiresAt time.Time
	Seq       uint64
	Counted   bool
}

// NewSessionEpoch 建立会话登记簿。
func NewSessionEpoch(cfg EpochConfig) *SessionEpoch {
	cfg.AttributeAllowlist = append([]string(nil), cfg.AttributeAllowlist...)
	return &SessionEpoch{state: &epochState{
		cfg:      cfg,
		records:  make(map[string]*sessionRecord),
		graves:   make(map[string]*tombstone),
		subjects: make(map[string]map[string]struct{}),
	}}
}

// Create 建立一个匿名会话。
func (s *SessionEpoch) Create(anon AnonSession) (SessionEpoch, error) {
	state, err := s.registryState()
	if err != nil {
		return SessionEpoch{}, err
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	id, err := state.newIDLocked()
	if err != nil {
		return SessionEpoch{}, err
	}
	record := &sessionRecord{
		ID:         id,
		Phase:      PhaseAnon,
		CreatedAt:  anon.Now,
		LastSeen:   anon.Now,
		ExpiresAt:  anon.Now.Add(state.cfg.AbsoluteTTL),
		Attributes: cloneAttributes(anon.Attributes),
	}
	state.records[id] = record
	return state.snapshotLocked(record), nil
}

// Promote 把匿名会话提权为已认证会话并轮换 ID。
func (s *SessionEpoch) Promote(sessionID, subject string) (SessionEpoch, error) {
	if subject == "" {
		return SessionEpoch{}, ErrInvalidSubject
	}
	state, err := s.registryState()
	if err != nil {
		return SessionEpoch{}, err
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	now := time.Now()
	record, err := state.lookupForOperationLocked(sessionID, now)
	if err != nil {
		return SessionEpoch{}, err
	}
	if record.Phase != PhaseAnon {
		return SessionEpoch{}, ErrInvalidSession
	}
	if state.isExpiredLocked(record, now) {
		return SessionEpoch{}, ErrSessionExpired
	}
	if state.activeCountLocked(subject, now) >= state.cfg.MaxSessionsPerSubject {
		return SessionEpoch{}, ErrSubjectLimit
	}

	newID, err := state.newIDLocked()
	if err != nil {
		return SessionEpoch{}, err
	}
	promoted := &sessionRecord{
		ID:         newID,
		Subject:    subject,
		Phase:      PhaseAuthed,
		CreatedAt:  record.CreatedAt,
		LastSeen:   record.LastSeen,
		ExpiresAt:  record.ExpiresAt,
		Attributes: state.allowedAttributesLocked(record.Attributes),
	}

	delete(state.records, record.ID)
	state.addTombstoneLocked(&tombstone{
		ID:        record.ID,
		Reason:    "promoted",
		RevokedAt: now,
		ExpiresAt: now.Add(state.cfg.TombstoneTTL),
	}, false)
	state.records[promoted.ID] = promoted
	state.addSubjectLocked(promoted.Subject, promoted.ID)
	return state.snapshotLocked(promoted), nil
}

// Renew 续期一条会话。
func (s *SessionEpoch) Renew(sessionID string, now time.Time) (SessionEpoch, error) {
	state, err := s.registryState()
	if err != nil {
		return SessionEpoch{}, err
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	record, err := state.lookupForOperationLocked(sessionID, now)
	if err != nil {
		return SessionEpoch{}, err
	}
	if state.isExpiredLocked(record, now) {
		return SessionEpoch{}, ErrSessionExpired
	}
	if now.After(record.LastSeen) {
		record.LastSeen = now
	}
	return state.snapshotLocked(record), nil
}

// Revoke 撤销会话并写入墓碑。
func (s *SessionEpoch) Revoke(sessionID, reason string) error {
	state, err := s.registryState()
	if err != nil {
		return err
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	now := time.Now()
	state.purgeExpiredTombstonesLocked(now)
	record, ok := state.records[sessionID]
	if !ok {
		if _, revoked := state.graves[sessionID]; revoked {
			return nil
		}
		return ErrSessionUnknown
	}

	delete(state.records, sessionID)
	state.removeSubjectLocked(record.Subject, sessionID)
	state.addTombstoneLocked(&tombstone{
		ID:        sessionID,
		Reason:    reason,
		RevokedAt: now,
		ExpiresAt: now.Add(state.cfg.TombstoneTTL),
	}, true)
	return nil
}

// Resolve 解析会话 ID 对应的会话。
func (s *SessionEpoch) Resolve(sessionID string) (SessionEpoch, error) {
	state, err := s.registryState()
	if err != nil {
		return SessionEpoch{}, err
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	now := time.Now()
	record, ok := state.records[sessionID]
	if ok {
		if state.isExpiredLocked(record, now) {
			return SessionEpoch{}, ErrSessionExpired
		}
		return state.snapshotLocked(record), nil
	}

	grave, ok := state.graves[sessionID]
	if !ok {
		return SessionEpoch{}, ErrSessionUnknown
	}
	if !now.Before(grave.ExpiresAt) {
		delete(state.graves, sessionID)
		return SessionEpoch{}, ErrSessionUnknown
	}
	return SessionEpoch{}, ErrSessionRevoked
}

// ListBySubject 返回某主体当前活跃的已认证会话，按 ID 升序。
func (s *SessionEpoch) ListBySubject(subject string) []SessionEpoch {
	state, err := s.registryState()
	if err != nil {
		return nil
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	now := time.Now()
	ids := state.activeIDsLocked(subject, now)
	result := make([]SessionEpoch, 0, len(ids))
	for _, id := range ids {
		result = append(result, state.snapshotLocked(state.records[id]))
	}
	return result
}

// ActiveCount 返回某主体当前活跃的已认证会话数。
func (s *SessionEpoch) ActiveCount(subject string) int {
	state, err := s.registryState()
	if err != nil {
		return 0
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	return state.activeCountLocked(subject, time.Now())
}

// TombstoneCount 返回当前墓碑条目数。
func (s *SessionEpoch) TombstoneCount() int {
	state, err := s.registryState()
	if err != nil {
		return 0
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	state.purgeExpiredTombstonesLocked(time.Now())
	count := 0
	for _, grave := range state.graves {
		if grave.Counted {
			count++
		}
	}
	return count
}

const snapshotVersion = 1

type registrySnapshot struct {
	Version    int                 `json:"version"`
	Config     EpochConfig         `json:"config"`
	Sessions   []sessionSnapshot   `json:"sessions"`
	Tombstones []tombstoneSnapshot `json:"tombstones"`
	Subjects   map[string][]string `json:"subjects"`
}

type sessionSnapshot struct {
	ID         string            `json:"id"`
	Subject    string            `json:"subject"`
	Phase      SessionPhase      `json:"phase"`
	CreatedAt  time.Time         `json:"created_at"`
	LastSeen   time.Time         `json:"last_seen"`
	ExpiresAt  time.Time         `json:"expires_at"`
	Attributes map[string]string `json:"attributes,omitempty"`
}

type tombstoneSnapshot struct {
	ID        string    `json:"id"`
	Reason    string    `json:"reason,omitempty"`
	RevokedAt time.Time `json:"revoked_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Seq       uint64    `json:"seq"`
	Counted   bool      `json:"counted"`
}

// Snapshot 导出登记簿状态。
func (s *SessionEpoch) Snapshot() ([]byte, error) {
	state, err := s.registryState()
	if err != nil {
		return nil, err
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	state.purgeExpiredTombstonesLocked(time.Now())

	ids := make([]string, 0, len(state.records))
	for id := range state.records {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	sessions := make([]sessionSnapshot, 0, len(ids))
	for _, id := range ids {
		record := state.records[id]
		sessions = append(sessions, sessionSnapshot{
			ID:         record.ID,
			Subject:    record.Subject,
			Phase:      record.Phase,
			CreatedAt:  record.CreatedAt,
			LastSeen:   record.LastSeen,
			ExpiresAt:  record.ExpiresAt,
			Attributes: cloneAttributes(record.Attributes),
		})
	}

	graveIDs := make([]string, 0, len(state.graves))
	for id := range state.graves {
		graveIDs = append(graveIDs, id)
	}
	sort.Strings(graveIDs)
	graves := make([]tombstoneSnapshot, 0, len(graveIDs))
	for _, id := range graveIDs {
		grave := state.graves[id]
		graves = append(graves, tombstoneSnapshot{
			ID:        grave.ID,
			Reason:    grave.Reason,
			RevokedAt: grave.RevokedAt,
			ExpiresAt: grave.ExpiresAt,
			Seq:       grave.Seq,
			Counted:   grave.Counted,
		})
	}

	subjects := make(map[string][]string, len(state.subjects))
	for subject, set := range state.subjects {
		subjectIDs := make([]string, 0, len(set))
		for id := range set {
			subjectIDs = append(subjectIDs, id)
		}
		sort.Strings(subjectIDs)
		subjects[subject] = subjectIDs
	}

	blob, err := json.Marshal(registrySnapshot{
		Version:    snapshotVersion,
		Config:     state.cfg,
		Sessions:   sessions,
		Tombstones: graves,
		Subjects:   subjects,
	})
	if err != nil {
		return nil, ErrInvalidSnapshot
	}
	return blob, nil
}

// Restore 用导出内容重建登记簿状态。
func (s *SessionEpoch) Restore(data []byte) error {
	state, err := s.registryState()
	if err != nil {
		return err
	}

	var blob registrySnapshot
	if err := json.Unmarshal(data, &blob); err != nil {
		return ErrInvalidSnapshot
	}
	if blob.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}

	cfg := blob.Config
	cfg.AttributeAllowlist = append([]string(nil), blob.Config.AttributeAllowlist...)
	records := make(map[string]*sessionRecord, len(blob.Sessions))
	subjects := make(map[string]map[string]struct{})
	for _, item := range blob.Sessions {
		if item.ID == "" {
			return ErrInvalidSnapshot
		}
		if _, exists := records[item.ID]; exists {
			return ErrInvalidSnapshot
		}
		if item.Phase != PhaseAnon && item.Phase != PhaseAuthed {
			return ErrInvalidSnapshot
		}
		if item.Phase == PhaseAnon && item.Subject != "" {
			return ErrInvalidSnapshot
		}
		if item.Phase == PhaseAuthed && item.Subject == "" {
			return ErrInvalidSnapshot
		}

		records[item.ID] = &sessionRecord{
			ID:         item.ID,
			Subject:    item.Subject,
			Phase:      item.Phase,
			CreatedAt:  item.CreatedAt,
			LastSeen:   item.LastSeen,
			ExpiresAt:  item.ExpiresAt,
			Attributes: cloneAttributes(item.Attributes),
		}
		if item.Phase == PhaseAuthed {
			addSubjectToSet(subjects, item.Subject, item.ID)
		}
	}

	graves := make(map[string]*tombstone, len(blob.Tombstones))
	var maxSeq uint64
	for _, item := range blob.Tombstones {
		if item.ID == "" {
			return ErrInvalidSnapshot
		}
		if _, exists := graves[item.ID]; exists {
			return ErrInvalidSnapshot
		}
		if _, exists := records[item.ID]; exists {
			return ErrInvalidSnapshot
		}
		grave := &tombstone{
			ID:        item.ID,
			Reason:    item.Reason,
			RevokedAt: item.RevokedAt,
			ExpiresAt: item.ExpiresAt,
			Seq:       item.Seq,
			Counted:   item.Counted,
		}
		graves[item.ID] = grave
		if grave.Seq > maxSeq {
			maxSeq = grave.Seq
		}
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	state.cfg = cfg
	state.records = records
	state.graves = graves
	state.subjects = subjects
	state.nextSeq = maxSeq
	state.pruneTombstonesLocked()
	return nil
}

func (s *SessionEpoch) registryState() (*epochState, error) {
	if s == nil || s.state == nil {
		return nil, ErrInvalidSession
	}
	return s.state, nil
}

func (state *epochState) newIDLocked() (string, error) {
	for {
		var raw [16]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return "", err
		}
		id := "sess-" + hex.EncodeToString(raw[:])
		if _, exists := state.records[id]; exists {
			continue
		}
		if _, exists := state.graves[id]; exists {
			continue
		}
		return id, nil
	}
}

func (state *epochState) lookupForOperationLocked(id string, now time.Time) (*sessionRecord, error) {
	if record, ok := state.records[id]; ok {
		return record, nil
	}
	if grave, ok := state.graves[id]; ok {
		if now.Before(grave.ExpiresAt) {
			return nil, ErrSessionRevoked
		}
		delete(state.graves, id)
	}
	return nil, ErrSessionUnknown
}

func (state *epochState) isExpiredLocked(record *sessionRecord, now time.Time) bool {
	if !now.Before(record.ExpiresAt) {
		return true
	}
	return now.Sub(record.LastSeen) > state.cfg.IdleTimeout
}

func (state *epochState) activeIDsLocked(subject string, now time.Time) []string {
	set := state.subjects[subject]
	ids := make([]string, 0, len(set))
	for id := range set {
		record, ok := state.records[id]
		if !ok || record.Phase != PhaseAuthed || record.Subject != subject {
			continue
		}
		if state.isExpiredLocked(record, now) {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (state *epochState) activeCountLocked(subject string, now time.Time) int {
	return len(state.activeIDsLocked(subject, now))
}

func (state *epochState) addSubjectLocked(subject, id string) {
	if subject == "" {
		return
	}
	set := state.subjects[subject]
	if set == nil {
		set = make(map[string]struct{})
		state.subjects[subject] = set
	}
	set[id] = struct{}{}
}

func (state *epochState) removeSubjectLocked(subject, id string) {
	if subject == "" {
		return
	}
	set := state.subjects[subject]
	if set == nil {
		return
	}
	delete(set, id)
	if len(set) == 0 {
		delete(state.subjects, subject)
	}
}

func (state *epochState) addTombstoneLocked(grave *tombstone, counted bool) {
	state.nextSeq++
	grave.Seq = state.nextSeq
	grave.Counted = counted
	state.graves[grave.ID] = grave
	state.pruneTombstonesLocked()
}

func (state *epochState) pruneTombstonesLocked() {
	limit := state.cfg.MaxTombstones
	if limit < 0 {
		limit = 0
	}
	for len(state.graves) > limit {
		var oldest *tombstone
		for _, grave := range state.graves {
			if oldest == nil ||
				grave.RevokedAt.Before(oldest.RevokedAt) ||
				(grave.RevokedAt.Equal(oldest.RevokedAt) && grave.Seq < oldest.Seq) {
				oldest = grave
			}
		}
		if oldest == nil {
			return
		}
		delete(state.graves, oldest.ID)
	}
}

func (state *epochState) purgeExpiredTombstonesLocked(now time.Time) {
	for id, grave := range state.graves {
		if !now.Before(grave.ExpiresAt) {
			delete(state.graves, id)
		}
	}
}

func (state *epochState) allowedAttributesLocked(attributes map[string]string) map[string]string {
	if len(attributes) == 0 || len(state.cfg.AttributeAllowlist) == 0 {
		return nil
	}
	allowed := make(map[string]struct{}, len(state.cfg.AttributeAllowlist))
	for _, key := range state.cfg.AttributeAllowlist {
		allowed[key] = struct{}{}
	}
	result := make(map[string]string)
	for key, value := range attributes {
		if _, ok := allowed[key]; ok {
			result[key] = value
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func (state *epochState) snapshotLocked(record *sessionRecord) SessionEpoch {
	return SessionEpoch{
		ID:         record.ID,
		Subject:    record.Subject,
		Phase:      record.Phase,
		CreatedAt:  record.CreatedAt,
		LastSeen:   record.LastSeen,
		ExpiresAt:  record.ExpiresAt,
		Attributes: cloneAttributes(record.Attributes),
		state:      state,
	}
}

func cloneAttributes(attributes map[string]string) map[string]string {
	if attributes == nil {
		return nil
	}
	clone := make(map[string]string, len(attributes))
	for key, value := range attributes {
		clone[key] = value
	}
	return clone
}

func addSubjectToSet(subjects map[string]map[string]struct{}, subject, id string) {
	set := subjects[subject]
	if set == nil {
		set = make(map[string]struct{})
		subjects[subject] = set
	}
	set[id] = struct{}{}
}

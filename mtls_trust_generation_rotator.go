package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

var (
	ErrInvalidInput        = errors.New("invalid input")
	ErrGenerationUnknown   = errors.New("generation unknown")
	ErrInvalidTransition   = errors.New("invalid generation transition")
	ErrRollbackForbidden   = errors.New("generation rollback forbidden")
	ErrTooManyGenerations  = errors.New("too many live generations")
	ErrBundleEmpty         = errors.New("empty ca bundle")
	ErrDuplicateCert       = errors.New("duplicate certificate in bundle")
	ErrTooManyCerts        = errors.New("too many certificates in bundle")
	ErrChainTooShort       = errors.New("chain too short")
	ErrChainTooLong        = errors.New("chain too long")
	ErrUntrustedAnchor     = errors.New("untrusted chain anchor")
	ErrChainBroken         = errors.New("chain issuer mismatch")
	ErrGenerationNotActive = errors.New("generation not serving")
	ErrInFlightDrain       = errors.New("generation still draining")
	ErrConnLimit           = errors.New("generation connection limit reached")
	ErrInvalidSnapshot     = errors.New("invalid snapshot")
)

// RotatorConfig 是信任库代际管理的容量配置。
type RotatorConfig struct {
	MaxCertsPerBundle int
	MaxChainLen       int
	MaxConns          int
}

// CertRef 是对一张证书的引用。
type CertRef struct {
	Fingerprint string
	Subject     string
	Issuer      string
}

// GenStatus 是代际状态。
type GenStatus string

const (
	GenPending  GenStatus = "pending"
	GenActive   GenStatus = "active"
	GenDraining GenStatus = "draining"
	GenRetired  GenStatus = "retired"
)

// GenerationState 是某一代际的对外快照。
type GenerationState struct {
	ID            string
	Number        int
	Status        GenStatus
	CreatedAt     time.Time
	DrainDeadline time.Time
	InFlight      int
	Certs         []CertRef
}

// PeerIdentity 是对端链校验通过后的身份信息。
type PeerIdentity struct {
	GenerationID      string
	LeafSubject       string
	LeafFingerprint   string
	AnchorFingerprint string
}

// TrustGeneration 既承载一代信任库的字段，也持有同一份轮转状态。
type TrustGeneration struct {
	ID     string
	Number int
	Status GenStatus
	Certs  []CertRef

	state *rotatorState
}

type rotatorState struct {
	mu          sync.Mutex
	cfg         RotatorConfig
	nextNumber  int
	generations map[string]*generationRecord
}

type generationRecord struct {
	id            string
	number        int
	status        GenStatus
	createdAt     time.Time
	drainDeadline time.Time
	inFlight      int
	certs         []CertRef
}

type snapshotEnvelope struct {
	Version     int               `json:"version"`
	Config      RotatorConfig     `json:"config"`
	NextNumber  int               `json:"next_number"`
	Generations []GenerationState `json:"generations"`
}

// NewTrustGeneration 建立信任库代际管理器。
func NewTrustGeneration(cfg RotatorConfig) *TrustGeneration {
	return &TrustGeneration{state: &rotatorState{
		cfg:         normalizeConfig(cfg),
		nextNumber:  1,
		generations: make(map[string]*generationRecord),
	}}
}

// Stage 登记一代待生效的信任库。
func (r *TrustGeneration) Stage(caBundle []CertRef) (TrustGeneration, error) {
	state := r.rotatorState()
	if state == nil {
		return TrustGeneration{}, ErrInvalidInput
	}
	if len(caBundle) == 0 {
		return TrustGeneration{}, ErrBundleEmpty
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	if len(caBundle) > state.cfg.MaxCertsPerBundle {
		return TrustGeneration{}, ErrTooManyCerts
	}

	seen := make(map[string]struct{}, len(caBundle))
	for _, cert := range caBundle {
		if _, ok := seen[cert.Fingerprint]; ok {
			return TrustGeneration{}, ErrDuplicateCert
		}
		seen[cert.Fingerprint] = struct{}{}
	}

	number := state.nextNumber
	record := &generationRecord{
		id:        formatGenerationID(number),
		number:    number,
		status:    GenPending,
		createdAt: time.Now(),
		certs:     cloneCerts(caBundle),
	}
	state.generations[record.id] = record
	state.nextNumber++

	return trustGenerationFromRecord(record, state), nil
}

// Activate 激活一代信任库。
func (r *TrustGeneration) Activate(genID string) error {
	state := r.rotatorState()
	if state == nil {
		return ErrInvalidInput
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	record, ok := state.generations[genID]
	if !ok {
		return ErrGenerationUnknown
	}
	switch record.status {
	case GenRetired:
		return ErrRollbackForbidden
	case GenActive, GenDraining:
		return ErrInvalidTransition
	case GenPending:
	default:
		return ErrInvalidTransition
	}

	live := 0
	for _, generation := range state.generations {
		if generation.status == GenActive || generation.status == GenDraining {
			live++
		}
	}
	if live >= 2 {
		return ErrTooManyGenerations
	}

	drainDeadline := time.Now()
	for _, generation := range state.generations {
		if generation.status == GenActive {
			generation.status = GenDraining
			generation.drainDeadline = drainDeadline
		}
	}
	record.status = GenActive
	return nil
}

// Drain 让一代信任库进入排空状态并记录截止时间。
func (r *TrustGeneration) Drain(genID string, deadline time.Time) error {
	state := r.rotatorState()
	if state == nil {
		return ErrInvalidInput
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	record, ok := state.generations[genID]
	if !ok {
		return ErrGenerationUnknown
	}
	if record.status != GenActive {
		return ErrInvalidTransition
	}
	record.status = GenDraining
	record.drainDeadline = deadline
	return nil
}

// Retire 退役一代信任库。
func (r *TrustGeneration) Retire(genID string) error {
	state := r.rotatorState()
	if state == nil {
		return ErrInvalidInput
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	record, ok := state.generations[genID]
	if !ok {
		return ErrGenerationUnknown
	}
	switch record.status {
	case GenPending:
		record.status = GenRetired
		return nil
	case GenDraining:
		if record.inFlight > 0 {
			return ErrInFlightDrain
		}
		record.status = GenRetired
		return nil
	default:
		return ErrInvalidTransition
	}
}

// CheckPeer 用指定代际的信任锚校验对端证书链。
func (r *TrustGeneration) CheckPeer(genID string, chain []CertRef) (PeerIdentity, error) {
	state := r.rotatorState()
	if state == nil {
		return PeerIdentity{}, ErrInvalidInput
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	record, ok := state.generations[genID]
	if !ok {
		return PeerIdentity{}, ErrGenerationUnknown
	}
	if !record.serving(time.Now()) {
		return PeerIdentity{}, ErrGenerationNotActive
	}
	if len(chain) < 2 {
		return PeerIdentity{}, ErrChainTooShort
	}
	if len(chain) > state.cfg.MaxChainLen {
		return PeerIdentity{}, ErrChainTooLong
	}
	for i := 0; i+1 < len(chain); i++ {
		if chain[i+1].Subject != chain[i].Issuer {
			return PeerIdentity{}, ErrChainBroken
		}
	}

	anchor := chain[len(chain)-1]
	if !containsFingerprint(record.certs, anchor.Fingerprint) {
		return PeerIdentity{}, ErrUntrustedAnchor
	}

	return PeerIdentity{
		GenerationID:      record.id,
		LeafSubject:       chain[0].Subject,
		LeafFingerprint:   chain[0].Fingerprint,
		AnchorFingerprint: anchor.Fingerprint,
	}, nil
}

// AttachConn 为一代信任库登记一条新建连接。
func (r *TrustGeneration) AttachConn(genID string) error {
	state := r.rotatorState()
	if state == nil {
		return ErrInvalidInput
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	record, ok := state.generations[genID]
	if !ok {
		return ErrGenerationUnknown
	}
	if !record.serving(time.Now()) {
		return ErrGenerationNotActive
	}
	if record.inFlight >= state.cfg.MaxConns {
		return ErrConnLimit
	}
	record.inFlight++
	return nil
}

// DetachConn 为一代信任库注销一条连接。
func (r *TrustGeneration) DetachConn(genID string) error {
	state := r.rotatorState()
	if state == nil {
		return ErrInvalidInput
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	record, ok := state.generations[genID]
	if !ok {
		return ErrGenerationUnknown
	}
	if record.status != GenActive && record.status != GenDraining {
		return ErrGenerationNotActive
	}
	if record.inFlight > 0 {
		record.inFlight--
	}
	return nil
}

// Generations 返回全部代际快照，按代际号升序。
func (r *TrustGeneration) Generations() []GenerationState {
	state := r.rotatorState()
	if state == nil {
		return nil
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	return state.snapshotGenerations()
}

// Generation 返回单代快照。
func (r *TrustGeneration) Generation(genID string) (GenerationState, bool) {
	state := r.rotatorState()
	if state == nil {
		return GenerationState{}, false
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	record, ok := state.generations[genID]
	if !ok {
		return GenerationState{}, false
	}
	return record.state(), true
}

// ActiveGeneration 返回当前生效代际。
func (r *TrustGeneration) ActiveGeneration() (string, bool) {
	state := r.rotatorState()
	if state == nil {
		return "", false
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	for id, record := range state.generations {
		if record.status == GenActive {
			return id, true
		}
	}
	return "", false
}

// Snapshot 导出轮转状态。
func (r *TrustGeneration) Snapshot() ([]byte, error) {
	state := r.rotatorState()
	if state == nil {
		return nil, ErrInvalidInput
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	envelope := snapshotEnvelope{
		Version:     1,
		Config:      state.cfg,
		NextNumber:  state.nextNumber,
		Generations: state.snapshotGenerations(),
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore 用导出内容重建轮转状态。
func (r *TrustGeneration) Restore(data []byte) error {
	state := r.rotatorState()
	if state == nil {
		return ErrInvalidInput
	}
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrInvalidSnapshot
	}
	if envelope.Version != 1 || !validConfig(envelope.Config) {
		return ErrInvalidSnapshot
	}

	generations, valid := restoreGenerations(envelope)
	if !valid {
		return ErrInvalidSnapshot
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	state.cfg = envelope.Config
	state.nextNumber = envelope.NextNumber
	state.generations = generations
	return nil
}

func (r *TrustGeneration) rotatorState() *rotatorState {
	if r == nil {
		return nil
	}
	return r.state
}

func normalizeConfig(cfg RotatorConfig) RotatorConfig {
	if cfg.MaxCertsPerBundle < 0 {
		cfg.MaxCertsPerBundle = 0
	}
	if cfg.MaxChainLen < 0 {
		cfg.MaxChainLen = 0
	}
	if cfg.MaxConns < 0 {
		cfg.MaxConns = 0
	}
	return cfg
}

func validConfig(cfg RotatorConfig) bool {
	return cfg.MaxCertsPerBundle >= 0 && cfg.MaxChainLen >= 0 && cfg.MaxConns >= 0
}

func formatGenerationID(number int) string {
	return fmt.Sprintf("gen-%06d", number)
}

func cloneCerts(certs []CertRef) []CertRef {
	if len(certs) == 0 {
		return nil
	}
	cloned := make([]CertRef, len(certs))
	copy(cloned, certs)
	return cloned
}

func containsFingerprint(certs []CertRef, fingerprint string) bool {
	for _, cert := range certs {
		if cert.Fingerprint == fingerprint {
			return true
		}
	}
	return false
}

func trustGenerationFromRecord(record *generationRecord, state *rotatorState) TrustGeneration {
	return TrustGeneration{
		ID:     record.id,
		Number: record.number,
		Status: record.status,
		Certs:  cloneCerts(record.certs),
		state:  state,
	}
}

func (g *generationRecord) state() GenerationState {
	return GenerationState{
		ID:            g.id,
		Number:        g.number,
		Status:        g.status,
		CreatedAt:     g.createdAt,
		DrainDeadline: g.drainDeadline,
		InFlight:      g.inFlight,
		Certs:         cloneCerts(g.certs),
	}
}

func (g *generationRecord) serving(now time.Time) bool {
	switch g.status {
	case GenActive:
		return true
	case GenDraining:
		return g.drainDeadline.IsZero() || now.Before(g.drainDeadline)
	default:
		return false
	}
}

func (s *rotatorState) snapshotGenerations() []GenerationState {
	result := make([]GenerationState, 0, len(s.generations))
	for _, record := range s.generations {
		result = append(result, record.state())
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Number < result[j].Number
	})
	return result
}

func restoreGenerations(envelope snapshotEnvelope) (map[string]*generationRecord, bool) {
	if len(envelope.Generations) == 0 {
		if envelope.NextNumber != 1 {
			return nil, false
		}
		return make(map[string]*generationRecord), true
	}

	result := make(map[string]*generationRecord, len(envelope.Generations))
	maxNumber := 0
	activeCount := 0
	liveCount := 0
	for _, item := range envelope.Generations {
		if item.Number <= 0 || item.ID != formatGenerationID(item.Number) {
			return nil, false
		}
		if _, exists := result[item.ID]; exists {
			return nil, false
		}
		if item.Number > maxNumber {
			maxNumber = item.Number
		}

		switch item.Status {
		case GenPending:
			if item.InFlight != 0 {
				return nil, false
			}
		case GenActive:
			activeCount++
			liveCount++
			if item.InFlight < 0 || item.InFlight > envelope.Config.MaxConns {
				return nil, false
			}
		case GenDraining:
			liveCount++
			if item.InFlight < 0 || item.InFlight > envelope.Config.MaxConns {
				return nil, false
			}
		case GenRetired:
			if item.InFlight != 0 {
				return nil, false
			}
		default:
			return nil, false
		}
		if activeCount > 1 || liveCount > 2 {
			return nil, false
		}
		if len(item.Certs) == 0 || len(item.Certs) > envelope.Config.MaxCertsPerBundle {
			return nil, false
		}

		seen := make(map[string]struct{}, len(item.Certs))
		for _, cert := range item.Certs {
			if _, exists := seen[cert.Fingerprint]; exists {
				return nil, false
			}
			seen[cert.Fingerprint] = struct{}{}
		}

		result[item.ID] = &generationRecord{
			id:            item.ID,
			number:        item.Number,
			status:        item.Status,
			createdAt:     item.CreatedAt,
			drainDeadline: item.DrainDeadline,
			inFlight:      item.InFlight,
			certs:         cloneCerts(item.Certs),
		}
	}

	if envelope.NextNumber != maxNumber+1 {
		return nil, false
	}
	return result, true
}

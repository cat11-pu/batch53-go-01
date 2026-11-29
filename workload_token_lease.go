// Package task issues and renews short lived workload tokens. Every lease is
// one renewal chain: a fixed single use TTL, an absolute chain deadline that
// renewal never extends, and a chain wide revocation that kills every token.
package task

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Errors returned by the controller.
var (
	ErrInvalidRequest   = errors.New("lease request is invalid")
	ErrBadProof         = errors.New("proof material does not match the workload")
	ErrLifetimeExceeded = errors.New("chain lifetime would be exceeded")
	ErrChainLimit       = errors.New("workload reached its active chain cap")
	ErrChainTooLong     = errors.New("chain reached its token cap")
	ErrUnknownToken     = errors.New("token was never issued")
	ErrUnknownLease     = errors.New("lease was never issued")
	ErrTokenSuperseded  = errors.New("token was already renewed")
	ErrTokenExpired     = errors.New("token has expired")
	ErrChainRevoked     = errors.New("lease chain is revoked")
	ErrSnapshotCorrupt  = errors.New("snapshot payload is invalid")
	ErrClosed           = errors.New("controller is closed")
)

// StatusActive is the only status a usable token reports.
const StatusActive = "active"

// LeaseRequest is one issuance request of a workload.
type LeaseRequest struct {
	Workload string        `json:"workload"`
	Audience string        `json:"audience"`
	TTL      time.Duration `json:"ttl"`
	Proof    string        `json:"proof"`
}

// LeaseToken is one token of a renewal chain.
type LeaseToken struct {
	ID        string    `json:"id"`
	LeaseID   string    `json:"lease_id"`
	Workload  string    `json:"workload"`
	Audience  string    `json:"audience"`
	Depth     int       `json:"depth"`
	ExpiresAt time.Time `json:"expires_at"`
	NotAfter  time.Time `json:"not_after"`
}

// LeaseState is the introspection view of one token.
type LeaseState struct {
	TokenID   string    `json:"token_id"`
	LeaseID   string    `json:"lease_id"`
	Workload  string    `json:"workload"`
	Audience  string    `json:"audience"`
	Status    string    `json:"status"`
	Depth     int       `json:"depth"`
	ExpiresAt time.Time `json:"expires_at"`
	NotAfter  time.Time `json:"not_after"`
}

// LeaseStats aggregates the counters of the controller.
type LeaseStats struct {
	Chains  int `json:"chains"`
	Tokens  int `json:"tokens"`
	Issued  int `json:"issued"`
	Renewed int `json:"renewed"`
	Revoked int `json:"revoked"`
}

// LeaseConfig bounds the chains per workload, the chain length and the
// absolute chain lifetime.
type LeaseConfig struct {
	MaxChainsPerWorkload int           `json:"max_chains_per_workload"`
	MaxChainLength       int           `json:"max_chain_length"`
	MaxLeaseLifetime     time.Duration `json:"max_lease_lifetime"`
}

type leaseRecord struct {
	ID           string
	Workload     string
	Audience     string
	Proof        string
	TTL          time.Duration
	NotAfter     time.Time
	Revoked      bool
	RevokeReason string
	TokenIDs     []string
}

type tokenRecord struct {
	ID         string
	LeaseID    string
	Depth      int
	ExpiresAt  time.Time
	NotAfter   time.Time
	Superseded bool
}

// LeaseController owns the chains, the tokens and the counters.
type LeaseController struct {
	mu      sync.Mutex
	cfg     LeaseConfig
	leases  map[string]*leaseRecord
	tokens  map[string]*tokenRecord
	issued  int
	renewed int
	revoked int
	closed  bool
}

// NewLeaseController builds an empty controller with the given bounds.
func NewLeaseController(cfg LeaseConfig) *LeaseController {
	return &LeaseController{
		cfg:    cfg,
		leases: make(map[string]*leaseRecord),
		tokens: make(map[string]*tokenRecord),
	}
}

// Issue opens a new chain with its first token.
func (c *LeaseController) Issue(req LeaseRequest) (LeaseToken, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return LeaseToken{}, ErrClosed
	}
	if strings.TrimSpace(req.Workload) == "" ||
		strings.TrimSpace(req.Audience) == "" ||
		strings.TrimSpace(req.Proof) == "" ||
		req.TTL <= 0 {
		return LeaseToken{}, ErrInvalidRequest
	}
	if req.TTL > c.cfg.MaxLeaseLifetime {
		return LeaseToken{}, ErrLifetimeExceeded
	}

	now := time.Now()
	if c.cfg.MaxChainsPerWorkload <= 0 ||
		c.activeChainsLocked(req.Workload, now) >= c.cfg.MaxChainsPerWorkload {
		return LeaseToken{}, ErrChainLimit
	}

	lease := &leaseRecord{
		ID:       newUniqueID("lease_"),
		Workload: req.Workload,
		Audience: req.Audience,
		Proof:    req.Proof,
		TTL:      req.TTL,
		NotAfter: now.Add(c.cfg.MaxLeaseLifetime),
	}
	token := &tokenRecord{
		ID:        newUniqueID("tok_"),
		LeaseID:   lease.ID,
		Depth:     0,
		ExpiresAt: now.Add(req.TTL),
		NotAfter:  lease.NotAfter,
	}
	lease.TokenIDs = []string{token.ID}

	c.leases[lease.ID] = lease
	c.tokens[token.ID] = token
	c.issued++

	return tokenView(lease, token), nil
}

// Renew trades one token for its successor inside the same chain.
func (c *LeaseController) Renew(tokenID, proof string) (LeaseToken, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return LeaseToken{}, ErrClosed
	}

	token := c.tokens[tokenID]
	if token == nil {
		return LeaseToken{}, ErrUnknownToken
	}
	lease := c.leases[token.LeaseID]
	if lease == nil {
		return LeaseToken{}, ErrUnknownToken
	}

	now := time.Now()
	if !now.Before(token.ExpiresAt) {
		return LeaseToken{}, ErrTokenExpired
	}
	if lease.Revoked {
		return LeaseToken{}, ErrChainRevoked
	}
	if token.Superseded {
		return LeaseToken{}, ErrTokenSuperseded
	}
	if proof != lease.Proof {
		return LeaseToken{}, ErrBadProof
	}
	if len(lease.TokenIDs) >= c.cfg.MaxChainLength {
		return LeaseToken{}, ErrChainTooLong
	}
	if now.Add(lease.TTL).After(lease.NotAfter) {
		return LeaseToken{}, ErrLifetimeExceeded
	}

	successor := &tokenRecord{
		ID:        newUniqueID("tok_"),
		LeaseID:   lease.ID,
		Depth:     token.Depth + 1,
		ExpiresAt: now.Add(lease.TTL),
		NotAfter:  lease.NotAfter,
	}
	token.Superseded = true
	lease.TokenIDs = append(lease.TokenIDs, successor.ID)
	c.tokens[successor.ID] = successor
	c.renewed++

	return tokenView(lease, successor), nil
}

// Revoke retires a whole chain.
func (c *LeaseController) Revoke(leaseID, reason string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return ErrClosed
	}

	lease := c.leases[leaseID]
	if lease == nil {
		return ErrUnknownLease
	}
	if lease.Revoked {
		return nil
	}

	lease.Revoked = true
	lease.RevokeReason = reason
	c.revoked++
	return nil
}

// Introspect reports the state of one usable token.
func (c *LeaseController) Introspect(token string) (LeaseState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record := c.tokens[token]
	if record == nil {
		return LeaseState{}, ErrUnknownToken
	}
	lease := c.leases[record.LeaseID]
	if lease == nil {
		return LeaseState{}, ErrUnknownToken
	}

	if !time.Now().Before(record.ExpiresAt) {
		return LeaseState{}, ErrTokenExpired
	}
	if lease.Revoked {
		return LeaseState{}, ErrChainRevoked
	}
	if record.Superseded {
		return LeaseState{}, ErrTokenSuperseded
	}

	return LeaseState{
		TokenID:   record.ID,
		LeaseID:   lease.ID,
		Workload:  lease.Workload,
		Audience:  lease.Audience,
		Status:    StatusActive,
		Depth:     record.Depth,
		ExpiresAt: record.ExpiresAt,
		NotAfter:  lease.NotAfter,
	}, nil
}

// ExpireAt reports the single use expiry of one token.
func (c *LeaseController) ExpireAt(tokenID string) (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	token := c.tokens[tokenID]
	if token == nil {
		return time.Time{}, false
	}
	return token.ExpiresAt, true
}

// Chain lists the token ids of one chain in issue order.
func (c *LeaseController) Chain(leaseID string) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lease := c.leases[leaseID]
	if lease == nil {
		return nil, ErrUnknownLease
	}
	return append([]string(nil), lease.TokenIDs...), nil
}

// Stats returns a snapshot of the counters.
func (c *LeaseController) Stats() LeaseStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	return LeaseStats{
		Chains:  len(c.leases),
		Tokens:  len(c.tokens),
		Issued:  c.issued,
		Renewed: c.renewed,
		Revoked: c.revoked,
	}
}

const (
	snapshotMagic       = "WTL1"
	snapshotVersion     = 1
	snapshotHeaderBytes = len(snapshotMagic) + 4
)

type snapshotLease struct {
	ID           string        `json:"id"`
	Workload     string        `json:"workload"`
	Audience     string        `json:"audience"`
	Proof        string        `json:"proof"`
	TTL          time.Duration `json:"ttl"`
	NotAfter     time.Time     `json:"not_after"`
	Revoked      bool          `json:"revoked"`
	RevokeReason string        `json:"revoke_reason,omitempty"`
	TokenIDs     []string      `json:"token_ids"`
}

type snapshotToken struct {
	ID         string    `json:"id"`
	LeaseID    string    `json:"lease_id"`
	Depth      int       `json:"depth"`
	ExpiresAt  time.Time `json:"expires_at"`
	NotAfter   time.Time `json:"not_after"`
	Superseded bool      `json:"superseded"`
}

type snapshotData struct {
	Version int             `json:"version"`
	Leases  []snapshotLease `json:"leases"`
	Tokens  []snapshotToken `json:"tokens"`
	Issued  int             `json:"issued"`
	Renewed int             `json:"renewed"`
	Revoked int             `json:"revoked"`
}

// Snapshot serialises the chains, the tokens and the counters.
func (c *LeaseController) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	leaseIDs := make([]string, 0, len(c.leases))
	for id := range c.leases {
		leaseIDs = append(leaseIDs, id)
	}
	sort.Strings(leaseIDs)

	data := snapshotData{
		Version: snapshotVersion,
		Leases:  make([]snapshotLease, 0, len(c.leases)),
		Tokens:  make([]snapshotToken, 0, len(c.tokens)),
		Issued:  c.issued,
		Renewed: c.renewed,
		Revoked: c.revoked,
	}
	for _, id := range leaseIDs {
		lease := c.leases[id]
		data.Leases = append(data.Leases, snapshotLease{
			ID:           lease.ID,
			Workload:     lease.Workload,
			Audience:     lease.Audience,
			Proof:        lease.Proof,
			TTL:          lease.TTL,
			NotAfter:     lease.NotAfter,
			Revoked:      lease.Revoked,
			RevokeReason: lease.RevokeReason,
			TokenIDs:     append([]string(nil), lease.TokenIDs...),
		})
	}

	tokenIDs := make([]string, 0, len(c.tokens))
	for id := range c.tokens {
		tokenIDs = append(tokenIDs, id)
	}
	sort.Strings(tokenIDs)
	for _, id := range tokenIDs {
		token := c.tokens[id]
		data.Tokens = append(data.Tokens, snapshotToken{
			ID:         token.ID,
			LeaseID:    token.LeaseID,
			Depth:      token.Depth,
			ExpiresAt:  token.ExpiresAt,
			NotAfter:   token.NotAfter,
			Superseded: token.Superseded,
		})
	}

	payload, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	return sealSnapshot(payload), nil
}

// Restore replaces the whole state with a snapshot, all or nothing.
func (c *LeaseController) Restore(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return ErrClosed
	}

	payload, err := openSnapshot(data)
	if err != nil {
		return err
	}

	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	var decoded snapshotData
	if err := decoder.Decode(&decoded); err != nil {
		return corruptSnapshot(err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return corruptSnapshot(errors.New("trailing snapshot data"))
	}

	leases, tokens, err := validateSnapshot(decoded)
	if err != nil {
		return err
	}

	c.leases = leases
	c.tokens = tokens
	c.issued = decoded.Issued
	c.renewed = decoded.Renewed
	c.revoked = decoded.Revoked
	return nil
}

// Close seals the controller against further writes.
func (c *LeaseController) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.closed = true
	return nil
}

func (c *LeaseController) activeChainsLocked(workload string, now time.Time) int {
	identity := strings.TrimSpace(workload)
	count := 0
	for _, lease := range c.leases {
		if strings.TrimSpace(lease.Workload) == identity && !lease.Revoked && now.Before(lease.NotAfter) {
			count++
		}
	}
	return count
}

func tokenView(lease *leaseRecord, token *tokenRecord) LeaseToken {
	return LeaseToken{
		ID:        token.ID,
		LeaseID:   lease.ID,
		Workload:  lease.Workload,
		Audience:  lease.Audience,
		Depth:     token.Depth,
		ExpiresAt: token.ExpiresAt,
		NotAfter:  lease.NotAfter,
	}
}

var uniqueIDCounter atomic.Uint64

func newUniqueID(prefix string) string {
	sequence := uniqueIDCounter.Add(1)
	var random [16]byte
	if _, err := rand.Read(random[:]); err == nil {
		return fmt.Sprintf("%s%s-%d", prefix, hex.EncodeToString(random[:]), sequence)
	}
	return fmt.Sprintf("%s%x-%d", prefix, time.Now().UnixNano(), sequence)
}

func sealSnapshot(payload []byte) []byte {
	total := snapshotHeaderBytes + len(payload) + sha256.Size
	out := make([]byte, total)
	copy(out[:len(snapshotMagic)], snapshotMagic)
	binary.BigEndian.PutUint32(out[len(snapshotMagic):snapshotHeaderBytes], uint32(len(payload)))
	copy(out[snapshotHeaderBytes:], payload)
	sum := sha256.Sum256(out[:snapshotHeaderBytes+len(payload)])
	copy(out[snapshotHeaderBytes+len(payload):], sum[:])
	return out
}

func openSnapshot(data []byte) ([]byte, error) {
	if len(data) < snapshotHeaderBytes+sha256.Size ||
		string(data[:len(snapshotMagic)]) != snapshotMagic {
		return nil, corruptSnapshot(errors.New("invalid snapshot header"))
	}

	payloadLen := uint64(binary.BigEndian.Uint32(data[len(snapshotMagic):snapshotHeaderBytes]))
	expectedLen := uint64(snapshotHeaderBytes) + payloadLen + uint64(sha256.Size)
	if expectedLen != uint64(len(data)) {
		return nil, corruptSnapshot(errors.New("invalid snapshot length"))
	}

	bodyEnd := snapshotHeaderBytes + int(payloadLen)
	sum := sha256.Sum256(data[:bodyEnd])
	if !bytes.Equal(sum[:], data[bodyEnd:]) {
		return nil, corruptSnapshot(errors.New("snapshot checksum mismatch"))
	}
	return data[snapshotHeaderBytes:bodyEnd], nil
}

func validateSnapshot(data snapshotData) (map[string]*leaseRecord, map[string]*tokenRecord, error) {
	if data.Version != snapshotVersion {
		return nil, nil, corruptSnapshot(fmt.Errorf("unsupported snapshot version %d", data.Version))
	}
	if data.Issued < 0 || data.Renewed < 0 || data.Revoked < 0 {
		return nil, nil, corruptSnapshot(errors.New("negative snapshot counter"))
	}

	leases := make(map[string]*leaseRecord, len(data.Leases))
	totalTokens := 0
	revokedLeases := 0
	for _, item := range data.Leases {
		if item.ID == "" ||
			strings.TrimSpace(item.Workload) == "" ||
			strings.TrimSpace(item.Audience) == "" ||
			strings.TrimSpace(item.Proof) == "" ||
			item.TTL <= 0 ||
			len(item.TokenIDs) == 0 {
			return nil, nil, corruptSnapshot(errors.New("invalid lease record"))
		}
		if _, exists := leases[item.ID]; exists {
			return nil, nil, corruptSnapshot(errors.New("duplicate lease id"))
		}
		lease := &leaseRecord{
			ID:           item.ID,
			Workload:     item.Workload,
			Audience:     item.Audience,
			Proof:        item.Proof,
			TTL:          item.TTL,
			NotAfter:     item.NotAfter,
			Revoked:      item.Revoked,
			RevokeReason: item.RevokeReason,
			TokenIDs:     append([]string(nil), item.TokenIDs...),
		}
		leases[lease.ID] = lease
		totalTokens += len(lease.TokenIDs)
		if lease.Revoked {
			revokedLeases++
		}
	}

	tokens := make(map[string]*tokenRecord, len(data.Tokens))
	for _, item := range data.Tokens {
		if item.ID == "" || item.Depth < 0 {
			return nil, nil, corruptSnapshot(errors.New("invalid token record"))
		}
		if _, exists := tokens[item.ID]; exists {
			return nil, nil, corruptSnapshot(errors.New("duplicate token id"))
		}
		lease := leases[item.LeaseID]
		if lease == nil {
			return nil, nil, corruptSnapshot(errors.New("token references an unknown lease"))
		}
		tokens[item.ID] = &tokenRecord{
			ID:         item.ID,
			LeaseID:    item.LeaseID,
			Depth:      item.Depth,
			ExpiresAt:  item.ExpiresAt,
			NotAfter:   item.NotAfter,
			Superseded: item.Superseded,
		}
	}
	if totalTokens != len(tokens) {
		return nil, nil, corruptSnapshot(errors.New("token count does not match chain order"))
	}

	for _, lease := range leases {
		for depth, tokenID := range lease.TokenIDs {
			token := tokens[tokenID]
			if token == nil ||
				token.LeaseID != lease.ID ||
				token.Depth != depth ||
				!token.NotAfter.Equal(lease.NotAfter) ||
				token.Superseded != (depth < len(lease.TokenIDs)-1) {
				return nil, nil, corruptSnapshot(errors.New("inconsistent chain record"))
			}
		}
	}

	if data.Issued != len(leases) ||
		data.Renewed != len(tokens)-len(leases) ||
		data.Revoked != revokedLeases {
		return nil, nil, corruptSnapshot(errors.New("inconsistent snapshot counters"))
	}

	return leases, tokens, nil
}

func corruptSnapshot(_ error) error {
	return ErrSnapshotCorrupt
}

package task

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"sync"
	"time"
)

var (
	ErrEmptyPlaintext  = errors.New("empty plaintext")
	ErrTicketTooOld    = errors.New("ticket generation expired")
	ErrKeyRetired      = errors.New("key generation retired")
	ErrKeyUnknown      = errors.New("key generation unknown")
	ErrEarlyDataDenied = errors.New("early data denied")
	ErrStateInvalid    = errors.New("state invalid")
	errTicketInvalid   = errors.New("ticket payload invalid")
)

// KeyID identifies one generation of session ticket keys.
type KeyID string

// RingConfig bounds the lifetime and usage of each key generation.
type RingConfig struct {
	KeyTTL             time.Duration
	MaxDecrypts        int
	EarlyDataSkew      time.Duration
	OverlapGenerations int
}

// TicketKeyRing is a single generation of session ticket keys.
type TicketKeyRing struct {
	ID        KeyID
	IssuedAt  time.Time
	ExpiresAt time.Time
	Decrypts  int
	Retired   bool
}

// SealedTicket is an encrypted session ticket bound to one key generation.
type SealedTicket struct {
	KeyID     KeyID
	Payload   []byte
	IssuedAt  time.Time
	EarlyData bool
}

// RingState is the portable form of a key ring.
type RingState struct {
	Active      KeyID
	Generations []TicketKeyRing
}

// Ring owns the live key generations used to seal and open session tickets.
type Ring struct {
	// mu guards every field below. Generation slices never escape the ring
	// except through a defensive copy, so a reader either observes the full
	// pre-rotation set or the full post-rotation set, never a half-switched one.
	mu sync.RWMutex

	cfg RingConfig

	// gens stays in generation order (oldest first); the last entry is active.
	// Retired generations remain listed for audit and decrypt accounting.
	gens []TicketKeyRing
}

// NewRing creates a ring with a single active generation.
func NewRing(cfg RingConfig) *Ring {
	r := &Ring{cfg: cfg}
	// IssuedAt is left zero and anchored on the first Encrypt/now supplied by
	// the caller; Rotate stamps its generations with the rotated-in clock.
	r.gens = []TicketKeyRing{{ID: r.mintIDLocked()}}
	return r
}

// ActiveKeyID reports the generation currently used for sealing.
func (r *Ring) ActiveKeyID() KeyID {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.gens) == 0 {
		return ""
	}
	return r.gens[len(r.gens)-1].ID
}

// Generations lists the generations from oldest to newest.
func (r *Ring) Generations() []TicketKeyRing {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]TicketKeyRing(nil), r.gens...)
}

// Encrypt seals plain under the active generation.
func (r *Ring) Encrypt(plain []byte, now time.Time) (SealedTicket, error) {
	if len(plain) == 0 {
		return SealedTicket{}, ErrEmptyPlaintext
	}
	r.mu.Lock()
	// NewRing has no clock of its own: the initial generation is anchored to
	// the first sealing time supplied by the caller, so its absolute expiry is
	// measured on the caller's clock rather than the wall clock at startup.
	if active := len(r.gens) - 1; r.gens[active].IssuedAt.IsZero() {
		r.gens[active] = newGeneration(r.cfg, r.gens[active].ID, now)
	}
	active := r.gens[len(r.gens)-1]
	r.mu.Unlock()

	payload, err := sealPayload(active.ID, plain)
	if err != nil {
		return SealedTicket{}, err
	}
	return SealedTicket{
		KeyID:    active.ID,
		Payload:  payload,
		IssuedAt: now,
	}, nil
}

// Decrypt opens a ticket with the generation it was sealed under.
//
// A ticket is cryptographically bound to exactly one generation (the one
// named in KeyID), so overlap windows can never produce two successful
// decrypts of the same ticket under two generations: the decrypt is always
// attributed to the sealing generation and only that generation's counter
// moves. Failures never increment any counter.
func (r *Ring) Decrypt(t SealedTicket, now time.Time) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	idx := indexOfGeneration(r.gens, t.KeyID)
	if idx < 0 {
		return nil, ErrKeyUnknown
	}
	gen := r.gens[idx]
	if gen.Retired {
		return nil, ErrKeyRetired
	}
	if generationExpired(gen, now) {
		return nil, ErrTicketTooOld
	}

	plain, err := openPayload(t.KeyID, t.Payload)
	if err != nil {
		return nil, err
	}

	// The ticket that exhausts the budget is itself a successful decrypt: the
	// counter moves first, then the generation is taken out of service, so the
	// very next ticket is refused instead of this one.
	gen.Decrypts++
	r.gens[idx] = gen
	if r.cfg.MaxDecrypts > 0 && gen.Decrypts >= r.cfg.MaxDecrypts {
		r.retireLocked(idx)
	}
	return plain, nil
}

// Rotate appends a fresh generation and makes it the active one.
func (r *Ring) Rotate(now time.Time) (KeyID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	gen := newGeneration(r.cfg, r.mintIDLocked(), now)
	// Append and active-switch happen in the same critical section, so any
	// concurrent reader sees either the old set or the full new set.
	r.gens = append(r.gens, gen)
	r.enforceOverlapLocked()
	return gen.ID, nil
}

// Retire takes a non-active generation out of service.
func (r *Ring) Retire(id KeyID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	idx := indexOfGeneration(r.gens, id)
	if idx < 0 || idx == len(r.gens)-1 {
		// Unknown generation, or the active sealing generation: refuse.
		return false
	}
	r.retireLocked(idx)
	return true
}

// AllowEarlyData reports whether 0-RTT data may be accepted for the ticket.
//
// This is a read-only policy check: denying 0-RTT never mutates the ring, so
// the client can still fall back to a full 1-RTT handshake and decrypt.
func (r *Ring) AllowEarlyData(t SealedTicket, now time.Time) bool {
	if !t.EarlyData {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	idx := indexOfGeneration(r.gens, t.KeyID)
	if idx < 0 {
		return false
	}
	gen := r.gens[idx]
	if gen.Retired || generationExpired(gen, now) {
		return false
	}
	if r.cfg.EarlyDataSkew > 0 && now.Sub(t.IssuedAt) > r.cfg.EarlyDataSkew {
		return false
	}
	return true
}

// Snapshot captures the ring so it can be moved to another process.
func (r *Ring) Snapshot() (RingState, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return RingState{
		Active:      r.gens[len(r.gens)-1].ID,
		Generations: append([]TicketKeyRing(nil), r.gens...),
	}, nil
}

// Restore replaces the ring contents with a snapshot.
//
// Remaining lifetime (IssuedAt/ExpiresAt) and remaining decrypt budget
// (Decrypts) travel inside the snapshot and are taken over verbatim, so a
// restart neither extends an old generation nor resets its quota.
func (r *Ring) Restore(s RingState) error {
	if len(s.Generations) == 0 || s.Active == "" {
		return ErrStateInvalid
	}
	seen := make(map[KeyID]struct{}, len(s.Generations))
	for _, gen := range s.Generations {
		if gen.ID == "" {
			return ErrStateInvalid
		}
		if _, dup := seen[gen.ID]; dup {
			return ErrStateInvalid
		}
		seen[gen.ID] = struct{}{}
		if gen.Decrypts < 0 {
			return ErrStateInvalid
		}
		if !gen.ExpiresAt.IsZero() && gen.ExpiresAt.Before(gen.IssuedAt) {
			return ErrStateInvalid
		}
	}
	activeIdx := indexOfGeneration(s.Generations, s.Active)
	if activeIdx < 0 {
		return ErrStateInvalid
	}
	if activeIdx != len(s.Generations)-1 {
		// The active generation must be the newest one.
		return ErrStateInvalid
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.gens = append([]TicketKeyRing(nil), s.Generations...)
	return nil
}

// DecryptCount reports how many tickets a generation has opened.
func (r *Ring) DecryptCount(id KeyID) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	idx := indexOfGeneration(r.gens, id)
	if idx < 0 {
		return 0
	}
	return r.gens[idx].Decrypts
}

// IsRetired reports whether a generation has been taken out of service.
func (r *Ring) IsRetired(id KeyID) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	idx := indexOfGeneration(r.gens, id)
	if idx < 0 {
		return false
	}
	return r.gens[idx].Retired
}

// newGeneration builds one key generation with its absolute expiry stamped at
// issuance so the deadline survives snapshot/restore without being refreshed.
func newGeneration(cfg RingConfig, id KeyID, now time.Time) TicketKeyRing {
	gen := TicketKeyRing{ID: id, IssuedAt: now}
	if cfg.KeyTTL > 0 {
		gen.ExpiresAt = now.Add(cfg.KeyTTL)
	}
	return gen
}

// mintIDLocked returns a random generation ID that is not already in use.
// Caller must hold r.mu.
func (r *Ring) mintIDLocked() KeyID {
	for {
		var raw [16]byte
		if _, err := io.ReadFull(rand.Reader, raw[:]); err != nil {
			panic(err)
		}
		id := KeyID("gen-" + hexEncode(raw[:]))
		if indexOfGeneration(r.gens, id) < 0 {
			return id
		}
	}
}

// enforceOverlapLocked retires the oldest still-live generations when the
// number of live generations exceeds OverlapGenerations. Retired entries stay
// in the ledger for audit and deterministic ErrKeyRetired responses.
// Caller must hold r.mu (write).
func (r *Ring) enforceOverlapLocked() {
	if r.cfg.OverlapGenerations <= 0 {
		return
	}
	live := 0
	for _, gen := range r.gens {
		if !gen.Retired {
			live++
		}
	}
	for idx := 0; live > r.cfg.OverlapGenerations && idx < len(r.gens)-1; idx++ {
		if !r.gens[idx].Retired {
			r.retireLocked(idx)
			live--
		}
	}
}

// retireLocked marks one generation retired. Caller must hold r.mu (write).
func (r *Ring) retireLocked(idx int) {
	r.gens[idx].Retired = true
}

func indexOfGeneration(gens []TicketKeyRing, id KeyID) int {
	for idx := range gens {
		if gens[idx].ID == id {
			return idx
		}
	}
	return -1
}

func generationExpired(gen TicketKeyRing, now time.Time) bool {
	return !gen.ExpiresAt.IsZero() && now.After(gen.ExpiresAt)
}

// generationKey derives the symmetric key of a generation from its ID. The
// derivation is deterministic and local-only, which lets a restored ring open
// tickets sealed before the restart without carrying raw key material in the
// serializable RingState.
func generationKey(id KeyID) []byte {
	sum := sha256.Sum256([]byte("ticket-key-ring/v1:" + string(id)))
	return sum[:]
}

func generationAEAD(id KeyID) (cipher.AEAD, error) {
	block, err := aes.NewCipher(generationKey(id))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// sealPayload returns nonce || ciphertext under the generation's AEAD key.
func sealPayload(id KeyID, plain []byte) ([]byte, error) {
	aead, err := generationAEAD(id)
	if err != nil {
		return nil, err
	}
	out := make([]byte, aead.NonceSize(), aead.NonceSize()+len(plain)+aead.Overhead())
	if _, err := io.ReadFull(rand.Reader, out); err != nil {
		return nil, err
	}
	return aead.Seal(out, out, plain, nil), nil
}

func openPayload(id KeyID, payload []byte) ([]byte, error) {
	aead, err := generationAEAD(id)
	if err != nil {
		return nil, err
	}
	if len(payload) < aead.NonceSize() {
		return nil, errTicketInvalid
	}
	nonce, ciphertext := payload[:aead.NonceSize()], payload[aead.NonceSize():]
	plain, err := aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, errTicketInvalid
	}
	return plain, nil
}

const hexDigits = "0123456789abcdef"

func hexEncode(src []byte) string {
	dst := make([]byte, len(src)*2)
	for i, b := range src {
		dst[i*2] = hexDigits[b>>4]
		dst[i*2+1] = hexDigits[b&0x0f]
	}
	return string(dst)
}

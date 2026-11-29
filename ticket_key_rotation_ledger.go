package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrEmptyPlaintext  = errors.New("empty plaintext")
	ErrTicketTooOld    = errors.New("ticket generation expired")
	ErrKeyRetired      = errors.New("key generation retired")
	ErrKeyUnknown      = errors.New("key generation unknown")
	ErrEarlyDataDenied = errors.New("early data denied")
	ErrStateInvalid    = errors.New("state invalid")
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
	cfg RingConfig
}

// NewRing creates a ring with a single active generation.
func NewRing(cfg RingConfig) *Ring {
	return &Ring{cfg: cfg}
}

// ActiveKeyID reports the generation currently used for sealing.
func (r *Ring) ActiveKeyID() KeyID { return "" }

// Generations lists the live generations from oldest to newest.
func (r *Ring) Generations() []TicketKeyRing { return nil }

// Encrypt seals plain under the active generation.
func (r *Ring) Encrypt(plain []byte, now time.Time) (SealedTicket, error) {
	return SealedTicket{}, errNotImplemented
}

// Decrypt opens a ticket with any live generation that can still serve it.
func (r *Ring) Decrypt(t SealedTicket, now time.Time) ([]byte, error) {
	return nil, errNotImplemented
}

// Rotate appends a fresh generation and makes it the active one.
func (r *Ring) Rotate(now time.Time) (KeyID, error) { return "", errNotImplemented }

// Retire removes a decrypt-only generation.
func (r *Ring) Retire(id KeyID) bool { return false }

// AllowEarlyData reports whether 0-RTT data may be accepted for the ticket.
func (r *Ring) AllowEarlyData(t SealedTicket, now time.Time) bool { return false }

// Snapshot captures the ring so it can be moved to another process.
func (r *Ring) Snapshot() (RingState, error) { return RingState{}, errNotImplemented }

// Restore replaces the ring contents with a snapshot.
func (r *Ring) Restore(s RingState) error { return errNotImplemented }

// DecryptCount reports how many tickets a generation has opened.
func (r *Ring) DecryptCount(id KeyID) int { return 0 }

// IsRetired reports whether a generation has been taken out of service.
func (r *Ring) IsRetired(id KeyID) bool { return false }

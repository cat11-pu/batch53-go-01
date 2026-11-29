package task

import (
	"crypto/x509"
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrHostUnknown  = errors.New("host not pinned")
	ErrHostDisabled = errors.New("host has no usable pins")
	ErrPinDuplicate = errors.New("pin already present")
	ErrPinLimit     = errors.New("pin limit reached")
	ErrHostLimit    = errors.New("host limit reached")
	ErrPinUnknown   = errors.New("pin not found")
	ErrPinMismatch  = errors.New("no mandatory pin matched")
	ErrBackupOnly   = errors.New("backup pin alone cannot authorize")
	ErrInvalidPin   = errors.New("invalid pin")
	ErrStateInvalid = errors.New("state invalid")
)

// Pin is one SPKI fingerprint allowed for a host.
type Pin struct {
	Hash      [32]byte
	Backup    bool
	ExpiresAt time.Time
}

// PinSet is the pinned fingerprint collection of one host.
type PinSet struct {
	Host string
	Pins []Pin
}

// PinLimits bounds the registry size.
type PinLimits struct {
	MaxPinsPerHost int
	MaxHosts       int
	RotationGrace  time.Duration
}

// MatchResult describes which pin authorized a certificate chain.
type MatchResult struct {
	Host       string
	Matched    bool
	Pin        Pin
	BackupOnly bool
	ChainDepth int
}

// Registry holds one pin set per host.
type Registry struct {
	cfg PinLimits
}

// NewRegistry creates an empty pin registry.
func NewRegistry(cfg PinLimits) *Registry {
	return &Registry{cfg: cfg}
}

// Add attaches a pin to a host.
func (r *Registry) Add(host string, pin Pin) error { return errNotImplemented }

// Remove detaches a pin from a host.
func (r *Registry) Remove(host string, pin Pin) error { return errNotImplemented }

// Match verifies a certificate chain against the host pin set.
func (r *Registry) Match(host string, chain []*x509.Certificate) (MatchResult, error) {
	return MatchResult{}, errNotImplemented
}

// Promote turns a backup pin into a mandatory one.
func (r *Registry) Promote(host string, pin Pin) error { return errNotImplemented }

// Expire drops pins whose lifetime ended, returning how many were removed.
func (r *Registry) Expire(now time.Time) int { return 0 }

// Snapshot copies every host pin set, ordered by host name.
func (r *Registry) Snapshot() ([]PinSet, error) { return nil, errNotImplemented }

// Restore replaces the registry contents with a snapshot.
func (r *Registry) Restore(sets []PinSet) error { return errNotImplemented }

// HostCount reports how many hosts are registered.
func (r *Registry) HostCount() int { return 0 }

// PinCount reports how many pins a host currently has.
func (r *Registry) PinCount(host string) (int, error) { return 0, errNotImplemented }

// HasPin reports whether a host already carries the pin.
func (r *Registry) HasPin(host string, pin Pin) (bool, error) { return false, errNotImplemented }

// NormalizeHost folds a host name into its canonical form.
func (r *Registry) NormalizeHost(host string) string { return "" }

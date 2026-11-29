package task

import (
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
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
	mu    sync.RWMutex
	cfg   PinLimits
	hosts map[string][]Pin
}

// NewRegistry creates an empty pin registry.
func NewRegistry(cfg PinLimits) *Registry {
	return &Registry{
		cfg:   cfg,
		hosts: make(map[string][]Pin),
	}
}

// Add attaches a pin to a host.
func (r *Registry) Add(host string, pin Pin) error {
	if pin.Hash == ([32]byte{}) {
		return ErrInvalidPin
	}

	host = r.NormalizeHost(host)

	r.mu.Lock()
	defer r.mu.Unlock()

	pins, exists := r.hosts[host]
	if pinIndex(pins, pin.Hash) >= 0 {
		return ErrPinDuplicate
	}
	if !exists && len(r.hosts) >= r.cfg.MaxHosts {
		return ErrHostLimit
	}
	if len(pins) >= r.cfg.MaxPinsPerHost {
		return ErrPinLimit
	}

	next := make([]Pin, len(pins)+1)
	copy(next, pins)
	next[len(pins)] = pin
	r.hosts[host] = next
	return nil
}

// Remove detaches a pin from a host.
func (r *Registry) Remove(host string, pin Pin) error {
	host = r.NormalizeHost(host)

	r.mu.Lock()
	defer r.mu.Unlock()

	pins, exists := r.hosts[host]
	if !exists {
		return ErrHostUnknown
	}

	idx := pinIndex(pins, pin.Hash)
	if idx < 0 {
		return ErrPinUnknown
	}

	next := make([]Pin, 0, len(pins)-1)
	next = append(next, pins[:idx]...)
	next = append(next, pins[idx+1:]...)
	r.hosts[host] = next
	return nil
}

// Match verifies a certificate chain against the host pin set.
func (r *Registry) Match(host string, chain []*x509.Certificate) (MatchResult, error) {
	host = r.NormalizeHost(host)

	r.mu.RLock()
	pins, exists := r.hosts[host]
	r.mu.RUnlock()

	result := MatchResult{Host: host}
	if !exists {
		return result, ErrHostUnknown
	}
	if len(pins) == 0 {
		return result, ErrHostDisabled
	}

	var backup *MatchResult
	for depth, cert := range chain {
		if cert == nil {
			continue
		}

		hash := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
		for _, pin := range pins {
			if pin.Hash != hash {
				continue
			}
			if !pin.Backup {
				return MatchResult{
					Host:       host,
					Matched:    true,
					Pin:        pin,
					ChainDepth: depth,
				}, nil
			}
			if backup == nil {
				match := MatchResult{
					Host:       host,
					Matched:    false,
					Pin:        pin,
					BackupOnly: true,
					ChainDepth: depth,
				}
				backup = &match
			}
		}
	}

	if backup != nil {
		return *backup, ErrBackupOnly
	}
	return result, ErrPinMismatch
}

// Promote turns a backup pin into a mandatory one.
func (r *Registry) Promote(host string, pin Pin) error {
	host = r.NormalizeHost(host)

	r.mu.Lock()
	defer r.mu.Unlock()

	pins, exists := r.hosts[host]
	if !exists {
		return ErrHostUnknown
	}

	idx := pinIndex(pins, pin.Hash)
	if idx < 0 {
		return ErrPinUnknown
	}
	if !pins[idx].Backup {
		return nil
	}

	next := make([]Pin, len(pins))
	copy(next, pins)
	next[idx].Backup = false
	r.hosts[host] = next
	return nil
}

// Expire drops pins whose lifetime ended, returning how many were removed.
func (r *Registry) Expire(now time.Time) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	removed := 0
	for host, pins := range r.hosts {
		expired := 0
		for _, pin := range pins {
			if !pin.ExpiresAt.After(now) {
				expired++
			}
		}
		if expired == 0 {
			continue
		}

		next := make([]Pin, 0, len(pins)-expired)
		for _, pin := range pins {
			if pin.ExpiresAt.After(now) {
				next = append(next, pin)
			}
		}
		r.hosts[host] = next
		removed += expired
	}
	return removed
}

// Snapshot copies every host pin set, ordered by host name.
func (r *Registry) Snapshot() ([]PinSet, error) {
	r.mu.RLock()
	sets := make([]PinSet, 0, len(r.hosts))
	for host, pins := range r.hosts {
		copied := clonePins(pins)
		sets = append(sets, PinSet{Host: host, Pins: copied})
	}
	r.mu.RUnlock()

	sort.Slice(sets, func(i, j int) bool {
		return sets[i].Host < sets[j].Host
	})
	return sets, nil
}

// Restore replaces the registry contents with a snapshot.
func (r *Registry) Restore(sets []PinSet) error {
	next := make(map[string][]Pin, len(sets))
	for _, set := range sets {
		host := r.NormalizeHost(set.Host)
		if _, exists := next[host]; exists {
			return ErrStateInvalid
		}
		if len(next) >= r.cfg.MaxHosts {
			return ErrStateInvalid
		}

		pins := clonePins(set.Pins)
		if len(pins) > r.cfg.MaxPinsPerHost {
			return ErrStateInvalid
		}

		seen := make(map[[32]byte]struct{}, len(pins))
		for _, pin := range pins {
			if pin.Hash == ([32]byte{}) {
				return ErrStateInvalid
			}
			if _, duplicate := seen[pin.Hash]; duplicate {
				return ErrStateInvalid
			}
			seen[pin.Hash] = struct{}{}
		}
		next[host] = pins
	}

	r.mu.Lock()
	r.hosts = next
	r.mu.Unlock()
	return nil
}

// HostCount reports how many hosts are registered.
func (r *Registry) HostCount() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.hosts)
}

// PinCount reports how many pins a host currently has.
func (r *Registry) PinCount(host string) (int, error) {
	host = r.NormalizeHost(host)

	r.mu.RLock()
	defer r.mu.RUnlock()

	pins, exists := r.hosts[host]
	if !exists {
		return 0, ErrHostUnknown
	}
	return len(pins), nil
}

// HasPin reports whether a host already carries the pin.
func (r *Registry) HasPin(host string, pin Pin) (bool, error) {
	host = r.NormalizeHost(host)

	r.mu.RLock()
	defer r.mu.RUnlock()

	pins, exists := r.hosts[host]
	if !exists {
		return false, ErrHostUnknown
	}
	return pinIndex(pins, pin.Hash) >= 0, nil
}

// NormalizeHost folds a host name into its canonical form.
func (r *Registry) NormalizeHost(host string) string {
	return strings.TrimRight(strings.ToLower(host), ".")
}

func pinIndex(pins []Pin, hash [32]byte) int {
	for i, pin := range pins {
		if pin.Hash == hash {
			return i
		}
	}
	return -1
}

func clonePins(pins []Pin) []Pin {
	if pins == nil {
		return nil
	}
	copied := make([]Pin, len(pins))
	copy(copied, pins)
	return copied
}
